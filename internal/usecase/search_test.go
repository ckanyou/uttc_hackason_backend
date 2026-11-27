package usecase

import (
	"reflect"
	"strings"
	"testing"
)

func TestSearchTerms(t *testing.T) {
	cases := map[string][]string{
		"線形代数　教科書":                     {"線形代数", "教科書"},
		"  本  本 Book book":             {"本", "book"},
		"a b c d e f g":                {"a", "b", "c", "d", "e"},
		"":                             nil,
		strings.Repeat("あ", 51) + " 本": {"本"},
	}
	for in, want := range cases {
		if got := SearchTerms(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}
