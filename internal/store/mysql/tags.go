package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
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

// ItemsSharingTags は、鍵を共有する数で数えてから商品を引く（索引 idx_item_tag_keys_norm を使う）。
func (s *Store) ItemsSharingTags(ctx context.Context, keys []string, excludeID string, f usecase.ItemFilter) ([]domain.SharedTagItem, error) {
	if len(keys) == 0 {
		return []domain.SharedTagItem{}, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?, ", len(keys)), ", ")
	args := make([]any, 0, len(keys)+6)
	for _, k := range keys {
		args = append(args, k)
	}
	args = append(args, excludeID, f.Now, f.ExcludeSellerID, f.ExcludeBlockedBy, f.Limit)
	// 連結するのはプレースホルダ（?）だけ。値はすべて args で渡す
	q := sharedHead + ph + sharedTail //nolint:gosec // プレースホルダ（?）のみ連結
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanShared(rows)
}

const sharedHead = `SELECT i.id, i.title, i.price, i.status, COALESCE(th.url, im.url, ''), i.like_count, i.created_at, i.category_id, i.item_condition,
i.shipping_payer, i.sale_type, i.auction_ends_at, i.bid_count, s.shared
FROM (SELECT item_id, COUNT(*) AS shared FROM item_tag_keys WHERE norm IN (`

const sharedTail = `) GROUP BY item_id) s
JOIN items i ON i.id = s.item_id
LEFT JOIN item_images th ON th.item_id = i.id AND th.position = 255
LEFT JOIN item_images im ON im.item_id = i.id AND im.position = 0
WHERE i.id <> ? AND i.status = 'on_sale' AND (i.sale_type = 'fixed' OR i.auction_ends_at > ?)
  AND i.seller_id <> ?
  AND NOT EXISTS (SELECT 1 FROM blocks b WHERE b.blocker_id = ? AND b.blocked_id = i.seller_id)
ORDER BY s.shared DESC, i.created_at DESC
LIMIT ?`

func scanShared(rows *sql.Rows) ([]domain.SharedTagItem, error) {
	out := []domain.SharedTagItem{}
	for rows.Next() {
		var it domain.SharedTagItem
		var sale domain.SaleType
		var ends sql.NullTime
		if err := rows.Scan(&it.ID, &it.Title, &it.Price, &it.Status, &it.Thumbnail, &it.LikeCount, &it.CreatedAt, &it.CategoryID,
			&it.Condition, &it.Payer, &sale, &ends, &it.BidCount, &it.Shared); err != nil {
			return nil, err
		}
		if sale == domain.SaleAuction && ends.Valid {
			t := ends.Time
			it.Auction, it.EndsAt = true, &t
		} else {
			it.BidCount = 0
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
