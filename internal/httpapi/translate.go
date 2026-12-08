package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/cache"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// 画面を英語にしたときの、商品名・説明の翻訳。
//
// 読み取り（GET）に ?lang=en が付いていれば、一覧の商品名と、商品ページの商品名・説明を訳して返す。
// 訳は元の文のハッシュで覚える（メモリ → DB の text_translations → 無ければ AI）。同じ文を訳すのは1回だけで、
// 出品者が文を直せば別の文として訳し直す。商品ページの元の文はそのまま返し、訳は translation に別に入れる
// （編集画面が訳を元の文として保存しないように）。
//
// 誰でも呼べる GET から AI を呼ぶので、訳すのは保存されている商品の文だけ・同じ文は同時に1回だけ・
// AI の呼び出しは同時に translateConcurrency 回まで、に絞る（費用が商品の数で頭打ちになる）。

const (
	translateConcurrency = 3
	translateBatchTexts  = 30   // 1回の問い合わせで訳す文の数
	translateBatchRunes  = 6000 // 1回の問い合わせで訳す文字数
	translateTimeout     = 40 * time.Second
	listTranslateWait    = 2500 * time.Millisecond // 一覧はここまで待つ（間に合わなかった分は次に開いたときに訳が出る）
	itemTranslateWait    = 6 * time.Second
)

type translator struct {
	ai       ai.Translator
	svc      *usecase.Service
	log      func(msg string, args ...any)
	sem      chan struct{}
	mem      *cache.TTL[string, string] // lang|hash → 訳（訳せなかった文は "" を短く覚える: failed）
	failed   *cache.TTL[string, bool]
	mu       sync.Mutex
	inflight map[string]chan struct{}
}

func newTranslator(t ai.Translator, svc *usecase.Service, log func(string, ...any)) *translator {
	return &translator{ai: t, svc: svc, log: log, sem: make(chan struct{}, translateConcurrency),
		mem: cache.NewTTL[string, string](6*time.Hour, 20_000), failed: cache.NewTTL[string, bool](10*time.Minute, 5_000),
		inflight: map[string]chan struct{}{}}
}

// reqLang は読み取りで訳す言語（?lang=en のときだけ。ほかは訳さない）。
func reqLang(r *http.Request) string {
	if r.URL.Query().Get("lang") == ai.LangEN {
		return ai.LangEN
	}
	return ""
}

func textHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

// needsTranslation は訳す必要がある文か（空や ASCII だけの文は英語の画面でもそのまま読める）。
func needsTranslation(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

// localize は ptrs の文を訳に置き換える（その場で書き換える）。wait まで待って間に合わなかった分は元の文のまま。
// 戻り値は、まだ訳していない文が残っているか。
func (t *translator) localize(ctx context.Context, lang string, ptrs []*string, wait time.Duration) (pending bool) {
	if t == nil || lang == "" || len(ptrs) == 0 {
		return false
	}
	byHash := map[string][]*string{}
	src := map[string]string{}
	for _, p := range ptrs {
		if p == nil || !needsTranslation(*p) {
			continue
		}
		h := textHash(*p)
		byHash[h] = append(byHash[h], p)
		src[h] = *p
	}
	if len(byHash) == 0 {
		return false
	}
	apply := func() (missing []string) {
		for h, ps := range byHash {
			v, ok := t.mem.Get(lang + "|" + h)
			if !ok {
				missing = append(missing, h)
				continue
			}
			for _, p := range ps {
				*p = v
			}
			delete(byHash, h)
		}
		return missing
	}
	missing := apply()
	if len(missing) == 0 {
		return false
	}
	// メモリに無ければ DB から
	if got, err := t.svc.Translations(ctx, lang, missing); err == nil {
		for h, v := range got {
			t.mem.Set(lang+"|"+h, v)
		}
	} else if ctx.Err() == nil {
		t.log("load translations failed", "err", err.Error())
	}
	missing = apply()
	if len(missing) == 0 {
		return false
	}
	// それでも無ければ AI で訳す（待っている人がいなくなっても最後まで訳して覚える）
	var waits []chan struct{}
	var todo []string
	t.mu.Lock()
	for _, h := range missing {
		if _, bad := t.failed.Get(lang + "|" + h); bad {
			continue
		}
		if ch, ok := t.inflight[lang+"|"+h]; ok {
			waits = append(waits, ch)
			continue
		}
		ch := make(chan struct{})
		t.inflight[lang+"|"+h] = ch
		waits = append(waits, ch)
		todo = append(todo, h)
	}
	t.mu.Unlock()
	for _, batch := range batches(todo, src) {
		texts := make([]string, len(batch))
		for i, h := range batch {
			texts[i] = src[h]
		}
		// 待っている人がいなくなっても最後まで訳して覚える（要求の取り消しは引き継がない）
		go t.run(context.WithoutCancel(ctx), lang, batch, texts)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for _, ch := range waits {
		select {
		case <-ch:
		case <-timer.C:
			return len(apply()) > 0
		case <-ctx.Done():
			return true
		}
	}
	return len(apply()) > 0
}

// batches は文を、1回の問い合わせに入る大きさに分ける。
func batches(hashes []string, src map[string]string) [][]string {
	var out [][]string
	var cur []string
	runes := 0
	for _, h := range hashes {
		n := utf8.RuneCountInString(src[h])
		if len(cur) > 0 && (len(cur) >= translateBatchTexts || runes+n > translateBatchRunes) {
			out = append(out, cur)
			cur, runes = nil, 0
		}
		cur = append(cur, h)
		runes += n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func (t *translator) run(parent context.Context, lang string, hashes, texts []string) {
	defer func() {
		t.mu.Lock()
		for _, h := range hashes {
			if ch, ok := t.inflight[lang+"|"+h]; ok {
				close(ch)
				delete(t.inflight, lang+"|"+h)
			}
		}
		t.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(parent, translateTimeout)
	defer cancel()
	select {
	case t.sem <- struct{}{}:
		defer func() { <-t.sem }()
	case <-ctx.Done():
		return
	}
	got, err := t.ai.Translate(ctx, lang, texts)
	if err != nil {
		t.log("translate failed", "err", err.Error(), "texts", len(texts))
		for _, h := range hashes {
			t.failed.Set(lang+"|"+h, true)
		}
		return
	}
	save := map[string]string{}
	for i, h := range hashes {
		if i < len(got) && got[i] != "" {
			save[h] = got[i]
			t.mem.Set(lang+"|"+h, got[i])
		} else {
			t.failed.Set(lang+"|"+h, true)
		}
	}
	if err := t.svc.SaveTranslations(ctx, lang, save); err != nil {
		t.log("save translations failed", "err", err.Error())
	}
}

// localizeTitles は一覧の商品名を訳した写しを返す（元の配列は覚えておいた一覧と共有していることがあるので書き換えない）。
func localizeTitles[T any](a *API, r *http.Request, items []T, title func(*T) *string) []T {
	lang := reqLang(r)
	if lang == "" || a.tr == nil || len(items) == 0 {
		return items
	}
	out := append([]T(nil), items...)
	ptrs := make([]*string, len(out))
	for i := range out {
		ptrs[i] = title(&out[i])
	}
	a.tr.localize(r.Context(), lang, ptrs, listTranslateWait)
	return out
}

func (a *API) localizeSummaries(r *http.Request, items []domain.ItemSummary) []domain.ItemSummary {
	return localizeTitles(a, r, items, func(it *domain.ItemSummary) *string { return &it.Title })
}

// itemTranslation は商品ページの訳（元の文は Item のまま）。
type itemTranslation struct {
	Lang        string `json:"lang"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type itemView struct {
	domain.Item
	Translation *itemTranslation `json:"translation,omitempty"`
	// Translating は訳がまだ間に合っていない（少し待って取り直せば訳が入る）
	Translating bool `json:"translating,omitempty"`
}

// localizeItem は商品ページの商品名・説明の訳を付ける。
func (a *API) localizeItem(r *http.Request, it domain.Item) itemView {
	v := itemView{Item: it}
	lang := reqLang(r)
	if lang == "" || a.tr == nil || (!needsTranslation(it.Title) && !needsTranslation(it.Description)) {
		return v
	}
	tr := itemTranslation{Lang: lang, Title: it.Title, Description: it.Description}
	v.Translating = a.tr.localize(r.Context(), lang, []*string{&tr.Title, &tr.Description}, itemTranslateWait)
	if tr.Title != it.Title || tr.Description != it.Description {
		v.Translation = &tr
	}
	return v
}
