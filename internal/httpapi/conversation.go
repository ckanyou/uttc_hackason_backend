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
	v, err := a.svc.Messages(r.Context(), u, r.PathValue("id"), q.Get("after"), limit)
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
