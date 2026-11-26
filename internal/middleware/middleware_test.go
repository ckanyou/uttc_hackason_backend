package middleware

import (
	"context"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestRateLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewRateLimiter(1, 3, 10)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !l.Allow("a") {
			t.Fatal("burst should be allowed")
		}
	}
	if l.Allow("a") {
		t.Fatal("4th must be limited")
	}
	now = now.Add(time.Second)
	if !l.Allow("a") {
		t.Fatal("refilled after 1s")
	}
}

func TestRateLimiterBoundedKeys(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewRateLimiter(1, 1, 100)
	l.now = func() time.Time { return now }
	for i := 0; i < 10_000; i++ {
		l.Allow(strconv.Itoa(i))
	}
	if l.Len() > 100 {
		t.Fatalf("keys grew to %d", l.Len())
	}
	now = now.Add(time.Hour)
	l.Sweep()
	if l.Len() != 0 {
		t.Fatalf("idle keys must be swept, %d left", l.Len())
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequestWithContext(context.Background(), "GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9") // 先頭は偽装可能、末尾がプロキシが付けた実IP
	if got := ClientIP(r, true); got != "203.0.113.9" {
		t.Fatalf("got %s", got)
	}
	if got := ClientIP(r, false); got != "10.0.0.1" {
		t.Fatalf("without trust: got %s", got)
	}
}
