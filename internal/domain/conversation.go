package domain

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxMessageLen = 1000
	// PreviewLen は一覧に出す最後のメッセージの長さ（DB の last_message と同じ）。
	PreviewLen = 100
)

// Conversation は1つの商品についての、購入希望者（Buyer）と出品者（Seller）の DM。
type Conversation struct {
	ID            string     `json:"id"`
	ItemID        string     `json:"itemId"`
	BuyerID       string     `json:"buyerId"`
	SellerID      string     `json:"sellerId"`
	LastMessage   string     `json:"lastMessage"`
	LastSenderID  string     `json:"lastSenderId,omitempty"`
	LastMessageAt time.Time  `json:"lastMessageAt"`
	BuyerReadAt   *time.Time `json:"-"`
	SellerReadAt  *time.Time `json:"-"`
	CreatedAt     time.Time  `json:"createdAt"`
}

// RoleIn は会話の中での立場。当事者でなければ false。
func (c Conversation) RoleIn(userID string) (Role, bool) {
	switch userID {
	case c.BuyerID:
		return RoleBuyer, true
	case c.SellerID:
		return RoleSeller, true
	}
	return "", false
}

// UnreadFor は、相手から自分が読んでいないメッセージが届いているか。
func (c Conversation) UnreadFor(userID string) bool {
	role, ok := c.RoleIn(userID)
	if !ok || c.LastSenderID == "" || c.LastSenderID == userID {
		return false
	}
	read := c.BuyerReadAt
	if role == RoleSeller {
		read = c.SellerReadAt
	}
	return read == nil || read.Before(c.LastMessageAt)
}

// ConversationSummary は一覧の1行（相手・商品・最後のメッセージ）。
type ConversationSummary struct {
	ID            string    `json:"id"`
	ItemID        string    `json:"itemId"`
	ItemTitle     string    `json:"itemTitle"`
	ItemThumbnail string    `json:"itemThumbnail"`
	OtherID       string    `json:"otherId"`
	OtherNickname string    `json:"otherNickname"`
	Role          Role      `json:"role"` // 自分の立場
	LastMessage   string    `json:"lastMessage"`
	LastMessageAt time.Time `json:"lastMessageAt"`
	Unread        bool      `json:"unread"`
}

type Message struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	SenderID       string    `json:"senderId"`
	Body           string    `json:"body"`
	CreatedAt      time.Time `json:"createdAt"`
}

// NormalizeMessage は本文を整えて検証する。改行とタブ以外の制御文字（見えない文字で表示を崩す等）は拒否する。
func NormalizeMessage(body string) (string, error) {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	if n := utf8.RuneCountInString(body); n == 0 || n > MaxMessageLen {
		return "", invalid("body", "1〜1000文字で入力してください")
	}
	if !utf8.ValidString(body) {
		return "", invalid("body", "文字コードが不正です")
	}
	for _, r := range body {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || isBidiControl(r)) {
			return "", invalid("body", "使えない文字が含まれています")
		}
	}
	return body, nil
}

// isBidiControl は文字の向きを変える制御文字（表示上の文字順を偽装できる）。
func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// Preview は一覧用に先頭だけ切り出し、改行を空白にする。
func Preview(body string) string {
	s := strings.Join(strings.Fields(body), " ")
	if r := []rune(s); len(r) > PreviewLen {
		return string(r[:PreviewLen-1]) + "…"
	}
	return s
}
