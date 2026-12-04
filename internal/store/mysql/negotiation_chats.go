package mysql

import (
	"context"
	"strings"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) AddNegotiationTurns(ctx context.Context, convID, userID string, turns []domain.NegotiationTurn) error {
	if len(turns) == 0 {
		return nil
	}
	ph := strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?, ?, ?), ", len(turns)), ", ")
	args := make([]any, 0, len(turns)*6)
	for _, t := range turns {
		args = append(args, t.ID, convID, userID, t.Role, t.Text, t.CreatedAt)
	}
	q := `INSERT INTO negotiation_chats (id, conversation_id, user_id, role, body, created_at) VALUES ` + ph //nolint:gosec // プレースホルダのみ連結
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}

// NegotiationTurns は新しい方から limit 件を取り、古い順に並べて返す。
func (s *Store) NegotiationTurns(ctx context.Context, convID, userID string, limit int) ([]domain.NegotiationTurn, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, role, body, created_at FROM (
  SELECT id, role, body, created_at FROM negotiation_chats WHERE conversation_id = ? AND user_id = ?
  ORDER BY created_at DESC, id DESC LIMIT ?) t ORDER BY created_at, id`, convID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.NegotiationTurn{}
	for rows.Next() {
		var t domain.NegotiationTurn
		if err := rows.Scan(&t.ID, &t.Role, &t.Text, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ClearNegotiationTurns(ctx context.Context, convID, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM negotiation_chats WHERE conversation_id = ? AND user_id = ?`, convID, userID)
	return err
}
