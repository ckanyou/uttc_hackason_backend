package mysql

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// 購入者として・出品者としての一覧。立場ごとに索引（buyer_id / seller_id, created_at）を使う固定の SQL を2つ用意する。
const listTxHead = `SELECT t.id, t.item_id, i.title, COALESCE(th.url, im.url, ''), o.id, o.nickname, t.price, t.status, t.updated_at
FROM transactions t
JOIN items i ON i.id = t.item_id
LEFT JOIN item_images th ON th.item_id = t.item_id AND th.position = 255
LEFT JOIN item_images im ON im.item_id = t.item_id AND im.position = 0
`

var listTxSQL = map[domain.Role]string{
	domain.RoleBuyer:  listTxHead + `JOIN users o ON o.id = t.seller_id WHERE t.buyer_id = ? ORDER BY t.created_at DESC, t.id DESC LIMIT ?`,
	domain.RoleSeller: listTxHead + `JOIN users o ON o.id = t.buyer_id WHERE t.seller_id = ? ORDER BY t.created_at DESC, t.id DESC LIMIT ?`,
}

func (s *Store) ListTransactions(ctx context.Context, userID string, role domain.Role, limit int) ([]domain.TransactionSummary, error) {
	q, ok := listTxSQL[role]
	if !ok {
		return nil, domain.ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, q, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.TransactionSummary{}
	for rows.Next() {
		t := domain.TransactionSummary{Role: role}
		if err := rows.Scan(&t.ID, &t.ItemID, &t.ItemTitle, &t.ItemThumbnail, &t.OtherID, &t.OtherNickname, &t.Price, &t.Status, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ListReviews(ctx context.Context, txID string) ([]domain.Review, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, transaction_id, reviewer_id, reviewee_id, rating, comment, created_at
FROM reviews WHERE transaction_id = ? ORDER BY created_at, id`, txID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Review{}
	for rows.Next() {
		var r domain.Review
		if err := rows.Scan(&r.ID, &r.TransactionID, &r.ReviewerID, &r.RevieweeID, &r.Rating, &r.Comment, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
