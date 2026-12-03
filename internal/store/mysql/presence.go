package mysql

import (
	"context"
	"database/sql"
	"time"
)

func (s *Store) TouchPresence(ctx context.Context, userID string, seen, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET online_until = ?, last_seen_at = ? WHERE id = ?`, until, seen, userID)
	return err
}

// SetOffline は期限を at に縮める（まだオンラインの期限が先にあるときだけ。最後に見えた時刻も at にする）。
func (s *Store) SetOffline(ctx context.Context, userID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET online_until = ?, last_seen_at = ? WHERE id = ? AND online_until > ?`, at, at, userID, at)
	return err
}

func (s *Store) Presence(ctx context.Context, userID string) (*time.Time, *time.Time, error) {
	var until, seen sql.NullTime
	if err := s.db.QueryRowContext(ctx, `SELECT online_until, last_seen_at FROM users WHERE id = ?`, userID).Scan(&until, &seen); err != nil {
		return nil, nil, notFound(err)
	}
	return nullTime(until), nullTime(seen), nil
}

func nullTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}
