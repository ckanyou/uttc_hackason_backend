package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func postPerf(t *testing.T, url, ctype, body string) int {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), "POST", url+"/api/v1/perf", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", ctype)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestPerfRecordAndSummary(t *testing.T) {
	srv := newServer(t)
	// sendBeacon は text/plain で送る（事前確認なしで送れる形）
	body := `{"events":[{"name":"nav","ms":20,"path":"/items/$id"},{"name":"nav","ms":40,"path":"/"},{"name":"ai_qa","ms":800},` +
		`{"name":"evil","ms":1},{"name":"nav","ms":999999}]}`
	if code := postPerf(t, srv.URL, "text/plain;charset=UTF-8", body); code != 204 {
		t.Fatalf("record: %d", code)
	}
	if code := postPerf(t, srv.URL, "application/x-www-form-urlencoded", body); code != 415 {
		t.Fatalf("form: %d", code)
	}
	if code := postPerf(t, srv.URL, "text/plain", `{"events":[],"extra":1}`); code != 400 {
		t.Fatalf("unknown field: %d", code)
	}

	resp, b := do(t, srv, "GET", "/api/v1/perf/summary", "", nil, nil)
	var s struct {
		WindowDays int
		Stats      []domain.PerfStat
	}
	_ = json.Unmarshal(b, &s)
	got := map[string]domain.PerfStat{}
	for _, st := range s.Stats {
		got[st.Name] = st
	}
	if resp.StatusCode != 200 || s.WindowDays != 7 || got["nav"].Count != 2 || got["nav"].P95 != 40 || got["ai_qa"].P50 != 800 || got["lcp"].Count != 0 {
		t.Fatalf("不正な計測は捨て、正しいものだけ集計する: %s", b)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "public, max-age=60" {
		t.Errorf("Cache-Control %q", cc)
	}
}

func TestPerfRateLimitPerIP(t *testing.T) {
	srv := newServer(t)
	limited := false
	for range 10 {
		limited = limited || postPerf(t, srv.URL, "text/plain", `{"events":[{"name":"nav","ms":1}]}`) == 429
	}
	if !limited {
		t.Fatal("同じ IP からの連打は止める")
	}
}
