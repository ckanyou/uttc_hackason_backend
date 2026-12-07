package mysql

import (
	"context"
	"strings"
	"time"
)

// Translations は覚えている翻訳を1回の問い合わせで引く。
func (s *Store) Translations(ctx context.Context, lang string, hashes []string) (map[string]string, error) {
	out := map[string]string{}
	if len(hashes) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(hashes)+1)
	args = append(args, lang)
	for _, h := range hashes {
		args = append(args, h)
	}
	const head = `SELECT src_hash, translated FROM text_translations WHERE lang = ? AND src_hash IN (`
	q := head + strings.Repeat("?,", len(hashes)-1) + "?)" //nolint:gosec // 増えるのは ? だけ
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var h, v string
		if err := rows.Scan(&h, &v); err != nil {
			return nil, err
		}
		out[h] = v
	}
	return out, rows.Err()
}

// SaveTranslations は翻訳をまとめて保存する（同じ文の訳が先に入っていれば上書き）。
func (s *Store) SaveTranslations(ctx context.Context, lang string, byHash map[string]string, at time.Time) error {
	if len(byHash) == 0 {
		return nil
	}
	args := make([]any, 0, len(byHash)*4)
	for h, v := range byHash {
		args = append(args, lang, h, v, at)
	}
	const head = `INSERT INTO text_translations (lang, src_hash, translated, created_at) VALUES `
	const tail = ` ON DUPLICATE KEY UPDATE translated = VALUES(translated), created_at = VALUES(created_at)`
	q := head + strings.Repeat("(?, ?, ?, ?),", len(byHash)-1) + "(?, ?, ?, ?)" + tail //nolint:gosec // 増えるのは ? だけ
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}
