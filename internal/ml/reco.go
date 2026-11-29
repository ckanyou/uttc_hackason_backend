package ml

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
)

//go:embed models/reco.json
var recoJSON []byte

// Reco はおすすめのモデル（ml/train_reco.py の v2）。MerRec のセッションで「次に見た商品」から学んだ、
// カテゴリ・価格・状態・送料の負担の4つの部品の「全体よりどれだけ見られやすいか」（lift）と、その重み。
type Reco struct {
	Categories                 []string           `json:"categories"`
	LogTrans                   [][]float64        `json:"logTrans"` // log P(次のカテゴリ | 今のカテゴリ)
	LogPop                     []float64          `json:"logPop"`   // log P(カテゴリ)
	Mu                         []float64          `json:"mu"`       // カテゴリごとの対数価格の平均
	Sd                         []float64          `json:"sd"`       // 同じく標準偏差
	RhoSame                    float64            `json:"rhoSame"`  // 標準化した対数価格の相関（同じカテゴリ）
	RhoCross                   float64            `json:"rhoCross"` // 同じく（違うカテゴリ）
	LogCondTrans               [][]float64        `json:"logCondTrans"`
	LogCondPop                 []float64          `json:"logCondPop"`
	LogShipTrans               [][]float64        `json:"logShipTrans"` // 0: 着払い, 1: 送料込み
	LogShipPop                 []float64          `json:"logShipPop"`
	Weights                    map[string]float64 `json:"weights"`
	HitRate10                  float64            `json:"hitRate10"`
	idx                        map[string]int
	wCat, wPrice, wCond, wShip float64
}

// Item はおすすめの計算に使う商品の項目。Condition は 1（新品）〜5、0 なら状態の部品を使わない。
type Item struct {
	Category   string
	PriceUSD   float64
	Condition  int
	SellerPays bool
}

// Seed は好みの手がかり（いいね・購入・問い合わせをした商品）。Weight は手がかりの強さ。
type Seed struct {
	Item
	Weight float64
}

// Score は候補の商品の点数（大きいほどおすすめ）。手がかりごとの「次に見る確率の比」の重み付きの和の対数。
// 手がかりも候補もモデルにないカテゴリなら ok=false。
func (r *Reco) Score(seeds []Seed, cand Item) (float64, bool) {
	b, ok := r.idx[cand.Category]
	if !ok || cand.PriceUSD <= 0 {
		return 0, false
	}
	terms := make([]float64, 0, len(seeds))
	for _, s := range seeds {
		a, ok := r.idx[s.Category]
		if !ok || s.PriceUSD <= 0 || s.Weight <= 0 {
			continue
		}
		terms = append(terms, math.Log(s.Weight)+r.pair(a, s.Item, b, cand))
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

// pair は手がかり a から候補 b への点数（4つの部品の重み付きの和）。Python の Model.parts と同じ計算。
func (r *Reco) pair(a int, sa Item, b int, sb Item) float64 {
	cat := r.LogTrans[a][b] - r.LogPop[b]
	za := (math.Log(sa.PriceUSD) - r.Mu[a]) / r.Sd[a]
	zb := (math.Log(sb.PriceUSD) - r.Mu[b]) / r.Sd[b]
	rho := r.RhoCross
	if a == b {
		rho = r.RhoSame
	}
	d := zb - rho*za
	price := -0.5*d*d/(1-rho*rho) - 0.5*math.Log(1-rho*rho) + 0.5*zb*zb
	s := r.wCat*cat + r.wPrice*price
	if sa.Condition >= 1 && sa.Condition <= 5 && sb.Condition >= 1 && sb.Condition <= 5 {
		s += r.wCond * (r.LogCondTrans[sa.Condition-1][sb.Condition-1] - r.LogCondPop[sb.Condition-1])
	}
	sp, bp := b2i(sa.SellerPays), b2i(sb.SellerPays)
	s += r.wShip * (r.LogShipTrans[sp][bp] - r.LogShipPop[bp])
	return s
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func loadReco() (*Reco, error) {
	var r Reco
	if err := json.Unmarshal(recoJSON, &r); err != nil {
		return nil, fmt.Errorf("ml: reco: %w", err)
	}
	n := len(r.Categories)
	if len(r.LogTrans) != n || len(r.LogPop) != n || len(r.Mu) != n || len(r.Sd) != n ||
		len(r.LogCondTrans) != 5 || len(r.LogCondPop) != 5 || len(r.LogShipTrans) != 2 || len(r.LogShipPop) != 2 ||
		math.Abs(r.RhoSame) >= 1 || math.Abs(r.RhoCross) >= 1 {
		return nil, fmt.Errorf("ml: reco: broken model")
	}
	for _, row := range r.LogCondTrans {
		if len(row) != 5 {
			return nil, fmt.Errorf("ml: reco: broken condition table")
		}
	}
	for _, row := range r.LogShipTrans {
		if len(row) != 2 {
			return nil, fmt.Errorf("ml: reco: broken shipping table")
		}
	}
	var ok bool
	for _, w := range []struct {
		dst  *float64
		name string
	}{{&r.wCat, "category"}, {&r.wPrice, "price"}, {&r.wCond, "condition"}, {&r.wShip, "shipping"}} {
		if *w.dst, ok = r.Weights[w.name]; !ok {
			return nil, fmt.Errorf("ml: reco: missing weight %s", w.name)
		}
	}
	r.idx = make(map[string]int, n)
	for i, c := range r.Categories {
		if len(r.LogTrans[i]) != n || r.Sd[i] <= 0 {
			return nil, fmt.Errorf("ml: reco: broken row %d", i)
		}
		r.idx[c] = i
	}
	return &r, nil
}
