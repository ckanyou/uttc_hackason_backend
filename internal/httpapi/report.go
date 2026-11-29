package httpapi

import (
	"net/http"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// ---- 通報・ブロック ----

// POST /api/v1/reports
func (a *API) addReport(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.ReportInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	if err := a.svc.Report(r.Context(), u, in); err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]bool{"reported": true}, private)
}

type blockState struct {
	Blocked bool `json:"blocked"`
}

// GET /api/v1/users/{id}/block
func (a *API) getBlock(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	b, err := a.svc.IsBlocking(r.Context(), u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, blockState{Blocked: b}, private)
}

func (a *API) putBlock(w http.ResponseWriter, r *http.Request)    { a.setBlock(w, r, true) }
func (a *API) deleteBlock(w http.ResponseWriter, r *http.Request) { a.setBlock(w, r, false) }

func (a *API) setBlock(w http.ResponseWriter, r *http.Request, on bool) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	b, err := a.svc.SetBlock(r.Context(), u, r.PathValue("id"), on)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, blockState{Blocked: b}, private)
}

// GET /api/v1/users/me/blocks
func (a *API) myBlocks(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	bs, err := a.svc.Blocks(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"users": bs}, private)
}

// ---- フォロー ----

type followState struct {
	Following bool `json:"following"`
}

// GET /api/v1/users/{id}/follow
func (a *API) getFollow(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	f, err := a.svc.IsFollowing(r.Context(), u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, followState{Following: f}, private)
}

func (a *API) putFollow(w http.ResponseWriter, r *http.Request)    { a.setFollow(w, r, true) }
func (a *API) deleteFollow(w http.ResponseWriter, r *http.Request) { a.setFollow(w, r, false) }

func (a *API) setFollow(w http.ResponseWriter, r *http.Request, on bool) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	f, err := a.svc.SetFollow(r.Context(), u, r.PathValue("id"), on)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, followState{Following: f}, private)
}

// GET /api/v1/users/me/following
func (a *API) myFollowing(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	fs, err := a.svc.Following(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"users": fs}, private)
}
