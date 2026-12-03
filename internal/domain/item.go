package domain

import (
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type ItemStatus string

const (
	ItemDraft   ItemStatus = "draft"
	ItemOnSale  ItemStatus = "on_sale"
	ItemTrading ItemStatus = "trading"
	ItemSold    ItemStatus = "sold"
	ItemHidden  ItemStatus = "hidden"
)

type Condition string

const (
	CondNew     Condition = "new"
	CondLikeNew Condition = "like_new"
	CondGood    Condition = "good"
	CondFair    Condition = "fair"
	CondPoor    Condition = "poor"
	CondBad     Condition = "bad"
)

var validConditions = map[Condition]bool{
	CondNew: true, CondLikeNew: true, CondGood: true, CondFair: true, CondPoor: true, CondBad: true,
}

const (
	MinPrice      = 300
	MaxPrice      = 9_999_999
	MaxTitleLen   = 80
	MaxDescLen    = 3000
	MaxImages     = 4
	MaxCourseCode = 32
)

type Item struct {
	ID          string     `json:"id"`
	SellerID    string     `json:"sellerId"`
	CategoryID  string     `json:"categoryId"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Price       int        `json:"price"`
	Condition   Condition  `json:"condition"`
	Status      ItemStatus `json:"status"`
	Campus      string     `json:"campus,omitempty"`
	CourseCode  string     `json:"courseCode,omitempty"`
	LikeCount   int        `json:"likeCount"`
	Shipping
	Images []string `json:"images"`
	// Thumbnail は一覧用の小さい画像（1枚目を長辺480pxに縮めたもの）。無ければ一覧は1枚目をそのまま使う
	Thumbnail string `json:"thumbnail,omitempty"`
	// SaleType は売り方。オークションのときは Auction に状態が入り、Price は現在の価格
	SaleType SaleType `json:"saleType"`
	Auction  *Auction `json:"auction,omitempty"`
	// Tags は表示用のタグ。TagRows は保存するときの形（検索用の鍵つき。JSON には出さない）
	Tags      []string  `json:"tags"`
	TagRows   []ItemTag `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ItemSummary は一覧用の軽い表現（必要な項目だけ返して転送量を減らす）。
type ItemSummary struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Price     int        `json:"price"`
	Status    ItemStatus `json:"status"`
	Thumbnail string     `json:"thumbnail"`
	LikeCount int        `json:"likeCount"`
	CreatedAt time.Time  `json:"createdAt"`
	// オークションのときだけ入る（定額の商品では JSON に出さない）
	Auction  bool       `json:"auction,omitempty"`
	EndsAt   *time.Time `json:"endsAt,omitempty"`
	BidCount int        `json:"bidCount,omitempty"`
	// CategoryID・Condition・Payer はおすすめの計算に使う（一覧の JSON には出さない。通信量を増やさない）
	CategoryID string        `json:"-"`
	Condition  Condition     `json:"-"`
	Payer      ShippingPayer `json:"-"`
}

// NewItemInput は出品フォームの入力。
type NewItemInput struct {
	CategoryID  string    `json:"categoryId"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Price       int       `json:"price"`
	Condition   Condition `json:"condition"`
	Campus      string    `json:"campus"`
	CourseCode  string    `json:"courseCode"`
	Images      []string  `json:"images"`
	Shipping
	// Thumbnail は任意。1枚目の画像を一覧用に縮めたもの（自分たちのストレージの URL だけ）
	Thumbnail string `json:"thumbnail"`
	// SaleType は売り方（空なら定額）。オークションでは Price が開始価格、AuctionMinutes が期間
	SaleType       SaleType `json:"saleType"`
	AuctionMinutes int      `json:"auctionMinutes"`
	// Tags は出品者が付けるタグ（最大10個）。編集で省略（null）なら今のタグのまま
	Tags []string `json:"tags"`
}

var validCampus = map[string]bool{"": true, "komaba": true, "hongo": true, "kashiwa": true}

// ImageURLChecker は画像URLが自分たちのストレージのものか判定する（外部URLの埋め込みを防ぐ）。
type ImageURLChecker func(raw string) bool

// Validate は入力を正規化して検証する。
func (in *NewItemInput) Validate(isOwnImage ImageURLChecker) error {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.CourseCode = strings.TrimSpace(in.CourseCode)

	if n := utf8.RuneCountInString(in.Title); n == 0 || n > MaxTitleLen {
		return invalid("title", "1〜80文字で入力してください")
	}
	if utf8.RuneCountInString(in.Description) > MaxDescLen {
		return invalid("description", "3000文字以内で入力してください")
	}
	if in.Price < MinPrice || in.Price > MaxPrice {
		return invalid("price", "300〜9,999,999円で入力してください")
	}
	switch in.SaleType {
	case "", SaleFixed:
		in.SaleType, in.AuctionMinutes = SaleFixed, 0
	case SaleAuction:
		if !AuctionMinutes[in.AuctionMinutes] {
			return invalid("auctionMinutes", "オークションの期間を選んでください")
		}
	default:
		return invalid("saleType", "売り方が不正です")
	}
	if in.Tags != nil {
		tags, err := ValidateTags(in.Tags)
		if err != nil {
			return err
		}
		in.Tags = tags
	}
	if !validConditions[in.Condition] {
		return invalid("condition", "商品の状態が不正です")
	}
	if !validCampus[in.Campus] {
		return invalid("campus", "キャンパスが不正です")
	}
	if len(in.CourseCode) > MaxCourseCode {
		return invalid("courseCode", "授業コードが長すぎます")
	}
	if err := in.Normalize(); err != nil {
		return err
	}
	if !IsValidID(in.CategoryID) {
		return invalid("categoryId", "カテゴリが不正です")
	}
	if len(in.Images) == 0 || len(in.Images) > MaxImages {
		return invalid("images", "画像は1〜4枚です")
	}
	if in.Thumbnail != "" {
		u, err := url.Parse(in.Thumbnail)
		if err != nil || u.Scheme != "https" || len(in.Thumbnail) > 1024 || (isOwnImage != nil && !isOwnImage(in.Thumbnail)) {
			return invalid("thumbnail", "画像が不正です")
		}
	}
	for _, img := range in.Images {
		u, err := url.Parse(img)
		if err != nil || u.Scheme != "https" || (isOwnImage != nil && !isOwnImage(img)) {
			return invalid("images", "画像URLが不正です")
		}
	}
	return nil
}

// Conditions は状態の選択肢（良い順）。
func Conditions() []Condition {
	return []Condition{CondNew, CondLikeNew, CondGood, CondFair, CondPoor, CondBad}
}
