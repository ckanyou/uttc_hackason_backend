// Package cache はプロセス内の小さな TTL キャッシュ。
// 件数に上限があるので、長時間動かしてもメモリが増え続けない。
package cache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	val     V
	expires time.Time
}

type TTL[K comparable, V any] struct {
	mu   sync.Mutex
	ttl  time.Duration
	max  int
	data map[K]entry[V]
	now  func() time.Time
}

func NewTTL[K comparable, V any](ttl time.Duration, max int) *TTL[K, V] {
	return &TTL[K, V]{ttl: ttl, max: max, data: make(map[K]entry[V], max), now: time.Now}
}

func (c *TTL[K, V]) Get(k K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.data[k]
	if !ok || c.now().After(e.expires) {
		var zero V
		return zero, false
	}
	return e.val, true
}

func (c *TTL[K, V]) Set(k K, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, exists := c.data[k]; !exists && len(c.data) >= c.max {
		// まず期限切れを掃除し、それでも満杯なら任意の1件を捨てる。
		for key, e := range c.data {
			if now.After(e.expires) {
				delete(c.data, key)
			}
		}
		if len(c.data) >= c.max {
			for key := range c.data {
				delete(c.data, key)
				break
			}
		}
	}
	c.data[k] = entry[V]{val: v, expires: now.Add(c.ttl)}
}

func (c *TTL[K, V]) Delete(k K) {
	c.mu.Lock()
	delete(c.data, k)
	c.mu.Unlock()
}

func (c *TTL[K, V]) Clear() {
	c.mu.Lock()
	clear(c.data)
	c.mu.Unlock()
}

func (c *TTL[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.data)
}
