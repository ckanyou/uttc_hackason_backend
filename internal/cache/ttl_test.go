package cache

import (
	"testing"
	"time"
)

func TestTTL(t *testing.T) {
	now := time.Unix(0, 0)
	c := NewTTL[string, int](time.Second, 3)
	c.now = func() time.Time { return now }

	c.Set("a", 1)
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatal("get")
	}
	now = now.Add(2 * time.Second)
	if _, ok := c.Get("a"); ok {
		t.Fatal("should expire")
	}
}

func TestTTL_Bounded(t *testing.T) {
	c := NewTTL[int, int](time.Hour, 100)
	for i := 0; i < 10_000; i++ {
		c.Set(i, i)
	}
	if n := c.Len(); n > 100 {
		t.Fatalf("cache grew to %d", n)
	}
}
