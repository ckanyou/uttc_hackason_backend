package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestLikeIsIdempotentAndNotifiesOnce(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)

	for range 3 { // 連打しても1つだけ
		st, err := svc.SetLike(ctx, buyer, it.ID, true)
		if err != nil || !st.Liked || st.LikeCount != 1 {
			t.Fatalf("like: %+v %v", st, err)
		}
	}
	got, _ := svc.GetItem(ctx, it.ID)
	if got.LikeCount != 1 {
		t.Fatalf("like_count = %d", got.LikeCount)
	}
	liked, _ := svc.LikedItems(ctx, buyer)
	if len(liked) != 1 || liked[0].ID != it.ID {
		t.Fatalf("liked items: %+v", liked)
	}
	ns, _ := svc.Notifications(ctx, seller)
	if len(ns) != 1 || ns[0].Type != domain.NotifyLike || ns[0].ActorNickname != buyer.Nickname || ns[0].ItemTitle != it.Title {
		t.Fatalf("notifications: %+v", ns)
	}

	for range 2 {
		st, err := svc.SetLike(ctx, buyer, it.ID, false)
		if err != nil || st.Liked || st.LikeCount != 0 {
			t.Fatalf("unlike: %+v %v", st, err)
		}
	}
	if st, _ := svc.LikeState(ctx, buyer, it.ID); st.Liked || st.LikeCount != 0 {
		t.Fatalf("state after unlike: %+v", st)
	}

	// 自分の出品へのいいねは自分に知らせない
	if _, err := svc.SetLike(ctx, seller, it.ID, true); err != nil {
		t.Fatal(err)
	}
	if ns, _ := svc.Notifications(ctx, seller); len(ns) != 1 {
		t.Fatalf("self like must not notify: %d", len(ns))
	}
}

func TestLikeHiddenItemIsNotFound(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)
	if err := svc.HideItem(ctx, seller, it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetLike(ctx, buyer, it.ID, true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	if _, err := svc.Comments(ctx, it.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestCommentsPermissions(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	other, _ := svc.Register(ctx, "fb-other", domain.RegisterInput{Nickname: "第三者"})
	it := newItem(t, svc, seller)

	c, err := svc.AddComment(ctx, buyer, it.ID, "  値下げできますか？ \r\n ")
	if err != nil || c.Body != "値下げできますか？" || c.Nickname != buyer.Nickname {
		t.Fatalf("add: %+v %v", c, err)
	}
	if _, err := svc.AddComment(ctx, buyer, it.ID, "   "); err == nil {
		t.Fatal("empty comment must be rejected")
	}
	long := make([]rune, domain.MaxCommentLen+1)
	for i := range long {
		long[i] = 'あ'
	}
	if _, err := svc.AddComment(ctx, buyer, it.ID, string(long)); err == nil {
		t.Fatal("too long comment must be rejected")
	}
	cs, _ := svc.Comments(ctx, it.ID)
	if len(cs) != 1 || cs[0].Nickname != buyer.Nickname {
		t.Fatalf("list: %+v", cs)
	}
	if ns, _ := svc.Notifications(ctx, seller); len(ns) != 1 || ns[0].Type != domain.NotifyComment {
		t.Fatalf("seller must be notified: %+v", ns)
	}

	// 第三者は消せない（存在も隠す）。本人と出品者は消せる
	if err := svc.DeleteComment(ctx, other, c.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other user: %v", err)
	}
	if err := svc.DeleteComment(ctx, seller, c.ID); err != nil {
		t.Fatalf("seller delete: %v", err)
	}
	c2, _ := svc.AddComment(ctx, buyer, it.ID, "もう一度")
	if err := svc.DeleteComment(ctx, buyer, c2.ID); err != nil {
		t.Fatalf("author delete: %v", err)
	}

	// 売り切れ・取引中の商品には書けない
	if _, err := svc.Purchase(ctx, buyer, it.ID, pin); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddComment(ctx, other, it.ID, "まだありますか"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("want conflict on trading item, got %v", err)
	}
}

func TestPurchaseAndReviewNotifyAndBadges(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)
	tx, err := svc.Purchase(ctx, buyer, it.ID, pin)
	if err != nil {
		t.Fatal(err)
	}
	ns, _ := svc.Notifications(ctx, seller)
	if len(ns) != 1 || ns[0].Type != domain.NotifyPurchase || ns[0].TransactionID != tx.ID {
		t.Fatalf("purchase notification: %+v", ns)
	}
	if _, err := svc.Act(ctx, seller, tx.ID, domain.ActHandover); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Comment(ctx, buyer, tx.ID, domain.CommentInput{Comment: "ありがとうございました"}); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.Badges(ctx, seller)
	if b.Notifications != 2 {
		t.Fatalf("badge = %d, want 2 (purchase + comment)", b.Notifications)
	}
	if err := svc.MarkNotificationsRead(ctx, seller); err != nil {
		t.Fatal(err)
	}
	if b, _ := svc.Badges(ctx, seller); b.Notifications != 0 {
		t.Fatalf("after read: %d", b.Notifications)
	}
	ns, _ = svc.Notifications(ctx, seller)
	if len(ns) != 2 || ns[0].Type != domain.NotifyReview || !ns[0].Read {
		t.Fatalf("newest first and read: %+v", ns)
	}
	// 購入者には「発送されました」だけが届く（購入とコメントは自分の操作）
	if ns, _ := svc.Notifications(ctx, buyer); len(ns) != 1 || ns[0].Type != domain.NotifyShipped {
		t.Fatalf("buyer: %+v", ns)
	}
}

func TestCancelNotifiesTheOtherParty(t *testing.T) {
	for _, who := range []string{"buyer", "seller"} {
		svc, seller, buyer := setup(t)
		ctx := context.Background()
		it := newItem(t, svc, seller)
		tx, _ := svc.Purchase(ctx, buyer, it.ID, pin)
		actor, other := buyer, seller
		if who == "seller" {
			actor, other = seller, buyer
		}
		before, _ := svc.Notifications(ctx, other)
		if _, err := svc.Act(ctx, actor, tx.ID, domain.ActCancel); err != nil {
			t.Fatal(err)
		}
		ns, _ := svc.Notifications(ctx, other)
		if len(ns) != len(before)+1 || ns[0].Type != domain.NotifyCancel || ns[0].ItemTitle != it.Title || ns[0].ActorID != actor.ID {
			t.Fatalf("%s cancels: %+v", who, ns)
		}
	}
}

func TestPriceDropNotifiesLikers(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	other, _ := svc.Register(ctx, "fb-other", domain.RegisterInput{Nickname: "第三者"})
	blocked, _ := svc.Register(ctx, "fb-blocked", domain.RegisterInput{Nickname: "ブロック"})
	it := newItem(t, svc, seller)
	for _, u := range []domain.User{buyer, blocked} {
		if _, err := svc.SetLike(ctx, u, it.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.SetBlock(ctx, seller, blocked.ID, true); err != nil {
		t.Fatal(err)
	}
	edit := func(price int) {
		t.Helper()
		if _, err := svc.UpdateItem(ctx, seller, it.ID, domain.NewItemInput{CategoryID: catID, Title: it.Title, Price: price,
			Condition: domain.CondGood, Images: []string{"https://img.test/a.webp"}}); err != nil {
			t.Fatal(err)
		}
	}
	edit(1500) // 値上げでは知らせない
	edit(900)
	ns, _ := svc.Notifications(ctx, buyer)
	if len(ns) != 1 || ns[0].Type != domain.NotifyPriceDrop || ns[0].Price != 900 || ns[0].PrevPrice != 1500 || ns[0].ItemID != it.ID {
		t.Fatalf("buyer: %+v", ns)
	}
	if ns, _ := svc.Notifications(ctx, other); len(ns) != 0 {
		t.Fatalf("not liked: %+v", ns)
	}
	if ns, _ := svc.Notifications(ctx, blocked); len(ns) != 0 {
		t.Fatalf("blocked must not be notified: %+v", ns)
	}
}
