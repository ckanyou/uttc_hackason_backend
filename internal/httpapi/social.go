package httpapi

import (
	"net/http"
)

// ---- いいね ----

func (a *API) getLike(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	st, err := a.svc.LikeState(r.Context(), u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st, privateRevalidate)
}

func (a *API) putLike(w http.ResponseWriter, r *http.Request)    { a.setLike(w, r, true) }
func (a *API) deleteLike(w http.ResponseWriter, r *http.Request) { a.setLike(w, r, false) }

func (a *API) setLike(w http.ResponseWriter, r *http.Request, on bool) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	st, err := a.svc.SetLike(r.Context(), u, r.PathValue("id"), on)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, st, private)
}

func (a *API) likedItems(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	items, err := a.svc.LikedItems(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, itemsResponse{Items: a.localizeSummaries(r, items)}, privateRevalidate)
}

// ---- コメント ----

func (a *API) listComments(w http.ResponseWriter, r *http.Request) {
	cs, err := a.svc.Comments(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"comments": cs}, noCache)
}

func (a *API) addComment(w http.ResponseWriter, r *http.Request) {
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
	c, err := a.svc.AddComment(r.Context(), u, r.PathValue("id"), req.Body)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, c, private)
}

func (a *API) deleteComment(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if err := a.svc.DeleteComment(r.Context(), u, r.PathValue("id")); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- お知らせ ----

func (a *API) listNotifications(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	ns, err := a.svc.Notifications(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"notifications": ns}, privateRevalidate)
}

func (a *API) readNotifications(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if err := a.svc.MarkNotificationsRead(r.Context(), u); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
