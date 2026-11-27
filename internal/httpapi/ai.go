package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
)

// AIDeps は AI 機能に必要なもの。nil なら AI のエンドポイントは 503 を返す。
type AIDeps struct {
	Gen    ai.Generator
	Images *ai.ImageFetcher
	// Limits は1ユーザーあたりの回数制限。生成は書き込みより高くつくので別枠で厳しくする。
	Limits *middleware.RateLimiter
}

var conditionLabels = map[domain.Condition]string{
	domain.CondNew: "新品・未使用", domain.CondLikeNew: "未使用に近い", domain.CondGood: "目立った傷や汚れなし",
	domain.CondFair: "やや傷や汚れあり", domain.CondPoor: "傷や汚れあり", domain.CondBad: "全体的に状態が悪い",
}

type describeRequest struct {
	Title      string           `json:"title"`
	CategoryID string           `json:"categoryId"`
	Condition  domain.Condition `json:"condition"`
	CourseCode string           `json:"courseCode"`
	Notes      string           `json:"notes"`
	Images     []string         `json:"images"`
}

// aiDescribe は商品説明の下書きを SSE で返す。
//
//	data: "生成された文字"   … 何回か続く（JSON 文字列なので改行も安全に運べる）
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
		Title: req.Title, Condition: conditionLabels[req.Condition], CourseCode: req.CourseCode,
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

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // 途中の中継でまとめられないように
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	var first time.Duration
	chars := 0
	emit := ai.Capped(ai.MaxOutputLen, func(s string) error {
		if first == 0 {
			first = time.Since(start)
		}
		chars += len([]rune(s))
		b, _ := json.Marshal(s)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return err // 画面を閉じられたら生成も止める（無駄な課金をしない）
		}
		return rc.Flush()
	})
	err = a.ai.Gen.StreamDescription(r.Context(), in, emit)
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
		_, _ = fmt.Fprintf(w, "event: error\ndata: {\"error\":%s}\n\n", strconv.Quote(code))
		_ = rc.Flush()
		return
	}
	_, _ = fmt.Fprint(w, "event: done\ndata: {}\n\n")
	_ = rc.Flush()
}
