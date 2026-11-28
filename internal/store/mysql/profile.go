package mysql

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) UpdateProfile(ctx context.Context, userID string, in domain.ProfileInput) error {
	// 値が同じだと影響行数は0になるので、行の有無は確かめない（本人は必ず存在する）
	_, err := s.db.ExecContext(ctx, `UPDATE users SET nickname = ?, bio = ?, avatar_url = ? WHERE id = ?`,
		in.Nickname, in.Bio, in.AvatarURL, userID)
	return err
}

// UserStats は3本の集計を1回の往復で返す。どれも索引（reviewee_id / seller_id）の範囲だけを数える。
func (s *Store) UserStats(ctx context.Context, userID string) (domain.Ratings, int, int, error) {
	var r domain.Ratings
	var sold, onSale int
	err := s.db.QueryRowContext(ctx, `SELECT
 (SELECT COUNT(*) FROM reviews WHERE reviewee_id = ? AND rating = 3),
 (SELECT COUNT(*) FROM reviews WHERE reviewee_id = ? AND rating = 2),
 (SELECT COUNT(*) FROM reviews WHERE reviewee_id = ? AND rating = 1),
 (SELECT COUNT(*) FROM transactions WHERE seller_id = ? AND status = 'completed'),
 (SELECT COUNT(*) FROM items WHERE seller_id = ? AND status = 'on_sale')`,
		userID, userID, userID, userID, userID).Scan(&r.Good, &r.Normal, &r.Bad, &sold, &onSale)
	return r, sold, onSale, err
}

func (s *Store) ReceivedReviews(ctx context.Context, userID string, limit int) ([]domain.ReceivedReview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.rating, r.comment, r.reviewer_id, u.nickname, i.title,
 IF(t.seller_id = r.reviewee_id, 'seller', 'buyer'), r.created_at
FROM reviews r
JOIN users u ON u.id = r.reviewer_id
JOIN transactions t ON t.id = r.transaction_id
JOIN items i ON i.id = t.item_id
WHERE r.reviewee_id = ?
ORDER BY r.created_at DESC
LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ReceivedReview{}
	for rows.Next() {
		var v domain.ReceivedReview
		if err := rows.Scan(&v.ID, &v.Rating, &v.Comment, &v.ReviewerID, &v.ReviewerNickname, &v.ItemTitle, &v.As, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
