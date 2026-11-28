package ws

import "sync"

// Hub は「話題（会話 ID など）ごとの購読者」に値を配る。1つのサーバーの中だけで配る
// （台数が増えたら台をまたいで届かない。その分はブラウザ側のゆっくりした新着確認が拾う）。
type Hub[T any] struct {
	mu     sync.Mutex
	topics map[string]map[chan T]struct{}
	// MaxPerTopic は1つの話題の購読者の上限（同じ会話を大量に開いてメモリを使わせない）
	MaxPerTopic int
}

func NewHub[T any](maxPerTopic int) *Hub[T] {
	return &Hub[T]{topics: map[string]map[chan T]struct{}{}, MaxPerTopic: maxPerTopic}
}

// Subscribe は話題を購読する。上限を超えたら ok=false。終わったら必ず cancel を呼ぶ。
func (h *Hub[T]) Subscribe(topic string) (ch <-chan T, cancel func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	subs := h.topics[topic]
	if len(subs) >= h.MaxPerTopic {
		return nil, func() {}, false
	}
	if subs == nil {
		subs = map[chan T]struct{}{}
		h.topics[topic] = subs
	}
	c := make(chan T, 16)
	subs[c] = struct{}{}
	var once sync.Once
	return c, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(subs, c)
			if len(subs) == 0 {
				delete(h.topics, topic)
			}
		})
	}, true
}

// Publish は話題の購読者全員に送る。受け取りが詰まっている購読者には送らない（全体を止めない。取りこぼしは新着確認が拾う）。
func (h *Hub[T]) Publish(topic string, v T) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.topics[topic] {
		select {
		case c <- v:
		default:
		}
	}
}

// Len は購読者のいる話題の数（テスト用）。
func (h *Hub[T]) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.topics)
}
