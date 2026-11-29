package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// ---- いいね ----

// SetLike は likes の行と items.like_count を同じトランザクションで変える。
// INSERT IGNORE / DELETE の影響行数で「実際に変わったか」が分かるので、連打しても数がずれない。
func (s *Store) SetLike(ctx context.Context, userID, itemID string, on bool, at time.Time) (int, bool, error) {
	var count int
	var changed bool
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		// 先に商品の行をロックして、同じ商品へのいいねを1つずつ処理する。
		// これが無いと、likes の外部キー確認で取る共有ロックと like_count の更新が交差してデッドロックしうる。
		if err := tx.QueryRowContext(ctx, `SELECT like_count FROM items WHERE id = ? FOR UPDATE`, itemID).Scan(&count); err != nil {
			return notFound(err)
		}
		var res sql.Result
		var err error
		if on {
			res, err = tx.ExecContext(ctx, `INSERT IGNORE INTO likes (user_id, item_id, created_at) VALUES (?, ?, ?)`, userID, itemID, at)
		} else {
			res, err = tx.ExecContext(ctx, `DELETE FROM likes WHERE user_id = ? AND item_id = ?`, userID, itemID)
		}
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = n > 0
		if changed {
			q := `UPDATE items SET like_count = like_count + 1 WHERE id = ?`
			if !on {
				q = `UPDATE items SET like_count = like_count - 1 WHERE id = ? AND like_count > 0`
			}
			if _, err := tx.ExecContext(ctx, q, itemID); err != nil {
				return err
			}
		}
		return notFound(tx.QueryRowContext(ctx, `SELECT like_count FROM items WHERE id = ?`, itemID).Scan(&count))
	})
	return count, changed, err
}

func (s *Store) IsLiked(ctx context.Context, userID, itemID string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM likes WHERE user_id = ? AND item_id = ?`, userID, itemID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) LikedItems(ctx context.Context, userID string, limit int) ([]domain.ItemSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id, i.title, i.price, i.status, COALESCE(th.url, im.url, ''), i.like_count, i.created_at, i.category_id, i.item_condition, i.shipping_payer
FROM likes l
JOIN items i ON i.id = l.item_id AND i.status IN ('on_sale', 'trading', 'sold')
LEFT JOIN item_images th ON th.item_id = i.id AND th.position = 255
LEFT JOIN item_images im ON im.item_id = i.id AND im.position = 0
WHERE l.user_id = ?
ORDER BY l.created_at DESC
LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ItemSummary{}
	for rows.Next() {
		var it domain.ItemSummary
		if err := rows.Scan(&it.ID, &it.Title, &it.Price, &it.Status, &it.Thumbnail, &it.LikeCount, &it.CreatedAt, &it.CategoryID, &it.Condition, &it.Payer); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ---- コメント ----

func (s *Store) AddComment(ctx context.Context, c domain.Comment) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO comments (id, item_id, user_id, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.ID, c.ItemID, c.UserID, c.Body, c.CreatedAt)
	return err
}

func (s *Store) GetComment(ctx context.Context, id string) (domain.Comment, error) {
	var c domain.Comment
	err := s.db.QueryRowContext(ctx, `SELECT c.id, c.item_id, c.user_id, u.nickname, c.body, c.created_at
FROM comments c JOIN users u ON u.id = c.user_id WHERE c.id = ?`, id).
		Scan(&c.ID, &c.ItemID, &c.UserID, &c.Nickname, &c.Body, &c.CreatedAt)
	return c, notFound(err)
}

func (s *Store) DeleteComment(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM comments WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ListComments は索引 (item_id, created_at) で新しい順に limit 件取り、古い順に並べ替えて返す。
func (s *Store) ListComments(ctx context.Context, itemID string, limit int) ([]domain.Comment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.item_id, c.user_id, u.nickname, c.body, c.created_at
FROM comments c JOIN users u ON u.id = c.user_id
WHERE c.item_id = ? ORDER BY c.created_at DESC, c.id DESC LIMIT ?`, itemID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Comment{}
	for rows.Next() {
		var c domain.Comment
		if err := rows.Scan(&c.ID, &c.ItemID, &c.UserID, &c.Nickname, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// ---- お知らせ ----

// notificationPayload は notifications.payload（JSON 列）の中身。
type notificationPayload struct {
	ItemID        string `json:"itemId,omitempty"`
	ItemTitle     string `json:"itemTitle,omitempty"`
	ActorID       string `json:"actorId,omitempty"`
	ActorNickname string `json:"actorNickname,omitempty"`
	TransactionID string `json:"transactionId,omitempty"`
	Price         int    `json:"price,omitempty"`
	PrevPrice     int    `json:"prevPrice,omitempty"`
}

func (s *Store) AddNotification(ctx context.Context, n domain.Notification) error {
	p, err := json.Marshal(notificationPayload{n.ItemID, n.ItemTitle, n.ActorID, n.ActorNickname, n.TransactionID, n.Price, n.PrevPrice})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO notifications (id, user_id, type, payload, created_at) VALUES (?, ?, ?, ?, ?)`,
		n.ID, n.UserID, n.Type, p, n.CreatedAt)
	return err
}

func (s *Store) ListNotifications(ctx context.Context, userID string, limit int) ([]domain.Notification, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, type, payload, read_at IS NOT NULL, created_at
FROM notifications WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Notification{}
	for rows.Next() {
		n := domain.Notification{UserID: userID}
		var raw []byte
		if err := rows.Scan(&n.ID, &n.Type, &raw, &n.Read, &n.CreatedAt); err != nil {
			return nil, err
		}
		var p notificationPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		n.ItemID, n.ItemTitle, n.ActorID, n.ActorNickname, n.TransactionID = p.ItemID, p.ItemTitle, p.ActorID, p.ActorNickname, p.TransactionID
		n.Price, n.PrevPrice = p.Price, p.PrevPrice
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkNotificationsRead は未読だけを更新する（索引 user_id, read_at の先頭で絞れる）。
func (s *Store) MarkNotificationsRead(ctx context.Context, userID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at IS NULL`, at, userID)
	return err
}

func (s *Store) Likers(ctx context.Context, itemID, sellerID string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.user_id FROM likes l
WHERE l.item_id = ? AND l.user_id <> ?
  AND NOT EXISTS (SELECT 1 FROM blocks b WHERE (b.blocker_id = ? AND b.blocked_id = l.user_id) OR (b.blocker_id = l.user_id AND b.blocked_id = ?))
ORDER BY l.created_at DESC LIMIT ?`, itemID, sellerID, sellerID, sellerID, limit)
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

// AddNotifications は複数のお知らせを1回の INSERT で保存する（往復を1回にして、出品・編集の応答を遅くしない）。
func (s *Store) AddNotifications(ctx context.Context, ns []domain.Notification) error {
	if len(ns) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("INSERT INTO notifications (id, user_id, type, payload, created_at) VALUES ")
	args := make([]any, 0, len(ns)*5)
	for i, n := range ns {
		p, err := json.Marshal(notificationPayload{n.ItemID, n.ItemTitle, n.ActorID, n.ActorNickname, n.TransactionID, n.Price, n.PrevPrice})
		if err != nil {
			return err
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("(?, ?, ?, ?, ?)")
		args = append(args, n.ID, n.UserID, n.Type, p, n.CreatedAt)
	}
	_, err := s.db.ExecContext(ctx, b.String(), args...)
	return err
}
