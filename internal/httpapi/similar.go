package httpapi

import (
	"net/http"
	"sort"

	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// similarItems は「この商品を買った・見た人へのおすすめ」（ログインは任意）。購入の完了画面と商品ページの下で使う。
// タグ・カテゴリ・価格の近さの点に、MerRec で学んだ「次に見られやすさ」の順位を足して並べる（ml.Reco）。
func (a *API) similarItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer := ""
	if u, err := a.currentUser(r); err == nil {
		viewer = u.ID
	}
	it, items, err := a.svc.SimilarItems(ctx, viewer, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.models != nil && len(items) > 1 {
		if cat, ok := a.models.Category(it.CategoryID); ok {
			seed := []ml.Seed{{Item: recoItemOf(cat, it.Price, it.Condition, it.Payer), Weight: 1}}
			type sc struct {
				i int
				v float64
			}
			var ss []sc
			for i, c := range items {
				if cc, ok := a.models.Category(c.CategoryID); ok {
					if v, ok := a.models.Reco.Score(seed, recoItemOf(cc, c.Price, c.Condition, c.Payer)); ok {
						ss = append(ss, sc{i, v})
					}
				}
			}
			// 順位で 0〜1.5 点を足す（モデルの点の大きさに左右されないよう、順位だけ使う）
			sort.Slice(ss, func(x, y int) bool { return ss[x].v > ss[y].v })
			for rank, s := range ss {
				items[s.i].Score += 1.5 * (1 - float64(rank)/float64(len(ss)))
			}
		}
	}
	cache := noCache
	if viewer != "" {
		cache = private
	}
	out := localizeTitles(a, r, usecase.TrimSimilar(items), func(it *usecase.SimilarItem) *string { return &it.Title })
	writeJSON(w, r, http.StatusOK, map[string]any{"items": out}, cache)
}
