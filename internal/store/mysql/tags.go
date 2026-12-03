package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// writeTags は商品のタグを入れ替える（同じトランザクションの中で）。rows が nil なら何もしない（今のタグのまま）。
func writeTags(ctx context.Context, tx *sql.Tx, itemID string, rows []domain.ItemTag) error {
	if rows == nil {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_tag_keys WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	tagQ := make([]string, len(rows))
	tagArgs := make([]any, 0, len(rows)*4)
	seen := map[string]bool{}
	var keyQ []string
	var keyArgs []any
	for i, r := range rows {
		tagQ[i] = "(?, ?, ?, ?)"
		tagArgs = append(tagArgs, itemID, i, r.Label, r.Norm)
		for _, k := range r.Keys {
			if !seen[k] {
				seen[k] = true
				keyQ = append(keyQ, "(?, ?)")
				keyArgs = append(keyArgs, itemID, k)
			}
		}
	}
	// 連結するのは "(?, ?, ?, ?)" などの固定文字列だけ。値はすべてプレースホルダで渡す
	if _, err := tx.ExecContext(ctx, `INSERT INTO item_tags (item_id, position, label, norm) VALUES `+strings.Join(tagQ, ", "), tagArgs...); err != nil { //nolint:gosec // 固定文字列のみ連結
		return err
	}
	if len(keyQ) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO item_tag_keys (item_id, norm) VALUES `+strings.Join(keyQ, ", "), keyArgs...) //nolint:gosec // 固定文字列のみ連結
	return err
}

// readTags は表示用のタグ（並び順どおり）。
func (s *Store) readTags(ctx context.Context, itemID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT label FROM item_tags WHERE item_id = ? ORDER BY position`, itemID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) TagAliases(ctx context.Context, norms []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(norms) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?, ", len(norms)), ", ")
	args := make([]any, len(norms))
	for i, n := range norms {
		args[i] = n
	}
	rows, err := s.db.QueryContext(ctx, `SELECT norm, aliases FROM tag_aliases WHERE norm IN (`+ph+`)`, args...) //nolint:gosec // プレースホルダのみ連結
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var n string
		var raw []byte
		if err := rows.Scan(&n, &raw); err != nil {
			return nil, err
		}
		var as []string
		if json.Unmarshal(raw, &as) == nil {
			out[n] = as
		}
	}
	return out, rows.Err()
}

func (s *Store) SaveTagAliases(ctx context.Context, m map[string][]string, at time.Time) error {
	for n, as := range m {
		if as == nil {
			as = []string{}
		}
		raw, err := json.Marshal(as)
		if err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO tag_aliases (norm, aliases, updated_at) VALUES (?, ?, ?)
ON DUPLICATE KEY UPDATE aliases = VALUES(aliases), updated_at = VALUES(updated_at)`, n, string(raw), at); err != nil { // []byte だと JSON 列に入らない（binary 扱い）
			return err
		}
	}
	return nil
}

// PopularTags は販売中の商品のタグを数える（表示名は、その形で最も多く使われている書き方）。
func (s *Store) PopularTags(ctx context.Context, prefix string, limit int) ([]domain.TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.norm, t.label, COUNT(*) AS c FROM item_tags t
JOIN items i ON i.id = t.item_id AND i.status = 'on_sale'
WHERE t.norm LIKE ? GROUP BY t.norm, t.label ORDER BY c DESC, t.label LIMIT ?`, likeEscape(prefix)+"%", limit*4)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	idx := map[string]int{}
	out := []domain.TagCount{}
	for rows.Next() {
		var n, l string
		var c int
		if err := rows.Scan(&n, &l, &c); err != nil {
			return nil, err
		}
		if i, ok := idx[n]; ok { // 同じタグの別の書き方は数だけ足す（先に来た＝多い書き方を表示名にする）
			out[i].Count += c
			continue
		}
		if len(out) == limit {
			continue
		}
		idx[n] = len(out)
		out = append(out, domain.TagCount{Label: l, Count: c})
	}
	return out, rows.Err()
}
