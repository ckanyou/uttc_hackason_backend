package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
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

// countingTranslator は訳した文の数を数え、"EN:" を付けて返す。
type countingTranslator struct{ calls, texts atomic.Int32 }

func (c *countingTranslator) Translate(_ context.Context, _ string, texts []string) ([]string, error) {
	c.calls.Add(1)
	c.texts.Add(int32(len(texts)))
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = "EN:" + t
	}
	return out, nil
}

func newTranslateServer(t *testing.T, tr ai.Translator) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "本・雑誌・漫画"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), AllowedOrigins: []string{origin},
		AI: &httpapi.AIDeps{Translator: tr},
	}))
	t.Cleanup(srv.Close)
	register(t, srv, "dev:seller")
	return srv
}

func TestTranslateItems(t *testing.T) {
	tr := &countingTranslator{}
	srv := newTranslateServer(t, tr)
	_, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{"categoryId": catID, "title": "微積分の教科書", "price": 1000,
		"description": "書き込みはありません。\n角に少し傷があります。", "condition": "good", "images": []string{"https://img.test/a.webp"}}, nil)
	var created struct{ ID string }
	_ = json.Unmarshal(b, &created)
	id := created.ID
	do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{"categoryId": catID, "title": "Calculus 2nd ed.", "price": 800,
		"condition": "good", "images": []string{"https://img.test/a.webp"}}, nil)

	_, b = do(t, srv, "GET", "/api/v1/items?lang=en", "", nil, nil)
	if !strings.Contains(string(b), `"title":"EN:微積分の教科書"`) || !strings.Contains(string(b), `"title":"Calculus 2nd ed."`) {
		t.Fatalf("一覧の商品名を訳す（英語の商品名はそのまま）: %s", b)
	}
	if n := tr.texts.Load(); n != 1 {
		t.Fatalf("英語の文は AI に送らない: %d", n)
	}
	_, b = do(t, srv, "GET", "/api/v1/items", "", nil, nil)
	if !strings.Contains(string(b), `"title":"微積分の教科書"`) || strings.Contains(string(b), "EN:") {
		t.Fatalf("lang が無ければ元のまま（覚えておいた一覧も書き換えない）: %s", b)
	}
	do(t, srv, "GET", "/api/v1/items?lang=en", "", nil, nil)
	if n := tr.calls.Load(); n != 1 {
		t.Fatalf("同じ文は1回だけ訳す: %d", n)
	}

	_, b = do(t, srv, "GET", "/api/v1/items/"+id+"?lang=en", "", nil, nil)
	var got struct {
		Title, Description string
		Translation        *struct{ Lang, Title, Description string }
	}
	_ = json.Unmarshal(b, &got)
	if got.Title != "微積分の教科書" || got.Translation == nil || got.Translation.Title != "EN:微積分の教科書" ||
		got.Translation.Description != "EN:書き込みはありません。\n角に少し傷があります。" || got.Translation.Lang != "en" {
		t.Fatalf("商品ページは元の文を残し、訳を別に付ける（編集で訳を保存しない）: %s", b)
	}
	if n := tr.calls.Load(); n != 2 {
		t.Fatalf("商品名は覚えた訳を使い、説明だけ訳す: %d", n)
	}
	_, b = do(t, srv, "GET", "/api/v1/items/"+id, "", nil, nil)
	if strings.Contains(string(b), "translation") {
		t.Fatalf("lang が無ければ訳を付けない: %s", b)
	}
}

type failingTranslator struct{ calls atomic.Int32 }

func (f *failingTranslator) Translate(context.Context, string, []string) ([]string, error) {
	f.calls.Add(1)
	return nil, context.DeadlineExceeded
}

func TestTranslateFailureFallsBack(t *testing.T) {
	tr := &failingTranslator{}
	srv := newTranslateServer(t, tr)
	createItem(t, srv, "dev:seller")
	for range 2 {
		resp, b := do(t, srv, "GET", "/api/v1/items?lang=en", "", nil, nil)
		if resp.StatusCode != 200 || !strings.Contains(string(b), `"title":"微積分の教科書"`) {
			t.Fatalf("訳せなくても元の文で返す: %d %s", resp.StatusCode, b)
		}
	}
	if n := tr.calls.Load(); n != 1 {
		t.Fatalf("失敗した文はしばらく訳し直さない（AI を叩き続けない）: %d", n)
	}
}
