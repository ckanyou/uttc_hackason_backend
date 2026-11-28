package domain

import (
	"strings"
	"testing"
)

var addr = ShippingAddress{Name: " 山田 太郎 ", PostalCode: "１２３-4567", Prefecture: "東京都", Address: "千代田区千代田1-1\r\nサンプル101"}

func TestPurchaseInputValidate(t *testing.T) {
	ok := PurchaseInput{PaymentMethod: PayCard, Address: addr}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok.Address.Name != "山田 太郎" || ok.Address.PostalCode != "1234567" || ok.Address.Address != "千代田区千代田1-1 サンプル101" {
		t.Fatalf("not normalized: %+v", ok.Address)
	}
	mod := func(f func(*PurchaseInput)) PurchaseInput {
		in := PurchaseInput{PaymentMethod: PayBank, Address: addr}
		f(&in)
		return in
	}
	bad := []PurchaseInput{
		mod(func(in *PurchaseInput) { in.PaymentMethod = "" }),
		mod(func(in *PurchaseInput) { in.PaymentMethod = PayCash }), // 以前の値は新しい購入では選べない
		mod(func(in *PurchaseInput) { in.Address.Name = "   " }),
		mod(func(in *PurchaseInput) { in.Address.Name = strings.Repeat("あ", MaxShipNameLen+1) }),
		mod(func(in *PurchaseInput) { in.Address.PostalCode = "123-456" }),
		mod(func(in *PurchaseInput) { in.Address.PostalCode = "12a4567" }),
		mod(func(in *PurchaseInput) { in.Address.Prefecture = "東京" }),
		mod(func(in *PurchaseInput) { in.Address.Address = "" }),
		mod(func(in *PurchaseInput) { in.Address.Address = strings.Repeat("あ", MaxShipAddressLen+1) }),
		mod(func(in *PurchaseInput) { in.Address.Address = "千代田\x00" }),
	}
	for i, in := range bad {
		if err := in.Validate(); err == nil {
			t.Errorf("#%d %+v must be rejected", i, in)
		}
	}
}

func TestShippingNormalize(t *testing.T) {
	var s Shipping
	if err := s.Normalize(); err != nil || s.Payer != PayerSeller || s.Method != ShipUndecided || s.Days != Ship2to3 {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	bad := []Shipping{
		{Payer: "both"},
		{Method: "drone"},
		{Days: "10"},
		{From: "東京"},
		{Payer: PayerBuyer, Method: ShipAnonymous}, // 匿名配送は着払いにできない
	}
	for _, b := range bad {
		if err := b.Normalize(); err == nil {
			t.Errorf("%+v must be rejected", b)
		}
	}
	ok := Shipping{Payer: PayerBuyer, Method: ShipCourier, From: "大阪府", Days: Ship4to7}
	if err := ok.Normalize(); err != nil {
		t.Fatal(err)
	}
}

func TestForViewerHidesAddressFromSellerOnAnonymous(t *testing.T) {
	a := addr
	tx := Transaction{BuyerID: "b", SellerID: "s", ShippingMethod: ShipAnonymous, Address: &a}
	if v := tx.ForViewer("s"); v.Address != nil || !v.AddressHidden {
		t.Fatal("seller must not see the address on anonymous shipping")
	}
	if v := tx.ForViewer("b"); v.Address == nil || v.AddressHidden {
		t.Fatal("buyer must see own address")
	}
	tx.ShippingMethod = ShipCourier
	if v := tx.ForViewer("s"); v.Address == nil {
		t.Fatal("seller needs the address to ship")
	}
}
