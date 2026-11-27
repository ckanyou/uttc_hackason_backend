package httpapi

import (
	"net/http"
	"strconv"
)

// privateRevalidate は本人だけのデータで、ブラウザに置いてよいが毎回確認させる（ETag で 304 を返せる）。
// DM の新着確認は数秒おきに来るので、変化がなければ本文を送らずに済ませる。
const privateRevalidate cachePolicy = "private, no-cache"

func (a *API) startConversation(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var req struct {
		ItemID string `json:"itemId"`
	}
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	c, err := a.svc.StartConversation(r.Context(), u, req.ItemID)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, c, private)
}

func (a *API) listConversations(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	cs, err := a.svc.Conversations(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"conversations": cs}, privateRevalidate)
}

func (a *API) listMessages(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	// 起点は X-After ヘッダー（ブラウザ用、事前確認のキャッシュが効く）か ?after=（curl などで試す用）
	after := r.Header.Get("X-After")
	if after == "" {
		after = q.Get("after")
	}
	w.Header().Add("Vary", "X-After") // 同じ URL でも起点が違えば別の応答（ブラウザのキャッシュを取り違えない）
	v, err := a.svc.Messages(r.Context(), u, r.PathValue("id"), after, limit)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, v, privateRevalidate)
}

func (a *API) sendMessage(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var req struct {
		Body string `json:"body"`
	}
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	m, err := a.svc.SendMessage(r.Context(), u, r.PathValue("id"), req.Body)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, m, private)
}

// badges はヘッダーの数。変化がなければ 304 で本文を送らない。
func (a *API) badges(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	b, err := a.svc.Badges(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, b, privateRevalidate)
}
