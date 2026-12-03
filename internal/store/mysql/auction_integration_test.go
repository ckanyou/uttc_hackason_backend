//go:build integration

package mysql_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	store "github.com/ckanyou/uttc_hackason_backend/internal/store/mysql"
)

func auctionItem(t *testing.T, s *store.Store, seller domain.User, ends time.Time) domain.Item {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	it := domain.Item{ID: domain.NewID(), SellerID: seller.ID, CategoryID: catID, Title: "腕時計",
		Price: 1000, Condition: domain.CondGood, Status: domain.ItemOnSale, Images: []string{"https://img.test/a.webp"},
		Shipping: domain.Shipping{Payer: domain.PayerSeller, Method: domain.ShipAnonymous, From: "東京都", Days: domain.Ship1to2},
		SaleType: domain.SaleAuction, Auction: &domain.Auction{StartPrice: 1000, EndsAt: ends.UTC().Truncate(time.Microsecond)},
		CreatedAt: now, UpdatedAt: now}
	if err := s.CreateItem(context.Background(), it); err != nil {
		t.Fatal(err)
	}
	return it
}

// 同じ金額の入札が50件同時に来ても通るのは1件。次の最低額未満の残りは弾かれる。
func TestConcurrentBidsMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	it := auctionItem(t, s, user(t, s), time.Now().Add(time.Hour))
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		b := user(t, s)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.PlaceBid(ctx, domain.Bid{ID: domain.NewID(), ItemID: it.ID, BidderID: b.ID, Amount: 1000, At: time.Now().UTC()}, time.Now().UTC())
			var ve *domain.ValidationError
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, domain.ErrConflict), errors.As(err, &ve):
			default:
				t.Errorf("unexpected: %v", err)
			}
		}()
	}
	wg.Wait()
	got, err := s.GetItem(ctx, it.ID)
	if err != nil || ok.Load() != 1 || got.Auction.BidCount != 1 || got.Price != 1000 {
		t.Fatalf("ok=%d item=%+v %v", ok.Load(), got.Auction, err)
	}
	bids, _ := s.ListBids(ctx, it.ID, 10)
	if len(bids) != 1 {
		t.Fatalf("bids %d", len(bids))
	}
}

// 入札と出品者の編集が同時に来ても、入札済みの商品が書き換わることはない。
func TestBidVersusEditMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	for range 10 {
		seller := user(t, s)
		it := auctionItem(t, s, seller, time.Now().Add(time.Hour))
		bidder := user(t, s)
		var bidErr, editErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, bidErr = s.PlaceBid(ctx, domain.Bid{ID: domain.NewID(), ItemID: it.ID, BidderID: bidder.ID, Amount: 1000, At: time.Now().UTC()}, time.Now().UTC())
		}()
		go func() {
			defer wg.Done()
			ed := it
			ed.Price, ed.Auction = 9000, &domain.Auction{StartPrice: 9000, EndsAt: it.Auction.EndsAt}
			ed.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
			editErr = s.UpdateItem(ctx, ed)
		}()
		wg.Wait()
		got, _ := s.GetItem(ctx, it.ID)
		if bidErr == nil && (got.Price != 1000 || editErr == nil) {
			t.Fatalf("入札が通ったのに編集も通った: price=%d edit=%v", got.Price, editErr)
		}
	}
}

// 締め処理を同時に何本走らせても、1つの商品は1回だけ締まる（知らせが二重にならない）。
func TestCloseAuctionsOnceMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller := user(t, s)
	it := auctionItem(t, s, seller, time.Now().Add(time.Minute))
	b := user(t, s)
	if _, err := s.PlaceBid(ctx, domain.Bid{ID: domain.NewID(), ItemID: it.ID, BidderID: b.ID, Amount: 1000, At: time.Now().UTC()}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour).UTC()
	var seen atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cs, err := s.CloseEndedAuctions(ctx, later, 100)
			if err != nil {
				t.Error(err)
			}
			for _, c := range cs {
				if c.ItemID == it.ID {
					seen.Add(1)
					if c.WinnerID != b.ID || c.Price != 1000 {
						t.Errorf("closed %+v", c)
					}
				}
			}
		}()
	}
	wg.Wait()
	if seen.Load() != 1 {
		t.Fatalf("closed %d times", seen.Load())
	}
	// 落札者以外は買えない・落札者は買える
	tx := func(u domain.User) error {
		at := later.Truncate(time.Microsecond) // 終了後の時刻として購入する
		_, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: u.ID, Status: domain.TxPaid, CreatedAt: at, UpdatedAt: at, ExpectedPrice: 1000})
		return err
	}
	if err := tx(user(t, s)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-winner: %v", err)
	}
	if err := tx(b); err != nil {
		t.Fatalf("winner: %v", err)
	}
}
