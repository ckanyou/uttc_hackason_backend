package domain

import (
	"strings"
	"testing"
)

func TestPurchaseInputValidate(t *testing.T) {
	ok := PurchaseInput{PaymentMethod: PayCash, DeliveryPlace: "  駒場キャンパス\r\n正門前 "}
	if err := ok.Validate(); err != nil || ok.DeliveryPlace != "駒場キャンパス\n正門前" {
		t.Fatalf("ok: %q %v", ok.DeliveryPlace, err)
	}
	bad := []PurchaseInput{
		{PaymentMethod: "", DeliveryPlace: "駒場"},
		{PaymentMethod: "credit", DeliveryPlace: "駒場"},
		{PaymentMethod: PayApp, DeliveryPlace: "   "},
		{PaymentMethod: PayBank, DeliveryPlace: strings.Repeat("あ", MaxDeliveryPlaceLen+1)},
		{PaymentMethod: PayBank, DeliveryPlace: "駒場\x00"},
	}
	for _, in := range bad {
		if err := in.Validate(); err == nil {
			t.Errorf("%+v must be rejected", in)
		}
	}
}
