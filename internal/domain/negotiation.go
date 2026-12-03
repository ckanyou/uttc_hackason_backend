package domain

import (
	"math"
	"sort"
)

// AppMarket は「このアプリの相場」: 似た商品（商品名の語が近い・同じカテゴリ）の価格の分布。
// 売れた商品の価格は実際に取引が成立した価格なので、出品中の価格とは分けて数える。
type AppMarket struct {
	Basis     string        `json:"basis"` // "similar"（商品名の語で探した）か "category"（同じカテゴリ）
	Count     int           `json:"count"`
	SoldCount int           `json:"soldCount"`
	Low       int           `json:"low"`    // 下から25%の価格
	Median    int           `json:"median"` // 真ん中の価格（売れた商品が3件以上あれば、売れた価格だけで計算）
	High      int           `json:"high"`   // 上から25%の価格
	Samples   []ItemSummary `json:"samples"`
}

// BuildAppMarket は似た商品から相場を作る。2件未満なら Count だけ入れて価格は 0（相場として使わない）。
func BuildAppMarket(basis string, items []ItemSummary) AppMarket {
	m := AppMarket{Basis: basis, Count: len(items), Samples: []ItemSummary{}}
	var all, sold []int
	for _, it := range items {
		all = append(all, it.Price)
		if it.Status == ItemSold || it.Status == ItemTrading {
			sold = append(sold, it.Price)
		}
	}
	m.SoldCount = len(sold)
	if len(all) < 2 {
		return m
	}
	sort.Ints(all)
	m.Low, m.High = quantile(all, 0.25), quantile(all, 0.75)
	m.Median = quantile(all, 0.5)
	if len(sold) >= 3 {
		sort.Ints(sold)
		m.Median = quantile(sold, 0.5)
	}
	m.Samples = append(m.Samples, items[:min(len(items), 4)]...)
	return m
}

func quantile(sorted []int, q float64) int {
	pos := q * float64(len(sorted)-1)
	i := int(pos)
	if i+1 >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	f := pos - float64(i)
	return int(math.Round(float64(sorted[i])*(1-f) + float64(sorted[i+1])*f))
}

// ReferencePrice は相場の目安: このアプリの真ん中の価格と、ほかのサイトの相場の平均（片方しか無ければそれ）。
// どちらも無ければ出品価格の9割。
func ReferencePrice(app AppMarket, world, listPrice int) int {
	var ps []int
	if app.Median > 0 {
		ps = append(ps, app.Median)
	}
	if world > 0 {
		ps = append(ps, world)
	}
	if len(ps) == 0 {
		return listPrice * 9 / 10
	}
	sum := 0
	for _, p := range ps {
		sum += p
	}
	return sum / len(ps)
}

// SuccessInput は成功率の目安の材料。
type SuccessInput struct {
	Role       Role // 相談している本人
	Price      int  // 提案する金額
	ListPrice  int
	Reference  int // ReferencePrice
	Offer      int // 会話の中で最後に示された買い手の希望額（無ければ 0）
	DaysListed int
	Likes      int
}

// SuccessProbability は提案が受け入れられる見込み（0.03〜0.97 の目安）。
//
// 買い手（値下げを頼む）: 売り手が受ける見込み。相場に近いほど・出品価格に近いほど・出品から日数が経っているほど高く、
// いいねが多い（ほかにも欲しい人がいる）ほど低い。
// 売り手（金額を返す）: 買い手が受ける見込み。相場より安いほど・買い手の希望額に近いほど高い。
// 実際の取引の結果から学んだ値ではなく、説明できる式で出す目安（画面にもそう書く）。
func SuccessProbability(in SuccessInput) float64 {
	if in.Price <= 0 || in.ListPrice <= 0 {
		return 0
	}
	ref := float64(in.Reference)
	if ref <= 0 {
		ref = float64(in.ListPrice) * 0.9
	}
	p := float64(in.Price)
	days := math.Min(float64(in.DaysListed), 60)
	likes := math.Min(float64(in.Likes), 10)
	var logit float64
	switch in.Role {
	case RoleBuyer:
		if in.Price >= in.ListPrice {
			return 0.97
		}
		logit = 9*(p/ref-0.9) + 3*(p/float64(in.ListPrice)-0.85) + 0.025*days - 0.12*likes
	default:
		if in.Offer > 0 && in.Price <= in.Offer {
			return 0.97
		}
		logit = 8*(ref/p-0.95) + 0.1*likes
		if in.Offer > 0 {
			logit += 10 * (float64(in.Offer)/p - 0.92)
		}
	}
	v := 1 / (1 + math.Exp(-logit))
	return math.Round(math.Max(0.03, math.Min(0.97, v))*100) / 100
}
