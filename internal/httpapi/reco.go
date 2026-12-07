package httpapi

import (
	"context"
	"net/http"
	"sort"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// おすすめ（さがす画面の上の段）。
//
// 手がかり: いいね（重み1）・問い合わせ（購入希望の DM, 重み1.5）・購入（重み2）をした商品のカテゴリ・価格・状態・送料の負担。
// 候補: 新しい出品中の商品（自分の出品と、手がかりの商品そのものは除く）。
// 点数: MerRec のセッションで学んだ「次に見られやすさ」（カテゴリ・価格・状態・送料の4つ）。ml.Reco を参照。
// 手がかりが無い人（ログインしていない・まだ何もしていない）には、いいねの多い順に出す。
const (
	recoLimit    = 8
	recoMaxSeeds = 20
)

type recoItem struct {
	domain.ItemSummary
	// Because は、いちばん効いた手がかりの商品名（「◯◯を見た人に人気」の説明に使う）
	Because string `json:"because,omitempty"`
}

type recoResponse struct {
	Basis string     `json:"basis"` // "personal"（手がかりから）か "popular"（いいねの多い順）
	Items []recoItem `json:"items"`
}

type seedItem struct {
	seed  ml.Seed
	id    string
	title string
}

// GET /api/v1/recommendations（ログインは任意）
func (a *API) recommendations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := a.currentUser(r)
	signedIn := err == nil
	f := usecase.ItemFilter{OnSale: true, HideSold: true, Limit: 60}
	if signedIn {
		f.ExcludeSellerID = u.ID
		f.ExcludeBlockedBy = u.ID // ブロックした出品者の商品は勧めない
	}
	cands, err := a.svc.ListItems(ctx, f)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var seeds []seedItem
	if signedIn && a.models != nil {
		seeds = a.recoSeeds(ctx, u)
	}
	res := recoResponse{Basis: "popular", Items: []recoItem{}}
	if len(seeds) > 0 {
		res = a.rank(cands, seeds)
	}
	if len(res.Items) == 0 {
		res.Basis = "popular"
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].LikeCount > cands[j].LikeCount })
		for _, c := range cands[:min(len(cands), recoLimit)] {
			res.Items = append(res.Items, recoItem{ItemSummary: c})
		}
	}
	// 商品名と「◯◯を見た人に人気」の◯◯を訳す（同じ文はまとめて1回）
	if lang := reqLang(r); lang != "" && a.tr != nil {
		ptrs := make([]*string, 0, len(res.Items)*2)
		for i := range res.Items {
			ptrs = append(ptrs, &res.Items[i].Title, &res.Items[i].Because)
		}
		a.tr.localize(ctx, lang, ptrs, listTranslateWait)
	}
	writeJSON(w, r, http.StatusOK, res, private)
}

// recoSeeds は手がかりの商品を集める（最大 recoMaxSeeds 個）。取れなかった分は飛ばす（おすすめは補助なので止めない）。
func (a *API) recoSeeds(ctx context.Context, u domain.User) []seedItem {
	seen := map[string]bool{}
	var out []seedItem
	add := func(id, title, categoryID string, price int, cond domain.Condition, payer domain.ShippingPayer, weight float64) {
		if seen[id] || len(out) >= recoMaxSeeds {
			return
		}
		cat, ok := a.models.Category(categoryID)
		if !ok {
			return
		}
		seen[id] = true
		out = append(out, seedItem{seed: ml.Seed{Item: recoItemOf(cat, price, cond, payer), Weight: weight}, id: id, title: title})
	}
	addByID := func(id string, weight float64) {
		if seen[id] || len(out) >= recoMaxSeeds {
			return
		}
		if it, err := a.svc.GetItem(ctx, id); err == nil {
			add(it.ID, it.Title, it.CategoryID, it.Price, it.Condition, it.Payer, weight)
		}
	}
	if txs, err := a.svc.Transactions(ctx, u, domain.RoleBuyer); err == nil {
		for _, t := range txs[:min(len(txs), 5)] {
			addByID(t.ItemID, 2)
		}
	}
	if cs, err := a.svc.Conversations(ctx, u); err == nil {
		n := 0
		for _, c := range cs {
			if c.Role == domain.RoleBuyer && n < 5 {
				addByID(c.ItemID, 1.5)
				n++
			}
		}
	}
	if likes, err := a.svc.LikedItems(ctx, u); err == nil {
		for _, l := range likes {
			add(l.ID, l.Title, l.CategoryID, l.Price, l.Condition, l.Payer, 1)
		}
	}
	return out
}

// rank は候補に点数を付けて上位を返す。手がかりの商品そのものは出さない。
func (a *API) rank(cands []domain.ItemSummary, seeds []seedItem) recoResponse {
	ss := make([]ml.Seed, len(seeds))
	isSeed := map[string]bool{}
	for i, s := range seeds {
		ss[i] = s.seed
		isSeed[s.id] = true
	}
	type scored struct {
		recoItem
		score float64
	}
	var list []scored
	for _, c := range cands {
		if isSeed[c.ID] {
			continue
		}
		cat, ok := a.models.Category(c.CategoryID)
		if !ok {
			continue
		}
		item := recoItemOf(cat, c.Price, c.Condition, c.Payer)
		sc, ok := a.models.Reco.Score(ss, item)
		if !ok {
			continue
		}
		// いちばん効いた手がかり（説明用）
		best, because := -1e300, ""
		for _, s := range seeds {
			if v, ok := a.models.Reco.Score([]ml.Seed{s.seed}, item); ok && v > best {
				best, because = v, s.title
			}
		}
		list = append(list, scored{recoItem{ItemSummary: c, Because: because}, sc})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	res := recoResponse{Basis: "personal", Items: []recoItem{}}
	for _, s := range list[:min(len(list), recoLimit)] {
		res.Items = append(res.Items, s.recoItem)
	}
	return res
}

// recoItemOf はアプリの商品をおすすめのモデルの形にする（円→ドル、状態→1〜5）。
func recoItemOf(category string, price int, cond domain.Condition, payer domain.ShippingPayer) ml.Item {
	return ml.Item{Category: category, PriceUSD: float64(price) / ml.JPYPerUSD, Condition: ml.Condition(cond), SellerPays: payer == domain.PayerSeller}
}
