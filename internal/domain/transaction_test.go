package domain

import (
	"errors"
	"testing"
)

// 全状態×全操作×全役割を総当たりし、許可された5通り以外はすべて拒否されることを確認する。
func TestNextStatus_AllCombinations(t *testing.T) {
	allowed := map[transitionKey]TxStatus{
		{TxPaid, ActHandover, RoleSeller}:          TxHandedOver,
		{TxHandedOver, ActComplete, RoleBuyer}:     TxCompleted,
		{TxBuyerReviewed, ActComplete, RoleSeller}: TxCompleted, // 以前の流れで止まっている取引
		{TxPaid, ActCancel, RoleBuyer}:             TxCanceled,
		{TxPaid, ActCancel, RoleSeller}:            TxCanceled,
	}
	states := []TxStatus{TxPaid, TxHandedOver, TxBuyerReviewed, TxCompleted, TxCanceled}
	actions := []TxAction{ActHandover, ActComplete, ActCancel}
	roles := []Role{RoleBuyer, RoleSeller}

	for _, s := range states {
		for _, a := range actions {
			for _, r := range roles {
				got, err := NextStatus(s, a, r)
				want, ok := allowed[transitionKey{s, a, r}]
				if ok {
					if err != nil || got != want {
						t.Errorf("%s/%s/%s: got (%q,%v), want %q", s, a, r, got, err, want)
					}
				} else if !errors.Is(err, ErrConflict) {
					t.Errorf("%s/%s/%s: should be rejected, got %q", s, a, r, got)
				}
			}
		}
	}
}

func TestRoleOf(t *testing.T) {
	tx := &Transaction{BuyerID: "B", SellerID: "S"}
	if r, _ := tx.RoleOf("B"); r != RoleBuyer {
		t.Fatal("buyer")
	}
	if r, _ := tx.RoleOf("S"); r != RoleSeller {
		t.Fatal("seller")
	}
	if _, err := tx.RoleOf("X"); !errors.Is(err, ErrForbidden) {
		t.Fatal("stranger must be forbidden")
	}
}

func TestItemStatusAfter(t *testing.T) {
	cases := map[TxStatus]ItemStatus{
		TxPaid: ItemTrading, TxHandedOver: ItemTrading, TxBuyerReviewed: ItemTrading,
		TxCompleted: ItemSold, TxCanceled: ItemOnSale,
	}
	for in, want := range cases {
		if got := ItemStatusAfter(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestCanComment(t *testing.T) {
	want := map[TxStatus]bool{TxPaid: false, TxHandedOver: true, TxBuyerReviewed: true, TxCompleted: true, TxCanceled: false}
	for s, w := range want {
		if s.CanComment() != w {
			t.Errorf("%s: %v", s, !w)
		}
	}
}
