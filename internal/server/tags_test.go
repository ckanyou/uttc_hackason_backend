package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// fixedTagger は決まったタグと言い換えを返す（「書き方が違う同じもの」を AI が結ぶ場面の再現）。
type fixedTagger struct{}

func (fixedTagger) Tags(_ context.Context, in ai.TagsInput) ([]ai.TagSuggestion, error) {
	out := []ai.TagSuggestion{}
	for _, l := range in.Labels {
		out = append(out, ai.TagSuggestion{Label: l})
	}
	if in.Suggest > 0 {
		out = append(out,
			ai.TagSuggestion{Label: "ドラえもん", Aliases: []string{"Doraemon", "どらえもん"}},
			ai.TagSuggestion{Label: "<script>", Aliases: nil}, // 不正なものは返さない
			ai.TagSuggestion{Label: "マンガ", Aliases: []string{"漫画", "comic"}})
	}
	return out, nil
}

func newTagServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	svc := usecase.NewService(st, isOwn)
	svc.SetTagAliasAI(httpapi.AliasFunc(fixedTagger{}))
	h := server.Handler(ctx, server.Options{
		Service: svc, Verifier: auth.DevVerifier{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AllowedOrigins: []string{origin},
		AI:             &httpapi.AIDeps{Tagger: fixedTagger{}, Images: ai.NewImageFetcher(&http.Client{}, isOwn)},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestTagsHTTP(t *testing.T) {
	srv := newTagServer(t)
	register(t, srv, "dev:seller")
	if resp, _ := do(t, srv, "POST", "/api/v1/ai/tags", "", map[string]any{"title": "x"}, nil); resp.StatusCode != 401 {
		t.Fatalf("AI のタグはログインが要る: %d", resp.StatusCode)
	}
	resp, b := do(t, srv, "POST", "/api/v1/ai/tags", "dev:seller", map[string]any{"title": "ドラえもん 全巻", "tags": []string{"まんが"}}, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"ドラえもん"`) || strings.Contains(string(b), "script") || strings.Contains(string(b), "マンガ") {
		t.Fatalf("提案は出品者のタグ（まんが≒マンガ）と重ならず、不正なものを除く: %d %s", resp.StatusCode, b)
	}
	// 提案で覚えた言い換えを使って、英語でも見つかる
	resp, b = do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
		"categoryId": catID, "title": "全巻セット", "price": 3000, "condition": "good",
		"images": []string{"https://img.test/a.webp"}, "tags": []string{"ドラえもん"},
	}, nil)
	if resp.StatusCode != 201 || !strings.Contains(string(b), `"tags":["ドラえもん"]`) {
		t.Fatalf("create: %d %s", resp.StatusCode, b)
	}
	_, b = do(t, srv, "GET", "/api/v1/items?q=doraemon", "", nil, nil)
	if !strings.Contains(string(b), "全巻セット") {
		t.Fatalf("言い換えで検索: %s", b)
	}
	_, b = do(t, srv, "GET", "/api/v1/items?tag="+"%EF%BE%84%EF%BE%9E%EF%BE%97%EF%BD%B4%EF%BE%93%EF%BE%9D", "", nil, nil) // ﾄﾞﾗｴﾓﾝ
	if !strings.Contains(string(b), "全巻セット") {
		t.Fatalf("半角カナのタグで絞り込み: %s", b)
	}
	_, b = do(t, srv, "GET", "/api/v1/tags?q=%E3%81%A9%E3%82%89", "", nil, nil) // どら
	if !strings.Contains(string(b), `"label":"ドラえもん","count":1`) {
		t.Fatalf("入力補完: %s", b)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
		"categoryId": catID, "title": "x", "price": 3000, "condition": "good",
		"images": []string{"https://img.test/a.webp"}, "tags": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"},
	}, nil); resp.StatusCode != 400 {
		t.Fatalf("11個は多すぎ: %d", resp.StatusCode)
	}
}

func TestSimilarHTTP(t *testing.T) {
	srv := newTagServer(t)
	register(t, srv, "dev:seller")
	mk := func(title string, tags ...string) string {
		resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
			"categoryId": catID, "title": title, "price": 1000, "condition": "good",
			"images": []string{"https://img.test/a.webp"}, "tags": tags,
		}, nil)
		if resp.StatusCode != 201 {
			t.Fatalf("create: %d %s", resp.StatusCode, b)
		}
		var it domain.Item
		_ = json.Unmarshal(b, &it)
		return it.ID
	}
	a := mk("本A", "ドラえもん")
	mk("本B", "どらえもん")
	resp, b := do(t, srv, "GET", "/api/v1/items/"+a+"/similar", "", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"title":"本B"`) || !strings.Contains(string(b), `"reason":"tag"`) || strings.Contains(string(b), `"title":"本A"`) {
		t.Fatalf("similar: %d %s", resp.StatusCode, b)
	}
}
