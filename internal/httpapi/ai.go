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
	"github.com/ckanyou/uttc_hackason_backend/internal/cache"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// AIDeps は AI 機能に必要なもの。nil なら AI のエンドポイントは 503 を返す。
type AIDeps struct {
	Gen ai.Generator
	// Attrs があれば、説明文と並行してカテゴリ・状態・価格も提案する（nil なら提案しない）
	Attrs ai.AttributeSuggester
	// Market があれば、ほかのサイトの相場（Google 検索）も調べて価格を提案する（nil なら調べない）
	Market ai.MarketPricer
	// QA があれば商品への質問に答える。QACache は答えを覚えておく場所（nil ならここで作らない。server が作る）
	QA      ai.Answerer
	QACache *cache.TTL[string, string]
	Images  *ai.ImageFetcher
	// Limits は1ユーザーあたりの回数制限。生成は書き込みより高くつくので別枠で厳しくする。
	Limits *middleware.RateLimiter
	// Search は自然文検索（nil なら自然文をそのまま検索語にする）。SearchCache は同じ文の答えを覚える場所
	Search      ai.SearchInterpreter
	SearchCache *cache.TTL[string, ai.SearchIntent]
	// Checker は出品前の AI チェック（nil なら決まった語の判定だけ）
	Checker ai.ItemChecker
	// Negotiator は値下げ交渉の補助（nil なら 503）。MarketCache は商品ごとの相場を覚える場所（検索の回数と待ち時間を減らす）
	Negotiator  ai.Negotiator
	MarketCache *cache.TTL[string, ai.MarketPrice]
	// Tagger はタグの提案と言い換え（nil なら 503）
	Tagger ai.Tagger
	// Planner は値下げ交渉の3つの案と相談（nil なら案は式だけで作り、相談は 503）
	Planner ai.NegotiationPlanner
	// Translator は英語の画面での商品名・説明の翻訳（nil なら訳さない）
	Translator ai.Translator
}

var conditionLabels = map[domain.Condition]string{
	domain.CondNew: "新品・未使用", domain.CondLikeNew: "未使用に近い", domain.CondGood: "目立った傷や汚れなし",
	domain.CondFair: "やや傷や汚れあり", domain.CondPoor: "傷や汚れあり", domain.CondBad: "全体的に状態が悪い",
}

type describeRequest struct {
	Title      string           `json:"title"`
	CategoryID string           `json:"categoryId"`
	Condition  domain.Condition `json:"condition"`
	Notes      string           `json:"notes"`
	Images     []string         `json:"images"`
	// Autofill が true なら、カテゴリ・状態・価格の提案も返す（event: attributes）
	Autofill bool `json:"autofill"`
}

// aiDescribe は商品説明の下書きを SSE で返す。
//
//	data: "生成された文字"   … 何回か続く（JSON 文字列なので改行も安全に運べる）
//	event: attributes       … autofill のとき1回。{"categoryId","condition","price","priceReason"}
//	event: done             … 正常終了
//	event: error            … 途中で失敗（data に {"error": "..."}）
//
// 生成を始める前のエラー（未ログイン・入力不正・回数超過）は普通の JSON で返す。
func (a *API) aiDescribe(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.ai == nil {
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "ai unavailable"}, private)
		return
	}
	if !a.ai.Limits.Allow(u.ID) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}
	var req describeRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	in := ai.DescribeInput{
		Lang:  langOf(r),
		Title: req.Title, Condition: conditionLabels[req.Condition],
		Notes: req.Notes, ImageURLs: req.Images,
	}
	if err := in.Validate(); err != nil {
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "invalid", Message: err.Error()}, private)
		return
	}
	if req.CategoryID != "" {
		if cs, err := a.svc.Categories(r.Context()); err == nil {
			for _, c := range cs {
				if c.ID == req.CategoryID {
					in.Category = c.Name
				}
			}
		}
	}
	if len(in.ImageURLs) > 0 {
		imgs, err := a.ai.Images.FetchAll(r.Context(), in.ImageURLs)
		if err != nil {
			if ai.IsBadImage(err) {
				writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "invalid", Field: "images"}, private)
				return
			}
			a.writeError(w, r, err)
			return
		}
		in.Images = imgs
	}
	fetched := time.Since(start)

	// カテゴリ・状態・価格の提案は、説明文と同時に別の問い合わせで作る（待ち時間を足し算にしない）
	var attrs <-chan ai.Attributes
	if req.Autofill && a.ai.Attrs != nil {
		attrs = a.startAttributes(r, in)
	}
	var market <-chan ai.MarketPrice
	if req.Autofill && a.ai.Market != nil {
		market = a.startMarket(r, in)
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // 途中の中継でまとめられないように
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	var mu sync.Mutex // 説明文とカテゴリ等の提案は別の goroutine から届くので、書き込みを1つずつにする
	write := func(format string, args ...any) error {
		mu.Lock()
		defer mu.Unlock()
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return err
		}
		return rc.Flush()
	}
	attrsSent := make(chan struct{})
	if attrs != nil {
		go func() {
			defer close(attrsSent)
			if v, ok := <-attrs; ok {
				b, _ := json.Marshal(v)
				_ = write("event: attributes\ndata: %s\n\n", b)
			}
		}()
	} else {
		close(attrsSent)
	}
	marketSent := make(chan struct{})
	go func() {
		defer close(marketSent)
		if market == nil {
			return
		}
		if v, ok := <-market; ok && v.Price > 0 {
			b, _ := json.Marshal(v)
			_ = write("event: market\ndata: %s\n\n", b)
		}
	}()

	var first time.Duration
	chars := 0
	emit := ai.Capped(ai.MaxOutputLen, func(s string) error {
		if first == 0 {
			first = time.Since(start)
		}
		chars += len([]rune(s))
		b, _ := json.Marshal(s)
		return write("data: %s\n\n", b) // 画面を閉じられたら失敗し、生成も止まる（無駄な課金をしない）
	})
	err = a.ai.Gen.StreamDescription(r.Context(), in, emit)
	<-attrsSent // 提案がまだなら届くまで待つ（リクエストの期限が来れば打ち切られる）
	<-marketSent
	a.log.InfoContext(r.Context(), "ai describe",
		"images", len(in.Images), "chars", chars,
		"fetch_ms", fetched.Milliseconds(), "first_ms", first.Milliseconds(), "total_ms", time.Since(start).Milliseconds(),
		"ok", err == nil)
	if err != nil {
		code := "failed"
		if errors.Is(err, ai.ErrBlocked) {
			code = "blocked"
		} else {
			a.log.ErrorContext(r.Context(), "ai describe failed", "err", err.Error())
		}
		_ = write("event: error\ndata: {\"error\":%s}\n\n", strconv.Quote(code))
		return
	}
	_ = write("event: done\ndata: {}\n\n")
}

// startMarket はほかのサイトの相場を別の goroutine で調べ、できたら1回だけ送る。失敗したら何も送らずに閉じる。
func (a *API) startMarket(r *http.Request, in ai.DescribeInput) <-chan ai.MarketPrice {
	out := make(chan ai.MarketPrice, 1)
	ctx := r.Context()
	go func() {
		defer close(out)
		start := time.Now()
		v, err := a.ai.Market.MarketPrice(ctx, in)
		a.log.InfoContext(ctx, "ai market", "ms", time.Since(start).Milliseconds(), "sources", len(v.Sources), "price", v.Price, "ok", err == nil)
		if err != nil {
			if ctx.Err() == nil {
				a.log.ErrorContext(ctx, "ai market failed", "err", err.Error())
			}
			return
		}
		out <- v
	}()
	return out
}

// startAttributes は提案を別の goroutine で作り、できたら1回だけ送る。失敗したら何も送らずに閉じる
// （説明文の生成は続ける。提案は補助なので、失敗しても画面の操作は止めない）。
func (a *API) startAttributes(r *http.Request, in ai.DescribeInput) <-chan ai.Attributes {
	out := make(chan ai.Attributes, 1)
	ctx := r.Context()
	go func() {
		defer close(out)
		ain := ai.AttributesInput{DescribeInput: in}
		if cs, err := a.svc.Categories(ctx); err == nil {
			for _, c := range cs {
				ain.Categories = append(ain.Categories, ai.Choice{ID: c.ID, Label: c.Name})
			}
		}
		for _, c := range domain.Conditions() {
			ain.Conditions = append(ain.Conditions, ai.Choice{ID: string(c), Label: conditionLabels[c]})
		}
		// 価格の参考: 商品名の先頭の語で、このアプリの似た商品を探す（売れたものも含む）
		if terms := usecase.SearchTerms(in.Title); len(terms) > 0 {
			q := strings.Join(terms[:min(2, len(terms))], " ")
			if items, err := a.svc.ListItems(ctx, usecase.ItemFilter{Query: q, Limit: 8}); err == nil {
				for _, it := range items {
					ain.Comparables = append(ain.Comparables, ai.Comparable{Title: it.Title, Price: it.Price, Sold: it.Status == domain.ItemSold})
				}
			}
		}
		start := time.Now()
		v, err := a.ai.Attrs.SuggestAttributes(ctx, ain)
		a.log.InfoContext(ctx, "ai attributes", "ms", time.Since(start).Milliseconds(), "comparables", len(ain.Comparables), "ok", err == nil)
		if err != nil {
			if ctx.Err() == nil {
				a.log.ErrorContext(ctx, "ai attributes failed", "err", err.Error())
			}
			return
		}
		out <- v
	}()
	return out
}
