package ws_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ws"
	"github.com/ckanyou/uttc_hackason_backend/internal/ws/wstest"
)

func TestAcceptMatchesRFCExample(t *testing.T) {
	// RFC 6455 1.3 の例
	if got := ws.Accept("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatal(got)
	}
}

// echo は受けたテキストを大文字にして返すサーバー（読み書きと ping/pong・close・上限を確かめる）。
func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r, func(o string) bool { return o == "https://app.test" })
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		c.SetReadTimeout(2 * time.Second)
		for {
			b, err := c.ReadText(1024)
			if err != nil {
				return
			}
			_ = c.WriteText([]byte(strings.ToUpper(string(b))))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEchoPingAndClose(t *testing.T) {
	srv := echoServer(t)
	c, err := wstest.Dial(srv.URL, "/", "https://app.test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// ping にはサーバーが pong で答え、そのあとのテキストも届く
	_ = c.Send(ws.OpPing, []byte("hi"))
	if op, p, err := c.Read(time.Second); err != nil || op != ws.OpPong || string(p) != "hi" {
		t.Fatalf("pong: %d %q %v", op, p, err)
	}
	long := strings.Repeat("あ", 200) // 126 バイト以上（長さ16ビットの形）
	_ = c.SendText(long)
	if got, err := c.ReadText(time.Second); err != nil || got != long {
		t.Fatalf("long text: %v", err)
	}
	_ = c.SendText("hello")
	if got, _ := c.ReadText(time.Second); got != "HELLO" {
		t.Fatal(got)
	}
	_ = c.Send(ws.OpClose, []byte{0x03, 0xE8})
	if got, _ := c.ReadText(time.Second); got != "close:1000" {
		t.Fatalf("close echo: %s", got)
	}
}

func TestRejects(t *testing.T) {
	srv := echoServer(t)
	// ほかのサイトからは断る
	if _, err := wstest.Dial(srv.URL, "/", "https://evil.test"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("origin: %v", err)
	}
	// 普通の GET は WebSocket ではない
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("plain get: %d", resp.StatusCode)
	}
	// 上限を超える長さは、読まずに 1009 で切る
	c, _ := wstest.Dial(srv.URL, "/", "https://app.test")
	defer c.Close()
	_ = c.SendText(strings.Repeat("x", 2000))
	if got, _ := c.ReadText(time.Second); got != "close:1009" {
		t.Fatalf("too big: %s", got)
	}
	// マスクしていないフレームはプロトコル違反
	c2, _ := wstest.Dial(srv.URL, "/", "https://app.test")
	defer c2.Close()
	_, _ = c2.Conn.Write([]byte{0x81, 0x02, 'h', 'i'})
	if got, _ := c2.ReadText(time.Second); got != "close:1002" {
		t.Fatalf("unmasked: %s", got)
	}
}

func TestHub(t *testing.T) {
	h := ws.NewHub[int](2)
	a, cancelA, _ := h.Subscribe("x")
	_, cancelB, _ := h.Subscribe("x")
	if _, _, ok := h.Subscribe("x"); ok {
		t.Fatal("limit per topic")
	}
	h.Publish("x", 7)
	h.Publish("y", 9) // 購読者のいない話題は何もしない
	if v := <-a; v != 7 {
		t.Fatal(v)
	}
	cancelA()
	cancelA() // 2回呼んでもよい
	cancelB()
	if h.Len() != 0 {
		t.Fatal("topic must be removed when empty")
	}
}
