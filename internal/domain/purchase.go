package domain

import "unicode/utf8"

// PaymentMethod は支払方法。アプリでは決済しない（当事者どうしで受け渡しのときに支払う）ので、取り決めの記録として持つ。
type PaymentMethod string

const (
	PayCash PaymentMethod = "cash" // 受け渡しのときに現金
	PayApp  PaymentMethod = "app"  // 送金アプリ（PayPay など）
	PayBank PaymentMethod = "bank" // 銀行振込
)

var validPayments = map[PaymentMethod]bool{PayCash: true, PayApp: true, PayBank: true}

const MaxDeliveryPlaceLen = 100

// PurchaseInput は購入のときに選ぶもの。
type PurchaseInput struct {
	PaymentMethod PaymentMethod `json:"paymentMethod"`
	DeliveryPlace string        `json:"deliveryPlace"` // 受け取り場所（学内の場所など）
}

func (in *PurchaseInput) Validate() error {
	if !validPayments[in.PaymentMethod] {
		return invalid("paymentMethod", "支払方法を選んでください")
	}
	p, err := NormalizeMessage(in.DeliveryPlace) // 前後の空白・改行を整え、制御文字を拒否
	if err != nil {
		return invalid("deliveryPlace", "受け取り場所を入力してください")
	}
	if utf8.RuneCountInString(p) > MaxDeliveryPlaceLen {
		return invalid("deliveryPlace", "100文字以内で入力してください")
	}
	in.DeliveryPlace = p
	return nil
}
