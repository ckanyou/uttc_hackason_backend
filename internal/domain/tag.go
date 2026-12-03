package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// タグ: 出品者が自由に付ける短い語（例「iPhone」「教養学部」「線形代数」）。
//
// 表記ゆれの吸収は2段構え:
//  1. NormalizeTag で「見た目の違い」をそろえる（全角/半角・大文字/小文字・カタカナ/ひらがな・記号・空白・語尾の長音）。
//     「ｉＰｈｏｎｅ」「iphone」「IPHONE」、「アイフォン」「あいふぉん」「ｱｲﾌｫﾝ」はそれぞれ同じ形になる
//  2. 「書き方そのものが違う」もの（iPhone と アイフォン、PC と パソコン）は、タグごとの言い換え（別名）で結ぶ。
//     別名は組み込みの辞書と AI から得て、商品ごとの検索用の鍵（ItemTag.Keys）に入れておく
const (
	MaxTags        = 10
	MaxTagRunes    = 20
	MaxTagAliases  = 6
	maxNormRunes   = 40
	TagSourceUser  = "seller"
	TagSourceAI    = "ai"
	MaxSuggestTags = 6
)

// ItemTag は商品に付いたタグ1つ。Keys は検索で一致させる正規化済みの語（Norm と別名の Norm）。
type ItemTag struct {
	Label string
	Norm  string
	Keys  []string
}

// TagCount はタグの候補（入力補完・人気のタグ）。
type TagCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// halfKana は半角カタカナ → 全角カタカナ。濁点・半濁点は後ろの文字と合わせる。
var halfKana = map[rune]rune{
	'ｦ': 'ヲ', 'ｧ': 'ァ', 'ｨ': 'ィ', 'ｩ': 'ゥ', 'ｪ': 'ェ', 'ｫ': 'ォ', 'ｬ': 'ャ', 'ｭ': 'ュ', 'ｮ': 'ョ', 'ｯ': 'ッ', 'ｰ': 'ー',
	'ｱ': 'ア', 'ｲ': 'イ', 'ｳ': 'ウ', 'ｴ': 'エ', 'ｵ': 'オ', 'ｶ': 'カ', 'ｷ': 'キ', 'ｸ': 'ク', 'ｹ': 'ケ', 'ｺ': 'コ',
	'ｻ': 'サ', 'ｼ': 'シ', 'ｽ': 'ス', 'ｾ': 'セ', 'ｿ': 'ソ', 'ﾀ': 'タ', 'ﾁ': 'チ', 'ﾂ': 'ツ', 'ﾃ': 'テ', 'ﾄ': 'ト',
	'ﾅ': 'ナ', 'ﾆ': 'ニ', 'ﾇ': 'ヌ', 'ﾈ': 'ネ', 'ﾉ': 'ノ', 'ﾊ': 'ハ', 'ﾋ': 'ヒ', 'ﾌ': 'フ', 'ﾍ': 'ヘ', 'ﾎ': 'ホ',
	'ﾏ': 'マ', 'ﾐ': 'ミ', 'ﾑ': 'ム', 'ﾒ': 'メ', 'ﾓ': 'モ', 'ﾔ': 'ヤ', 'ﾕ': 'ユ', 'ﾖ': 'ヨ',
	'ﾗ': 'ラ', 'ﾘ': 'リ', 'ﾙ': 'ル', 'ﾚ': 'レ', 'ﾛ': 'ロ', 'ﾜ': 'ワ', 'ﾝ': 'ン',
}

// ヴ行は「ば行」にそろえる（ヴァイオリン = バイオリン）
var vu = strings.NewReplacer("ゔぁ", "ば", "ゔぃ", "び", "ゔぇ", "べ", "ゔぉ", "ぼ", "ゔ", "ぶ")

// NormalizeTag は表記ゆれをそろえた比較用の形を返す。空なら比較に使わない。
func NormalizeTag(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r >= '！' && r <= '～': // 全角英数・記号 → 半角
			r -= 0xFEE0
		case r == '　':
			r = ' '
		}
		if k, ok := halfKana[r]; ok { // 半角カナ（＋濁点・半濁点）
			r = k
			if i+1 < len(rs) && (rs[i+1] == 'ﾞ' || rs[i+1] == 'ﾟ') {
				r = withMark(r, rs[i+1] == 'ﾟ')
				i++
			}
		}
		if r >= 'ァ' && r <= 'ヶ' { // カタカナ → ひらがな（ヵヶ も）
			r -= 0x60
		}
		r = unicode.ToLower(r)
		// 空白・記号（・-_ / . など）は区切りの違いなので落とす。長音は語尾だけ落とす（下で）
		if unicode.IsSpace(r) || (unicode.IsPunct(r) && r != 'ー') || unicode.IsSymbol(r) || r == '#' {
			continue
		}
		b.WriteRune(r)
	}
	out := vu.Replace(b.String())
	out = strings.TrimRight(out, "ー〜-") // 「コンピューター」と「コンピュータ」
	if utf8.RuneCountInString(out) > maxNormRunes {
		out = string([]rune(out)[:maxNormRunes])
	}
	return out
}

// withMark は濁点（semi なら半濁点）付きの文字にする。付かない文字はそのまま。
func withMark(r rune, semi bool) rune {
	if semi {
		if strings.ContainsRune("ハヒフヘホ", r) {
			return r + 2
		}
		return r
	}
	switch {
	case r == 'ウ':
		return 'ヴ'
	case strings.ContainsRune("カキクケコサシスセソタチツテトハヒフヘホ", r):
		return r + 1
	}
	return r
}

// CleanTagLabel は表示用のタグを整える（前後の空白と先頭の # を除く）。長すぎ・空は ""。
func CleanTagLabel(s string) string {
	s = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), "#＃"))
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || utf8.RuneCountInString(s) > MaxTagRunes || NormalizeTag(s) == "" {
		return ""
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return ""
		}
	}
	return s
}

// ValidateTags は入力のタグを整え、同じもの（正規化して同じ）を1つにまとめる。
func ValidateTags(in []string) ([]string, error) {
	if len(in) > MaxTags*2 { // 明らかに多すぎるものは見ない
		return nil, invalid("tags", "タグは10個までです")
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		l := CleanTagLabel(t)
		if l == "" {
			if strings.TrimSpace(t) == "" {
				continue
			}
			return nil, invalid("tags", "タグは1〜20文字で、記号だけ・山かっこは使えません")
		}
		n := NormalizeTag(l)
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, l)
	}
	if len(out) > MaxTags {
		return nil, invalid("tags", "タグは10個までです")
	}
	return out, nil
}

// builtinAliases は、よく使われる「書き方が違う同じもの」。片方の正規化形からもう片方を引く。
// AI が使えないときでも、代表的な言い換えは検索で結ばれる。
var builtinAliases = func() map[string][]string {
	groups := [][]string{
		{"iPhone", "アイフォン", "アイホン"},
		{"iPad", "アイパッド"},
		{"MacBook", "マックブック"},
		{"Mac", "マック"},
		{"AirPods", "エアポッズ"},
		{"Apple Watch", "アップルウォッチ"},
		{"PC", "パソコン", "パーソナルコンピュータ", "computer"},
		{"ノートPC", "ノートパソコン", "laptop"},
		{"スマホ", "スマートフォン", "smartphone"},
		{"Switch", "スイッチ", "ニンテンドースイッチ", "Nintendo Switch"},
		{"PS5", "プレステ5", "プレイステーション5", "PlayStation 5"},
		{"PS4", "プレステ4", "プレイステーション4", "PlayStation 4"},
		{"教科書", "テキスト", "textbook"},
		{"参考書", "問題集"},
		{"過去問", "過去問題"},
		{"線形代数", "線型代数", "linear algebra"},
		{"微積分", "微分積分", "解析学", "calculus"},
		{"TOEIC", "トーイック"},
		{"TOEFL", "トーフル"},
		{"ヘッドホン", "ヘッドフォン", "headphones"},
		{"イヤホン", "イヤフォン", "earphones"},
		{"Tシャツ", "ティーシャツ", "tee"},
		{"スニーカー", "sneakers"},
		{"ナイキ", "NIKE"},
		{"アディダス", "adidas"},
		{"ユニクロ", "UNIQLO"},
		{"無印良品", "無印", "MUJI"},
		{"自転車", "チャリ", "bicycle"},
		{"冷蔵庫", "fridge"},
		{"電子レンジ", "レンジ"},
		{"ギター", "guitar"},
		{"キーボード", "keyboard"},
		{"モニター", "ディスプレイ", "monitor"},
		{"カメラ", "camera"},
		{"一眼レフ", "デジイチ"},
		{"ポケモン", "ポケットモンスター", "pokemon"},
		{"駒場", "駒場キャンパス", "komaba"},
		{"本郷", "本郷キャンパス", "hongo"},
	}
	m := map[string][]string{}
	for _, g := range groups {
		for _, a := range g {
			n := NormalizeTag(a)
			for _, b := range g {
				if b != a {
					m[n] = append(m[n], b)
				}
			}
		}
	}
	return m
}()

// BuiltinAliases は組み込みの辞書にある言い換え。無ければ nil。
func BuiltinAliases(label string) []string { return builtinAliases[NormalizeTag(label)] }

// TagKeys は、タグと別名から検索用の鍵（正規化形・重複なし）を作る。
func TagKeys(label string, aliases ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if n := NormalizeTag(s); n != "" && !seen[n] && len(out) < 1+MaxTagAliases*2 {
			seen[n] = true
			out = append(out, n)
		}
	}
	add(label)
	for _, as := range aliases {
		for _, a := range as {
			add(a)
		}
	}
	return out
}

// TagSuggestion は AI が出すタグと、その言い換え（読み・英語の綴りなど）。
type TagSuggestion struct {
	Label   string   `json:"label"`
	Aliases []string `json:"aliases,omitempty"`
}

// SharedTagItem は、ある商品とタグを共有する商品と、共有する鍵の数。
type SharedTagItem struct {
	ItemSummary
	Shared int
}
