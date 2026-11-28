package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

type convView struct {
	Conversation domain.Conversation `json:"conversation"`
	Role         string              `json:"role"`
	Messages     []domain.Message    `json:"messages"`
}

func TestDMFlow(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	register(t, srv, "dev:other")
	itemID := createItem(t, srv, "dev:seller")

	// 出品者は自分の商品について話しかけられない
	if resp, _ := do(t, srv, "POST", "/api/v1/conversations", "dev:seller", map[string]string{"itemId": itemID}, nil); resp.StatusCode != 403 {
		t.Fatalf("seller start: %d", resp.StatusCode)
	}
	resp, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("start: %d %s", resp.StatusCode, b)
	}
	var c domain.Conversation
	_ = json.Unmarshal(b, &c)
	// 2回押しても同じ会話
	_, b2 := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var c2 domain.Conversation
	_ = json.Unmarshal(b2, &c2)
	if c2.ID != c.ID {
		t.Fatal("同じ商品・同じ相手の会話は1つ")
	}

	msgs := "/api/v1/conversations/" + c.ID + "/messages"
	if resp, b := do(t, srv, "POST", msgs, "dev:buyer", map[string]string{"body": "  まだ買えますか？  "}, nil); resp.StatusCode != 201 {
		t.Fatalf("send: %d %s", resp.StatusCode, b)
	}

	// 出品者の一覧では未読
	_, b = do(t, srv, "GET", "/api/v1/conversations", "dev:seller", nil, nil)
	var list struct{ Conversations []domain.ConversationSummary }
	_ = json.Unmarshal(b, &list)
	if len(list.Conversations) != 1 || !list.Conversations[0].Unread || list.Conversations[0].OtherNickname != "taro" ||
		list.Conversations[0].LastMessage != "まだ買えますか？" || list.Conversations[0].ItemTitle != "微積分の教科書" ||
		list.Conversations[0].Role != domain.RoleSeller {
		t.Fatalf("seller list: %s", b)
	}

	// 出品者が開くと既読になり、メッセージが見える
	_, b = do(t, srv, "GET", msgs, "dev:seller", nil, nil)
	var v convView
	_ = json.Unmarshal(b, &v)
	if v.Role != "seller" || len(v.Messages) != 1 || v.Messages[0].Body != "まだ買えますか？" {
		t.Fatalf("seller view: %s", b)
	}
	_, b = do(t, srv, "GET", "/api/v1/conversations", "dev:seller", nil, nil)
	_ = json.Unmarshal(b, &list)
	if list.Conversations[0].Unread {
		t.Fatal("開いたら既読")
	}

	// 返信 → 購入者が after で新着だけ取れる
	first := v.Messages[0].ID
	if resp, _ := do(t, srv, "POST", msgs, "dev:seller", map[string]string{"body": "はい、買えます"}, nil); resp.StatusCode != 201 {
		t.Fatal("reply")
	}
	_, b = do(t, srv, "GET", msgs+"?after="+first, "dev:buyer", nil, nil)
	_ = json.Unmarshal(b, &v)
	if len(v.Messages) != 1 || v.Messages[0].Body != "はい、買えます" {
		t.Fatalf("after: %s", b)
	}
	// 新着がなければ空で、2回目は 304（本文を送らない）
	last := v.Messages[0].ID
	resp, _ = do(t, srv, "GET", msgs+"?after="+last, "dev:buyer", nil, nil)
	etag := resp.Header.Get("ETag")
	if resp.StatusCode != 200 || etag == "" || resp.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("poll: %d etag=%q cc=%q", resp.StatusCode, etag, resp.Header.Get("Cache-Control"))
	}
	if resp, _ := do(t, srv, "GET", msgs+"?after="+last, "dev:buyer", nil, map[string]string{"If-None-Match": etag}); resp.StatusCode != 304 {
		t.Fatalf("変化がなければ 304: %d", resp.StatusCode)
	}

	// 当事者以外は、会話があるかどうかも分からない（404）
	for _, tc := range []struct{ method, path string }{{"GET", msgs}, {"POST", msgs}} {
		if resp, _ := do(t, srv, tc.method, tc.path, "dev:other", map[string]string{"body": "x"}, nil); resp.StatusCode != 404 {
			t.Errorf("other %s: %d", tc.method, resp.StatusCode)
		}
	}
	_, b = do(t, srv, "GET", "/api/v1/conversations", "dev:other", nil, nil)
	if !strings.Contains(string(b), `"conversations":[]`) {
		t.Errorf("other list: %s", b)
	}
}

func TestDMValidation(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	itemID := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var c domain.Conversation
	_ = json.Unmarshal(b, &c)
	msgs := "/api/v1/conversations/" + c.ID + "/messages"

	for _, body := range []string{"", "   ", strings.Repeat("あ", 1001), "向き\u202Eを反転"} {
		if resp, _ := do(t, srv, "POST", msgs, "dev:buyer", map[string]string{"body": body}, nil); resp.StatusCode != 400 {
			t.Errorf("%q: %d", body, resp.StatusCode)
		}
	}
	if resp, _ := do(t, srv, "POST", msgs, "", map[string]string{"body": "x"}, nil); resp.StatusCode != 401 {
		t.Errorf("未ログイン: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": domain.NewID()}, nil); resp.StatusCode != 404 {
		t.Errorf("存在しない商品: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "GET", msgs+"?after=../../x", "dev:buyer", nil, nil); resp.StatusCode != 404 {
		t.Errorf("不正な after: %d", resp.StatusCode)
	}
}

func TestDMAfterHeader(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	itemID := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var c domain.Conversation
	_ = json.Unmarshal(b, &c)
	msgs := "/api/v1/conversations/" + c.ID + "/messages"
	_, b = do(t, srv, "POST", msgs, "dev:buyer", map[string]string{"body": "1通目"}, nil)
	var m1 domain.Message
	_ = json.Unmarshal(b, &m1)
	do(t, srv, "POST", msgs, "dev:seller", map[string]string{"body": "2通目"}, nil)

	resp, b := do(t, srv, "GET", msgs, "dev:buyer", nil, map[string]string{"X-After": m1.ID})
	var v convView
	_ = json.Unmarshal(b, &v)
	if len(v.Messages) != 1 || v.Messages[0].Body != "2通目" {
		t.Fatalf("X-After: %s", b)
	}
	if !strings.Contains(strings.Join(resp.Header.Values("Vary"), ","), "X-After") {
		t.Fatal("同じ URL で起点が違う応答を取り違えないよう Vary: X-After")
	}
	// 事前確認で X-After を許可する
	resp, _ = do(t, srv, "OPTIONS", msgs, "", nil, map[string]string{
		"Origin": origin, "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "authorization,x-after",
	})
	if resp.StatusCode != 204 || !strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "X-After") {
		t.Fatalf("preflight: %d %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Headers"))
	}
}

func TestBadges(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	badges := func(tok string) domain.Badges {
		t.Helper()
		resp, b := do(t, srv, "GET", "/api/v1/users/me/badges", tok, nil, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%d %s", resp.StatusCode, b)
		}
		var v domain.Badges
		_ = json.Unmarshal(b, &v)
		return v
	}
	itemID := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var c domain.Conversation
	_ = json.Unmarshal(b, &c)
	if got := badges("dev:seller"); got != (domain.Badges{}) {
		t.Fatalf("メッセージがまだなければ0: %+v", got)
	}
	do(t, srv, "POST", "/api/v1/conversations/"+c.ID+"/messages", "dev:buyer", map[string]string{"body": "質問です"}, nil)
	if got := badges("dev:seller"); got.UnreadMessages != 1 {
		t.Fatalf("出品者に未読1: %+v", got)
	}
	if got := badges("dev:buyer"); got.UnreadMessages != 0 {
		t.Fatalf("送った本人は0: %+v", got)
	}
	do(t, srv, "GET", "/api/v1/conversations/"+c.ID+"/messages", "dev:seller", nil, nil)
	if got := badges("dev:seller"); got.UnreadMessages != 0 {
		t.Fatalf("開いたら0: %+v", got)
	}

	_, b = do(t, srv, "POST", "/api/v1/items/"+itemID+"/purchase", "dev:buyer", pinBody, nil)
	var tx domain.Transaction
	_ = json.Unmarshal(b, &tx)
	if s, bu := badges("dev:seller"), badges("dev:buyer"); s.MyTurn != 1 || bu.MyTurn != 0 {
		t.Fatalf("購入直後は出品者の番: seller=%+v buyer=%+v", s, bu)
	}
	do(t, srv, "POST", "/api/v1/transactions/"+tx.ID+"/handover", "dev:seller", nil, nil)
	if s, bu := badges("dev:seller"), badges("dev:buyer"); s.MyTurn != 0 || bu.MyTurn != 1 {
		t.Fatalf("受け渡し後は購入者の番: seller=%+v buyer=%+v", s, bu)
	}
	resp, _ := do(t, srv, "GET", "/api/v1/users/me/badges", "dev:buyer", nil, nil)
	if resp, _ := do(t, srv, "GET", "/api/v1/users/me/badges", "dev:buyer", nil, map[string]string{"If-None-Match": resp.Header.Get("ETag")}); resp.StatusCode != 304 {
		t.Fatalf("変化がなければ 304: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "GET", "/api/v1/users/me/badges", "", nil, nil); resp.StatusCode != 401 {
		t.Fatal("未ログインは 401")
	}
}
