package usecase_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

func taggedItem(t *testing.T, svc *usecase.Service, seller domain.User, title string, tags ...string) domain.Item {
	t.Helper()
	it, err := svc.CreateItem(context.Background(), seller, domain.NewItemInput{
		CategoryID: catID, Title: title, Price: 1200, Condition: domain.CondGood,
		Images: []string{"https://img.test/a.webp"}, Tags: tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func ids(items []domain.ItemSummary) []string {
	out := []string{}
	for _, x := range items {
		out = append(out, x.ID)
	}
	return out
}

func TestTagSearchAbsorbsVariants(t *testing.T) {
	svc, seller, _ := setup(t)
	ctx := context.Background()
	phone := taggedItem(t, svc, seller, "スマートフォン 64GB", "ｉＰｈｏｎｅ", "#ジャンク")
	book := taggedItem(t, svc, seller, "数学の本", "線形代数")
	if !slices.Equal(phone.Tags, []string{"ｉＰｈｏｎｅ", "ジャンク"}) {
		t.Fatalf("表示は書いたまま（# だけ除く）: %v", phone.Tags)
	}
	for _, q := range []string{"iphone", "IPHONE", "アイフォン", "あいふぉん", "ｱｲﾌｫﾝ", "じゃんく", "ｼﾞｬﾝｸ"} {
		got, _ := svc.ListItems(ctx, usecase.ItemFilter{Query: q})
		if !slices.Equal(ids(got), []string{phone.ID}) {
			t.Errorf("q=%q → %v", q, ids(got))
		}
	}
	got, _ := svc.ListItems(ctx, usecase.ItemFilter{Query: "線形"}) // 前方一致
	if !slices.Equal(ids(got), []string{book.ID}) {
		t.Errorf("前方一致: %v", ids(got))
	}
	got, _ = svc.ListItems(ctx, usecase.ItemFilter{Tag: "アイホン"})
	if !slices.Equal(ids(got), []string{phone.ID}) {
		t.Errorf("tag 絞り込み: %v", ids(got))
	}
	got, _ = svc.ListItems(ctx, usecase.ItemFilter{Query: "iphone 数学"})
	if len(got) != 0 {
		t.Errorf("語どうしは AND: %v", ids(got))
	}
}

func TestSellerOwnTagGetsAIAliases(t *testing.T) {
	svc, seller, _ := setup(t)
	ctx := context.Background()
	var calls atomic.Int32
	svc.SetTagAliasAI(func(_ context.Context, labels []string) (map[string][]string, error) {
		calls.Add(1)
		out := map[string][]string{}
		for _, l := range labels {
			if l == "ぴかちゅう" {
				out[l] = []string{"ピカチュウ", "Pikachu"}
			} else {
				out[l] = nil
			}
		}
		return out, nil
	})
	it := taggedItem(t, svc, seller, "ぬいぐるみ", "ぴかちゅう", "iPhone")
	if calls.Load() != 1 {
		t.Fatalf("辞書に無いタグだけ、まとめて1回尋ねる: %d", calls.Load())
	}
	got, _ := svc.ListItems(ctx, usecase.ItemFilter{Query: "pikachu"})
	if !slices.Equal(ids(got), []string{it.ID}) {
		t.Fatalf("AI の言い換えで見つかる: %v", ids(got))
	}
	taggedItem(t, svc, seller, "ぬいぐるみ2", "ピカチュウ")
	if calls.Load() != 1 {
		t.Fatal("一度覚えたタグは（表記が違っても）もう尋ねない")
	}
	// 編集でタグを省略すると今のまま、空にすると消える
	in := domain.NewItemInput{CategoryID: catID, Title: "ぬいぐるみ", Price: 1200, Condition: domain.CondGood, Images: []string{"https://img.test/a.webp"}}
	up, err := svc.UpdateItem(ctx, seller, it.ID, in)
	if err != nil || len(up.Tags) != 2 {
		t.Fatalf("keep: %v %v", up.Tags, err)
	}
	in.Tags = []string{}
	if _, err := svc.UpdateItem(ctx, seller, it.ID, in); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.GetItem(ctx, it.ID); len(got.Tags) != 0 {
		t.Fatalf("clear: %v", got.Tags)
	}
}

func TestAliasAIFailureStillSaves(t *testing.T) {
	svc, seller, _ := setup(t)
	svc.SetTagAliasAI(func(ctx context.Context, _ []string) (map[string][]string, error) {
		<-ctx.Done() // 時間切れまで返さない
		return nil, ctx.Err()
	})
	start := time.Now()
	it := taggedItem(t, svc, seller, "本", "めずらしいタグ")
	if len(it.Tags) != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("AI が遅くても上限で切り上げて保存する: %v %v", it.Tags, time.Since(start))
	}
}

func TestPopularTagsAndValidation(t *testing.T) {
	svc, seller, _ := setup(t)
	ctx := context.Background()
	taggedItem(t, svc, seller, "a", "iPhone")
	taggedItem(t, svc, seller, "b", "iPhone", "教科書")
	taggedItem(t, svc, seller, "c", "IPHONE")
	tags, _ := svc.PopularTags(ctx, "")
	if len(tags) != 2 || tags[0].Count != 3 {
		t.Fatalf("表記違いは同じタグとして数える: %+v", tags)
	}
	tags, _ = svc.PopularTags(ctx, "ｉｐ")
	if len(tags) != 1 {
		t.Fatalf("入力補完: %+v", tags)
	}
	_, err := svc.CreateItem(ctx, seller, domain.NewItemInput{CategoryID: catID, Title: "x", Price: 1000, Condition: domain.CondGood,
		Images: []string{"https://img.test/a.webp"}, Tags: []string{"<b>"}})
	var ve *domain.ValidationError
	if !errors.As(err, &ve) || ve.Field != "tags" {
		t.Fatalf("不正なタグ: %v", err)
	}
}
