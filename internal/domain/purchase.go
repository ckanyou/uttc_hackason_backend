package domain

// PaymentMethod は支払方法。一般的なフリマアプリと同じ選択肢を出す。
// このアプリは実際の決済はしない（デモ）ので、選んだ方法を記録するだけ。カード番号などは受け取らない。
type PaymentMethod string

const (
	PayCard        PaymentMethod = "card"        // クレジットカード
	PayConvenience PaymentMethod = "convenience" // コンビニ払い
	PayCarrier     PaymentMethod = "carrier"     // キャリア決済
	PayBank        PaymentMethod = "bank"        // 銀行振込
	// 以前の画面（手渡し前提）の値。表示のために残し、新しい購入では選べない
	PayCash PaymentMethod = "cash"
	PayApp  PaymentMethod = "app"
)

var validPayments = map[PaymentMethod]bool{PayCard: true, PayConvenience: true, PayCarrier: true, PayBank: true}

// PurchaseInput は購入のときに選ぶもの。
type PurchaseInput struct {
	PaymentMethod PaymentMethod   `json:"paymentMethod"`
	Address       ShippingAddress `json:"shippingAddress"`
	// ExpectedPrice は購入画面に出ていた価格。0 でなければ、その価格のときだけ買える（途中で値上げされたら止める）
	ExpectedPrice int `json:"expectedPrice"`
}

func (in *PurchaseInput) Validate() error {
	if !validPayments[in.PaymentMethod] {
		return invalid("paymentMethod", "支払方法を選んでください")
	}
	if in.ExpectedPrice < 0 {
		return invalid("expectedPrice", "価格が不正です")
	}
	return in.Address.Validate()
}
