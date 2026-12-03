package usecase_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// clock はテスト用の時計。進めるとオークションの終了を再現できる。
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func auctionSetup(t *testing.T) (*usecase.Service, *clock, domain.User, domain.User, domain.User, domain.Item) {
	t.Helper()
	svc, seller, a := setup(t)
	c := &clock{t: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	svc.SetClock(c.now)
	b, err := svc.Register(context.Background(), "fb-b", domain.RegisterInput{Nickname: "ほかの人"})
	if err != nil {
		t.Fatal(err)
	}
	it, err := svc.CreateItem(context.Background(), seller, domain.NewItemInput{
		CategoryID: catID, Title: "腕時計", Price: 1000, Condition: domain.CondGood,
		Images: []string{"https://img.test/a.webp"}, SaleType: domain.SaleAuction, AuctionMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, c, seller, a, b, it
}

func bid(t *testing.T, svc *usecase.Service, u domain.User, id string, amount int) (domain.Item, error) {
	t.Helper()
	return svc.PlaceBid(context.Background(), u, id, domain.BidInput{Amount: amount})
}

func countType(t *testing.T, svc *usecase.Service, u domain.User, typ domain.NotificationType) int {
	t.Helper()
	ns, err := svc.Notifications(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, x := range ns {
		if x.Type == typ {
			n++
		}
	}
	return n
}

func TestAuctionBidRules(t *testing.T) {
	svc, c, seller, a, b, it := auctionSetup(t)
	var ve *domain.ValidationError
	if it.Auction == nil || it.Auction.MinNextBid != 1000 || it.SaleType != domain.SaleAuction {
		t.Fatalf("created: %+v", it)
	}
	if _, err := bid(t, svc, seller, it.ID, 1000); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("出品者は入札できない: %v", err)
	}
	if _, err := bid(t, svc, a, it.ID, 900); !errors.As(err, &ve) {
		t.Fatalf("開始価格より低い: %v", err)
	}
	got, err := bid(t, svc, a, it.ID, 1000)
	if err != nil || got.Price != 1000 || got.Auction.BidCount != 1 || got.Auction.TopBidderID != a.ID || got.Auction.MinNextBid != 1100 {
		t.Fatalf("first bid: %+v %v", got.Auction, err)
	}
	if _, err := bid(t, svc, a, it.ID, 1500); !errors.As(err, &ve) {
		t.Fatalf("最高額の人は重ねて入札できない: %v", err)
	}
	if _, err := bid(t, svc, b, it.ID, 1050); !errors.As(err, &ve) {
		t.Fatalf("上げ幅が足りない: %v", err)
	}
	if _, err := bid(t, svc, b, it.ID, 1100); err != nil {
		t.Fatal(err)
	}
	if countType(t, svc, a, domain.NotifyOutbid) != 1 || countType(t, svc, seller, domain.NotifyBid) != 2 {
		t.Fatal("上回られた人と出品者に知らせる")
	}
	// 入札が入ったら、出品者は直せないし取り下げられない
	if _, err := svc.UpdateItem(context.Background(), seller, it.ID, domain.NewItemInput{
		CategoryID: catID, Title: "腕時計", Price: 300, Condition: domain.CondGood, Images: []string{"https://img.test/a.webp"},
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("update after bids: %v", err)
	}
	if err := svc.HideItem(context.Background(), seller, it.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("hide after bids: %v", err)
	}
	// 終了前は落札者でも買えない
	if _, err := svc.Purchase(context.Background(), b, it.ID, pin); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("purchase before end: %v", err)
	}
	_ = c
}

func TestAuctionExtendsNearEnd(t *testing.T) {
	svc, c, _, a, b, it := auctionSetup(t)
	c.add(58 * time.Minute) // 残り2分
	got, err := bid(t, svc, a, it.ID, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if want := c.now().Add(domain.AuctionExtend); !got.Auction.EndsAt.Equal(want) {
		t.Fatalf("終了間際の入札で5分延長: %v want %v", got.Auction.EndsAt, want)
	}
	c.add(3 * time.Minute) // 元の終了時刻を過ぎたが、延長後はまだ
	if _, err := bid(t, svc, b, it.ID, 1100); err != nil {
		t.Fatalf("延長中は入札できる: %v", err)
	}
	c.add(10 * time.Minute)
	if _, err := bid(t, svc, a, it.ID, 1200); !errors.Is(err, domain.ErrAuctionEnded) {
		t.Fatalf("終わったら入札できない: %v", err)
	}
}

func TestAuctionCloseAndWinnerPurchase(t *testing.T) {
	svc, c, seller, a, b, it := auctionSetup(t)
	ctx := context.Background()
	if _, err := bid(t, svc, a, it.ID, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := bid(t, svc, b, it.ID, 1500); err != nil {
		t.Fatal(err)
	}
	c.add(2 * time.Hour)
	// 「販売中だけ」の一覧からは消える（もう誰も入札・購入できない）
	list, _ := svc.ListItems(ctx, usecase.ItemFilter{OnSale: true})
	for _, x := range list {
		if x.ID == it.ID {
			t.Fatal("終わったオークションは販売中の一覧に出さない")
		}
	}
	if n := svc.CloseEndedAuctions(ctx); n != 1 {
		t.Fatalf("closed %d", n)
	}
	if n := svc.CloseEndedAuctions(ctx); n != 0 {
		t.Fatal("2回目は何も締めない（知らせが二重にならない）")
	}
	if countType(t, svc, b, domain.NotifyAuctionWon) != 1 || countType(t, svc, seller, domain.NotifyAuctionSold) != 1 {
		t.Fatal("落札者と出品者に1回ずつ知らせる")
	}
	if _, err := svc.Purchase(ctx, a, it.ID, pin); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("落札者以外は買えない: %v", err)
	}
	stale := pin
	stale.ExpectedPrice = 1000
	if _, err := svc.Purchase(ctx, b, it.ID, stale); !errors.Is(err, domain.ErrPriceChanged) {
		t.Fatalf("見ていた価格と違えば止める: %v", err)
	}
	ok := pin
	ok.ExpectedPrice = 1500
	tx, err := svc.Purchase(ctx, b, it.ID, ok)
	if err != nil || tx.Price != 1500 {
		t.Fatalf("winner purchase: %+v %v", tx, err)
	}
}

func TestAuctionWithoutBidsCanBeRelisted(t *testing.T) {
	svc, c, seller, a, _, it := auctionSetup(t)
	ctx := context.Background()
	c.add(2 * time.Hour)
	if n := svc.CloseEndedAuctions(ctx); n != 1 || countType(t, svc, seller, domain.NotifyAuctionUnsold) != 1 {
		t.Fatalf("入札なしの終了を知らせる: %d", n)
	}
	got, err := svc.UpdateItem(ctx, seller, it.ID, domain.NewItemInput{CategoryID: catID, Title: "腕時計", Price: 800, Condition: domain.CondGood,
		Images: []string{"https://img.test/a.webp"}, SaleType: domain.SaleAuction, AuctionMinutes: 10})
	if err != nil || got.Auction.Ended || got.Auction.StartPrice != 800 {
		t.Fatalf("relist: %+v %v", got.Auction, err)
	}
	if _, err := bid(t, svc, a, it.ID, 800); err != nil {
		t.Fatalf("出し直した後は入札できる: %v", err)
	}
}

// TestConcurrentBids は同じ金額の入札が同時に来ても、通るのは1件だけであること。
func TestConcurrentBids(t *testing.T) {
	svc, _, _, _, _, it := auctionSetup(t)
	ctx := context.Background()
	var users []domain.User
	for i := range 30 {
		u, err := svc.Register(ctx, "fb-c"+string(rune('a'+i)), domain.RegisterInput{Nickname: "c"})
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, u)
	}
	var ok atomic.Int32
	var wg sync.WaitGroup
	for _, u := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.PlaceBid(ctx, u, it.ID, domain.BidInput{Amount: 1000}); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	got, _ := svc.GetItem(ctx, it.ID)
	if ok.Load() != 1 || got.Auction.BidCount != 1 {
		t.Fatalf("同じ金額は1件だけ: ok=%d count=%d", ok.Load(), got.Auction.BidCount)
	}
}

// TestPriceChangedBeforePurchase は、購入画面を開いた後に値上げされたら、その価格では買わせないこと。
func TestPriceChangedBeforePurchase(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)
	if _, err := svc.UpdateItem(ctx, seller, it.ID, domain.NewItemInput{CategoryID: catID, Title: it.Title, Price: 5000,
		Condition: domain.CondGood, Images: it.Images}); err != nil {
		t.Fatal(err)
	}
	in := pin
	in.ExpectedPrice = it.Price
	if _, err := svc.Purchase(ctx, buyer, it.ID, in); !errors.Is(err, domain.ErrPriceChanged) {
		t.Fatalf("値上げ後は止める: %v", err)
	}
	in.ExpectedPrice = 5000
	if _, err := svc.Purchase(ctx, buyer, it.ID, in); err != nil {
		t.Fatal(err)
	}
}

func TestBidsAreMasked(t *testing.T) {
	svc, _, _, a, b, it := auctionSetup(t)
	ctx := context.Background()
	_, _ = bid(t, svc, a, it.ID, 1000)
	_, _ = bid(t, svc, b, it.ID, 1200)
	bids, err := svc.Bids(ctx, a.ID, it.ID)
	if err != nil || len(bids) != 2 || bids[0].Amount != 1200 || bids[0].BidderLabel != "ほ***" || bids[0].Mine || !bids[1].Mine {
		t.Fatalf("bids: %+v %v", bids, err)
	}
}
