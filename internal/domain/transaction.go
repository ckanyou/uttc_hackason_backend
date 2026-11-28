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
	ActHandover TxAction = "handover" // 出品者: 受け渡し完了
	ActReview   TxAction = "review"   // 購入者→出品者の順に評価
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
	// 購入のときに選んだ支払方法と受け取り場所（当事者だけが見られる）
	PaymentMethod PaymentMethod `json:"paymentMethod"`
	DeliveryPlace string        `json:"deliveryPlace"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`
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
	{TxPaid, ActHandover, RoleSeller}:        TxHandedOver,
	{TxHandedOver, ActReview, RoleBuyer}:     TxBuyerReviewed,
	{TxBuyerReviewed, ActReview, RoleSeller}: TxCompleted,
	{TxPaid, ActCancel, RoleBuyer}:           TxCanceled,
	{TxPaid, ActCancel, RoleSeller}:          TxCanceled,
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
