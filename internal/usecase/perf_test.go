package usecase

import (
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestSummarize(t *testing.T) {
	vs := make([]int, 0, 100)
	for i := 100; i >= 1; i-- { // 並びがばらばらでもよい
		vs = append(vs, i)
	}
	got := Summarize("nav", vs)
	if got != (domain.PerfStat{Name: "nav", Count: 100, P50: 50, P75: 75, P95: 95}) {
		t.Fatalf("got %+v", got)
	}
	if one := Summarize("x", []int{7}); one.P50 != 7 || one.P95 != 7 {
		t.Fatalf("1件: %+v", one)
	}
	if none := Summarize("x", nil); none.Count != 0 || none.P50 != 0 {
		t.Fatalf("0件: %+v", none)
	}
}

func TestPerfEventValid(t *testing.T) {
	ok := []domain.PerfEvent{{Name: "nav", Ms: 32, Path: "/items/$id"}, {Name: "ai_qa", Ms: 0}, {Name: "lcp", Ms: 60000, Path: "/"}}
	bad := []domain.PerfEvent{
		{Name: "unknown", Ms: 1}, {Name: "nav", Ms: -1}, {Name: "nav", Ms: 60001},
		{Name: "nav", Ms: 1, Path: "/items/01JD0000000000000000000001?token=x"}, // 実際の URL・クエリは受け付けない
		{Name: "nav", Ms: 1, Path: "https://evil.example/"},
	}
	for _, e := range ok {
		if !e.Valid() {
			t.Errorf("%+v should be valid", e)
		}
	}
	for _, e := range bad {
		if e.Valid() {
			t.Errorf("%+v should be invalid", e)
		}
	}
}
