package httpapi

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestLangOf(t *testing.T) {
	for h, want := range map[string]string{
		"":                        "",
		"ja":                      "",
		"en":                      "en",
		"en-US,en;q=0.9,ja;q=0.8": "en",
		"ja-JP,ja;q=0.9,en;q=0.8": "",
		"EN-gb;q=0.7":             "en",
	} {
		r := httptest.NewRequestWithContext(context.Background(), "GET", "/", nil)
		r.Header.Set("Accept-Language", h)
		if got := langOf(r); got != want {
			t.Errorf("%q: got %q want %q", h, got, want)
		}
	}
}
