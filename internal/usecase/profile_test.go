package usecase_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestUpdateProfileValidatesAndRefreshesCache(t *testing.T) {
	svc, seller, _ := setup(t)
	ctx := context.Background()
	bad := []domain.ProfileInput{
		{Nickname: ""},
		{Nickname: strings.Repeat("あ", 21)},
		{Nickname: "ok", Bio: strings.Repeat("あ", domain.MaxBioLen+1)},
		{Nickname: "ok", Bio: "a\x00b"},
		{Nickname: "ok", AvatarURL: "https://evil.example/a.png"},
	}
	for _, in := range bad {
		var ve *domain.ValidationError
		if _, err := svc.UpdateProfile(ctx, seller, in); !errors.As(err, &ve) {
			t.Fatalf("%+v: want validation error, got %v", in, err)
		}
	}
	u, err := svc.UpdateProfile(ctx, seller, domain.ProfileInput{Nickname: " 新しい名前 ", Bio: "数学科です\r\nよろしく", AvatarURL: "https://img.test/me.webp"})
	if err != nil || u.Nickname != "新しい名前" || u.Bio != "数学科です\nよろしく" {
		t.Fatalf("update: %+v %v", u, err)
	}
	// ログイン中のユーザーのキャッシュも新しくなっている（コメントやお知らせに新しい名前が出る）
	cur, _ := svc.CurrentUser(ctx, "fb-seller")
	if cur.Nickname != "新しい名前" || cur.AvatarURL != "https://img.test/me.webp" {
		t.Fatalf("cache: %+v", cur)
	}
	if p, _ := svc.Profile(ctx, seller.ID); p.Nickname != "新しい名前" {
		t.Fatalf("profile: %+v", p)
	}
}

func TestProfileStatsAndReviews(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	it := newItem(t, svc, seller)
	newItem(t, svc, seller)
	tx, _ := svc.Purchase(ctx, buyer, it.ID, pin)
	steps := []struct {
		u  domain.User
		a  domain.TxAction
		in *domain.ReviewInput
	}{
		{seller, domain.ActHandover, nil},
		{buyer, domain.ActReview, &domain.ReviewInput{Rating: domain.RatingGood, Comment: "丁寧でした"}},
		{seller, domain.ActReview, &domain.ReviewInput{Rating: domain.RatingNormal}},
	}
	for _, s := range steps {
		if _, err := svc.Act(ctx, s.u, tx.ID, s.a, s.in); err != nil {
			t.Fatal(err)
		}
	}
	p, err := svc.Profile(ctx, seller.ID)
	if err != nil || p.Ratings != (domain.Ratings{Good: 1}) || p.Sold != 1 || p.OnSale != 1 {
		t.Fatalf("seller profile: %+v %v", p, err)
	}
	rs, _ := svc.ReceivedReviews(ctx, seller.ID)
	if len(rs) != 1 || rs[0].ReviewerNickname != buyer.Nickname || rs[0].As != domain.RoleSeller || rs[0].ItemTitle != it.Title || rs[0].Comment != "丁寧でした" {
		t.Fatalf("reviews: %+v", rs)
	}
	if p, _ := svc.Profile(ctx, buyer.ID); p.Ratings != (domain.Ratings{Normal: 1}) || p.Sold != 0 {
		t.Fatalf("buyer profile: %+v", p)
	}
	items, _ := svc.UserItems(ctx, seller.ID)
	if len(items) != 2 {
		t.Fatalf("user items: %d", len(items))
	}
	if _, err := svc.Profile(ctx, "../etc"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
}
