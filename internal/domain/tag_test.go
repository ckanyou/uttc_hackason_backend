package domain

import (
	"errors"
	"slices"
	"testing"
)

func TestNormalizeTag(t *testing.T) {
	same := [][]string{
		{"iPhone", "ｉＰｈｏｎｅ", "IPHONE", "#iphone", " i phone "},
		{"アイフォン", "あいふぉん", "ｱｲﾌｫﾝ"},
		{"コンピューター", "コンピュータ", "こんぴゅーた"},
		{"ヴァイオリン", "バイオリン", "ﾊﾞｲｵﾘﾝ"},
		{"Tシャツ", "ｔしゃつ", "T-シャツ", "T・シャツ"},
		{"線形代数", "線形 代数"},
		{"ポケモン", "ﾎﾟｹﾓﾝ"},
	}
	for _, g := range same {
		for _, s := range g[1:] {
			if NormalizeTag(s) != NormalizeTag(g[0]) {
				t.Errorf("%q → %q, %q → %q", g[0], NormalizeTag(g[0]), s, NormalizeTag(s))
			}
		}
	}
	if NormalizeTag("ー・ー") != "" || NormalizeTag("線形代数") == NormalizeTag("線形") {
		t.Fatal("記号だけは空・違う語は違う形")
	}
}

func TestValidateTags(t *testing.T) {
	got, err := ValidateTags([]string{" #教科書 ", "きょうかしょ", "キョウカショ", "", "数学"})
	if err != nil || !slices.Equal(got, []string{"教科書", "きょうかしょ", "数学"}) {
		// 「教科書」と「きょうかしょ」は漢字とかなで別の形（読みは AI の別名で結ぶ）
		t.Fatalf("%v %v", got, err)
	}
	var ve *ValidationError
	if _, err := ValidateTags([]string{"<script>"}); !errors.As(err, &ve) {
		t.Fatal("山かっこは弾く")
	}
	long := make([]string, MaxTags+1)
	for i := range long {
		long[i] = string(rune('a' + i))
	}
	if _, err := ValidateTags(long); !errors.As(err, &ve) {
		t.Fatal("多すぎ")
	}
	if _, err := ValidateTags([]string{"あいうえおかきくけこさしすせそたちつてとな"}); !errors.As(err, &ve) {
		t.Fatal("長すぎ")
	}
}

func TestTagKeysAndBuiltin(t *testing.T) {
	keys := TagKeys("アイフォン", BuiltinAliases("アイフォン"))
	for _, want := range []string{"あいふぉん", "iphone", "あいほん"} {
		if !slices.Contains(keys, want) {
			t.Fatalf("%v に %s が無い", keys, want)
		}
	}
	if BuiltinAliases("ｉＰｈｏｎｅ") == nil || BuiltinAliases("知らない語") != nil {
		t.Fatal("辞書の引き方")
	}
}
