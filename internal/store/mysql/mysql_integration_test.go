//go:build integration

// 実際の MySQL に対するテスト。CI では MySQL コンテナを起動して実行する。
// ローカル: docker compose up -d db && TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3306)/uttc?parseTime=true&loc=UTC' go test -tags integration ./internal/store/mysql/
package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	store "github.com/ckanyou/uttc_hackason_backend/internal/store/mysql"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

const catID = "01JD0000000000000000000001" // マイグレーションで投入済み

func open(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	store.ConfigurePool(db)
	t.Cleanup(func() { db.Close() })
	return store.New(db)
}

func user(t *testing.T, s *store.Store) domain.User {
	t.Helper()
	u := domain.User{ID: domain.NewID(), FirebaseUID: domain.NewID(), Nickname: "test", CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
	if err := s.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func item(t *testing.T, s *store.Store, seller domain.User) domain.Item {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	it := domain.Item{ID: domain.NewID(), SellerID: seller.ID, CategoryID: catID, Title: "線形代数の教科書",
		Description: "テスト", Price: 1000, Condition: domain.CondGood, Status: domain.ItemOnSale,
		Images: []string{"https://img.test/a.webp", "https://img.test/b.webp"}, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateItem(context.Background(), it); err != nil {
		t.Fatal(err)
	}
	return it
}

func TestDuplicateFirebaseUID(t *testing.T) {
	s := open(t)
	u := user(t, s)
	dup := u
	dup.ID = domain.NewID()
	if err := s.CreateUser(context.Background(), dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
}

func TestItemRoundTrip(t *testing.T) {
	s := open(t)
	it := item(t, s, user(t, s))
	got, err := s.GetItem(context.Background(), it.ID)
	if err != nil || got.Title != it.Title || len(got.Images) != 2 || !got.CreatedAt.Equal(it.CreatedAt) {
		t.Fatalf("got %+v %v", got, err)
	}
}

// 50人が同時に同じ商品を買っても、成功は1件だけ（FOR UPDATE と UNIQUE 制約）。
func TestConcurrentPurchase(t *testing.T) {
	s := open(t)
	it := item(t, s, user(t, s))
	buyers := make([]domain.User, 50)
	for i := range buyers {
		buyers[i] = user(t, s)
	}
	var ok, conflict atomic.Int32
	var wg sync.WaitGroup
	for _, b := range buyers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := time.Now().UTC().Truncate(time.Microsecond)
			_, err := s.Purchase(context.Background(), domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: b.ID,
				Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now})
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, domain.ErrConflict):
				conflict.Add(1)
			default:
				t.Errorf("unexpected: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || conflict.Load() != 49 {
		t.Fatalf("ok=%d conflict=%d", ok.Load(), conflict.Load())
	}
}

func TestCancelThenRebuy(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	it := item(t, s, user(t, s))
	now := time.Now().UTC().Truncate(time.Microsecond)
	tx, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: user(t, s).ID, Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxCanceled, domain.ItemOnSale); err != nil {
		t.Fatal(err)
	}
	// 古い状態からの更新は拒否される（楽観的ロック）
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxHandedOver, domain.ItemTrading); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale update must conflict, got %v", err)
	}
	if _, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: user(t, s).ID, Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("rebuy after cancel: %v", err)
	}
}

func TestListItemsCursorAndSearch(t *testing.T) {
	s := open(t)
	seller := user(t, s)
	for i := 0; i < 5; i++ {
		item(t, s, seller)
		time.Sleep(2 * time.Millisecond)
	}
	ctx := context.Background()
	first, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3})
	if err != nil || len(first) != 3 {
		t.Fatalf("%v %d", err, len(first))
	}
	if first[0].Thumbnail != "https://img.test/a.webp" {
		t.Fatalf("thumbnail = %q", first[0].Thumbnail)
	}
	last := first[2]
	next, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3, Cursor: &usecase.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}})
	if err != nil || len(next) == 0 {
		t.Fatalf("%v %d", err, len(next))
	}
	for _, n := range next {
		for _, f := range first {
			if n.ID == f.ID {
				t.Fatal("pages overlap")
			}
		}
	}
	// SQL として解釈されうる文字列でも普通の検索語として扱われる
	if _, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3, Query: "'; DROP TABLE items; --"}); err != nil {
		t.Fatalf("search with quotes: %v", err)
	}
	if got, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3, Query: "線形代数"}); err != nil || len(got) == 0 {
		t.Fatalf("ngram search: %v %d", err, len(got))
	}
}
