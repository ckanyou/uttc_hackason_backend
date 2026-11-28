package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// 出品画面の「売れやすさ」と価格の確認。ログイン不要・同じ入力には同じ答え（キャッシュしてよい）。
func TestMLEstimate(t *testing.T) {
	models, err := ml.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "x"}})
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, func(string) bool { return true }), Verifier: auth.DevVerifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), AllowedOrigins: []string{origin}, ML: models,
	}))
	t.Cleanup(srv.Close)

	// 家電（MerRec の Electronics）。カテゴリの中央値あたりの価格
	cat := "01JD0000000000000000000003"
	name, ok := models.Category(cat)
	if !ok {
		t.Skip("model has no Electronics")
	}
	median := int(models.PriceGMM.Categories[name].MedianUSD * ml.JPYPerUSD)
	get := func(q string) (int, map[string]any, string) {
		resp, b := do(t, srv, "GET", "/api/v1/ml/estimate?"+q, "", nil, nil)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return resp.StatusCode, m, resp.Header.Get("Cache-Control")
	}
	code, m, cc := get("categoryId=" + cat + "&condition=good&shippingPayer=seller&price=" + itoa(median))
	if code != 200 || m["available"] != true || !strings.Contains(cc, "public") {
		t.Fatalf("estimate: %d %v %s", code, m, cc)
	}
	p := m["probability"].(float64)
	curve := m["curve"].([]any)
	if p <= 0 || p >= 1 || len(curve) != 6 {
		t.Fatalf("probability %v curve %v", p, curve)
	}
	first := curve[0].(map[string]any)["probability"].(float64)
	last := curve[len(curve)-1].(map[string]any)["probability"].(float64)
	if !(first > last) {
		t.Fatalf("cheaper should sell more: %v vs %v", first, last)
	}
	if pc := m["priceCheck"].(map[string]any); pc["anomaly"] != false {
		t.Fatalf("median is normal: %v", pc)
	}
	// とても安い価格は外れ（詐欺・入力ミスの疑い）
	_, m, _ = get("categoryId=" + cat + "&condition=good&price=300")
	if pc := m["priceCheck"].(map[string]any); pc["anomaly"] != true || pc["direction"] != "low" {
		t.Fatalf("too cheap: %v", pc)
	}
	for _, bad := range []string{"categoryId=x&price=1000", "categoryId=" + cat + "&price=10", "categoryId=" + cat + "&price=abc"} {
		if code, _, _ := get(bad); code != 400 {
			t.Fatalf("%s: %d", bad, code)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// おすすめ: いいねした商品と同じカテゴリ・近い価格の出品が先に来る。手がかりが無ければいいねの多い順。
func TestRecommendations(t *testing.T) {
	models, err := ml.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	const elec, books, beauty = "01JD0000000000000000000003", "01JD0000000000000000000001", "01JD000000000000000000000A"
	st := memory.New([]domain.Category{{ID: elec, Name: "家電"}, {ID: books, Name: "本"}, {ID: beauty, Name: "コスメ"}})
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }), Verifier: auth.DevVerifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), AllowedOrigins: []string{origin}, ML: models,
	}))
	t.Cleanup(srv.Close)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	mk := func(title, cat string, price int) string {
		resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
			"categoryId": cat, "title": title, "price": price, "condition": "good", "images": []string{"https://img.test/a.webp"},
		}, nil)
		if resp.StatusCode != 201 {
			t.Fatalf("create %s: %d %s", title, resp.StatusCode, b)
		}
		var it struct{ ID string }
		_ = json.Unmarshal(b, &it)
		return it.ID
	}
	liked := mk("ワイヤレスイヤホン", elec, 6000)
	near := mk("Bluetooth スピーカー", elec, 7500)
	mk("ミラーレス一眼", elec, 200000)
	mk("文庫本", books, 1500)
	mk("化粧水", beauty, 3000)

	_, b := do(t, srv, "GET", "/api/v1/recommendations", "", nil, nil)
	var anon struct {
		Basis string
		Items []struct{ ID, Because string }
	}
	_ = json.Unmarshal(b, &anon)
	if anon.Basis != "popular" || len(anon.Items) == 0 {
		t.Fatalf("anonymous: %s", b)
	}
	do(t, srv, "PUT", "/api/v1/items/"+liked+"/like", "dev:buyer", nil, nil)
	_, b = do(t, srv, "GET", "/api/v1/recommendations", "dev:buyer", nil, nil)
	var got struct {
		Basis string
		Items []struct{ ID, Because string }
	}
	_ = json.Unmarshal(b, &got)
	if got.Basis != "personal" || len(got.Items) == 0 || got.Items[0].ID != near || got.Items[0].Because != "ワイヤレスイヤホン" {
		t.Fatalf("personal: %s", b)
	}
	for _, it := range got.Items {
		if it.ID == liked {
			t.Fatal("the liked item itself must not be recommended")
		}
	}
	if strings.Contains(string(b), "categoryId") {
		t.Fatal("category id is internal")
	}
}
