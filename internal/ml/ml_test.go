package ml

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// Python（LightGBM / scikit-learn）で出した値と、Go の推論が一致すること。
func TestMatchesPython(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var sc []struct {
		X []float64 `json:"x"`
		P float64   `json:"p"`
	}
	b, _ := os.ReadFile("testdata/sellability_cases.json")
	if err := json.Unmarshal(b, &sc); err != nil || len(sc) == 0 {
		t.Fatal("cases", err)
	}
	for _, c := range sc {
		p := 1 / (1 + math.Exp(-m.Sellability.raw(c.X)))
		if math.Abs(p-c.P) > 1e-9 {
			t.Fatalf("sellability %v: go %.12f python %.12f", c.X, p, c.P)
		}
	}
	var gc []struct {
		C0       string  `json:"c0"`
		LogPrice float64 `json:"logPrice"`
		LL       float64 `json:"ll"`
		Tier     int     `json:"tier"`
	}
	b, _ = os.ReadFile("testdata/price_gmm_cases.json")
	if err := json.Unmarshal(b, &gc); err != nil || len(gc) == 0 {
		t.Fatal("gmm cases", err)
	}
	for _, c := range gc {
		r, ok := m.PriceGMM.Check(c.C0, math.Exp(c.LogPrice))
		if !ok || math.Abs(r.LogLik-c.LL) > 1e-6 || r.Tier != c.Tier {
			t.Fatalf("gmm %s %.3f: go %+v python ll=%.9f tier=%d", c.C0, c.LogPrice, r, c.LL, c.Tier)
		}
	}
}

func TestBehaviour(t *testing.T) {
	m, _ := Load()
	cat := m.Sellability.Categories[0]
	med := math.Exp(m.Sellability.LogMedian[0])
	cheap, _ := m.Sellability.Predict(Listing{Category: cat, Condition: 3, SellerPays: true, PriceUSD: med * 0.5})
	dear, _ := m.Sellability.Predict(Listing{Category: cat, Condition: 3, SellerPays: true, PriceUSD: med * 2})
	if !(cheap > dear) {
		t.Fatalf("cheaper should sell more: %.3f vs %.3f", cheap, dear)
	}
	if _, ok := m.Sellability.Predict(Listing{Category: "no such", Condition: 3, PriceUSD: 10}); ok {
		t.Fatal("unknown category")
	}
	d := m.PriceGMM.Categories[cat]
	if r, _ := m.PriceGMM.Check(cat, d.MedianUSD); r.Anomaly {
		t.Fatal("median price is not an anomaly")
	}
	if r, _ := m.PriceGMM.Check(cat, d.MedianUSD/200); !r.Anomaly || r.Direction != "low" {
		t.Fatalf("far too cheap: %+v", r)
	}
	if r, _ := m.PriceGMM.Check(cat, d.MedianUSD*200); !r.Anomaly || r.Direction != "high" {
		t.Fatalf("far too expensive: %+v", r)
	}
}

func BenchmarkPredict(b *testing.B) {
	m, _ := Load()
	l := Listing{Category: m.Sellability.Categories[0], Condition: 2, SellerPays: true, PriceUSD: 20}
	for b.Loop() {
		m.Sellability.Predict(l)
		m.PriceGMM.Check(l.Category, l.PriceUSD)
	}
}

func TestReco(t *testing.T) {
	m, _ := Load()
	r := m.Reco
	seeds := []Seed{{Item: Item{Category: "Electronics", PriceUSD: 50, Condition: 3}, Weight: 1}}
	sc := func(s []Seed, cat string, usd float64, cond int) (float64, bool) {
		return r.Score(s, Item{Category: cat, PriceUSD: usd, Condition: cond})
	}
	same, ok1 := sc(seeds, "Electronics", 55, 3)
	far, _ := sc(seeds, "Electronics", 1500, 3)
	other, _ := sc(seeds, "Pet Supplies", 55, 3)
	if !ok1 || !(same > far) || !(same > other) {
		t.Fatalf("same category & close price should rank first: same=%.2f far=%.2f other=%.2f", same, far, other)
	}
	// 中古の手がかりからは、新品より中古の方が上（状態の部品）
	used, _ := sc(seeds, "Electronics", 55, 3)
	brandNew, _ := sc(seeds, "Electronics", 55, 1)
	if !(used > brandNew) {
		t.Fatalf("condition: used=%.3f new=%.3f", used, brandNew)
	}
	if _, ok := r.Score(nil, Item{Category: "Electronics", PriceUSD: 50}); ok {
		t.Fatal("no seeds")
	}
	if _, ok := sc(seeds, "no such", 50, 3); ok {
		t.Fatal("unknown category")
	}
	// 手がかりが2つなら、どちらに近い商品も点が上がる
	two := append(seeds, Seed{Item: Item{Category: "Books", PriceUSD: 10, Condition: 3}, Weight: 1})
	b1, _ := sc(seeds, "Books", 10, 3)
	b2, _ := sc(two, "Books", 10, 3)
	if !(b2 > b1) {
		t.Fatal("second seed should help")
	}
}

// Python（ml/train_reco.py）と同じ点数を出す。
func TestRecoMatchesPython(t *testing.T) {
	m, _ := Load()
	var cases []struct {
		Seeds []struct {
			Category   string
			PriceUSD   float64
			Condition  int
			SellerPays bool
			Weight     float64
		}
		Cand  Item
		Score float64
	}
	b, _ := os.ReadFile("testdata/reco_cases.json")
	if err := json.Unmarshal(b, &cases); err != nil || len(cases) == 0 {
		t.Fatal("reco cases", err)
	}
	for i, c := range cases {
		var seeds []Seed
		for _, s := range c.Seeds {
			seeds = append(seeds, Seed{Item: Item{Category: s.Category, PriceUSD: s.PriceUSD, Condition: s.Condition, SellerPays: s.SellerPays}, Weight: s.Weight})
		}
		got, ok := m.Reco.Score(seeds, c.Cand)
		// モデルは小数5桁に丸めて書き出すので、Python の点数とは 1e-3 まで一致すればよい
		if !ok || math.Abs(got-c.Score) > 1e-3 {
			t.Fatalf("case %d: go=%.6f python=%.6f", i, got, c.Score)
		}
	}
}

// 価格を上げると、売れやすさは上がらない（学習時の単調性の制約が Go の推論でも守られている）。
func TestSellabilityIsMonotoneInPrice(t *testing.T) {
	m, _ := Load()
	for _, c := range m.Sellability.Categories {
		for cond := 1; cond <= 5; cond++ {
			for _, seller := range []bool{true, false} {
				prev := 2.0
				for usd := 3.0; usd < 2000; usd *= 1.15 {
					p, _ := m.Sellability.Predict(Listing{Category: c, Condition: cond, SellerPays: seller, PriceUSD: usd})
					if p > prev+1e-12 {
						t.Fatalf("%s cond=%d seller=%v: %.2f USD -> %.6f > %.6f", c, cond, seller, usd, p, prev)
					}
					prev = p
				}
			}
		}
	}
}
