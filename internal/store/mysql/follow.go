package mysql

import (
	"context"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) SetFollow(ctx context.Context, followerID, followeeID string, on bool, at time.Time) error {
	if !on {
		_, err := s.db.ExecContext(ctx, `DELETE FROM follows WHERE follower_id = ? AND followee_id = ?`, followerID, followeeID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT IGNORE INTO follows (follower_id, followee_id, created_at) VALUES (?, ?, ?)`,
		followerID, followeeID, at)
	return err
}

func (s *Store) IsFollowing(ctx context.Context, followerID, followeeID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM follows WHERE follower_id = ? AND followee_id = ?`,
		followerID, followeeID).Scan(&n)
	return n > 0, err
}

// ListFollowing はフォローしている相手と、その人の出品中の数（1本の SQL。N+1 にしない）。
func (s *Store) ListFollowing(ctx context.Context, followerID string, limit int) ([]domain.FollowedUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.nickname, COALESCE(u.avatar_url, ''),
 (SELECT COUNT(*) FROM items i WHERE i.seller_id = u.id AND i.status = 'on_sale'), f.created_at
FROM follows f JOIN users u ON u.id = f.followee_id
WHERE f.follower_id = ?
ORDER BY f.created_at DESC
LIMIT ?`, followerID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.FollowedUser{}
	for rows.Next() {
		var f domain.FollowedUser
		if err := rows.Scan(&f.ID, &f.Nickname, &f.AvatarURL, &f.OnSale, &f.FollowedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) Followers(ctx context.Context, followeeID string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT follower_id FROM follows WHERE followee_id = ? ORDER BY created_at DESC LIMIT ?`,
		followeeID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) FollowCounts(ctx context.Context, userID string) (followers, following int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT
 (SELECT COUNT(*) FROM follows WHERE followee_id = ?),
 (SELECT COUNT(*) FROM follows WHERE follower_id = ?)`, userID, userID).Scan(&followers, &following)
	return followers, following, err
}
