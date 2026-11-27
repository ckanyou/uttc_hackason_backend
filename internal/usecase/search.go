package usecase

import (
	"strings"
	"unicode/utf8"
)

const maxSearchTerms = 5

// SearchTerms は検索語を空白（全角の空白も）で区切り、重複を除いて最大5語にする。
// すべての語を含む商品だけを返す（AND）。
func SearchTerms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range strings.Fields(strings.ReplaceAll(q, "　", " ")) {
		t = strings.ToLower(t)
		if seen[t] || utf8.RuneCountInString(t) > 50 {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) == maxSearchTerms {
			break
		}
	}
	return out
}
