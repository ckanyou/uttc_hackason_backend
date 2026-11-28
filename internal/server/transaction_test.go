package server_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

type txView struct {
	Transaction   domain.Transaction `json:"transaction"`
	Role          string             `json:"role"`
	WaitingOn     string             `json:"waitingOn"`
	ItemTitle     string             `json:"itemTitle"`
	OtherNickname string             `json:"otherNickname"`
	Reviews       []domain.Review    `json:"reviews"`
}

func TestTransactionPageFlow(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	itemID := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/items/"+itemID+"/purchase", "dev:buyer", pinBody, nil)
	var tx domain.Transaction
	_ = json.Unmarshal(b, &tx)
	path := "/api/v1/transactions/" + tx.ID

	view := func(tok string) txView {
		t.Helper()
		resp, b := do(t, srv, "GET", path, tok, nil, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("view: %d %s", resp.StatusCode, b)
		}
		var v txView
		_ = json.Unmarshal(b, &v)
		return v
	}
	v := view("dev:buyer")
	if v.Role != "buyer" || v.WaitingOn != "seller" || v.ItemTitle != "微積分の教科書" || v.OtherNickname != "taro" || v.Reviews == nil {
		t.Fatalf("buyer view: %+v", v)
	}

	// 一覧（購入者は buying、出品者は selling）
	_, b = do(t, srv, "GET", "/api/v1/transactions?role=buying", "dev:buyer", nil, nil)
	if !strings.Contains(string(b), tx.ID) {
		t.Fatalf("buying: %s", b)
	}
	_, b = do(t, srv, "GET", "/api/v1/transactions?role=selling", "dev:seller", nil, nil)
	if !strings.Contains(string(b), tx.ID) {
		t.Fatalf("selling: %s", b)
	}
	if resp, _ := do(t, srv, "GET", "/api/v1/transactions?role=x", "dev:buyer", nil, nil); resp.StatusCode != 400 {
		t.Fatalf("bad role: %d", resp.StatusCode)
	}

	// 出品者からも取引の会話を開ける（どちらから開いても同じ会話）
	_, b1 := do(t, srv, "POST", path+"/conversation", "dev:seller", nil, nil)
	_, b2 := do(t, srv, "POST", path+"/conversation", "dev:buyer", nil, nil)
	var c1, c2 domain.Conversation
	_ = json.Unmarshal(b1, &c1)
	_ = json.Unmarshal(b2, &c2)
	if c1.ID == "" || c1.ID != c2.ID {
		t.Fatalf("conversation: %s / %s", b1, b2)
	}

	if resp, _ := do(t, srv, "POST", path+"/handover", "dev:seller", nil, nil); resp.StatusCode != 200 {
		t.Fatal("handover")
	}
	if resp, _ := do(t, srv, "POST", path+"/review", "dev:buyer", map[string]any{"rating": 3}, nil); resp.StatusCode != 404 {
		t.Fatal("評価の操作は無くなった")
	}
	if resp, b := do(t, srv, "POST", path+"/complete", "dev:buyer", nil, nil); resp.StatusCode != 200 {
		t.Fatalf("complete: %d %s", resp.StatusCode, b)
	}
	if v := view("dev:seller"); v.Transaction.Status != domain.TxCompleted || v.WaitingOn != "" {
		t.Fatalf("completed: %+v", v)
	}
	// コメント: 本文なし（415）・空・長すぎ（400）は保存しない
	for _, body := range []any{nil, map[string]any{"comment": ""}, map[string]any{"comment": strings.Repeat("あ", 501)}} {
		if resp, b := do(t, srv, "POST", path+"/comment", "dev:buyer", body, nil); resp.StatusCode != 400 && resp.StatusCode != 415 {
			t.Errorf("%v: %d %s", body, resp.StatusCode, b)
		}
	}
	if resp, b := do(t, srv, "POST", path+"/comment", "dev:buyer", map[string]any{"comment": "ありがとうございました"}, nil); resp.StatusCode != 201 {
		t.Fatalf("comment: %d %s", resp.StatusCode, b)
	}
	if resp, _ := do(t, srv, "POST", path+"/comment", "dev:buyer", map[string]any{"comment": "2つ目"}, nil); resp.StatusCode != 409 {
		t.Fatal("2つ目は 409")
	}
	if v := view("dev:seller"); len(v.Reviews) != 1 || v.Reviews[0].Comment != "ありがとうございました" {
		t.Fatalf("after comment: %+v", v)
	}
	// 出品者のプロフィールで誰でも読める
	_, b = do(t, srv, "GET", "/api/v1/users/"+v0SellerID(t, srv)+"/reviews", "", nil, nil)
	if !strings.Contains(string(b), "ありがとうございました") {
		t.Fatalf("public comments: %s", b)
	}

	register(t, srv, "dev:other")
	if resp, _ := do(t, srv, "POST", path+"/conversation", "dev:other", nil, nil); resp.StatusCode != 404 {
		t.Fatal("当事者以外は 404")
	}
}

func v0SellerID(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, b := do(t, srv, "GET", "/api/v1/users/me", "dev:seller", nil, nil)
	var u struct{ ID string }
	_ = json.Unmarshal(b, &u)
	return u.ID
}
