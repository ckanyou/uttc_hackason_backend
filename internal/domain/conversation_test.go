package domain

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeMessage(t *testing.T) {
	ok := map[string]string{
		"  こんにちは  ":               "こんにちは",
		"1行目\r\n2行目":              "1行目\n2行目",
		"タブ\tも可":                  "タブ\tも可",
		strings.Repeat("あ", 1000): strings.Repeat("あ", 1000),
	}
	for in, want := range ok {
		got, err := NormalizeMessage(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q err %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "   ", strings.Repeat("あ", 1001), "ベル\a", "向き\u202Eを反転", "隔離\u2066"} {
		if _, err := NormalizeMessage(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestPreview(t *testing.T) {
	if got := Preview("1行目\n\n  2行目"); got != "1行目 2行目" {
		t.Errorf("got %q", got)
	}
	long := Preview(strings.Repeat("あ", 150))
	if n := len([]rune(long)); n != PreviewLen || !strings.HasSuffix(long, "…") {
		t.Errorf("len %d %q", n, long)
	}
}

func TestUnreadFor(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	c := Conversation{BuyerID: "b", SellerID: "s", LastSenderID: "b", LastMessageAt: t1, BuyerReadAt: &t1}
	if c.UnreadFor("b") {
		t.Error("自分が送った最後のメッセージは未読にならない")
	}
	if !c.UnreadFor("s") {
		t.Error("相手が一度も読んでいなければ未読")
	}
	c.SellerReadAt = &t0
	if !c.UnreadFor("s") {
		t.Error("読んだ後に届いたら未読")
	}
	c.SellerReadAt = &t1
	if c.UnreadFor("s") || c.UnreadFor("stranger") {
		t.Error("読んだ後は既読、当事者以外は常に false")
	}
	if (Conversation{BuyerID: "b", SellerID: "s"}).UnreadFor("s") {
		t.Error("メッセージがなければ未読ではない")
	}
}

func TestReviewInput(t *testing.T) {
	ok := ReviewInput{Rating: 3, Comment: "  良い取引でした  "}
	if err := ok.Validate(); err != nil || ok.Comment != "良い取引でした" {
		t.Fatalf("%+v %v", ok, err)
	}
	for _, bad := range []ReviewInput{{Rating: 0}, {Rating: 4}, {Rating: 2, Comment: strings.Repeat("あ", 501)}, {Rating: 2, Comment: "向き\u202Eを反転"}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
}

func TestWaitingOn(t *testing.T) {
	cases := map[TxStatus]Role{TxPaid: RoleSeller, TxHandedOver: RoleBuyer, TxBuyerReviewed: RoleSeller, TxCompleted: "", TxCanceled: ""}
	for s, want := range cases {
		if got := s.WaitingOn(); got != want {
			t.Errorf("%s: got %q want %q", s, got, want)
		}
	}
}
