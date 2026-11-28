package server_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSearchAndFilters(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	create := func(title string, price int) string {
		resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
			"categoryId": catID, "title": title, "price": price, "condition": "good", "images": []string{"https://img.test/a.webp"},
		}, nil)
		if resp.StatusCode != 201 {
			t.Fatalf("%d %s", resp.StatusCode, b)
		}
		return string(b)
	}
	create("線形代数の教科書", 1500)
	create("代数学入門", 800)
	sold := createItem(t, srv, "dev:seller") // 「微積分の教科書」1000円
	do(t, srv, "POST", "/api/v1/items/"+sold+"/purchase", "dev:buyer", pinBody, nil)

	get := func(qs string) string {
		t.Helper()
		resp, b := do(t, srv, "GET", "/api/v1/items?"+qs, "", nil, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d", qs, resp.StatusCode)
		}
		return string(b)
	}
	if b := get("q=" + "線形代数"); !strings.Contains(b, "線形代数の教科書") || strings.Contains(b, "代数学入門") {
		t.Errorf("線形代数: %s", b)
	}
	if b := get("q=" + "教科書　線形"); !strings.Contains(b, "線形代数の教科書") || strings.Contains(b, "微積分") {
		t.Errorf("全角空白で区切った AND: %s", b)
	}
	if b := get("q=教科書&onSale=1"); strings.Contains(b, "微積分") || !strings.Contains(b, "線形代数") {
		t.Errorf("販売中のみ: %s", b)
	}
	if b := get("min=900&max=1200"); !strings.Contains(b, "微積分") || strings.Contains(b, "線形代数") || strings.Contains(b, "代数学") {
		t.Errorf("価格: %s", b)
	}
	if b := get("category=" + catID + "&q=入門"); !strings.Contains(b, "代数学入門") {
		t.Errorf("カテゴリ+語: %s", b)
	}
}

func TestListExcludesSeller(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:me")
	register(t, srv, "dev:other")
	mine := createItem(t, srv, "dev:me")
	theirs := createItem(t, srv, "dev:other")
	_, b := do(t, srv, "GET", "/api/v1/users/me", "dev:me", nil, nil)
	var me struct{ ID string }
	_ = json.Unmarshal(b, &me)
	_, b = do(t, srv, "GET", "/api/v1/items?exclude="+me.ID, "", nil, nil)
	if strings.Contains(string(b), mine) || !strings.Contains(string(b), theirs) {
		t.Fatalf("exclude: %s", b)
	}
	// 不正な値は無視（除かない）
	if _, b := do(t, srv, "GET", "/api/v1/items?exclude=%27%20OR%201%3D1", "", nil, nil); !strings.Contains(string(b), mine) {
		t.Fatalf("bad exclude: %s", b)
	}
}
