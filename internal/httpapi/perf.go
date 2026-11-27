package httpapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
)

const maxPerfBody = 8 << 10

// recordPerf は画面の計測を受け取る。ブラウザは画面を閉じる直前に navigator.sendBeacon で送る。
// sendBeacon は Content-Type を application/json にすると CORS の事前確認が要り送れないので、
// text/plain の JSON も受け付ける（中身は同じく厳格に読む）。ログイン不要・IP ごとの回数制限つき。
func (a *API) recordPerf(w http.ResponseWriter, r *http.Request) {
	if a.perfLimits != nil && !a.perfLimits.Allow(middleware.ClientIP(r, a.TrustProxy)) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "text/plain" && mt != "application/json" {
		a.writeError(w, r, errUnsupportedMedia)
		return
	}
	var body struct {
		Events []domain.PerfEvent `json:"events"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxPerfBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		a.writeError(w, r, errBadRequest)
		return
	}
	if _, err := a.svc.RecordPerf(r.Context(), body.Events); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type perfSummary struct {
	WindowDays int               `json:"windowDays"`
	Stats      []domain.PerfStat `json:"stats"`
}

// perfSummary は誰でも見られる集計（個人に結びつく値は含まない）。
func (a *API) perfSummary(w http.ResponseWriter, r *http.Request) {
	st, err := a.svc.PerfSummary(r.Context())
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, perfSummary{WindowDays: 7, Stats: st}, "public, max-age=60")
}
