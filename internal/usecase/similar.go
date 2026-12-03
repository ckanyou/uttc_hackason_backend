package usecase

import (
	"context"
	"math"
	"sort"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// 似た商品（購入した直後・商品ページの下に出す「こちらもおすすめ」）。
//
// 候補: (1) タグを共有する商品（表記ゆれ・言い換え込みの鍵で照合）、(2) 同じカテゴリの新しい商品。どちらも販売中だけ。
// 点数: 共有するタグの鍵の数 ×3 ＋ 同じカテゴリ 2 ＋ 価格の近さ（0〜1。4倍以上離れると0）。
// 見ている人の出品・ブロックした出品者の商品・元の商品そのものは出さない。
const (
	similarLimit = 8
	similarPool  = 30
)

// SimilarItem は似た商品と、選んだ理由（"tag" か "category"）。Score は並べ替えの点（外側で補正できるように返す）。
type SimilarItem struct {
	domain.ItemSummary
	Reason string  `json:"reason"`
	Score  float64 `json:"-"`
}

// SimilarItems は itemID に似た販売中の商品。viewerID は空でもよい（ログインしていない）。
func (s *Service) SimilarItems(ctx context.Context, viewerID, itemID string) (domain.Item, []SimilarItem, error) {
	it, err := s.GetItem(ctx, itemID)
	if err != nil {
		return domain.Item{}, nil, err
	}
	f := ItemFilter{OnSale: true, HideSold: true, ExcludeSellerID: viewerID, ExcludeBlockedBy: viewerID, Now: s.now().UTC(), Limit: similarPool}
	byID := map[string]*SimilarItem{}
	var order []string
	add := func(sum domain.ItemSummary, reason string, score float64) {
		if sum.ID == it.ID {
			return
		}
		if c, ok := byID[sum.ID]; ok {
			c.Score += score
			return
		}
		byID[sum.ID] = &SimilarItem{ItemSummary: sum, Reason: reason, Score: score}
		order = append(order, sum.ID)
	}
	if keys := s.searchKeys(ctx, it.Tags); len(keys) > 0 {
		shared, err := s.store.ItemsSharingTags(ctx, keys, it.ID, f)
		if err != nil {
			return it, nil, err
		}
		for _, x := range shared {
			add(x.ItemSummary, "tag", 3*float64(x.Shared))
		}
	}
	cf := f
	cf.CategoryID = it.CategoryID
	same, err := s.store.ListItems(ctx, cf)
	if err != nil {
		return it, nil, err
	}
	for _, x := range same {
		add(x, "category", 0)
	}
	out := make([]SimilarItem, 0, len(order))
	for _, id := range order {
		c := byID[id]
		if c.CategoryID == it.CategoryID {
			c.Score += 2
		}
		c.Score += priceNearness(it.Price, c.Price)
		out = append(out, *c)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return it, out, nil
}

// TrimSimilar は上位 similarLimit 件にする（外側で点を補正して並べ直したあとに使う）。
func TrimSimilar(items []SimilarItem) []SimilarItem {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Score > items[j].Score })
	return items[:min(len(items), similarLimit)]
}

// priceNearness は価格の近さ（同じなら1、4倍以上離れると0。比で見るので安い物と高い物で公平）。
func priceNearness(a, b int) float64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	return math.Max(0, 1-math.Abs(math.Log(float64(b)/float64(a)))/math.Log(4))
}

// searchKeys はタグから検索用の鍵を作る（AI は呼ばない。組み込みの辞書と覚えてある言い換えだけ）。
func (s *Service) searchKeys(ctx context.Context, labels []string) []string {
	if len(labels) == 0 {
		return nil
	}
	norms := make([]string, len(labels))
	for i, l := range labels {
		norms[i] = domain.NormalizeTag(l)
	}
	known, _ := s.store.TagAliases(ctx, norms)
	seen := map[string]bool{}
	var out []string
	for i, l := range labels {
		for _, k := range domain.TagKeys(l, domain.BuiltinAliases(l), known[norms[i]]) {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}
