package server_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReportAndBlockAPI(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	id := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "GET", "/api/v1/users/me", "dev:seller", nil, nil)
	var seller struct{ ID string }
	_ = json.Unmarshal(b, &seller)

	report := map[string]any{"targetType": "item", "targetId": id, "reason": "counterfeit", "detail": "ロゴの形が違う"}
	if resp, _ := do(t, srv, "POST", "/api/v1/reports", "", report, nil); resp.StatusCode != 401 {
		t.Fatalf("未ログインは通報できない: %d", resp.StatusCode)
	}
	if resp, b := do(t, srv, "POST", "/api/v1/reports", "dev:buyer", report, nil); resp.StatusCode != 201 {
		t.Fatalf("report: %d %s", resp.StatusCode, b)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/reports", "dev:buyer", report, nil); resp.StatusCode != 409 {
		t.Fatalf("同じ人の2回目: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/reports", "dev:buyer", map[string]any{"targetType": "item", "targetId": id, "reason": "nope"}, nil); resp.StatusCode != 400 {
		t.Fatalf("不明な理由: %d", resp.StatusCode)
	}

	path := "/api/v1/users/" + seller.ID + "/block"
	if resp, _ := do(t, srv, "PUT", path, "dev:seller", nil, nil); resp.StatusCode != 403 {
		t.Fatalf("自分はブロックできない: %d", resp.StatusCode)
	}
	if resp, b := do(t, srv, "PUT", path, "dev:buyer", nil, nil); resp.StatusCode != 200 || !strings.Contains(string(b), `"blocked":true`) {
		t.Fatalf("block: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, srv, "GET", path, "dev:buyer", nil, nil); !strings.Contains(string(b), `"blocked":true`) {
		t.Fatalf("state: %s", b)
	}
	// ブロックした側からも、相手の商品は買えない（403 と "blocked" で画面が出し分ける）
	if resp, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", pinBody, nil); resp.StatusCode != 403 || !strings.Contains(string(b), `"blocked"`) {
		t.Fatalf("purchase while blocked: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/blocks", "dev:buyer", nil, nil); !strings.Contains(string(b), seller.ID) {
		t.Fatalf("my blocks: %s", b)
	}
	if resp, b := do(t, srv, "DELETE", path, "dev:buyer", nil, nil); resp.StatusCode != 200 || !strings.Contains(string(b), `"blocked":false`) {
		t.Fatalf("unblock: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", pinBody, nil); resp.StatusCode != 201 {
		t.Fatalf("purchase after unblock: %d %s", resp.StatusCode, b)
	}
}

func TestFollowAPI(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	_, b := do(t, srv, "GET", "/api/v1/users/me", "dev:seller", nil, nil)
	var seller struct{ ID string }
	_ = json.Unmarshal(b, &seller)
	path := "/api/v1/users/" + seller.ID + "/follow"
	if resp, _ := do(t, srv, "PUT", path, "", nil, nil); resp.StatusCode != 401 {
		t.Fatalf("未ログイン: %d", resp.StatusCode)
	}
	if resp, b := do(t, srv, "PUT", path, "dev:buyer", nil, nil); resp.StatusCode != 200 || !strings.Contains(string(b), `"following":true`) {
		t.Fatalf("follow: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/"+seller.ID, "", nil, nil); !strings.Contains(string(b), `"followers":1`) {
		t.Fatalf("profile count: %s", b)
	}
	createItem(t, srv, "dev:seller")
	if _, b := do(t, srv, "GET", "/api/v1/notifications", "dev:buyer", nil, nil); !strings.Contains(string(b), `"type":"new_item"`) {
		t.Fatalf("new item notice: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/following", "dev:buyer", nil, nil); !strings.Contains(string(b), seller.ID) || !strings.Contains(string(b), `"onSale":1`) {
		t.Fatalf("following list: %s", b)
	}
	if resp, b := do(t, srv, "DELETE", path, "dev:buyer", nil, nil); resp.StatusCode != 200 || !strings.Contains(string(b), `"following":false`) {
		t.Fatalf("unfollow: %d %s", resp.StatusCode, b)
	}
}
