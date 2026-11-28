package ml

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
)

//go:embed models/reco.json
var recoJSON []byte

// Reco はおすすめのモデル（ml/train_reco.py）。MerRec のセッションで「次に見た商品」から学んだ
// カテゴリの移り変わり（log P(次のカテゴリ | 今のカテゴリ)）と、価格の差の広がり（対数価格の標準偏差）。
type Reco struct {
	Categories []string    `json:"categories"`
	LogTrans   [][]float64 `json:"logTrans"`
	SigmaSame  float64     `json:"sigmaSame"`
	SigmaCross float64     `json:"sigmaCross"`
	HitRate10  float64     `json:"hitRate10"`
	idx        map[string]int
}

// Seed は好みの手がかり（いいね・購入・問い合わせをした商品）。Weight は手がかりの強さ。
type Seed struct {
	Category string
	PriceUSD float64
	Weight   float64
}

// Score は候補の商品の点数（大きいほどおすすめ）。手がかりごとの「次に見る確率」の重み付きの和の対数。
// 手がかりも候補もモデルにないカテゴリなら ok=false。
func (r *Reco) Score(seeds []Seed, category string, priceUSD float64) (float64, bool) {
	b, ok := r.idx[category]
	if !ok || priceUSD <= 0 {
		return 0, false
	}
	lp := math.Log(priceUSD)
	terms := make([]float64, 0, len(seeds))
	for _, s := range seeds {
		a, ok := r.idx[s.Category]
		if !ok || s.PriceUSD <= 0 || s.Weight <= 0 {
			continue
		}
		sg := r.SigmaCross
		if a == b {
			sg = r.SigmaSame
		}
		d := (lp - math.Log(s.PriceUSD)) / sg
		terms = append(terms, math.Log(s.Weight)+r.LogTrans[a][b]-0.5*d*d-math.Log(sg))
	}
	if len(terms) == 0 {
		return 0, false
	}
	maxT := math.Inf(-1)
	for _, t := range terms {
		maxT = math.Max(maxT, t)
	}
	sum := 0.0
	for _, t := range terms {
		sum += math.Exp(t - maxT)
	}
	return maxT + math.Log(sum), true
}

func loadReco() (*Reco, error) {
	var r Reco
	if err := json.Unmarshal(recoJSON, &r); err != nil {
		return nil, fmt.Errorf("ml: reco: %w", err)
	}
	if len(r.LogTrans) != len(r.Categories) || r.SigmaSame <= 0 || r.SigmaCross <= 0 {
		return nil, fmt.Errorf("ml: reco: broken model")
	}
	r.idx = make(map[string]int, len(r.Categories))
	for i, c := range r.Categories {
		if len(r.LogTrans[i]) != len(r.Categories) {
			return nil, fmt.Errorf("ml: reco: broken row %d", i)
		}
		r.idx[c] = i
	}
	return &r, nil
}
