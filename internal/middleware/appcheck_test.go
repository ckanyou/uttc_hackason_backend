package middleware

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeAppCheck struct{}

func (fakeAppCheck) Verify(_ context.Context, tok string) (string, error) {
	if tok == "good" {
		return "app", nil
	}
	return "", errors.New("bad")
}

func TestAppCheckModes(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	run := func(mode, method, path, tok string) int {
		h := AppCheck(mode, fakeAppCheck{}, log)(ok)
		req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
		if tok != "" {
			req.Header.Set("X-Firebase-AppCheck", tok)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	cases := []struct {
		mode, method, path, tok string
		want                    int
	}{
		{AppCheckEnforce, "POST", "/api/v1/items", "", 401},
		{AppCheckEnforce, "POST", "/api/v1/items", "forged", 401},
		{AppCheckEnforce, "POST", "/api/v1/items", "good", 204},
		{AppCheckEnforce, "PATCH", "/api/v1/users/me", "", 401},
		{AppCheckEnforce, "POST", "/api/v1/ai/search", "", 401},
		{AppCheckEnforce, "GET", "/api/v1/items", "", 204},     // 読み取りは対象外（速さ）
		{AppCheckEnforce, "OPTIONS", "/api/v1/items", "", 204}, // CORS の事前確認
		{AppCheckEnforce, "POST", "/api/v1/perf", "", 204},     // sendBeacon はヘッダーを付けられない
		{AppCheckMonitor, "POST", "/api/v1/items", "", 204},    // 記録だけ
		{AppCheckMonitor, "POST", "/api/v1/items", "forged", 204},
		{AppCheckOff, "POST", "/api/v1/items", "", 204},
	}
	for _, c := range cases {
		if got := run(c.mode, c.method, c.path, c.tok); got != c.want {
			t.Errorf("%s %s %s tok=%q: got %d want %d", c.mode, c.method, c.path, c.tok, got, c.want)
		}
	}
}
