package mysql

import (
	"context"
	"strings"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) InsertPerfEvents(ctx context.Context, es []domain.PerfEvent) error {
	if len(es) == 0 {
		return nil
	}
	// 1回の INSERT にまとめる（50件を50回の往復にしない）。SQL に入るのは「(?, ?, ?, ?)」の繰り返しだけ
	q := `INSERT INTO perf_events (name, value_ms, path, created_at) VALUES ` + //nolint:gosec // プレースホルダの繰り返しのみ
		strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?),", len(es)), ",")
	args := make([]any, 0, len(es)*4)
	for _, e := range es {
		args = append(args, e.Name, e.Ms, e.Path, e.CreatedAt)
	}
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}

func (s *Store) PerfValues(ctx context.Context, name string, since time.Time, limit int) ([]int, error) {
	// 索引 (name, created_at) だけで範囲を引ける
	rows, err := s.db.QueryContext(ctx, `SELECT value_ms FROM perf_events WHERE name = ? AND created_at >= ?
ORDER BY created_at DESC LIMIT ?`, name, since, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []int{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
