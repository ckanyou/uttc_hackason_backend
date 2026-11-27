package usecase

import (
	"context"
	"slices"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const (
	maxPerfBatch   = 50
	perfWindow     = 7 * 24 * time.Hour
	perfSampleSize = 5000 // 計測ごとに直近の最大件数（集計を軽く保つ）
)

// RecordPerf は正しい計測だけを保存する。不正なものは黙って捨てる（送り手に手掛かりを与えない）。
func (s *Service) RecordPerf(ctx context.Context, es []domain.PerfEvent) (int, error) {
	if len(es) > maxPerfBatch {
		es = es[:maxPerfBatch]
	}
	now := s.now().UTC()
	ok := make([]domain.PerfEvent, 0, len(es))
	for _, e := range es {
		if e.Valid() {
			e.CreatedAt = now
			ok = append(ok, e)
		}
	}
	if len(ok) == 0 {
		return 0, nil
	}
	return len(ok), s.store.InsertPerfEvents(ctx, ok)
}

// PerfSummary は直近7日の計測ごとの中央値・p75・p95。誰でも見られる画面なので、1分だけ覚えて DB の負荷を抑える。
func (s *Service) PerfSummary(ctx context.Context) ([]domain.PerfStat, error) {
	if v, ok := s.perfCache.Get(""); ok {
		return v, nil
	}
	since := s.now().UTC().Add(-perfWindow)
	out := make([]domain.PerfStat, 0, len(domain.PerfMetrics))
	for _, name := range domain.PerfMetrics {
		vs, err := s.store.PerfValues(ctx, name, since, perfSampleSize)
		if err != nil {
			return nil, err
		}
		out = append(out, Summarize(name, vs))
	}
	s.perfCache.Set("", out)
	return out, nil
}

// Summarize は値の並びから集計する（最近傍法の百分位）。
func Summarize(name string, vs []int) domain.PerfStat {
	st := domain.PerfStat{Name: name, Count: len(vs)}
	if len(vs) == 0 {
		return st
	}
	sorted := slices.Clone(vs)
	slices.Sort(sorted)
	at := func(p int) int {
		i := (p*len(sorted) + 99) / 100 // ceil(p/100 * n)
		return sorted[max(0, min(len(sorted)-1, i-1))]
	}
	st.P50, st.P75, st.P95 = at(50), at(75), at(95)
	return st
}
