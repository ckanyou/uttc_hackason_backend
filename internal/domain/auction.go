package domain

import (
	"errors"
	"fmt"
	"time"
)

// SaleType は売り方。定額（fixed）とオークション（auction）。
type SaleType string

const (
	SaleFixed   SaleType = "fixed"
	SaleAuction SaleType = "auction"
)

// AuctionMinutes は選べるオークションの期間（分）。10分はデモと練習用。
var AuctionMinutes = map[int]bool{10: true, 60: true, 1440: true, 4320: true, 10080: true}

// AuctionExtend は終了間際の入札で延長する長さ。終了5分前より後に入札があると、その時刻から5分後まで延びる
// （最後の数秒に入札して競り勝つ「スナイプ」を防ぎ、ほかの人にも応じる時間を残す）。
const AuctionExtend = 5 * time.Minute

var (
	// ErrAuctionEnded は終わったオークションへの入札。
	ErrAuctionEnded = errors.New("auction ended")
	// ErrPriceChanged は、購入しようとした間に価格が変わった（見ていた価格と違う額で買わせない）。
	ErrPriceChanged = errors.New("price changed")
)

// Auction はオークションの状態。現在の価格は Item.Price（入札が無ければ開始価格）。
type Auction struct {
	StartPrice  int        `json:"startPrice"`
	EndsAt      time.Time  `json:"endsAt"`
	BidCount    int        `json:"bidCount"`
	TopBidderID string     `json:"topBidderId,omitempty"`
	ClosedAt    *time.Time `json:"-"`
	// 以下は応答のときに埋める
	Ended      bool `json:"ended"`
	MinNextBid int  `json:"minNextBid"`
}

// MinIncrement は、現在の価格から次に入札できる最小の上げ幅。
func MinIncrement(price int) int {
	switch {
	case price < 5_000:
		return 100
	case price < 50_000:
		return 500
	default:
		return 1_000
	}
}

// NextMinBid は次の入札の最小額。入札が無ければ開始価格ちょうどから入れる。
func NextMinBid(bidCount, startPrice, price int) int {
	if bidCount == 0 {
		return startPrice
	}
	return price + MinIncrement(price)
}

// ExtendedEnd は入札があったときの新しい終了時刻。終了5分前より後なら now+5分 まで延ばす。
func ExtendedEnd(endsAt, now time.Time) time.Time {
	if endsAt.Sub(now) < AuctionExtend {
		return now.Add(AuctionExtend)
	}
	return endsAt
}

// Fill は応答用の値（終わったか・次の最小額）を埋める。
func (a *Auction) Fill(now time.Time, price int) {
	a.Ended = !now.Before(a.EndsAt)
	a.MinNextBid = NextMinBid(a.BidCount, a.StartPrice, price)
}

// Bid は入札1件。
type Bid struct {
	ID       string    `json:"id"`
	ItemID   string    `json:"-"`
	BidderID string    `json:"-"`
	Amount   int       `json:"amount"`
	At       time.Time `json:"createdAt"`
	// BidderLabel は表示用の伏せた名前（「た***」）。入札者の ID は出さない
	BidderLabel string `json:"bidder"`
	// Mine は見ている本人の入札か
	Mine bool `json:"mine,omitempty"`
}

// BidInput は入札の入力。
type BidInput struct {
	Amount int `json:"amount"`
}

func (in BidInput) Validate() error {
	if in.Amount < MinPrice || in.Amount > MaxPrice {
		return invalid("amount", "300〜9,999,999円で入力してください")
	}
	return nil
}

// BidTooLow は最小額より低い入札。
func BidTooLow(min int) error {
	return invalid("amount", fmt.Sprintf("%d円以上で入札してください", min))
}

// AlreadyTop は自分が最高額のときの再入札。
func AlreadyTop() error {
	return invalid("amount", "すでにあなたが最高額で入札しています")
}

// BidResult は入札の結果（直前の最高入札者は、上回られたことを知らせるのに使う）。
type BidResult struct {
	Bid       Bid
	SellerID  string
	Title     string
	PrevTopID string
	Price     int
	EndsAt    time.Time
	BidCount  int
}

// ClosedAuction は締め切ったオークション（落札者が居なければ WinnerID は空）。
type ClosedAuction struct {
	ItemID   string
	SellerID string
	Title    string
	WinnerID string
	Price    int
}

// MaskName は入札履歴に出す伏せた名前（先頭1文字＋***）。
func MaskName(nickname string) string {
	for _, r := range nickname {
		return string(r) + "***"
	}
	return "***"
}
