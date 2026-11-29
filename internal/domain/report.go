package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrBlocked は、相手にブロックされている（または自分がブロックしている）ために操作できないこと。
// 画面で「この出品者とは取引できません」と出し分けるため、ErrForbidden とは分ける。
var ErrBlocked = errors.New("blocked")

// ReportTarget は通報の対象の種類。
type ReportTarget string

const (
	ReportItem ReportTarget = "item"
	ReportUser ReportTarget = "user"
)

// ReportReason は通報の理由（一般的なフリマアプリと同じ程度の粒度）。
type ReportReason string

const (
	ReasonProhibited    ReportReason = "prohibited"    // 出品が禁止されているもの
	ReasonCounterfeit   ReportReason = "counterfeit"   // 偽物・コピー品の疑い
	ReasonFraud         ReportReason = "fraud"         // 詐欺・外部への誘導の疑い
	ReasonInappropriate ReportReason = "inappropriate" // 不適切な画像・文章
	ReasonHarassment    ReportReason = "harassment"    // 嫌がらせ・迷惑な行為
	ReasonOther         ReportReason = "other"
)

var validReasons = map[ReportReason]bool{
	ReasonProhibited: true, ReasonCounterfeit: true, ReasonFraud: true,
	ReasonInappropriate: true, ReasonHarassment: true, ReasonOther: true,
}

const (
	MaxReportDetailLen = 500
	// ReportHideThreshold は、別々の人からこの数だけ通報された出品中の商品を自動で非公開にする数。
	// 1人の通報で消せると嫌がらせに使われるので、複数人の一致を条件にする。
	ReportHideThreshold = 3
)

// ReportInput は通報の入力。
type ReportInput struct {
	TargetType ReportTarget `json:"targetType"`
	TargetID   string       `json:"targetId"`
	Reason     ReportReason `json:"reason"`
	Detail     string       `json:"detail"`
}

func (in *ReportInput) Validate() error {
	if in.TargetType != ReportItem && in.TargetType != ReportUser {
		return invalid("targetType", "item か user です")
	}
	if !IsValidID(in.TargetID) {
		return invalid("targetId", "対象が正しくありません")
	}
	if !validReasons[in.Reason] {
		return invalid("reason", "理由を選んでください")
	}
	in.Detail = strings.TrimSpace(in.Detail)
	if !utf8.ValidString(in.Detail) || utf8.RuneCountInString(in.Detail) > MaxReportDetailLen {
		return invalid("detail", "詳しい内容は500文字以内です")
	}
	if in.Reason == ReasonOther && in.Detail == "" {
		return invalid("detail", "「その他」のときは内容を書いてください")
	}
	return nil
}

// Report は通報の記録。同じ人が同じ対象を通報できるのは1回。
type Report struct {
	ID         string
	ReporterID string
	TargetType ReportTarget
	TargetID   string
	Reason     ReportReason
	Detail     string
	CreatedAt  time.Time
}

// BlockedUser はブロックした相手（マイページの一覧用）。
type BlockedUser struct {
	ID        string    `json:"id"`
	Nickname  string    `json:"nickname"`
	AvatarURL string    `json:"avatarUrl,omitempty"`
	BlockedAt time.Time `json:"blockedAt"`
}

// FollowedUser はフォローしている相手（「フォロー中」のページ用）。
type FollowedUser struct {
	ID         string    `json:"id"`
	Nickname   string    `json:"nickname"`
	AvatarURL  string    `json:"avatarUrl,omitempty"`
	OnSale     int       `json:"onSale"` // いま出品中の数
	FollowedAt time.Time `json:"followedAt"`
}
