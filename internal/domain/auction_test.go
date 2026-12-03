package domain

import (
	"errors"
	"testing"
	"time"
)

func TestMinIncrementAndNextMinBid(t *testing.T) {
	cases := []struct{ count, start, price, want int }{
		{0, 1000, 1000, 1000},     // 最初の入札は開始価格ちょうどから
		{1, 1000, 1000, 1100},     // 5,000円未満は100円刻み
		{3, 1000, 4999, 5099},     // 境目の手前
		{3, 1000, 5000, 5500},     // 5,000円からは500円刻み
		{3, 1000, 50_000, 51_000}, // 50,000円からは1,000円刻み
	}
	for _, c := range cases {
		if got := NextMinBid(c.count, c.start, c.price); got != c.want {
			t.Errorf("NextMinBid(%d,%d,%d) = %d, want %d", c.count, c.start, c.price, got, c.want)
		}
	}
}

func TestExtendedEnd(t *testing.T) {
	ends := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if got := ExtendedEnd(ends, ends.Add(-10*time.Minute)); !got.Equal(ends) {
		t.Fatalf("10分前の入札は延長しない: %v", got)
	}
	now := ends.Add(-30 * time.Second)
	if got := ExtendedEnd(ends, now); !got.Equal(now.Add(AuctionExtend)) {
		t.Fatalf("終了30秒前の入札は5分延長: %v", got)
	}
}

func TestAuctionFill(t *testing.T) {
	ends := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	a := Auction{StartPrice: 1000, EndsAt: ends, BidCount: 2}
	a.Fill(ends.Add(-time.Second), 1200)
	if a.Ended || a.MinNextBid != 1300 {
		t.Fatalf("before end: %+v", a)
	}
	a.Fill(ends, 1200)
	if !a.Ended {
		t.Fatal("終了時刻ちょうどで終わり")
	}
}

func TestNewItemInputSaleType(t *testing.T) {
	base := func() NewItemInput {
		return NewItemInput{CategoryID: "01JD0000000000000000000001", Title: "本", Price: 1000, Condition: CondGood,
			Images: []string{"https://img/a"}, Shipping: Shipping{Payer: PayerSeller, Method: ShipAnonymous, From: "東京都", Days: Ship1to2}}
	}
	own := func(string) bool { return true }
	in := base()
	if err := in.Validate(own); err != nil || in.SaleType != SaleFixed {
		t.Fatalf("空は定額: %v %q", err, in.SaleType)
	}
	in = base()
	in.SaleType, in.AuctionMinutes = SaleAuction, 1440
	if err := in.Validate(own); err != nil {
		t.Fatalf("auction 1日: %v", err)
	}
	in = base()
	in.SaleType, in.AuctionMinutes = SaleAuction, 7
	var ve *ValidationError
	if err := in.Validate(own); !errors.As(err, &ve) || ve.Field != "auctionMinutes" {
		t.Fatalf("期間が選択肢に無い: %v", err)
	}
	in = base()
	in.SaleType = "lottery"
	if err := in.Validate(own); !errors.As(err, &ve) || ve.Field != "saleType" {
		t.Fatalf("未知の売り方: %v", err)
	}
}

func TestMaskName(t *testing.T) {
	if MaskName("たくみ") != "た***" || MaskName("") != "***" {
		t.Fatal(MaskName("たくみ"), MaskName(""))
	}
}
