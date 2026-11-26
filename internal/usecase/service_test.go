package usecase_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

var catID = domain.NewID()

func setup(t *testing.T) (*usecase.Service, domain.User, domain.User) {
	t.Helper()
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	own := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	svc := usecase.NewService(st, own)
	ctx := context.Background()
	seller, err := svc.Register(ctx, "fb-seller", domain.RegisterInput{Nickname: "売る人", Campus: "komaba"})
	if err != nil {
		t.Fatal(err)
	}
	buyer, err := svc.Register(ctx, "fb-buyer", domain.RegisterInput{Nickname: "買う人"})
	if err != nil {
		t.Fatal(err)
	}
	return svc, seller, buyer
}

func newItem(t *testing.T, svc *usecase.Service, seller domain.User) domain.Item {
	t.Helper()
	it, err := svc.CreateItem(context.Background(), seller, domain.NewItemInput{
		CategoryID: catID, Title: "線形代数入門", Price: 1200, Condition: domain.CondGood,
		Images: []string{"https://img.test/a.webp"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestRegisterIsIdempotent(t *testing.T) {
	svc, seller, _ := setup(t)
	again, err := svc.Register(context.Background(), "fb-seller", domain.RegisterInput{Nickname: "別名"})
	if err != nil || again.ID != seller.ID {
		t.Fatalf("second register must return the same user: %v", err)
	}
}

func TestCreateItemRejectsForeignImage(t *testing.T) {
	svc, seller, _ := setup(t)
	_, err := svc.CreateItem(context.Background(), seller, domain.NewItemInput{
		CategoryID: catID, Title: "x", Price: 1000, Condition: domain.CondGood,
		Images: []string{"https://evil.example/a.png"},
	})
	var ve *domain.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want validation error, got %v", err)
	}
}

func TestCannotBuyOwnItem(t *testing.T) {
	svc, seller, _ := setup(t)
	it := newItem(t, svc, seller)
	if _, err := svc.Purchase(context.Background(), seller, it.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("want forbidden, got %v", err)
	}
}

func TestCannotBuySoldItem(t *testing.T) {
	svc, seller, buyer := setup(t)
	it := newItem(t, svc, seller)
	if _, err := svc.Purchase(context.Background(), buyer, it.ID); err != nil {
		t.Fatal(err)
	}
	other, _ := svc.Register(context.Background(), "fb-other", domain.RegisterInput{Nickname: "3人目"})
	if _, err := svc.Purchase(context.Background(), other, it.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
}

// 同じ商品に20人が同時に購入しても成功は1件だけ。
func TestConcurrentPurchase(t *testing.T) {
	svc, seller, _ := setup(t)
	it := newItem(t, svc, seller)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		u, err := svc.Register(context.Background(), "fb-"+string(rune('a'+i)), domain.RegisterInput{Nickname: "u"})
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Purchase(context.Background(), u, it.ID); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatalf("%d purchases succeeded", ok.Load())
	}
}

func TestTransactionFlowAndPrivacy(t *testing.T) {
	ctx := context.Background()
	svc, seller, buyer := setup(t)
	it := newItem(t, svc, seller)
	tx, err := svc.Purchase(ctx, buyer, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	stranger, _ := svc.Register(ctx, "fb-stranger", domain.RegisterInput{Nickname: "他人"})
	if _, err := svc.Transaction(ctx, stranger, tx.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("stranger must not see the transaction")
	}
	if _, err := svc.Act(ctx, stranger, tx.ID, domain.ActCancel); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("stranger must not act on the transaction")
	}
	// 購入者は受け渡し完了を押せない
	if _, err := svc.Act(ctx, buyer, tx.ID, domain.ActHandover); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("buyer cannot hand over")
	}
	steps := []struct {
		u    domain.User
		a    domain.TxAction
		want domain.TxStatus
	}{
		{seller, domain.ActHandover, domain.TxHandedOver},
		{buyer, domain.ActReview, domain.TxBuyerReviewed},
		{seller, domain.ActReview, domain.TxCompleted},
	}
	for _, s := range steps {
		got, err := svc.Act(ctx, s.u, tx.ID, s.a)
		if err != nil || got.Status != s.want {
			t.Fatalf("%s: got %v %v", s.a, got.Status, err)
		}
	}
	item, _ := svc.GetItem(ctx, it.ID)
	if item.Status != domain.ItemSold {
		t.Fatalf("item should be sold, got %s", item.Status)
	}
}

func TestCancelReopensItem(t *testing.T) {
	ctx := context.Background()
	svc, seller, buyer := setup(t)
	it := newItem(t, svc, seller)
	tx, _ := svc.Purchase(ctx, buyer, it.ID)
	if _, err := svc.Act(ctx, buyer, tx.ID, domain.ActCancel); err != nil {
		t.Fatal(err)
	}
	other, _ := svc.Register(ctx, "fb-next", domain.RegisterInput{Nickname: "次の人"})
	if _, err := svc.Purchase(ctx, other, it.ID); err != nil {
		t.Fatalf("item should be purchasable again: %v", err)
	}
}

func TestListItemsPagination(t *testing.T) {
	ctx := context.Background()
	svc, seller, _ := setup(t)
	for i := 0; i < 5; i++ {
		newItem(t, svc, seller)
	}
	first, _ := svc.ListItems(ctx, usecase.ItemFilter{Limit: 2})
	if len(first) != 2 {
		t.Fatalf("got %d", len(first))
	}
	last := first[len(first)-1]
	next, _ := svc.ListItems(ctx, usecase.ItemFilter{Limit: 2, Cursor: &usecase.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}})
	if len(next) != 2 || next[0].ID == first[0].ID || next[0].ID == first[1].ID {
		t.Fatal("cursor pagination returned overlapping items")
	}
}
