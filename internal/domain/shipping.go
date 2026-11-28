package domain

import (
	"strings"
	"unicode/utf8"
)

// 配送の取り決め。一般的なフリマアプリと同じく、出品者が出品のときに決める。

// ShippingPayer は送料をどちらが払うか。
type ShippingPayer string

const (
	PayerSeller ShippingPayer = "seller" // 送料込み（出品者負担）
	PayerBuyer  ShippingPayer = "buyer"  // 着払い（購入者負担）
)

// ShippingMethod は配送の方法。
type ShippingMethod string

const (
	ShipAnonymous ShippingMethod = "anonymous" // 匿名配送（お互いに住所・氏名を知らせない）
	ShipPost      ShippingMethod = "post"      // 郵便（定形外・ゆうメールなど）
	ShipCourier   ShippingMethod = "courier"   // 宅配便
	ShipUndecided ShippingMethod = "undecided" // 未定（購入後に相談）
)

// ShipDays は発送までの日数。
type ShipDays string

const (
	Ship1to2 ShipDays = "1-2"
	Ship2to3 ShipDays = "2-3"
	Ship4to7 ShipDays = "4-7"
)

var (
	validPayers  = map[ShippingPayer]bool{PayerSeller: true, PayerBuyer: true}
	validMethods = map[ShippingMethod]bool{ShipAnonymous: true, ShipPost: true, ShipCourier: true, ShipUndecided: true}
	validDays    = map[ShipDays]bool{Ship1to2: true, Ship2to3: true, Ship4to7: true}
)

// Prefectures は都道府県（発送元・配送先の選択肢）。
var Prefectures = []string{
	"北海道", "青森県", "岩手県", "宮城県", "秋田県", "山形県", "福島県",
	"茨城県", "栃木県", "群馬県", "埼玉県", "千葉県", "東京都", "神奈川県",
	"新潟県", "富山県", "石川県", "福井県", "山梨県", "長野県", "岐阜県", "静岡県", "愛知県",
	"三重県", "滋賀県", "京都府", "大阪府", "兵庫県", "奈良県", "和歌山県",
	"鳥取県", "島根県", "岡山県", "広島県", "山口県",
	"徳島県", "香川県", "愛媛県", "高知県",
	"福岡県", "佐賀県", "長崎県", "熊本県", "大分県", "宮崎県", "鹿児島県", "沖縄県",
}

var validPrefectures = func() map[string]bool {
	m := make(map[string]bool, len(Prefectures))
	for _, p := range Prefectures {
		m[p] = true
	}
	return m
}()

// Shipping は商品ごとの配送の取り決め。
type Shipping struct {
	Payer  ShippingPayer  `json:"shippingPayer"`
	Method ShippingMethod `json:"shippingMethod"`
	From   string         `json:"shipFrom"` // 発送元の都道府県（空は未設定）
	Days   ShipDays       `json:"shipDays"`
}

// Normalize は未指定を既定値で埋めて検証する（以前の画面からの出品でも通るように）。
func (s *Shipping) Normalize() error {
	if s.Payer == "" {
		s.Payer = PayerSeller
	}
	if s.Method == "" {
		s.Method = ShipUndecided
	}
	if s.Days == "" {
		s.Days = Ship2to3
	}
	switch {
	case !validPayers[s.Payer]:
		return invalid("shippingPayer", "配送料の負担を選んでください")
	case !validMethods[s.Method]:
		return invalid("shippingMethod", "配送の方法を選んでください")
	case !validDays[s.Days]:
		return invalid("shipDays", "発送までの日数を選んでください")
	case s.From != "" && !validPrefectures[s.From]:
		return invalid("shipFrom", "発送元の地域を選んでください")
	case s.Method == ShipAnonymous && s.Payer != PayerSeller:
		// 匿名配送は送料をアプリ経由で払う前提なので、着払いにはできない（一般的なフリマアプリと同じ）
		return invalid("shippingMethod", "匿名配送は「送料込み」のときだけ選べます")
	}
	return nil
}

// ShippingAddress は配送先。購入者が購入のときに入力し、当事者だけが見られる（匿名配送なら出品者にも見せない）。
type ShippingAddress struct {
	Name       string `json:"name"`
	PostalCode string `json:"postalCode"` // 7桁の数字（ハイフンなしで保存）
	Prefecture string `json:"prefecture"`
	Address    string `json:"address"` // 市区町村・番地・建物名
}

const (
	MaxShipNameLen    = 50
	MaxShipAddressLen = 150
)

func (a *ShippingAddress) Validate() error {
	name, err := NormalizeMessage(a.Name)
	if err != nil || utf8.RuneCountInString(name) > MaxShipNameLen || strings.ContainsAny(name, "\n") {
		return invalid("name", "お名前を50文字以内で入力してください")
	}
	postal := normalizePostal(a.PostalCode)
	if len(postal) != 7 {
		return invalid("postalCode", "郵便番号は7桁の数字で入力してください")
	}
	if !validPrefectures[a.Prefecture] {
		return invalid("prefecture", "都道府県を選んでください")
	}
	addr, err := NormalizeMessage(a.Address)
	if err != nil || utf8.RuneCountInString(addr) > MaxShipAddressLen {
		return invalid("address", "住所を150文字以内で入力してください")
	}
	a.Name, a.PostalCode, a.Address = name, postal, strings.ReplaceAll(addr, "\n", " ")
	return nil
}

// normalizePostal は「123-4567」「１２３４５６７」を「1234567」にする。数字以外が混ざれば空を返す。
func normalizePostal(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= '０' && r <= '９':
			b.WriteRune('0' + (r - '０'))
		case r == '-' || r == '－' || r == 'ー' || r == ' ':
		default:
			return ""
		}
	}
	return b.String()
}
