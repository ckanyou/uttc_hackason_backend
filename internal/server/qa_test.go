package server_test

import (
	"context"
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

// countingQA は呼ばれた回数を数え、受け取った商品情報を覚える。
type countingQA struct {
	calls atomic.Int32
	last  atomic.Value
}

func (c *countingQA) StreamAnswer(_ context.Context, in ai.QAInput, emit func(string) error) error {
	c.calls.Add(1)
	c.last.Store(in)
	for _, s := range []string{"書き込みは", "ありません。"} {
		if err := emit(s); err != nil {
			return err
		}
	}
	return nil
}

func newQAServer(t *testing.T, qa ai.Answerer) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AllowedOrigins: []string{origin},
		AI:             &httpapi.AIDeps{Gen: ai.Fake{}, QA: qa, Images: ai.NewImageFetcher(&http.Client{}, isOwn)},
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAIQA(t *testing.T) {
	qa := &countingQA{}
	srv := newQAServer(t, qa)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	itemID := createItem(t, srv, "dev:seller")
	path := "/api/v1/ai/item-qa"

	if resp, _ := do(t, srv, "POST", path, "", map[string]string{"itemId": itemID, "question": "x"}, nil); resp.StatusCode != 401 {
		t.Errorf("未ログイン: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", path, "dev:buyer", map[string]string{"itemId": itemID, "question": "  "}, nil); resp.StatusCode != 400 {
		t.Errorf("空の質問: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", path, "dev:buyer", map[string]string{"itemId": domain.NewID(), "question": "x"}, nil); resp.StatusCode != 404 {
		t.Errorf("ない商品: %d", resp.StatusCode)
	}

	resp, b := do(t, srv, "POST", path, "dev:buyer", map[string]string{"itemId": itemID, "question": "書き込みはありますか？"}, nil)
	text, last := parseSSE(t, string(b))
	if resp.StatusCode != 200 || text != "書き込みはありません。" || last != "done" || !strings.Contains(string(b), `"cached":false`) {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	in := qa.last.Load().(ai.QAInput)
	if in.Title != "微積分の教科書" || in.Category != "教科書" || in.Condition != "目立った傷や汚れなし" || in.Status != "出品中" || in.Price != 1000 {
		t.Fatalf("商品情報をサーバー側で集めて渡す: %+v", in)
	}

	// 表記が少し違う同じ質問は、覚えた答えを即座に返す（Gemini を呼ばない）
	_, b = do(t, srv, "POST", path, "dev:seller", map[string]string{"itemId": itemID, "question": "書き込みは  ありますか"}, nil)
	if text, _ := parseSSE(t, string(b)); text != "書き込みはありません。" || !strings.Contains(string(b), `"cached":true`) || qa.calls.Load() != 1 {
		t.Fatalf("cache: calls=%d %s", qa.calls.Load(), b)
	}
	// 覚えた答えは回数制限を消費しない（連打しても 429 にならない）
	for range 10 {
		if resp, _ := do(t, srv, "POST", path, "dev:buyer", map[string]string{"itemId": itemID, "question": "書き込みはありますか？"}, nil); resp.StatusCode != 200 {
			t.Fatalf("cached answers should not be rate limited: %d", resp.StatusCode)
		}
	}
	// 新しい質問は回数制限の対象
	limited := false
	for i := range 10 {
		resp, _ := do(t, srv, "POST", path, "dev:buyer", map[string]string{"itemId": itemID, "question": "質問" + string(rune('A'+i))}, nil)
		limited = limited || resp.StatusCode == 429
	}
	if !limited {
		t.Fatal("新しい質問の連打は止める")
	}
}

func TestAIQADisabled(t *testing.T) {
	srv := newAIServer(t, &recordingGen{}) // QA なし
	register(t, srv, "dev:u")
	id := createItem(t, srv, "dev:u")
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/item-qa", "dev:u", map[string]string{"itemId": id, "question": "x"}, nil); resp.StatusCode != 503 {
		t.Fatalf("got %d", resp.StatusCode)
	}
}
