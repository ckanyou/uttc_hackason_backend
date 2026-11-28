// Package ml は、ml/ の Python で学習したモデルを Go で使う（推論だけ）。
//
// どれも MerRec（メルカリ米国の 2023 年の行動ログ）で学習した:
//   - Sellability（教師あり, LightGBM）: 出品の時点の情報から「購入完了まで進むか」の確率
//   - PriceGMM（教師なし, 混合ガウスモデル）: カテゴリごとの価格の分布。価格帯と、とても外れた価格を見つける
//   - Reco（おすすめ）: セッションの中で次に見る商品の、カテゴリの移り変わりと価格の近さ
//
// モデルは JSON でバイナリに埋め込む（Cloud Run に Python を置かない。1件の推論は1ミリ秒もかからない）。
// 円の価格は 1ドル=150円 でドルにそろえる（ml/common.py と同じ）。
package ml

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
)

// JPYPerUSD は円をドルにそろえる値（学習側と同じ）。
const JPYPerUSD = 150.0

//go:embed models/sellability.json
var sellabilityJSON []byte

//go:embed models/price_gmm.json
var priceGMMJSON []byte

// node は決定木の節。V があれば葉。In があればカテゴリの分かれ目（含まれれば左）、なければ数値（T 以下なら左）。
type node struct {
	F  int      `json:"f"`
	T  float64  `json:"t"`
	In []int    `json:"in"`
	DL bool     `json:"dl"`
	L  *node    `json:"l"`
	R  *node    `json:"r"`
	V  *float64 `json:"v"`
}

func (n *node) eval(x []float64) float64 {
	for n.V == nil {
		v := x[n.F]
		left := false
		if n.In != nil {
			for _, c := range n.In {
				if int(v) == c {
					left = true
					break
				}
			}
		} else {
			left = v <= n.T
		}
		if left {
			n = n.L
		} else {
			n = n.R
		}
	}
	return *n.V
}

// Sellability は売れやすさのモデル。
type Sellability struct {
	Features   []string  `json:"features"`
	Categories []string  `json:"categories"`
	LogMedian  []float64 `json:"logMedian"`
	Priors     []float64 `json:"prior"` // カテゴリの平均の割合
	Trees      []*node   `json:"trees"`
	AUC        float64   `json:"auc"`
	TrainedOn  string    `json:"trained_on"`
	catIndex   map[string]int
}

// Listing は予測に使う出品の情報（アプリの項目を MerRec の形にしたもの）。
type Listing struct {
	Category   string  // MerRec の最上位カテゴリ名
	Condition  int     // 1 New 〜 5 Poor
	SellerPays bool    // 送料込み
	PriceUSD   float64 // ドル
}

func (m *Sellability) features(l Listing) ([]float64, bool) {
	ci, ok := m.catIndex[l.Category]
	if !ok || l.PriceUSD <= 0 {
		return nil, false
	}
	lp := math.Log(l.PriceUSD)
	sp := 0.0
	if l.SellerPays {
		sp = 1
	}
	return []float64{float64(ci), float64(l.Condition), sp, lp, lp - m.LogMedian[ci]}, true
}

// raw は特徴量からの生の値（木の葉の和）。テストで Python の値と比べるために分けておく。
func (m *Sellability) raw(x []float64) float64 {
	s := 0.0
	for _, t := range m.Trees {
		s += t.eval(x)
	}
	return s
}

// Prior はカテゴリの平均の割合（画面で「平均の何倍か」に使う）。
func (m *Sellability) Prior(category string) float64 {
	if i, ok := m.catIndex[category]; ok {
		return m.Priors[i]
	}
	return 0
}

// Predict は購入につながる行動が起きる確率。知らないカテゴリなら ok=false。
func (m *Sellability) Predict(l Listing) (p float64, ok bool) {
	x, ok := m.features(l)
	if !ok {
		return 0, false
	}
	return 1 / (1 + math.Exp(-m.raw(x))), true
}

// Component は混合ガウスの1つの成分（対数価格の正規分布）。
type Component struct {
	W   float64 `json:"w"`
	Mu  float64 `json:"mu"`
	Var float64 `json:"var"`
}

// PriceDist はカテゴリ1つの価格の分布。成分は価格の安い順。
type PriceDist struct {
	Components []Component `json:"components"`
	Threshold  float64     `json:"threshold"` // これより対数尤度が低い価格は「めったにない」
	MedianUSD  float64     `json:"medianUSD"`
	TypicalUSD [2]float64  `json:"typicalUSD"`
}

// PriceGMM はカテゴリごとの価格の分布。
type PriceGMM struct {
	Categories map[string]PriceDist `json:"categories"`
	TrainedOn  string               `json:"trained_on"`
}

// PriceCheck は価格を分布に当てた結果。
type PriceCheck struct {
	LogLik     float64    `json:"logLik"`
	Anomaly    bool       `json:"anomaly"`
	Direction  string     `json:"direction,omitempty"` // 外れているとき "low"（安すぎ）か "high"（高すぎ）
	Tier       int        `json:"tier"`                // いちばん当てはまる価格帯（0 が最も安い）
	Tiers      int        `json:"tiers"`
	TypicalUSD [2]float64 `json:"typicalUSD"`
}

func (d PriceDist) logLik(lp float64) float64 {
	// log Σ w·N(lp; μ, σ²) を、桁あふれしないよう最大値を引いて計算する
	terms := make([]float64, len(d.Components))
	maxT := math.Inf(-1)
	for i, c := range d.Components {
		terms[i] = math.Log(c.W) - 0.5*math.Log(2*math.Pi*c.Var) - (lp-c.Mu)*(lp-c.Mu)/(2*c.Var)
		maxT = math.Max(maxT, terms[i])
	}
	s := 0.0
	for _, t := range terms {
		s += math.Exp(t - maxT)
	}
	return maxT + math.Log(s)
}

// Check は価格を分布に当てる。知らないカテゴリなら ok=false。
func (g *PriceGMM) Check(category string, priceUSD float64) (PriceCheck, bool) {
	d, ok := g.Categories[category]
	if !ok || priceUSD <= 0 || len(d.Components) == 0 {
		return PriceCheck{}, false
	}
	lp := math.Log(priceUSD)
	ll := d.logLik(lp)
	r := PriceCheck{LogLik: ll, Anomaly: ll < d.Threshold, Tiers: len(d.Components), TypicalUSD: d.TypicalUSD}
	best := math.Inf(-1)
	for i, c := range d.Components {
		// 事後確率が最大の成分 = 価格帯
		t := math.Log(c.W) - 0.5*math.Log(c.Var) - (lp-c.Mu)*(lp-c.Mu)/(2*c.Var)
		if t > best {
			best, r.Tier = t, i
		}
	}
	if r.Anomaly {
		r.Direction = "high"
		if priceUSD < d.MedianUSD {
			r.Direction = "low"
		}
	}
	return r, true
}

// Models は埋め込んだ2つのモデル。
type Models struct {
	Sellability *Sellability
	PriceGMM    *PriceGMM
	Reco        *Reco
}

// Load は埋め込んだモデルを読む（起動時に1回）。
func Load() (*Models, error) {
	var s Sellability
	if err := json.Unmarshal(sellabilityJSON, &s); err != nil {
		return nil, fmt.Errorf("ml: sellability: %w", err)
	}
	if len(s.Categories) != len(s.LogMedian) || len(s.Categories) != len(s.Priors) || len(s.Trees) == 0 {
		return nil, fmt.Errorf("ml: sellability: broken model")
	}
	s.catIndex = make(map[string]int, len(s.Categories))
	for i, c := range s.Categories {
		s.catIndex[c] = i
	}
	var g PriceGMM
	if err := json.Unmarshal(priceGMMJSON, &g); err != nil {
		return nil, fmt.Errorf("ml: price gmm: %w", err)
	}
	r, err := loadReco()
	if err != nil {
		return nil, err
	}
	return &Models{Sellability: &s, PriceGMM: &g, Reco: r}, nil
}
