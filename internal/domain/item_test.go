package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validInput() NewItemInput {
	return NewItemInput{
		CategoryID: NewID(), Title: "線形代数の教科書", Description: "書き込みなし",
		Price: 1500, Condition: CondGood, Campus: "komaba",
		Images: []string{"https://firebasestorage.googleapis.com/v0/b/x/o/a.webp"},
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name  string
		mod   func(*NewItemInput)
		field string // 空なら成功を期待
	}{
		{"ok", func(*NewItemInput) {}, ""},
		{"title empty", func(i *NewItemInput) { i.Title = "   " }, "title"},
		{"title too long", func(i *NewItemInput) { i.Title = strings.Repeat("あ", 81) }, "title"},
		{"title 80 runes ok", func(i *NewItemInput) { i.Title = strings.Repeat("あ", 80) }, ""},
		{"price low", func(i *NewItemInput) { i.Price = 299 }, "price"},
		{"price high", func(i *NewItemInput) { i.Price = 10_000_000 }, "price"},
		{"condition", func(i *NewItemInput) { i.Condition = "broken" }, "condition"},
		{"campus", func(i *NewItemInput) { i.Campus = "mars" }, "campus"},
		{"category", func(i *NewItemInput) { i.CategoryID = "1; DROP TABLE" }, "categoryId"},
		{"no images", func(i *NewItemInput) { i.Images = nil }, "images"},
		{"5 images", func(i *NewItemInput) { i.Images = make([]string, 5) }, "images"},
		{"http image", func(i *NewItemInput) { i.Images = []string{"http://x/a.png"} }, "images"},
		{"javascript image", func(i *NewItemInput) { i.Images = []string{"javascript:alert(1)"} }, "images"},
		{"foreign host", func(i *NewItemInput) { i.Images = []string{"https://evil.example/a.png"} }, "images"},
	}
	own := func(s string) bool { return strings.HasPrefix(s, "https://firebasestorage.googleapis.com/") }
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := validInput()
			c.mod(&in)
			err := in.Validate(own)
			var ve *ValidationError
			if c.field == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if !errors.As(err, &ve) || ve.Field != c.field {
				t.Fatalf("want error on %s, got %v", c.field, err)
			}
		})
	}
}

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for i := 0; i < 1000; i++ {
		id := newIDAt(time.UnixMilli(int64(1_700_000_000_000 + i)))
		if !IsValidID(id) {
			t.Fatalf("invalid id %q", id)
		}
		if seen[id] {
			t.Fatal("duplicate")
		}
		if id <= prev {
			t.Fatalf("not sortable: %s <= %s", id, prev)
		}
		seen[id], prev = true, id
	}
	for _, bad := range []string{"", "short", strings.Repeat("I", 26), strings.Repeat("8", 26), "01ARZ3NDEKTSV4RRFFQ69G5FA!"} {
		if IsValidID(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}
