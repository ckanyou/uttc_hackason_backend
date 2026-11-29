package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestReportHidesItemAfterThreeReporters(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)
	in := func() domain.ReportInput {
		return domain.ReportInput{TargetType: domain.ReportItem, TargetID: it.ID, Reason: domain.ReasonCounterfeit}
	}

	if err := svc.Report(ctx, seller, in()); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("own item: %v", err)
	}
	bad := in()
	bad.Reason = domain.ReasonOther // 「その他」は内容が必要
	if err := svc.Report(ctx, buyer, bad); err == nil {
		t.Fatal("other without detail must be rejected")
	}
	if err := svc.Report(ctx, buyer, in()); err != nil {
		t.Fatal(err)
	}
	if err := svc.Report(ctx, buyer, in()); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same person twice: %v", err)
	}
	// 2人目までは出品中のまま
	u2, _ := svc.Register(ctx, "fb-r2", domain.RegisterInput{Nickname: "通報2"})
	if err := svc.Report(ctx, u2, in()); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.GetItem(ctx, it.ID); err != nil || got.Status != domain.ItemOnSale {
		t.Fatalf("2 reporters must not hide: %+v %v", got.Status, err)
	}
	// 3人目で非公開になり、出品者に（通報した人の名前なしで）知らせる
	u3, _ := svc.Register(ctx, "fb-r3", domain.RegisterInput{Nickname: "通報3"})
	if err := svc.Report(ctx, u3, in()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetItem(ctx, it.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("3 reporters must hide: %v", err)
	}
	ns, _ := svc.Notifications(ctx, seller)
	if len(ns) == 0 || ns[0].Type != domain.NotifyHidden || ns[0].ActorNickname != "" || ns[0].ActorID != "" {
		t.Fatalf("hidden notification: %+v", ns)
	}
}

func TestReportUser(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	in := domain.ReportInput{TargetType: domain.ReportUser, TargetID: seller.ID, Reason: domain.ReasonFraud, Detail: "外部の決済に誘導された"}
	if err := svc.Report(ctx, buyer, in); err != nil {
		t.Fatal(err)
	}
	in.TargetID = buyer.ID
	if err := svc.Report(ctx, buyer, in); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("self: %v", err)
	}
	in.TargetID = domain.NewID()
	if err := svc.Report(ctx, buyer, in); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestBlockStopsCommentsMessagesAndPurchase(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)
	conv, err := svc.StartConversation(ctx, buyer, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetBlock(ctx, seller, seller.ID, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("self block: %v", err)
	}
	if on, err := svc.SetBlock(ctx, seller, buyer.ID, true); err != nil || !on {
		t.Fatalf("block: %v %v", on, err)
	}
	if b, _ := svc.IsBlocking(ctx, seller, buyer.ID); !b {
		t.Fatal("seller should be blocking")
	}
	if b, _ := svc.IsBlocking(ctx, buyer, seller.ID); b {
		t.Fatal("buyer is not blocking")
	}
	// ブロックされた側も、した側も、相手に向けた操作はできない
	for name, f := range map[string]func() error{
		"comment":      func() error { _, err := svc.AddComment(ctx, buyer, it.ID, "質問です"); return err },
		"start dm":     func() error { _, err := svc.StartConversation(ctx, buyer, it.ID); return err },
		"buyer sends":  func() error { _, err := svc.SendMessage(ctx, buyer, conv.ID, "こんにちは"); return err },
		"seller sends": func() error { _, err := svc.SendMessage(ctx, seller, conv.ID, "こんにちは"); return err },
		"purchase":     func() error { _, err := svc.Purchase(ctx, buyer, it.ID, pin); return err },
	} {
		if err := f(); !errors.Is(err, domain.ErrBlocked) {
			t.Fatalf("%s: want blocked, got %v", name, err)
		}
	}
	bs, _ := svc.Blocks(ctx, seller)
	if len(bs) != 1 || bs[0].ID != buyer.ID || bs[0].Nickname != buyer.Nickname {
		t.Fatalf("blocks: %+v", bs)
	}
	// 解除すれば元どおり
	if on, err := svc.SetBlock(ctx, seller, buyer.ID, false); err != nil || on {
		t.Fatalf("unblock: %v %v", on, err)
	}
	if _, err := svc.AddComment(ctx, buyer, it.ID, "質問です"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Purchase(ctx, buyer, it.ID, pin); err != nil {
		t.Fatal(err)
	}
}
