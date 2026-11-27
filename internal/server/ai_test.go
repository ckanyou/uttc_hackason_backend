package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// recordingGen は受け取った入力を覚えて、決まった文字列を3回に分けて返す。
type recordingGen struct {
	mu   sync.Mutex
	last ai.DescribeInput
	err  error
}

func (g *recordingGen) StreamDescription(_ context.Context, in ai.DescribeInput, emit func(string) error) error {
	g.mu.Lock()
	g.last = in
	g.mu.Unlock()
	for _, s := range []string{"線形代数の", "教科書です。\n", "【要確認】書き込み"} {
		if err := emit(s); err != nil {
			return err
		}
	}
	return g.err
}

func newAIServer(t *testing.T, gen ai.Generator) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	h := server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AllowedOrigins: []string{origin},
		AI:             &httpapi.AIDeps{Gen: gen, Images: ai.NewImageFetcher(&http.Client{}, isOwn)},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// parseSSE は data 行を取り出す（JSON 文字列を戻す）。最後のイベント名も返す。
func parseSSE(t *testing.T, body string) (text string, lastEvent string) {
	t.Helper()
	for _, block := range strings.Split(strings.TrimSpace(body), "\n\n") {
		ev, data := "", ""
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				ev = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				data = v
			}
		}
		if ev == "" {
			var s string
			if err := json.Unmarshal([]byte(data), &s); err != nil {
				t.Fatalf("bad data %q", data)
			}
			text += s
		}
		lastEvent = ev
	}
	return text, lastEvent
}

func TestAIDescribeStreams(t *testing.T) {
	gen := &recordingGen{}
	srv := newAIServer(t, gen)
	register(t, srv, "dev:seller")

	resp, b := do(t, srv, "POST", "/api/v1/ai/item-description", "dev:seller",
		map[string]any{"title": "線形代数", "categoryId": catID, "condition": "good", "notes": "書き込み少し"}, nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %s %s", resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Error("生成結果を中継やブラウザに残さない")
	}
	text, last := parseSSE(t, string(b))
	if text != "線形代数の教科書です。\n【要確認】書き込み" || last != "done" {
		t.Fatalf("text=%q last=%q", text, last)
	}
	gen.mu.Lock()
	defer gen.mu.Unlock()
	if gen.last.Category != "教科書" || gen.last.Condition != "目立った傷や汚れなし" || gen.last.Notes != "書き込み少し" {
		t.Fatalf("ID はサーバー側で名前に直して渡す: %+v", gen.last)
	}
}

func TestAIDescribeErrors(t *testing.T) {
	srv := newAIServer(t, &recordingGen{})
	path := "/api/v1/ai/item-description"
	body := map[string]any{"title": "本"}

	if resp, _ := do(t, srv, "POST", path, "", body, nil); resp.StatusCode != 401 {
		t.Errorf("未ログイン: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", path, "dev:nobody", body, nil); resp.StatusCode != 403 {
		t.Errorf("未登録: %d", resp.StatusCode)
	}
	register(t, srv, "dev:u")
	if resp, _ := do(t, srv, "POST", path, "dev:u", map[string]any{}, nil); resp.StatusCode != 400 {
		t.Errorf("タイトルも画像もない: %d", resp.StatusCode)
	}
	// 自分たちの Storage 以外の画像 URL は取りに行かない（SSRF 対策）
	resp, b := do(t, srv, "POST", path, "dev:u", map[string]any{"title": "本", "images": []string{"http://169.254.169.254/latest"}}, nil)
	if resp.StatusCode != 400 || !strings.Contains(string(b), `"images"`) {
		t.Errorf("外部の画像: %d %s", resp.StatusCode, b)
	}
}

func TestAIDescribeRateLimitPerUser(t *testing.T) {
	srv := newAIServer(t, &recordingGen{})
	register(t, srv, "dev:a")
	register(t, srv, "dev:b")
	path := "/api/v1/ai/item-description"
	limited := 0
	for range 8 {
		if resp, _ := do(t, srv, "POST", path, "dev:a", map[string]any{"title": "本"}, nil); resp.StatusCode == 429 {
			limited++
			if resp.Header.Get("Retry-After") == "" {
				t.Error("Retry-After がない")
			}
		}
	}
	if limited == 0 {
		t.Fatal("連打は止める")
	}
	if resp, _ := do(t, srv, "POST", path, "dev:b", map[string]any{"title": "本"}, nil); resp.StatusCode != 200 {
		t.Fatalf("他の人は巻き込まない: %d", resp.StatusCode)
	}
}

func TestAIDescribeFailureMidStream(t *testing.T) {
	srv := newAIServer(t, &recordingGen{err: ai.ErrBlocked})
	register(t, srv, "dev:u")
	_, b := do(t, srv, "POST", "/api/v1/ai/item-description", "dev:u", map[string]any{"title": "本"}, nil)
	_, last := parseSSE(t, string(b))
	if last != "error" || !strings.Contains(string(b), `{"error":"blocked"}`) {
		t.Fatalf("途中の失敗はイベントで知らせる: %s", b)
	}
	srv2 := newAIServer(t, &recordingGen{err: errors.New("boom")})
	register(t, srv2, "dev:u")
	_, b = do(t, srv2, "POST", "/api/v1/ai/item-description", "dev:u", map[string]any{"title": "本"}, nil)
	if !strings.Contains(string(b), `{"error":"failed"}`) || strings.Contains(string(b), "boom") {
		t.Fatalf("内部のエラー文は外に出さない: %s", b)
	}
}

func TestAIDisabled(t *testing.T) {
	srv := newServer(t) // AI なし
	register(t, srv, "dev:u")
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/item-description", "dev:u", map[string]any{"title": "本"}, nil); resp.StatusCode != 503 {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestAIDescribeAutofill(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	fake := ai.Fake{}
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AllowedOrigins: []string{origin},
		AI:             &httpapi.AIDeps{Gen: fake, Attrs: fake, Images: ai.NewImageFetcher(&http.Client{}, isOwn)},
	}))
	t.Cleanup(srv.Close)
	register(t, srv, "dev:seller")
	createItem(t, srv, "dev:seller") // 「微積分の教科書」1000円 → 価格の参考になる

	_, b := do(t, srv, "POST", "/api/v1/ai/item-description", "dev:seller", map[string]any{"title": "微積分の教科書", "autofill": true}, nil)
	var attrs ai.Attributes
	for _, block := range strings.Split(string(b), "\n\n") {
		if data, ok := strings.CutPrefix(block, "event: attributes\ndata: "); ok {
			if err := json.Unmarshal([]byte(data), &attrs); err != nil {
				t.Fatal(err)
			}
		}
	}
	if attrs.CategoryID != catID || attrs.Condition != "good" || attrs.Price != 1000 {
		t.Fatalf("参考にした似た商品の価格・存在するカテゴリで提案する: %+v\n%s", attrs, b)
	}
	if _, last := parseSSE(t, string(b)); last != "done" {
		t.Fatalf("最後は done: %s", b)
	}
	// autofill を頼まなければ提案は送らない
	_, b = do(t, srv, "POST", "/api/v1/ai/item-description", "dev:seller", map[string]any{"title": "本"}, nil)
	if strings.Contains(string(b), "event: attributes") {
		t.Fatal("頼んでいない提案")
	}
}
