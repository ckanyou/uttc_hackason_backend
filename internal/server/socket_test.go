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
	got, err := buyer.ReadText(2 * time.Second)
	if err != nil || !strings.Contains(got, `"type":"message"`) || !strings.Contains(got, "こんにちは") {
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
