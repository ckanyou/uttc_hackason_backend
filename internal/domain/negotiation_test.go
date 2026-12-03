package domain

import "testing"

func TestBuildAppMarket(t *testing.T) {
	items := []ItemSummary{{Price: 1000, Status: ItemSold}, {Price: 2000, Status: ItemOnSale}, {Price: 3000, Status: ItemSold}, {Price: 1200, Status: ItemSold}, {Price: 5000}}
	m := BuildAppMarket("similar", items)
	if m.Count != 5 || m.SoldCount != 3 || m.Median != 1200 || m.Low != 1200 || m.High != 3000 || len(m.Samples) != 4 {
		t.Fatalf("%+v", m)
	}
	if m := BuildAppMarket("category", items[:1]); m.Median != 0 || m.Count != 1 {
		t.Fatalf("1件では相場にしない: %+v", m)
	}
}

func TestReferencePrice(t *testing.T) {
	if ReferencePrice(AppMarket{Median: 2000}, 3000, 5000) != 2500 || ReferencePrice(AppMarket{}, 0, 5000) != 4500 || ReferencePrice(AppMarket{}, 1800, 5000) != 1800 {
		t.Fatal("参考価格")
	}
}

func TestSuccessProbability(t *testing.T) {
	buyer := func(p int) float64 {
		return SuccessProbability(SuccessInput{Role: RoleBuyer, Price: p, ListPrice: 3000, Reference: 2500, DaysListed: 10, Likes: 2})
	}
	if !(buyer(2000) < buyer(2300) && buyer(2300) < buyer(2700)) || buyer(3000) != 0.97 {
		t.Fatalf("高く頼むほど通りやすい: %v %v %v", buyer(2000), buyer(2300), buyer(2700))
	}
	if b := buyer(1000); b != 0.03 {
		t.Fatalf("極端な値下げはほぼ通らない: %v", b)
	}
	old := SuccessProbability(SuccessInput{Role: RoleBuyer, Price: 2300, ListPrice: 3000, Reference: 2500, DaysListed: 60})
	popular := SuccessProbability(SuccessInput{Role: RoleBuyer, Price: 2300, ListPrice: 3000, Reference: 2500, DaysListed: 10, Likes: 10})
	if !(old > buyer(2300) && popular < buyer(2300)) {
		t.Fatal("日数が経つと上がり、いいねが多いと下がる")
	}
	seller := func(p int) float64 {
		return SuccessProbability(SuccessInput{Role: RoleSeller, Price: p, ListPrice: 3000, Reference: 2500, Offer: 2200})
	}
	if !(seller(2800) < seller(2500) && seller(2500) < seller(2300)) || seller(2200) != 0.97 {
		t.Fatalf("売り手は希望額に寄るほど通りやすい: %v %v %v", seller(2800), seller(2500), seller(2300))
	}
}
