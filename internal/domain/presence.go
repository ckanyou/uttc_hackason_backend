package domain

import "time"

// Presence は相手がいまアプリを開いているか（オンライン）と、最後に見えた時刻。
type Presence struct {
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
}

// PresenceOf は保存してある2つの時刻から、now の時点の状態を作る。
func PresenceOf(onlineUntil, lastSeen *time.Time, now time.Time) Presence {
	p := Presence{LastSeenAt: lastSeen}
	if onlineUntil != nil && onlineUntil.After(now) {
		p.Online = true
	}
	return p
}

// NegotiationTurn は値下げ交渉の AI との相談の1発言（本人だけが見る）。Role は "user" か "ai"。
type NegotiationTurn struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}
