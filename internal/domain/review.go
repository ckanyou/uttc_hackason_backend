package domain

import (
	"time"
	"unicode/utf8"
)

// 取引コメント: 取引ごとに、当事者がお互いに1つずつ相手へのコメントを書ける。プロフィールで誰でも読める。
// 以前は3段階の評価（rating）を取引の手順に組み込んでいたが、評価をやめてコメントにした（rating は古いデータだけが持つ）。
const MaxReviewLen = 500

type Review struct {
	ID            string    `json:"id"`
	TransactionID string    `json:"transactionId"`
	ReviewerID    string    `json:"reviewerId"`
	RevieweeID    string    `json:"revieweeId"`
	Rating        int       `json:"rating,omitempty"` // 古いデータだけ（新しいコメントは 0）
	Comment       string    `json:"comment"`
	CreatedAt     time.Time `json:"createdAt"`
}

// CommentInput は取引相手へのコメント。
type CommentInput struct {
	Comment string `json:"comment"`
}

func (in *CommentInput) Validate() error {
	c, err := NormalizeMessage(in.Comment) // 前後の空白・改行をそろえ、表示を崩す制御文字を拒否
	if err != nil {
		return invalid("comment", "コメントを入力してください")
	}
	if utf8.RuneCountInString(c) > MaxReviewLen {
		return invalid("comment", "500文字以内で入力してください")
	}
	in.Comment = c
	return nil
}

// CanComment は取引コメントを書ける状態か（受け渡しが済んだ後。キャンセルされた取引には書けない）。
func (s TxStatus) CanComment() bool {
	return s == TxHandedOver || s == TxBuyerReviewed || s == TxCompleted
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
		return RoleBuyer // 受け取り完了
	case TxBuyerReviewed:
		return RoleSeller // 以前の流れで止まっている取引の完了
	}
	return ""
}

// Badges はヘッダーに出す数。
type Badges struct {
	UnreadMessages int `json:"unreadMessages"` // 相手からの未読がある会話の数
	MyTurn         int `json:"myTurn"`         // 自分が操作する番の取引の数
	Notifications  int `json:"notifications"`  // 未読のお知らせの数
}
