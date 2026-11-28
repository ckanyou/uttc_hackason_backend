package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestItemEditAndHide(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	id := createItem(t, srv, "dev:seller")
	path := "/api/v1/items/" + id
	edit := map[string]any{
		"categoryId": catID, "title": "微積分の教科書（改訂版）", "description": "書き込みなし", "price": 900, "condition": "like_new",
		"images": []string{"https://img.test/b.webp", "https://img.test/a.webp"},
	}

	if resp, _ := do(t, srv, "PATCH", path, "dev:buyer", edit, nil); resp.StatusCode != 404 {
		t.Fatalf("他人の商品は直せない（存在も明かさない）: %d", resp.StatusCode)
	}
	bad := map[string]any{"categoryId": catID, "title": " ", "price": 900, "condition": "good", "images": []string{"https://img.test/a.webp"}}
	if resp, _ := do(t, srv, "PATCH", path, "dev:seller", bad, nil); resp.StatusCode != 400 {
		t.Fatalf("空の商品名: %d", resp.StatusCode)
	}
	evil := map[string]any{"categoryId": catID, "title": "x", "price": 900, "condition": "good", "images": []string{"https://evil.example/a.png"}}
	if resp, _ := do(t, srv, "PATCH", path, "dev:seller", evil, nil); resp.StatusCode != 400 {
		t.Fatalf("自分の Storage 以外の画像: %d", resp.StatusCode)
	}
	if resp, b := do(t, srv, "PATCH", path, "dev:seller", edit, nil); resp.StatusCode != 200 {
		t.Fatalf("edit: %d %s", resp.StatusCode, b)
	}
	_, b := do(t, srv, "GET", path, "", nil, nil)
	var it domain.Item
	_ = json.Unmarshal(b, &it)
	if it.Title != "微積分の教科書（改訂版）" || it.Price != 900 || it.Condition != "like_new" || len(it.Images) != 2 || it.Images[0] != "https://img.test/b.webp" || it.Status != domain.ItemOnSale {
		t.Fatalf("after edit: %+v", it)
	}

	// 取引中は直せない・取り下げられない（買った人との約束が変わるため）
	do(t, srv, "POST", path+"/purchase", "dev:buyer", pinBody, nil)
	if resp, _ := do(t, srv, "PATCH", path, "dev:seller", edit, nil); resp.StatusCode != 409 {
		t.Fatalf("取引中の編集: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "DELETE", path, "dev:seller", nil, nil); resp.StatusCode != 409 {
		t.Fatalf("取引中の取り下げ: %d", resp.StatusCode)
	}

	// 取り下げ → 詳細も一覧も出ない。マイページの一覧からも消える
	id2 := createItem(t, srv, "dev:seller")
	if resp, _ := do(t, srv, "DELETE", "/api/v1/items/"+id2, "dev:buyer", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("他人は取り下げられない: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "DELETE", "/api/v1/items/"+id2, "dev:seller", nil, nil); resp.StatusCode != 204 {
		t.Fatalf("hide: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "GET", "/api/v1/items/"+id2, "", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("取り下げた商品の詳細: %d", resp.StatusCode)
	}
	if _, b := do(t, srv, "GET", "/api/v1/items", "", nil, nil); strings.Contains(string(b), id2) {
		t.Fatal("取り下げた商品が一覧に出ている")
	}
	_, b = do(t, srv, "GET", "/api/v1/users/me/items", "dev:seller", nil, nil)
	if !strings.Contains(string(b), id) || strings.Contains(string(b), id2) {
		t.Fatalf("my items: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/items", "dev:buyer", nil, nil); strings.Contains(string(b), id) {
		t.Fatal("他人の出品が自分の一覧に出ている")
	}
}
