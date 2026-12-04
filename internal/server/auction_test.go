package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestAuctionHTTP(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:a")
	register(t, srv, "dev:b")
	resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
		"categoryId": catID, "title": "腕時計", "price": 1000, "condition": "good",
		"images": []string{"https://img.test/a.webp"}, "saleType": "auction", "auctionMinutes": 60,
	}, nil)
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %s", resp.StatusCode, b)
	}
	var it domain.Item
	_ = json.Unmarshal(b, &it)
	path := "/api/v1/items/" + it.ID + "/bids"

	if resp, _ := do(t, srv, "POST", path, "", map[string]int{"amount": 1000}, nil); resp.StatusCode != 401 {
		t.Fatalf("未ログインは入札できない: %d", resp.StatusCode)
	}
	if resp, b := do(t, srv, "POST", path, "dev:a", map[string]int{"amount": 500}, nil); resp.StatusCode != 400 || !strings.Contains(string(b), "amount") {
		t.Fatalf("低すぎる入札: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, srv, "POST", path, "dev:a", map[string]int{"amount": 1000}, nil); resp.StatusCode != 201 {
		t.Fatalf("bid: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, srv, "POST", path, "dev:b", map[string]int{"amount": 1100}, nil); resp.StatusCode != 201 {
		t.Fatalf("bid b: %d %s", resp.StatusCode, b)
	}
	// 一覧にはオークションの印と終了時刻が出る
	_, b = do(t, srv, "GET", "/api/v1/items", "", nil, nil)
	if !strings.Contains(string(b), `"auction":true`) || !strings.Contains(string(b), `"bidCount":2`) {
		t.Fatalf("list: %s", b)
	}
	// 入札の履歴は高い順で、入札者は伏せる。自分の入札には印
	_, b = do(t, srv, "GET", path, "dev:a", nil, nil)
	var out struct {
		Bids []domain.Bid `json:"bids"`
	}
	_ = json.Unmarshal(b, &out)
	if len(out.Bids) != 2 || out.Bids[0].Amount != 1100 || out.Bids[0].BidderLabel != "t***" || !out.Bids[1].Mine || strings.Contains(string(b), "bidderId") {
		t.Fatalf("bids: %s", b)
	}
	// 終了前の購入は 409、落札者以外の購入は 403（終了後）
	if resp, _ := do(t, srv, "POST", "/api/v1/items/"+it.ID+"/purchase", "dev:b", pinBody, nil); resp.StatusCode != 409 {
		t.Fatalf("purchase before end: %d", resp.StatusCode)
	}
	// 入札があると出品者は直せない
	if resp, _ := do(t, srv, "DELETE", "/api/v1/items/"+it.ID, "dev:seller", nil, nil); resp.StatusCode != 409 {
		t.Fatalf("hide after bids: %d", resp.StatusCode)
	}
}

func TestPriceChangedCode(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	id := createItem(t, srv, "dev:seller")
	var body map[string]any
	_ = json.Unmarshal([]byte(mustJSON(t, pinBody)), &body)
	body["expectedPrice"] = 999
	resp, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", body, nil)
	if resp.StatusCode != 409 || !strings.Contains(string(b), "price_changed") {
		t.Fatalf("price changed: %d %s", resp.StatusCode, b)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAuctionList(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	mk := func(title string, minutes int) {
		body := map[string]any{"categoryId": catID, "title": title, "price": 1000, "condition": "good", "images": []string{"https://img.test/a.webp"}}
		if minutes > 0 {
			body["saleType"], body["auctionMinutes"] = "auction", minutes
		}
		if resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", body, nil); resp.StatusCode != 201 {
			t.Fatalf("%d %s", resp.StatusCode, b)
		}
	}
	mk("長いオークション", 1440)
	mk("定額の商品", 0)
	mk("短いオークション", 10)
	_, b := do(t, srv, "GET", "/api/v1/items?auction=1", "", nil, nil)
	s := string(b)
	if strings.Contains(s, "定額の商品") || strings.Index(s, "短いオークション") > strings.Index(s, "長いオークション") || strings.Contains(s, "nextCursor") {
		t.Fatalf("開催中のオークションだけを終わるのが早い順に: %s", s)
	}
}
