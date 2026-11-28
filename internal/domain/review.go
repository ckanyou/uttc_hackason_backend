package domain

import (
	"strings"
	"time"
	"unicode/utf8"
)

// 評価は3段階（良い・普通・残念）。5段階より迷わず、取引の目安としては十分。
const (
	RatingBad    = 1
	RatingNormal = 2
	RatingGood   = 3
	MaxReviewLen = 500
)

type Review struct {
	ID            string    `json:"id"`
	TransactionID string    `json:"transactionId"`
	ReviewerID    string    `json:"reviewerId"`
	RevieweeID    string    `json:"revieweeId"`
	Rating        int       `json:"rating"`
	Comment       string    `json:"comment"`
	CreatedAt     time.Time `json:"createdAt"`
}

type ReviewInput struct {
	Rating  int    `json:"rating"`
	Comment string `json:"comment"`
}

func (in *ReviewInput) Validate() error {
	if in.Rating < RatingBad || in.Rating > RatingGood {
		return invalid("rating", "評価を選んでください")
	}
	in.Comment = strings.TrimSpace(strings.ReplaceAll(in.Comment, "\r\n", "\n"))
	if utf8.RuneCountInString(in.Comment) > MaxReviewLen {
		return invalid("comment", "500文字以内で入力してください")
	}
	if in.Comment != "" {
		// DM と同じく、表示を崩す制御文字は拒否する
		if _, err := NormalizeMessage(in.Comment); err != nil {
			return invalid("comment", "使えない文字が含まれています")
		}
	}
	return nil
}

// TransactionSummary は取引の一覧の1行。
type TransactionSummary struct {
	ID            string    `json:"id"`
	ItemID        string    `json:"itemId"`
	ItemTitle     string    `json:"itemTitle"`
	ItemThumbnail string    `json:"itemThumbnail"`
	OtherID       string    `json:"otherId"`
	OtherNickname string    `json:"otherNickname"`
	Role          Role      `json:"role"`
	Price         int       `json:"price"`
	Status        TxStatus  `json:"status"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// WaitingOn は、いま操作する番の人（誰の番でもなければ空）。一覧で「あなたの番」を出すのに使う。
func (s TxStatus) WaitingOn() Role {
	switch s {
	case TxPaid:
		return RoleSeller // 受け渡し
	case TxHandedOver:
		return RoleBuyer // 購入者の評価
	case TxBuyerReviewed:
		return RoleSeller // 出品者の評価
	}
	return ""
}

// Badges はヘッダーに出す数。
type Badges struct {
	UnreadMessages int `json:"unreadMessages"` // 相手からの未読がある会話の数
	MyTurn         int `json:"myTurn"`         // 自分が操作する番の取引の数
	Notifications  int `json:"notifications"`  // 未読のお知らせの数
}
