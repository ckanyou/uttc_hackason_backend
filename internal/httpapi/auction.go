package httpapi

import (
	"net/http"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
)

// placeBid は入札する。成功したら最新の商品（現在の価格・件数・終了時刻）を返す。
func (a *API) placeBid(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.BidInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	it, err := a.svc.PlaceBid(r.Context(), u, r.PathValue("id"), in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, it, private)
}

// listBids は入札の履歴（高い順、入札者は伏せる）。ログインしていれば自分の入札に印が付く。
func (a *API) listBids(w http.ResponseWriter, r *http.Request) {
	viewer := ""
	if _, ok := middleware.FirebaseUID(r.Context()); ok {
		if u, err := a.currentUser(r); err == nil {
			viewer = u.ID
		}
	}
	bids, err := a.svc.Bids(r.Context(), viewer, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	cp := noCache
	if viewer != "" {
		cp = private
	}
	writeJSON(w, r, http.StatusOK, struct {
		Bids []domain.Bid `json:"bids"`
	}{bids}, cp)
}
