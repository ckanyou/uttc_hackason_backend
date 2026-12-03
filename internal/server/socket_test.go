package server_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ws/wstest"
)

// DM の新着が WebSocket で即座に届く。当事者以外・トークンなし・ほかのサイトからは購読できない。
func TestChatSocket(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	register(t, srv, "dev:other")
	itemID := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var conv struct{ ID string }
	_ = json.Unmarshal(b, &conv)
	path := "/api/v1/conversations/" + conv.ID + "/ws"

	open := func(token string) (*wstest.Client, string) {
		t.Helper()
		c, err := wstest.Dial(srv.URL, path, origin)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SendText(`{"token":"` + token + `"}`)
		first, err := c.ReadText(2 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return c, first
	}

	buyer, first := open("dev:buyer")
	defer buyer.Close()
	if first != `{"type":"ready"}` {
		t.Fatalf("ready: %s", first)
	}
	// 売り手が REST で送ると、買い手の WebSocket に届く
	start := time.Now()
	if resp, b := do(t, srv, "POST", "/api/v1/conversations/"+conv.ID+"/messages", "dev:seller", map[string]string{"body": "こんにちは"}, nil); resp.StatusCode != 201 {
		t.Fatalf("send: %d %s", resp.StatusCode, b)
	}
	got, err := readType(buyer, "message")
	if err != nil || !strings.Contains(got, "こんにちは") {
		t.Fatalf("push: %s %v", got, err)
	}
	t.Logf("delivered in %v", time.Since(start))

	if c, first := open("dev:other"); first != "close:4404" {
		c.Close()
		t.Fatalf("other user: %s", first)
	}
	if c, first := open("not-a-token"); first != "close:4401" {
		c.Close()
		t.Fatalf("bad token: %s", first)
	}
	if _, err := wstest.Dial(srv.URL, path, "https://evil.example"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("cross-site: %v", err)
	}
}

// readType は type が want の知らせが来るまで読む（オンライン表示などほかの知らせは飛ばす）。
func readType(c *wstest.Client, want string) (string, error) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		got, err := c.ReadText(time.Until(deadline))
		if err != nil {
			return "", err
		}
		if strings.Contains(got, `"type":"`+want+`"`) {
			return got, nil
		}
	}
}

// 既読とオンライン表示が WebSocket ですぐ届く。
func TestChatSocketReadAndPresence(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	itemID := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var conv struct{ ID string }
	_ = json.Unmarshal(b, &conv)
	base := "/api/v1/conversations/" + conv.ID

	// 売り手はいったんオフラインにしておく
	if resp, _ := do(t, srv, "POST", "/api/v1/users/me/offline", "dev:seller", nil, nil); resp.StatusCode != 204 {
		t.Fatalf("offline: %d", resp.StatusCode)
	}
	buyer, err := wstest.Dial(srv.URL, base+"/ws", origin)
	if err != nil {
		t.Fatal(err)
	}
	defer buyer.Close()
	_ = buyer.SendText(`{"token":"dev:buyer"}`)
	if _, err := readType(buyer, "ready"); err != nil {
		t.Fatal(err)
	}
	if got, err := readType(buyer, "presence"); err != nil || !strings.Contains(got, `"online":false`) {
		t.Fatalf("最初は相手がオフライン: %s %v", got, err)
	}
	// 買い手が送り、売り手が会話を開く（＝通信したのでオンライン、読んだので既読）
	if resp, _ := do(t, srv, "POST", base+"/messages", "dev:buyer", map[string]string{"body": "値下げできますか"}, nil); resp.StatusCode != 201 {
		t.Fatal("send")
	}
	resp, b := do(t, srv, "GET", base+"/messages", "dev:seller", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"partner":{"online":true`) {
		t.Fatalf("売り手から見た買い手はオンライン: %s", b)
	}
	if got, err := readType(buyer, "presence"); err != nil || !strings.Contains(got, `"online":true`) {
		t.Fatalf("売り手がオンラインになった: %s %v", got, err)
	}
	if got, err := readType(buyer, "read"); err != nil || !strings.Contains(got, `"readAt"`) {
		t.Fatalf("既読: %s %v", got, err)
	}
	// 買い手から見ると、自分のメッセージは既読（partnerReadAt がある）
	_, b = do(t, srv, "GET", base+"/messages", "dev:buyer", nil, nil)
	if !strings.Contains(string(b), `"partnerReadAt"`) {
		t.Fatalf("partnerReadAt: %s", b)
	}
	// 売り手が画面を閉じると、すぐオフラインが届く
	do(t, srv, "POST", "/api/v1/users/me/offline", "dev:seller", nil, nil)
	if got, err := readType(buyer, "presence"); err != nil || !strings.Contains(got, `"online":false`) {
		t.Fatalf("オフライン: %s %v", got, err)
	}
}
