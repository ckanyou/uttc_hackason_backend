package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

var statusLabels = map[domain.ItemStatus]string{
	domain.ItemOnSale: "出品中", domain.ItemTrading: "取引中", domain.ItemSold: "売り切れ",
}

// qaKey は答えを覚えておくときのキー。商品が更新されたら（updated_at が変われば）別のキーになるので、
// 古い説明に基づいた答えを返さない。質問は表記の揺れ（空白・末尾の？・大文字小文字）をそろえる。
// 日本語の質問は空白の有無が意味を変えないので、空白はすべて除く。
func qaKey(it domain.Item, lang, q string) string {
	q = strings.ToLower(strings.Join(strings.Fields(q), ""))
	q = strings.TrimRight(q, "?？。 ")
	return it.ID + "|" + strconv.FormatInt(it.UpdatedAt.UnixNano(), 36) + "|" + lang + "|" + q
}

// langOf は画面の言語（Accept-Language の最初の言語が英語なら "en"、それ以外は日本語の ""）。
// フロントは選んだ言語をこのヘッダーで送る。
func langOf(r *http.Request) string {
	first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	first, _, _ = strings.Cut(strings.TrimSpace(first), ";")
	if strings.HasPrefix(strings.ToLower(first), "en") {
		return ai.LangEN
	}
	return ""
}

// sse は SSE を1つずつ書き込む（複数の goroutine から呼んでも混ざらない）。
type sse struct {
	mu sync.Mutex
	w  http.ResponseWriter
	rc *http.ResponseController
}

func startSSE(w http.ResponseWriter) *sse {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	s := &sse{w: w, rc: http.NewResponseController(w)}
	_ = s.rc.Flush()
	return s
}

func (s *sse) send(event string, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if event != "" {
		_, err = fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, data)
	} else {
		_, err = fmt.Fprintf(s.w, "data: %s\n\n", data)
	}
	if err != nil {
		return err
	}
	return s.rc.Flush()
}

func (s *sse) text(t string) error {
	b, _ := json.Marshal(t)
	return s.send("", string(b))
}

// aiQA は商品への質問に、商品情報の範囲だけで答える（SSE）。形式は aiDescribe と同じで、
// 最後の event: done の data に {"cached": true/false} が入る。
func (a *API) aiQA(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.ai == nil || a.ai.QA == nil {
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "ai unavailable"}, private)
		return
	}
	var req struct {
		ItemID   string `json:"itemId"`
		Question string `json:"question"`
	}
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	in := ai.QAInput{Lang: langOf(r), Question: req.Question}
	if err := in.Validate(); err != nil {
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "invalid", Field: "question", Message: err.Error()}, private)
		return
	}
	it, err := a.svc.GetItem(r.Context(), req.ItemID)
	if err != nil {
		a.writeError(w, r, err)
		return
	}

	// よくある質問は覚えた答えを即座に返す（Gemini を呼ばないので速く、回数制限も消費しない）
	key := qaKey(it, in.Lang, in.Question)
	if cached, ok := a.ai.QACache.Get(key); ok {
		s := startSSE(w)
		_ = s.text(cached)
		_ = s.send("done", `{"cached":true}`)
		a.log.InfoContext(r.Context(), "ai qa", "cached", true, "total_ms", time.Since(start).Milliseconds())
		return
	}
	if !a.ai.Limits.Allow(u.ID) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}

	in.Title, in.Description, in.Price = it.Title, it.Description, it.Price
	in.Condition, in.Status = conditionLabels[it.Condition], statusLabels[it.Status]
	if cs, err := a.svc.Categories(r.Context()); err == nil {
		for _, c := range cs {
			if c.ID == it.CategoryID {
				in.Category = c.Name
			}
		}
	}
	// 写真は2枚まで（「傷はありますか」などに写真で答えられる。多いほど遅くなるので絞る）
	if imgs := it.Images[:min(2, len(it.Images))]; len(imgs) > 0 {
		if got, err := a.ai.Images.FetchAll(r.Context(), imgs); err == nil {
			in.Images = got
		} else {
			a.log.WarnContext(r.Context(), "ai qa: images skipped", "err", err.Error()) // 写真なしでも答えは作れる
		}
	}

	s := startSSE(w)
	var answer strings.Builder
	var first time.Duration
	emit := ai.Capped(1000, func(t string) error {
		if first == 0 {
			first = time.Since(start)
		}
		answer.WriteString(t)
		return s.text(t)
	})
	err = a.ai.QA.StreamAnswer(r.Context(), in, emit)
	a.log.InfoContext(r.Context(), "ai qa", "cached", false, "images", len(in.Images),
		"first_ms", first.Milliseconds(), "total_ms", time.Since(start).Milliseconds(), "ok", err == nil)
	if err != nil {
		code := "failed"
		if errors.Is(err, ai.ErrBlocked) {
			code = "blocked"
		} else {
			a.log.ErrorContext(r.Context(), "ai qa failed", "err", err.Error())
		}
		_ = s.send("error", `{"error":`+strconv.Quote(code)+`}`)
		return
	}
	a.ai.QACache.Set(key, answer.String())
	_ = s.send("done", `{"cached":false}`)
}
