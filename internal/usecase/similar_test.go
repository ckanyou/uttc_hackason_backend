package usecase_test

import (
	"context"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestSimilarItems(t *testing.T) {
	svc, seller, buyer := setup(t)
	ctx := context.Background()
	bought := taggedItem(t, svc, seller, "線形代数入門", "線形代数", "教養")
	sameTags := taggedItem(t, svc, seller, "線形代数演習", "線型代数", "教養") // 言い換え（線型）も同じタグとして数える
	oneTag := taggedItem(t, svc, seller, "解析学", "教養")
	plain := taggedItem(t, svc, seller, "英語の本") // 同じカテゴリだけ
	own := taggedItem(t, svc, buyer, "自分の出品", "線形代数")

	_, got, err := svc.SimilarItems(ctx, buyer.ID, bought.ID)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, x := range got {
		order = append(order, x.ID)
		if x.ID == bought.ID || x.ID == own.ID {
			t.Fatal("元の商品と、見ている人の出品は出さない")
		}
	}
	if len(order) != 3 || order[0] != sameTags.ID || order[1] != oneTag.ID || order[2] != plain.ID {
		t.Fatalf("共有するタグの多い順・次に同じカテゴリ: %v", order)
	}
	if got[0].Reason != "tag" || got[2].Reason != "category" {
		t.Fatalf("理由: %+v", got)
	}
	if _, err := svc.Purchase(ctx, buyer, sameTags.ID, pin); err != nil {
		t.Fatal(err)
	}
	_, got, _ = svc.SimilarItems(ctx, "", bought.ID)
	for _, x := range got {
		if x.ID == sameTags.ID {
			t.Fatal("売れた商品は出さない")
		}
	}
	if _, _, err := svc.SimilarItems(ctx, "", domain.NewID()); err == nil {
		t.Fatal("無い商品は 404")
	}
}
