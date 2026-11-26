package domain

import (
	"strings"
	"time"
	"unicode/utf8"
)

type User struct {
	ID          string    `json:"id"`
	FirebaseUID string    `json:"-"` // 外部に出さない
	Nickname    string    `json:"nickname"`
	AvatarURL   string    `json:"avatarUrl,omitempty"`
	Campus      string    `json:"campus,omitempty"`
	Bio         string    `json:"bio,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

type Category struct {
	ID        string `json:"id"`
	ParentID  string `json:"parentId,omitempty"`
	Name      string `json:"name"`
	SortOrder int    `json:"sortOrder"`
}

type RegisterInput struct {
	Nickname string `json:"nickname"`
	Campus   string `json:"campus"`
}

func (in *RegisterInput) Validate() error {
	in.Nickname = strings.TrimSpace(in.Nickname)
	if n := utf8.RuneCountInString(in.Nickname); n == 0 || n > 20 {
		return invalid("nickname", "1〜20文字で入力してください")
	}
	if !validCampus[in.Campus] {
		return invalid("campus", "キャンパスが不正です")
	}
	return nil
}
