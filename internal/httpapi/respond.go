package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// cachePolicy は応答の Cache-Control。
type cachePolicy string

const (
	// noCache は「毎回確認するが、変わっていなければ 304 で本文を送らない」。
	noCache cachePolicy = "no-cache"
	// public1h はカテゴリなどほぼ変わらないもの。
	public1h cachePolicy = "public, max-age=3600"
	// private は本人だけのデータ。ブラウザにも残さない。
	private cachePolicy = "private, no-store"
)

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}

// writeJSON は JSON を返す。GET では ETag を付けて 304 に対応し、1KB を超えたら gzip 圧縮する。
func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any, cp cachePolicy) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"internal"}`, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", string(cp))
	h.Add("Vary", "Accept-Encoding")

	if r.Method == http.MethodGet && status == http.StatusOK && cp != private {
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		h.Set("ETag", etag)
		if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	if len(body) > 1024 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		var buf bytes.Buffer
		gz := gzPool.Get().(*gzip.Writer)
		gz.Reset(&buf)
		_, _ = gz.Write(body)
		_ = gz.Close()
		gzPool.Put(gz)
		h.Set("Content-Encoding", "gzip")
		body = buf.Bytes()
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

type errorBody struct {
	Error   string `json:"error"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message,omitempty"`
}

// writeError は業務エラーを HTTP ステータスに変換する。想定外のエラーの中身は利用者に返さずログにだけ残す。
func (a *API) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *domain.ValidationError
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "invalid", Field: ve.Field, Message: ve.Message}, private)
	case errors.As(err, &mbe):
		writeJSON(w, r, http.StatusRequestEntityTooLarge, errorBody{Error: "too large"}, private)
	case errors.Is(err, errBadRequest):
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "bad request"}, private)
	case errors.Is(err, errUnsupportedMedia):
		writeJSON(w, r, http.StatusUnsupportedMediaType, errorBody{Error: "content-type must be application/json"}, private)
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "unauthorized"}, private)
	case errors.Is(err, errNotRegistered):
		writeJSON(w, r, http.StatusForbidden, errorBody{Error: "registration required"}, private)
	case errors.Is(err, domain.ErrBlocked):
		writeJSON(w, r, http.StatusForbidden, errorBody{Error: "blocked"}, private)
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, r, http.StatusForbidden, errorBody{Error: "forbidden"}, private)
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, r, http.StatusNotFound, errorBody{Error: "not found"}, private)
	case errors.Is(err, domain.ErrAuctionEnded):
		writeJSON(w, r, http.StatusConflict, errorBody{Error: "auction_ended"}, private)
	case errors.Is(err, domain.ErrPriceChanged):
		writeJSON(w, r, http.StatusConflict, errorBody{Error: "price_changed"}, private)
	case errors.Is(err, domain.ErrConflict):
		writeJSON(w, r, http.StatusConflict, errorBody{Error: "conflict"}, private)
	case errors.Is(err, context.DeadlineExceeded):
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "timeout"}, private)
	default:
		a.log.ErrorContext(r.Context(), "internal error", slog.String("route", r.Pattern), slog.String("err", err.Error()))
		writeJSON(w, r, http.StatusInternalServerError, errorBody{Error: "internal"}, private)
	}
}

var (
	errBadRequest       = errors.New("bad request")
	errUnsupportedMedia = errors.New("unsupported media type")
	errNotRegistered    = errors.New("not registered")
)

// decodeJSON は本文を厳格に読む: Content-Type は application/json のみ、未知の項目は拒否、末尾のゴミも拒否。
func decodeJSON(r *http.Request, v any) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return errUnsupportedMedia
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return errBadRequest
	}
	if dec.More() {
		return errBadRequest
	}
	return nil
}
