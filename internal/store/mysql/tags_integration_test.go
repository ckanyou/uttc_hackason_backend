//go:build integration

package mysql_test

import (
	"context"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

func TestTagsMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller := user(t, s)
	it := item(t, s, seller)           // タグなし
	uniq := "tg" + domain.NewID()[16:] // ほかのテストの商品と混ざらない語
	label := "ｱｲﾌｫﾝ" + uniq
	it.TagRows = []domain.ItemTag{{Label: label, Norm: domain.NormalizeTag(label), Keys: domain.TagKeys(label, []string{"iPhone" + uniq})}}
	it.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
	if err := s.UpdateItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetItem(ctx, it.ID)
	if err != nil || len(got.Tags) != 1 || got.Tags[0] != label {
		t.Fatalf("tags: %v %v", got.Tags, err)
	}
	find := func(f usecase.ItemFilter) int {
		f.Limit = 10
		items, err := s.ListItems(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, x := range items {
			if x.ID == it.ID {
				n++
			}
		}
		return n
	}
	for _, q := range []string{"アイフォン" + uniq, "iphone" + uniq, "IPHONE" + uniq} {
		if find(usecase.ItemFilter{Query: q}) != 1 {
			t.Errorf("q=%s", q)
		}
	}
	if find(usecase.ItemFilter{Query: "線形代数の教科書 iphone" + uniq}) != 1 { // 本文 AND タグ
		t.Error("本文とタグの AND")
	}
	if find(usecase.ItemFilter{Tag: domain.NormalizeTag("iPhone" + uniq)}) != 1 {
		t.Error("tag filter")
	}
	// 省略（nil）なら今のまま、空なら消える（UpdatedAt を変えないと「変わった行が0」になり競合と区別できない）
	it.TagRows = nil
	it.UpdatedAt = it.UpdatedAt.Add(time.Microsecond)
	if err := s.UpdateItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GetItem(ctx, it.ID); len(g.Tags) != 1 {
		t.Fatal("nil は今のまま")
	}
	pop, err := s.PopularTags(ctx, domain.NormalizeTag("あいふぉん"+uniq), 5)
	if err != nil || len(pop) != 1 || pop[0].Count != 1 {
		t.Fatalf("popular: %+v %v", pop, err)
	}
	it.TagRows = []domain.ItemTag{}
	it.UpdatedAt = it.UpdatedAt.Add(time.Microsecond)
	if err := s.UpdateItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	if find(usecase.ItemFilter{Query: "iphone" + uniq}) != 0 {
		t.Error("消したタグでは見つからない")
	}

	// 言い換えの覚え書き
	n := "x" + uniq
	if err := s.SaveTagAliases(ctx, map[string][]string{n: {"a", "b"}}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTagAliases(ctx, map[string][]string{n: {"c"}}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	m, err := s.TagAliases(ctx, []string{n, "none" + uniq})
	if err != nil || len(m) != 1 || len(m[n]) != 1 || m[n][0] != "c" {
		t.Fatalf("aliases: %v %v", m, err)
	}
}

func TestItemsSharingTagsMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, viewer := user(t, s), user(t, s)
	uniq := "sh" + domain.NewID()[16:]
	tag := func(it domain.Item, labels ...string) {
		it.UpdatedAt = it.UpdatedAt.Add(time.Microsecond)
		it.TagRows = []domain.ItemTag{}
		for _, l := range labels {
			it.TagRows = append(it.TagRows, domain.ItemTag{Label: l, Norm: domain.NormalizeTag(l), Keys: domain.TagKeys(l)})
		}
		if err := s.UpdateItem(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
	base, two, one, mine := item(t, s, seller), item(t, s, seller), item(t, s, seller), item(t, s, viewer)
	tag(base, "a"+uniq, "b"+uniq)
	tag(two, "A"+uniq, "ｂ"+uniq)
	tag(one, "b"+uniq)
	tag(mine, "a"+uniq)
	got, err := s.ItemsSharingTags(ctx, domain.TagKeys("a"+uniq, []string{"b" + uniq}), base.ID,
		usecase.ItemFilter{Now: time.Now().UTC(), ExcludeSellerID: viewer.ID, Limit: 10})
	if err != nil || len(got) != 2 || got[0].ID != two.ID || got[0].Shared != 2 || got[1].ID != one.ID || got[0].Thumbnail == "" {
		t.Fatalf("shared: %+v %v", got, err)
	}
}
