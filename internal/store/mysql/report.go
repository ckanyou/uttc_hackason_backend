package mysql

import (
	"context"
	"database/sql"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// AddReport は通報を保存し、同じ対象を通報した人の数を返す（UNIQUE で1人1回）。
func (s *Store) AddReport(ctx context.Context, r domain.Report) (int, error) {
	var n int
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO reports (id, reporter_id, target_type, target_id, reason, detail, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, r.ID, r.ReporterID, r.TargetType, r.TargetID, r.Reason, r.Detail, r.CreatedAt)
		if isDuplicate(err) {
			return domain.ErrConflict
		}
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM reports WHERE target_type = ? AND target_id = ?`,
			r.TargetType, r.TargetID).Scan(&n)
	})
	return n, err
}

func (s *Store) SetBlock(ctx context.Context, blockerID, blockedID string, on bool, at time.Time) error {
	if !on {
		_, err := s.db.ExecContext(ctx, `DELETE FROM blocks WHERE blocker_id = ? AND blocked_id = ?`, blockerID, blockedID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT IGNORE INTO blocks (blocker_id, blocked_id, created_at) VALUES (?, ?, ?)`,
		blockerID, blockedID, at)
	return err
}

// BlockedBetween はどちらかが相手をブロックしているか（主キーと blocked_id の索引だけで引く）。
func (s *Store) BlockedBetween(ctx context.Context, a, b string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM blocks
WHERE (blocker_id = ? AND blocked_id = ?) OR (blocker_id = ? AND blocked_id = ?)`, a, b, b, a).Scan(&n)
	return n > 0, err
}

func (s *Store) IsBlocking(ctx context.Context, blockerID, blockedID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM blocks WHERE blocker_id = ? AND blocked_id = ?`,
		blockerID, blockedID).Scan(&n)
	return n > 0, err
}

func (s *Store) ListBlocks(ctx context.Context, blockerID string, limit int) ([]domain.BlockedUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.nickname, COALESCE(u.avatar_url, ''), b.created_at
FROM blocks b JOIN users u ON u.id = b.blocked_id
WHERE b.blocker_id = ?
ORDER BY b.created_at DESC
LIMIT ?`, blockerID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.BlockedUser{}
	for rows.Next() {
		var b domain.BlockedUser
		if err := rows.Scan(&b.ID, &b.Nickname, &b.AvatarURL, &b.BlockedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
