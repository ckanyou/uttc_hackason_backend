package httpapi

import (
	"math"
	"net/http"
	"strconv"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
)

// 独自モデル（MerRec で学習）の推論。出品画面の「売れやすさ」と、価格の外れの確認に使う。
// 入力は出品の項目だけで、利用者の情報は使わない。毎回同じ答えなので、ブラウザと CDN に1時間覚えさせる。

// SetML はモデルを使えるようにする（nil なら /ml は 503）。
func (a *API) SetML(m *ml.Models) { a.models = m }

type curvePoint struct {
	Price       int     `json:"price"`
	Probability float64 `json:"probability"`
}

type estimateResponse struct {
	Available bool   `json:"available"`
	Category  string `json:"category,omitempty"` // 対応づけた MerRec のカテゴリ
	// Probability は購入完了まで進む確率。Curve は価格だけを変えたときの確率（出品価格の 70〜120%）
	Probability float64      `json:"probability,omitempty"`
	Curve       []curvePoint `json:"curve,omitempty"`
	AUC         float64      `json:"auc,omitempty"`
	// Prior はこのカテゴリの平均の割合（画面では Probability / Prior =「平均の何倍か」で見せる）
	Prior float64 `json:"prior,omitempty"`
	// PriceCheck は価格の分布（教師なし）に当てた結果。TypicalJPY は「よくある価格」の範囲
	PriceCheck *priceCheck `json:"priceCheck,omitempty"`
}

type priceCheck struct {
	Anomaly    bool   `json:"anomaly"`
	Direction  string `json:"direction,omitempty"`
	Tier       int    `json:"tier"`
	Tiers      int    `json:"tiers"`
	TypicalJPY [2]int `json:"typicalJPY"`
}

// roundYen は 10 円単位に丸める。
func roundYen(v float64) int { return int(math.Round(v/10)) * 10 }

// GET /api/v1/ml/estimate?categoryId=&condition=&price=&shippingPayer=
func (a *API) mlEstimate(w http.ResponseWriter, r *http.Request) {
	if a.models == nil {
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "ml unavailable"}, private)
		return
	}
	q := r.URL.Query()
	price, err := strconv.Atoi(q.Get("price"))
	if err != nil || price < domain.MinPrice || price > domain.MaxPrice || !domain.IsValidID(q.Get("categoryId")) {
		a.writeError(w, r, errBadRequest)
		return
	}
	cat, ok := a.models.Category(q.Get("categoryId"))
	if !ok {
		writeJSON(w, r, http.StatusOK, estimateResponse{Available: false}, public1h)
		return
	}
	l := ml.Listing{
		Category: cat, Condition: ml.Condition(domain.Condition(q.Get("condition"))),
		SellerPays: q.Get("shippingPayer") != string(domain.PayerBuyer), PriceUSD: float64(price) / ml.JPYPerUSD,
	}
	p, _ := a.models.Sellability.Predict(l)
	res := estimateResponse{Available: true, Category: cat, Probability: p, AUC: a.models.Sellability.AUC, Prior: a.models.Sellability.Prior(cat)}
	for _, f := range []float64{0.7, 0.8, 0.9, 1.0, 1.1, 1.2} {
		yen := roundYen(float64(price) * f)
		if yen < domain.MinPrice || yen > domain.MaxPrice {
			continue
		}
		l.PriceUSD = float64(yen) / ml.JPYPerUSD
		pp, _ := a.models.Sellability.Predict(l)
		res.Curve = append(res.Curve, curvePoint{Price: yen, Probability: pp})
	}
	if c, ok := a.models.PriceGMM.Check(cat, float64(price)/ml.JPYPerUSD); ok {
		res.PriceCheck = &priceCheck{
			Anomaly: c.Anomaly, Direction: c.Direction, Tier: c.Tier, Tiers: c.Tiers,
			TypicalJPY: [2]int{roundYen(c.TypicalUSD[0] * ml.JPYPerUSD), roundYen(c.TypicalUSD[1] * ml.JPYPerUSD)},
		}
	}
	writeJSON(w, r, http.StatusOK, res, public1h)
}
