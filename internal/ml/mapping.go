package ml

import "github.com/ckanyou/uttc_hackason_backend/internal/domain"

// アプリのカテゴリ（db/migrations の 000005）を、MerRec の最上位カテゴリ（c0）に対応づける。
// MerRec の c0 は Women, Men, Toys & Collectibles, Kids, Electronics, Home, Beauty, Vintage & collectibles,
// Books, Other, Sports & outdoors, Handmade, Garden & Outdoor, Office, Arts & Crafts, Pet Supplies, Tools。
var categoryMap = map[string]string{
	"01JD0000000000000000000001": "Books",               // 本・雑誌・漫画
	"01JD0000000000000000000002": "Toys & Collectibles", // おもちゃ・ホビー・グッズ
	"01JD0000000000000000000003": "Electronics",         // 家電・スマホ・カメラ
	"01JD0000000000000000000004": "Handmade",            // ハンドメイド
	"01JD0000000000000000000005": "Home",                // インテリア・住まい・小物
	"01JD0000000000000000000006": "Women",               // ファッション（いちばん大きい Women を代表にする）
	"01JD0000000000000000000007": "Electronics",         // 音楽・ゲーム・映像（MerRec ではゲーム機・ソフトは Electronics の下）
	"01JD0000000000000000000008": "Other",               // その他
	"01JD0000000000000000000009": "Sports & outdoors",   // スポーツ・レジャー
	"01JD000000000000000000000A": "Beauty",              // コスメ・香水・美容
	"01JD000000000000000000000B": "Kids",                // ベビー・キッズ
}

// conditionMap はアプリの状態（6段階）を MerRec の 1〜5 に対応づける。
var conditionMap = map[domain.Condition]int{
	"new": 1, "like_new": 2, "good": 3, "fair": 4, "poor": 5, "bad": 5,
}

// Category はアプリのカテゴリ ID に対応する MerRec のカテゴリ名（モデルにあるもの）。無ければ "", false。
func (m *Models) Category(categoryID string) (string, bool) {
	c, ok := categoryMap[categoryID]
	if !ok {
		return "", false
	}
	_, ok = m.Sellability.catIndex[c]
	return c, ok
}

// Condition はアプリの状態を MerRec の 1〜5 にする。分からなければ 3（Good）。
func Condition(c domain.Condition) int {
	if v, ok := conditionMap[c]; ok {
		return v
	}
	return 3
}
