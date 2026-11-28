package mysql

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const convCols = `id, item_id, buyer_id, seller_id, last_message, COALESCE(last_sender_id, ''), last_message_at,
buyer_read_at, seller_read_at, created_at`

func scanConv(row interface{ Scan(...any) error }) (domain.Conversation, error) {
	var c domain.Conversation
	var br, sr sql.NullTime
	err := row.Scan(&c.ID, &c.ItemID, &c.BuyerID, &c.SellerID, &c.LastMessage, &c.LastSenderID, &c.LastMessageAt,
		&br, &sr, &c.CreatedAt)
	if br.Valid {
		c.BuyerReadAt = &br.Time
	}
	if sr.Valid {
		c.SellerReadAt = &sr.Time
	}
	return c, err
}

func (s *Store) CreateConversation(ctx context.Context, c domain.Conversation) (domain.Conversation, error) {
	_, err := s.db.ExecContext(ctx, `INSERT INTO conversations (id, item_id, buyer_id, seller_id, last_message_at, created_at)
VALUES (?, ?, ?, ?, ?, ?)`, c.ID, c.ItemID, c.BuyerID, c.SellerID, c.LastMessageAt, c.CreatedAt)
	if isDuplicate(err) {
		// 既にある（2回押した・2つの画面から同時に押した）ならそれを返す
		got, err := scanConv(s.db.QueryRowContext(ctx,
			`SELECT `+convCols+` FROM conversations WHERE item_id = ? AND buyer_id = ?`, c.ItemID, c.BuyerID))
		return got, notFound(err)
	}
	if err != nil {
		return domain.Conversation{}, err
	}
	return c, nil
}

func (s *Store) GetConversation(ctx context.Context, id string) (domain.Conversation, error) {
	c, err := scanConv(s.db.QueryRowContext(ctx, `SELECT `+convCols+` FROM conversations WHERE id = ?`, id))
	return c, notFound(err)
}

// listConvPart は「自分が buyer の会話」「自分が seller の会話」のどちらか。
// OR でまとめると索引が効かないので、それぞれ索引（buyer_id / seller_id, last_message_at）で引いて UNION ALL する。
const listConvPart = `SELECT c.id, c.item_id, i.title, COALESCE(th.url, im.url, '') AS thumb, c.buyer_id, c.seller_id,
  ub.nickname AS buyer_nick, us.nickname AS seller_nick, c.last_message, COALESCE(c.last_sender_id, '') AS last_sender,
  c.last_message_at, c.buyer_read_at, c.seller_read_at, c.created_at
FROM conversations c
JOIN items i ON i.id = c.item_id
LEFT JOIN item_images th ON th.item_id = c.item_id AND th.position = 255
LEFT JOIN item_images im ON im.item_id = c.item_id AND im.position = 0
JOIN users ub ON ub.id = c.buyer_id
JOIN users us ON us.id = c.seller_id
WHERE `

const listConvSQL = `(` + listConvPart + `c.buyer_id = ? ORDER BY c.last_message_at DESC LIMIT ?)
UNION ALL
(` + listConvPart + `c.seller_id = ? ORDER BY c.last_message_at DESC LIMIT ?)
ORDER BY last_message_at DESC, id DESC
LIMIT ?`

func (s *Store) ListConversations(ctx context.Context, userID string, limit int) ([]domain.ConversationSummary, error) {
	rows, err := s.db.QueryContext(ctx, listConvSQL, userID, limit, userID, limit, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ConversationSummary{}
	for rows.Next() {
		var c domain.Conversation
		var title, thumb, buyerNick, sellerNick string
		var br, sr sql.NullTime
		if err := rows.Scan(&c.ID, &c.ItemID, &title, &thumb, &c.BuyerID, &c.SellerID, &buyerNick, &sellerNick,
			&c.LastMessage, &c.LastSenderID, &c.LastMessageAt, &br, &sr, &c.CreatedAt); err != nil {
			return nil, err
		}
		if br.Valid {
			c.BuyerReadAt = &br.Time
		}
		if sr.Valid {
			c.SellerReadAt = &sr.Time
		}
		role, _ := c.RoleIn(userID)
		sum := domain.ConversationSummary{
			ID: c.ID, ItemID: c.ItemID, ItemTitle: title, ItemThumbnail: thumb, Role: role,
			OtherID: c.SellerID, OtherNickname: sellerNick,
			LastMessage: c.LastMessage, LastMessageAt: c.LastMessageAt, Unread: c.UnreadFor(userID),
		}
		if role == domain.RoleSeller {
			sum.OtherID, sum.OtherNickname = c.BuyerID, buyerNick
		}
		out = append(out, sum)
	}
	return out, rows.Err()
}

// readColumn は立場に対応する既読の列名。返すのは固定の2つだけで、利用者の入力は入らない。
func readColumn(role domain.Role) string {
	if role == domain.RoleSeller {
		return "seller_read_at"
	}
	return "buyer_read_at"
}

func (s *Store) AddMessage(ctx context.Context, m domain.Message, senderRole domain.Role) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (id, conversation_id, sender_id, body, created_at) VALUES (?, ?, ?, ?, ?)`,
			m.ID, m.ConversationID, m.SenderID, m.Body, m.CreatedAt); err != nil {
			return err
		}
		// 送った人は、その時点までを読んだことになる
		q := `UPDATE conversations SET last_message = ?, last_sender_id = ?, last_message_at = ?, ` + //nolint:gosec // 列名は固定の2つから選ぶ
			readColumn(senderRole) + ` = ? WHERE id = ?`
		res, err := tx.ExecContext(ctx, q, domain.Preview(m.Body), m.SenderID, m.CreatedAt, m.CreatedAt, m.ConversationID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.ErrNotFound
		}
		return nil
	})
}

const msgCols = `m.id, m.conversation_id, m.sender_id, m.body, m.created_at`

func (s *Store) ListMessages(ctx context.Context, convID, after string, limit int) ([]domain.Message, error) {
	var rows *sql.Rows
	var err error
	if after == "" {
		// 最新 limit 件を新しい順に取り、最後に古い順へ並べ替える
		rows, err = s.db.QueryContext(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.conversation_id = ?
ORDER BY m.created_at DESC, m.id DESC LIMIT ?`, convID, limit)
	} else {
		// after のメッセージより後ろ（同じ会話の中だけ）。新着の確認は大抵0件なので、索引だけで終わる
		rows, err = s.db.QueryContext(ctx, `SELECT `+msgCols+` FROM messages m
JOIN messages a ON a.id = ? AND a.conversation_id = m.conversation_id
WHERE m.conversation_id = ? AND (m.created_at, m.id) > (a.created_at, a.id)
ORDER BY m.created_at, m.id LIMIT ?`, after, convID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Message{}
	for rows.Next() {
		var m domain.Message
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.Body, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if after == "" {
		slices.Reverse(out)
	}
	return out, nil
}

func (s *Store) MarkRead(ctx context.Context, convID string, role domain.Role, at time.Time) error {
	q := `UPDATE conversations SET ` + readColumn(role) + ` = ? WHERE id = ?` //nolint:gosec // 列名は固定の2つから選ぶ
	_, err := s.db.ExecContext(ctx, q, at, convID)
	return err
}
