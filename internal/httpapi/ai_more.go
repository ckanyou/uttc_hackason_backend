package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
)

// aiLimitKey はログイン中ならユーザー、未ログインなら IP ごとに数える（自然文検索はログインなしで使えるため）。
func (a *API) aiLimitKey(r *http.Request) string {
	if uid, ok := middleware.FirebaseUID(r.Context()); ok {
		return "u:" + uid
	}
	return "ip:" + middleware.ClientIP(r, a.TrustProxy)
}

type searchResponse struct {
	ai.SearchIntent
	// Fallback は AI を使えず、文をそのまま検索語にしたこと（画面で「AI を使えませんでした」と出す）
	Fallback bool `json:"fallback,omitempty"`
}

// aiSearch は「1000円以下の統計の教科書」のような文を、一覧の検索条件に直して返す。
// 一覧そのものは返さない。画面は返った条件で URL を作り、いつもの一覧 API を呼ぶ（条件が URL に残り、共有・戻るが効く）。
func (a *API) aiSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	text, err := ai.NormalizeSearchText(req.Text)
	if err != nil {
		a.writeError(w, r, &domain.ValidationError{Field: "text", Message: "1〜100文字で入力してください"})
		return
	}
	fallback := searchResponse{SearchIntent: ai.SearchIntent{Query: text}, Fallback: true}
	if a.ai == nil || a.ai.Search == nil {
		writeJSON(w, r, http.StatusOK, fallback, private)
		return
	}
	key := strings.ToLower(text)
	if v, ok := a.ai.SearchCache.Get(key); ok { // 覚えている文は回数に数えず、すぐ返す
		writeJSON(w, r, http.StatusOK, searchResponse{SearchIntent: v}, private)
		return
	}
	if !a.ai.Limits.Allow(a.aiLimitKey(r)) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}
	var choices []ai.Choice
	if cs, err := a.svc.Categories(r.Context()); err == nil {
		for _, c := range cs {
			choices = append(choices, ai.Choice{ID: c.ID, Label: c.Name})
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	start := time.Now()
	intent, err := a.ai.Search.InterpretSearch(ctx, text, choices)
	if err != nil {
		// 検索は止めない。文をそのまま検索語にして返す
		a.log.Warn("ai search failed", "err", err)
		writeJSON(w, r, http.StatusOK, fallback, private)
		return
	}
	a.log.Info("ai search", "ms", time.Since(start).Milliseconds())
	a.ai.SearchCache.Set(key, intent)
	writeJSON(w, r, http.StatusOK, searchResponse{SearchIntent: intent}, private)
}

type checkRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	CategoryID  string `json:"categoryId"`
	Condition   string `json:"condition"`
	Price       int    `json:"price"`
	// Images は写真の URL（このアプリのストレージのものだけ。最初の2枚を見る）
	Images []string `json:"images"`
}

// maxCheckImages は出品前チェックで見る写真の数（待ち時間と料金を抑える。1〜2枚で食い違いは分かる）
const maxCheckImages = 2

type checkResponse struct {
	ai.Assessment
	// AI は AI の判定も含むか（false なら決まった語の判定だけ）
	AI bool `json:"ai"`
}

// aiItemCheck は出品前のチェック。決まった語の判定に、AI の判定を重ねる（厳しい方を採る）。
// 結果は警告として画面に出すだけで、出品そのものは止めない（誤判定で正当な出品を妨げないため）。
func (a *API) aiItemCheck(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var req checkRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	req.Title, req.Description = strings.TrimSpace(req.Title), strings.TrimSpace(req.Description)
	if utf8.RuneCountInString(req.Title) > domain.MaxTitleLen || utf8.RuneCountInString(req.Description) > domain.MaxDescLen ||
		req.Price < 0 || req.Price > domain.MaxPrice || (req.Title == "" && req.Description == "") {
		a.writeError(w, r, errBadRequest)
		return
	}
	if len(req.Images) > ai.MaxImages {
		a.writeError(w, r, errBadRequest)
		return
	}
	in := ai.CheckInput{Lang: langOf(r), Title: req.Title, Description: req.Description, Price: req.Price, Condition: conditionLabels[domain.Condition(req.Condition)]}
	if cs, err := a.svc.Categories(r.Context()); err == nil {
		for _, c := range cs {
			if c.ID == req.CategoryID {
				in.Category = c.Name
			}
		}
	}
	rules := ai.RuleCheck(in)
	if a.ai == nil || a.ai.Checker == nil || !a.ai.Limits.Allow(u.ID) {
		writeJSON(w, r, http.StatusOK, checkResponse{Assessment: rules}, private)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	if urls := req.Images[:min(len(req.Images), maxCheckImages)]; len(urls) > 0 && a.ai.Images != nil {
		imgs, err := a.ai.Images.FetchAll(ctx, urls)
		switch {
		case err == nil:
			in.Images = imgs
		case ai.IsBadImage(err):
			a.writeError(w, r, errBadRequest) // 外部の URL など
			return
		default:
			a.log.Warn("item check: image fetch failed", "err", err) // 写真なしで判定を続ける
		}
	}
	got, err := a.ai.Checker.CheckItem(ctx, in)
	if err != nil {
		a.log.Warn("ai item check failed", "err", err)
		writeJSON(w, r, http.StatusOK, checkResponse{Assessment: rules}, private)
		return
	}
	writeJSON(w, r, http.StatusOK, checkResponse{Assessment: ai.Merge(rules, got), AI: true}, private)
}
