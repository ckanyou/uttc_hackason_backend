package domain

import "time"

type TxStatus string

const (
	TxPaid          TxStatus = "paid"
	TxHandedOver    TxStatus = "handed_over"
	TxBuyerReviewed TxStatus = "buyer_reviewed"
	TxCompleted     TxStatus = "completed"
	TxCanceled      TxStatus = "canceled"
)

type TxAction string

const (
	ActHandover TxAction = "handover" // 出品者: 発送した
	ActComplete TxAction = "complete" // 購入者: 受け取り完了（これで取引完了）
	ActCancel   TxAction = "cancel"   // 支払済の間だけ
)

type Role string

const (
	RoleBuyer  Role = "buyer"
	RoleSeller Role = "seller"
)

type Transaction struct {
	ID       string   `json:"id"`
	ItemID   string   `json:"itemId"`
	BuyerID  string   `json:"buyerId"`
	SellerID string   `json:"sellerId"`
	Price    int      `json:"price"`
	Status   TxStatus `json:"status"`
	// 購入のときに選んだ支払方法と配送先（当事者だけが見られる）
	PaymentMethod PaymentMethod `json:"paymentMethod"`
	// ShippingMethod は購入のときの商品の配送方法（あとで変わらないよう取引に写しておく）
	ShippingMethod ShippingMethod   `json:"shippingMethod"`
	Address        *ShippingAddress `json:"shippingAddress,omitempty"`
	// AddressHidden は匿名配送のため、出品者には配送先を見せていないこと
	AddressHidden bool `json:"addressHidden,omitempty"`
	// DeliveryPlace は以前の画面（手渡し）で選んだ受け取り場所。新しい取引では空
	DeliveryPlace string    `json:"deliveryPlace,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	// ExpectedPrice は購入画面に出ていた価格（保存しない。ストアが商品行をロックしたうえで照らし合わせる）
	ExpectedPrice int `json:"-"`
}

// ForViewer は見る人に合わせて配送先を隠す。匿名配送では出品者に購入者の氏名・住所を見せない。
func (t Transaction) ForViewer(userID string) Transaction {
	if t.ShippingMethod == ShipAnonymous && userID == t.SellerID && t.Address != nil {
		t.Address = nil
		t.AddressHidden = true
	}
	return t
}

// RoleOf はユーザーの取引上の役割を返す。当事者でなければ ErrForbidden。
func (t *Transaction) RoleOf(userID string) (Role, error) {
	switch userID {
	case t.BuyerID:
		return RoleBuyer, nil
	case t.SellerID:
		return RoleSeller, nil
	}
	return "", ErrForbidden
}

type transitionKey struct {
	from   TxStatus
	action TxAction
	role   Role
}

// transitions は取引で許される遷移の一覧。ここに無い組み合わせはすべて拒否する。
var transitions = map[transitionKey]TxStatus{
	{TxPaid, ActHandover, RoleSeller}:      TxHandedOver,
	{TxHandedOver, ActComplete, RoleBuyer}: TxCompleted,
	// 以前の流れ（購入者が評価済み）で止まっている取引は、出品者が完了にできる
	{TxBuyerReviewed, ActComplete, RoleSeller}: TxCompleted,
	{TxPaid, ActCancel, RoleBuyer}:             TxCanceled,
	{TxPaid, ActCancel, RoleSeller}:            TxCanceled,
}

// NextStatus は遷移後の状態を返す。許されない操作なら ErrConflict。
func NextStatus(from TxStatus, action TxAction, role Role) (TxStatus, error) {
	if to, ok := transitions[transitionKey{from, action, role}]; ok {
		return to, nil
	}
	return "", ErrConflict
}

// ItemStatusAfter は取引状態に対応する商品状態。
func ItemStatusAfter(s TxStatus) ItemStatus {
	switch s {
	case TxCompleted:
		return ItemSold
	case TxCanceled:
		return ItemOnSale
	default:
		return ItemTrading
	}
}
