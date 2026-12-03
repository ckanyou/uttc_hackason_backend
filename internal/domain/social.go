package domain

import (
	"time"
	"unicode/utf8"
)

// MaxCommentLen はコメントの上限。DM より短く、商品ページで読み切れる長さにする。
const MaxCommentLen = 500

// Comment は商品ページの公開コメント（質問や値下げ交渉など、誰でも読める）。
type Comment struct {
	ID        string    `json:"id"`
	ItemID    string    `json:"itemId"`
	UserID    string    `json:"userId"`
	Nickname  string    `json:"nickname"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

// NormalizeComment は DM と同じ正規化（前後の空白、改行、制御文字の拒否）に、短い上限を足す。
func NormalizeComment(body string) (string, error) {
	b, err := NormalizeMessage(body)
	if err != nil {
		return "", err
	}
	if utf8.RuneCountInString(b) > MaxCommentLen {
		return "", invalid("body", "500文字以内で入力してください")
	}
	return b, nil
}

// LikeState はいいねの状態（押した直後の画面表示に使う）。
type LikeState struct {
	Liked     bool `json:"liked"`
	LikeCount int  `json:"likeCount"`
}

type NotificationType string

const (
	NotifyLike      NotificationType = "like"       // 自分の出品にいいね
	NotifyComment   NotificationType = "comment"    // 自分の出品にコメント
	NotifyPurchase  NotificationType = "purchase"   // 自分の出品が購入された
	NotifyReview    NotificationType = "review"     // 取引相手からコメントが届いた
	NotifyCancel    NotificationType = "cancel"     // 取引相手が取引をキャンセルした
	NotifyShipped   NotificationType = "shipped"    // 買った商品が発送された
	NotifyReceived  NotificationType = "received"   // 売った商品を購入者が受け取った（取引完了）
	NotifyHidden    NotificationType = "hidden"     // 自分の出品が、複数の人からの通報で非公開になった
	NotifyPriceDrop NotificationType = "price_drop" // いいねした商品が値下げされた
	NotifyNewItem   NotificationType = "new_item"   // フォローしている人が出品した
	// オークション
	NotifyBid           NotificationType = "bid"            // 自分の出品に入札があった
	NotifyOutbid        NotificationType = "outbid"         // 入札していた商品で、ほかの人が上回った
	NotifyAuctionWon    NotificationType = "auction_won"    // 落札した（購入手続きへ）
	NotifyAuctionSold   NotificationType = "auction_sold"   // 自分の出品が落札された
	NotifyAuctionUnsold NotificationType = "auction_unsold" // 自分の出品が入札なしで終わった
)

// Notification はお知らせ1件。名前と商品名は作成時点のものを持つ（一覧を1回の SQL で返すため）。
type Notification struct {
	ID            string           `json:"id"`
	UserID        string           `json:"-"`
	Type          NotificationType `json:"type"`
	ItemID        string           `json:"itemId,omitempty"`
	ItemTitle     string           `json:"itemTitle,omitempty"`
	ActorID       string           `json:"actorId,omitempty"`
	ActorNickname string           `json:"actorNickname,omitempty"`
	TransactionID string           `json:"transactionId,omitempty"`
	// Price・PrevPrice は値下げのお知らせ（price_drop）の新しい価格と元の価格
	Price     int       `json:"price,omitempty"`
	PrevPrice int       `json:"prevPrice,omitempty"`
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"createdAt"`
}
