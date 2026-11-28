package domain

import (
	"strings"
	"time"
	"unicode/utf8"
)

const MaxBioLen = 300

// ProfileInput はプロフィールの編集内容。avatarUrl は空（画像なし）か、自分たちのストレージの URL だけ。
type ProfileInput struct {
	Nickname  string `json:"nickname"`
	Bio       string `json:"bio"`
	AvatarURL string `json:"avatarUrl"`
}

func (in *ProfileInput) Validate(isOwnImage ImageURLChecker) error {
	in.Nickname = strings.TrimSpace(in.Nickname)
	if n := utf8.RuneCountInString(in.Nickname); n == 0 || n > 20 {
		return invalid("nickname", "1〜20文字で入力してください")
	}
	if in.Bio = strings.TrimSpace(strings.ReplaceAll(in.Bio, "\r\n", "\n")); in.Bio != "" {
		b, err := NormalizeMessage(in.Bio) // DM と同じく制御文字を拒否
		if err != nil {
			return invalid("bio", "使えない文字が含まれています")
		}
		if utf8.RuneCountInString(b) > MaxBioLen {
			return invalid("bio", "300文字以内で入力してください")
		}
		in.Bio = b
	}
	if in.AvatarURL != "" && (len(in.AvatarURL) > 1024 || !isOwnImage(in.AvatarURL)) {
		return invalid("avatarUrl", "画像が不正です")
	}
	return nil
}

// Ratings は受け取った評価の数（3段階）。
type Ratings struct {
	Good   int `json:"good"`
	Normal int `json:"normal"`
	Bad    int `json:"bad"`
}

// Profile は他人にも見せるプロフィール。User の項目に、評価と取引の実績を足したもの。
type Profile struct {
	User
	Ratings Ratings `json:"ratings"`
	Sold    int     `json:"sold"`   // 出品者として取引を完了した数
	OnSale  int     `json:"onSale"` // いま出品中の数
}

// ReceivedReview は受け取った評価1件（プロフィールに並べる）。
type ReceivedReview struct {
	ID               string    `json:"id"`
	Rating           int       `json:"rating"`
	Comment          string    `json:"comment"`
	ReviewerID       string    `json:"reviewerId"`
	ReviewerNickname string    `json:"reviewerNickname"`
	ItemTitle        string    `json:"itemTitle"`
	As               Role      `json:"as"` // 評価された人の立場（出品者として / 購入者として）
	CreatedAt        time.Time `json:"createdAt"`
}
