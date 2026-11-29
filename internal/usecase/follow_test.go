package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestFollowNotifiesNewItems(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	other, _ := svc.Register(ctx, "fb-other", domain.RegisterInput{Nickname: "第三者"})

	if _, err := svc.SetFollow(ctx, buyer, buyer.ID, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("self follow: %v", err)
	}
	if _, err := svc.SetFollow(ctx, buyer, domain.NewID(), true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	for range 2 { // 2回目は何もしない
		if on, err := svc.SetFollow(ctx, buyer, seller.ID, true); err != nil || !on {
			t.Fatalf("follow: %v %v", on, err)
		}
	}
	if f, _ := svc.IsFollowing(ctx, buyer, seller.ID); !f {
		t.Fatal("should be following")
	}
	p, _ := svc.Profile(ctx, seller.ID)
	if p.Followers != 1 || p.Following != 0 {
		t.Fatalf("counts: %+v", p)
	}

	it := newItem(t, svc, seller)
	ns, _ := svc.Notifications(ctx, buyer)
	if len(ns) != 1 || ns[0].Type != domain.NotifyNewItem || ns[0].ItemID != it.ID || ns[0].ActorNickname != seller.Nickname || ns[0].Price != it.Price {
		t.Fatalf("new item notice: %+v", ns)
	}
	if ns, _ := svc.Notifications(ctx, other); len(ns) != 0 {
		t.Fatalf("non-follower got: %+v", ns)
	}
	fs, _ := svc.Following(ctx, buyer)
	if len(fs) != 1 || fs[0].ID != seller.ID || fs[0].OnSale != 1 {
		t.Fatalf("following: %+v", fs)
	}

	// やめたら届かない
	if on, err := svc.SetFollow(ctx, buyer, seller.ID, false); err != nil || on {
		t.Fatalf("unfollow: %v %v", on, err)
	}
	newItem(t, svc, seller)
	if ns, _ := svc.Notifications(ctx, buyer); len(ns) != 1 {
		t.Fatalf("after unfollow: %d notices", len(ns))
	}
}

func TestBlockRemovesFollowBothWays(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	if _, err := svc.SetFollow(ctx, buyer, seller.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetFollow(ctx, seller, buyer.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetBlock(ctx, seller, buyer.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]domain.User{{buyer, seller}, {seller, buyer}} {
		if f, _ := svc.IsFollowing(ctx, pair[0], pair[1].ID); f {
			t.Fatalf("%s still follows %s", pair[0].Nickname, pair[1].Nickname)
		}
	}
	// ブロック中はフォローし直せない（どちらから見ても）
	if _, err := svc.SetFollow(ctx, buyer, seller.ID, true); !errors.Is(err, domain.ErrBlocked) {
		t.Fatalf("follow while blocked: %v", err)
	}
	newItem(t, svc, seller)
	if ns, _ := svc.Notifications(ctx, buyer); len(ns) != 0 {
		t.Fatalf("blocked user must not get new item notices: %+v", ns)
	}
}
