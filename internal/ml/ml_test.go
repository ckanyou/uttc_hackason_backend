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
	seeds := []Seed{{Category: "Electronics", PriceUSD: 50, Weight: 1}}
	same, ok1 := r.Score(seeds, "Electronics", 55)
	far, _ := r.Score(seeds, "Electronics", 1500)
	other, _ := r.Score(seeds, "Pet Supplies", 55)
	if !ok1 || !(same > far) || !(same > other) {
		t.Fatalf("same category & close price should rank first: same=%.2f far=%.2f other=%.2f", same, far, other)
	}
	if _, ok := r.Score(nil, "Electronics", 50); ok {
		t.Fatal("no seeds")
	}
	if _, ok := r.Score(seeds, "no such", 50); ok {
		t.Fatal("unknown category")
	}
	// 手がかりが2つなら、どちらに近い商品も点が上がる
	two := append(seeds, Seed{Category: "Books", PriceUSD: 10, Weight: 1})
	b1, _ := r.Score(seeds, "Books", 10)
	b2, _ := r.Score(two, "Books", 10)
	if !(b2 > b1) {
		t.Fatal("second seed should help")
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
