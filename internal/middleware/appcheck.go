package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
)

// App Check の動かし方。
const (
	AppCheckOff     = "off"     // 何もしない
	AppCheckMonitor = "monitor" // 検証して記録するだけ（拒否しない）。設定を確かめる期間に使う
	AppCheckEnforce = "enforce" // 無い・正しくないトークンの書き込みを 401 で拒否する
)

type AppCheckVerifier interface {
	Verify(ctx context.Context, token string) (appID string, err error)
}

// needsAppCheck は守る対象か。読み取り（GET）は誰でも速く見られるように対象外。
// 計測の送信は sendBeacon でヘッダーを付けられないので対象外（IP ごとの回数制限で守る）。
func needsAppCheck(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/v1/") && r.URL.Path != "/api/v1/perf"
}

// AppCheck は書き込みと AI のリクエストに Firebase App Check のトークン（X-Firebase-AppCheck）を求める。
// App Check は「このアプリの本物の画面から来たか」を確かめる仕組みで、ログインとは別。
// スクリプトから API を直接叩く大量の出品・AI の乱用を防ぐ。
//
// monitor の間は結果（ok / missing / invalid）をすべてログに出す。ok だけになったのを確かめてから enforce にする。
func AppCheck(mode string, v AppCheckVerifier, log *slog.Logger) Middleware {
	if mode != AppCheckMonitor && mode != AppCheckEnforce || v == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !needsAppCheck(r) {
				next.ServeHTTP(w, r)
				return
			}
			tok := r.Header.Get("X-Firebase-AppCheck")
			result := "ok"
			if tok == "" {
				result = "missing"
			} else if _, err := v.Verify(r.Context(), tok); err != nil {
				result = "invalid"
			}
			if mode == AppCheckMonitor || result != "ok" {
				log.Info("app check", "result", result, "mode", mode, "path", r.URL.Path)
			}
			if result != "ok" {
				if mode == AppCheckEnforce {
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Cache-Control", "no-store")
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":"app check required"}`))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
