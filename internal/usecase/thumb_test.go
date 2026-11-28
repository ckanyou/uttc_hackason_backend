package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

func TestThumbnailIsUsedInListsOnly(t *testing.T) {
	svc, seller, _ := setup(t)
	ctx := context.Background()
	in := domain.NewItemInput{CategoryID: catID, Title: "線形代数", Price: 1000, Condition: domain.CondGood,
		Images: []string{"https://img.test/full.webp", "https://img.test/2.webp"}, Thumbnail: "https://img.test/thumb.webp"}
	it, err := svc.CreateItem(ctx, seller, in)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := svc.GetItem(ctx, it.ID)
	if len(got.Images) != 2 || got.Images[0] != "https://img.test/full.webp" || got.Thumbnail != "https://img.test/thumb.webp" {
		t.Fatalf("detail keeps full images: %+v", got)
	}
	list, _ := svc.ListItems(ctx, usecase.ItemFilter{Limit: 10})
	if list[0].Thumbnail != "https://img.test/thumb.webp" {
		t.Fatalf("list uses thumbnail: %+v", list[0])
	}
	// 小さい画像が無い（以前の出品）なら1枚目
	in.Thumbnail = ""
	if _, err := svc.UpdateItem(ctx, seller, it.ID, in); err != nil {
		t.Fatal(err)
	}
	if list, _ := svc.ListItems(ctx, usecase.ItemFilter{Limit: 10}); list[0].Thumbnail != "https://img.test/full.webp" {
		t.Fatalf("fallback: %+v", list[0])
	}
	// 外部の URL は受け付けない
	in.Thumbnail = "https://evil.example/x.webp"
	var ve *domain.ValidationError
	if _, err := svc.CreateItem(ctx, seller, in); !errors.As(err, &ve) || ve.Field != "thumbnail" {
		t.Fatalf("foreign thumbnail: %v", err)
	}
}
