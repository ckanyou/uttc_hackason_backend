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

// Profile は他人にも見せるプロフィール。User の項目に、取引コメントの数と取引の実績を足したもの。
type Profile struct {
	User
	Comments int `json:"comments"` // 受け取った取引コメントの数
	Sold     int `json:"sold"`     // 出品者として取引を完了した数
	OnSale   int `json:"onSale"`   // いま出品中の数
	// Followers・Following はフォローされている人数・フォローしている人数
	Followers int `json:"followers"`
	Following int `json:"following"`
}

// ReceivedReview は受け取った取引コメント1件（プロフィールに並べる。誰でも読める）。
type ReceivedReview struct {
	ID               string    `json:"id"`
	Comment          string    `json:"comment"`
	ReviewerID       string    `json:"reviewerId"`
	ReviewerNickname string    `json:"reviewerNickname"`
	ItemTitle        string    `json:"itemTitle"`
	As               Role      `json:"as"` // 評価された人の立場（出品者として / 購入者として）
	CreatedAt        time.Time `json:"createdAt"`
}
