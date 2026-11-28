package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

type countingSearch struct {
	calls atomic.Int32
	err   error
}

func (c *countingSearch) InterpretSearch(_ context.Context, text string, cats []ai.Choice) (ai.SearchIntent, error) {
	c.calls.Add(1)
	if c.err != nil {
		return ai.SearchIntent{}, c.err
	}
	return ai.SearchIntent{Query: "統計", CategoryID: cats[0].ID, MaxPrice: 1000}, nil
}

type fixedChecker struct {
	a   ai.Assessment
	err error
}

func (f fixedChecker) CheckItem(context.Context, ai.CheckInput) (ai.Assessment, error) {
	return f.a, f.err
}

func newAIMoreServer(t *testing.T, s ai.SearchInterpreter, c ai.ItemChecker) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	h := server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AllowedOrigins: []string{origin},
		AI:             &httpapi.AIDeps{Search: s, Checker: c, Images: ai.NewImageFetcher(&http.Client{}, isOwn)},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestAISearch(t *testing.T) {
	s := &countingSearch{}
	srv := newAIMoreServer(t, s, nil)
	// ログインなしで使える
	resp, b := do(t, srv, "POST", "/api/v1/ai/search", "", map[string]string{"text": "1000円以下の統計の教科書"}, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"query":"統計"`) || !strings.Contains(string(b), `"maxPrice":1000`) || strings.Contains(string(b), "fallback") {
		t.Fatalf("search: %d %s", resp.StatusCode, b)
	}
	// 同じ文（表記ゆれ込み）は AI を呼ばずに返す
	do(t, srv, "POST", "/api/v1/ai/search", "", map[string]string{"text": " 1000円以下の統計の教科書 "}, nil)
	if s.calls.Load() != 1 {
		t.Fatalf("cache: calls=%d", s.calls.Load())
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/search", "", map[string]string{"text": strings.Repeat("あ", 101)}, nil); resp.StatusCode != 400 {
		t.Fatalf("too long: %d", resp.StatusCode)
	}
	// AI が失敗しても、文をそのまま検索語にして返す
	srv2 := newAIMoreServer(t, &countingSearch{err: errors.New("down")}, nil)
	resp, b = do(t, srv2, "POST", "/api/v1/ai/search", "", map[string]string{"text": "線形代数"}, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"query":"線形代数"`) || !strings.Contains(string(b), `"fallback":true`) {
		t.Fatalf("fallback: %d %s", resp.StatusCode, b)
	}
	// 未ログインは IP ごとに回数制限
	limited := false
	for i := range 10 {
		if resp, _ := do(t, srv2, "POST", "/api/v1/ai/search", "", map[string]string{"text": "q" + strings.Repeat("x", i)}, nil); resp.StatusCode == 429 {
			limited = true
		}
	}
	if !limited {
		t.Fatal("anonymous search must be rate limited")
	}
}

func TestAIItemCheck(t *testing.T) {
	srv := newAIMoreServer(t, nil, fixedChecker{a: ai.Assessment{Level: ai.LevelCaution, Reasons: []string{"価格が極端に安いです"}}})
	register(t, srv, "dev:seller")
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/item-check", "", map[string]any{"title": "x"}, nil); resp.StatusCode != 401 {
		t.Fatalf("login required: %d", resp.StatusCode)
	}
	// 決まった語（ng）と AI（caution）の厳しい方。理由は両方
	resp, b := do(t, srv, "POST", "/api/v1/ai/item-check", "dev:seller", map[string]any{"title": "学生証", "price": 300}, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"level":"ng"`) || !strings.Contains(string(b), "身分証") || !strings.Contains(string(b), "価格") || !strings.Contains(string(b), `"ai":true`) {
		t.Fatalf("check: %d %s", resp.StatusCode, b)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/item-check", "dev:seller", map[string]any{"title": "", "description": ""}, nil); resp.StatusCode != 400 {
		t.Fatalf("empty: %d", resp.StatusCode)
	}
	// 写真はこのアプリのストレージのものだけ（外の URL を取りに行かせない）
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/item-check", "dev:seller", map[string]any{"title": "腕時計", "images": []string{"https://evil.example/a.jpg"}}, nil); resp.StatusCode != 400 {
		t.Fatalf("external image: %d", resp.StatusCode)
	}
	// AI が落ちていても、決まった語の判定は返る
	srv2 := newAIMoreServer(t, nil, fixedChecker{err: errors.New("down")})
	register(t, srv2, "dev:seller")
	resp, b = do(t, srv2, "POST", "/api/v1/ai/item-check", "dev:seller", map[string]any{"title": "線形代数の教科書", "price": 1000}, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"level":"ok","reasons":[]`) || !strings.Contains(string(b), `"ai":false`) {
		t.Fatalf("fallback: %d %s", resp.StatusCode, b)
	}
}
