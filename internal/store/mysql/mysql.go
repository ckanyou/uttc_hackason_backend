// Package mysql は usecase.Store の MySQL 実装。
//
// SQL はすべてプレースホルダ（?）で値を渡し、文字列連結で値を埋め込まない（SQL インジェクション対策）。
// ドライバ（github.com/go-sql-driver/mysql）の登録は cmd/server で行い、このパッケージは database/sql だけに依存する。
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

// ConfigurePool は接続プールに上限を設ける（長時間動かしても接続が増え続けない）。
func ConfigurePool(db *sql.DB) {
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(20)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
}

// isDuplicate は MySQL の重複キーエラー（1062）か判定する。
// ドライバ型に依存しないよう文字列で判定している（ドライバのエラー文は "Error 1062 (23000): ..."）。
func isDuplicate(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Error 1062")
}

// likeEscape は LIKE の特殊文字（% _ \）を文字として扱わせる。
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	return err
}

// ---- users ----

func (s *Store) CreateUser(ctx context.Context, u domain.User) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, firebase_uid, nickname, avatar_url, campus, bio, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.FirebaseUID, u.Nickname, u.AvatarURL, u.Campus, u.Bio, u.CreatedAt)
	if isDuplicate(err) {
		return domain.ErrConflict
	}
	return err
}

const userCols = `id, firebase_uid, nickname, avatar_url, campus, bio, created_at`

func scanUser(row *sql.Row) (domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.FirebaseUID, &u.Nickname, &u.AvatarURL, &u.Campus, &u.Bio, &u.CreatedAt)
	return u, notFound(err)
}

func (s *Store) UserByFirebaseUID(ctx context.Context, fuid string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE firebase_uid = ?`, fuid))
}

func (s *Store) UserByID(ctx context.Context, id string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// ---- categories ----

func (s *Store) ListCategories(ctx context.Context) ([]domain.Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(parent_id, ''), name, sort_order FROM categories ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Category{}
	for rows.Next() {
		var c domain.Category
		if err := rows.Scan(&c.ID, &c.ParentID, &c.Name, &c.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- items ----

// thumbPosition は一覧用の小さい画像を置く item_images.position。
// 列を足すマイグレーション（手作業で本番に流す必要があり、コードより先に流し忘れると一覧が壊れる）を避け、
// 既存の表の使っていない番号（画像は 0〜3）に置く。一覧は「小さい画像 → 無ければ1枚目」の順で使う。
const thumbPosition = 255

// insertImages は画像（0〜3）と小さい画像（255）を入れる。
func insertImages(ctx context.Context, tx *sql.Tx, it domain.Item) error {
	for i, u := range it.Images {
		if _, err := tx.ExecContext(ctx, `INSERT INTO item_images (item_id, position, url) VALUES (?, ?, ?)`, it.ID, i, u); err != nil {
			return err
		}
	}
	if it.Thumbnail != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO item_images (item_id, position, url) VALUES (?, ?, ?)`, it.ID, thumbPosition, it.Thumbnail); err != nil {
			return err
		}
	}
	return nil
}

const (
	listItemsHead = `SELECT i.id, i.title, i.price, i.status, COALESCE(th.url, im.url, ''), i.like_count, i.created_at, i.category_id, i.item_condition, i.shipping_payer,
i.sale_type, i.auction_ends_at, i.bid_count
FROM items i
LEFT JOIN item_images th ON th.item_id = i.id AND th.position = 255
LEFT JOIN item_images im ON im.item_id = i.id AND im.position = 0
WHERE `
	listItemsTail = `
ORDER BY i.created_at DESC, i.id DESC
LIMIT ?`
	// 開催中のオークションは、終わるのが早い順（索引 idx_items_auction_open を使う）
	listAuctionsTail = `
ORDER BY i.auction_ends_at, i.id
LIMIT ?`
)

// ListItems は一覧を1本の SQL で返す（サムネイルは JOIN で取得し、N+1 にしない）。
func (s *Store) ListItems(ctx context.Context, f usecase.ItemFilter) ([]domain.ItemSummary, error) {
	where := []string{"i.status IN ('on_sale', 'trading', 'sold')"}
	if f.HideSold {
		where = []string{"i.status IN ('on_sale', 'trading')"}
	}
	args := []any{}
	if f.OnSale {
		// 終わったオークションは、もう買えない（落札者の手続き待ち）ので「販売中」に出さない
		where = []string{"i.status = 'on_sale'", "(i.sale_type = 'fixed' OR i.auction_ends_at > ?)"}
		args = append(args, f.Now)
	}
	// 日本語の検索: 全文索引は ngram（2文字ずつ）で作ってある。
	// - 2文字以上の語は BOOLEAN MODE の「+"語"」（その並びを含む）にする。自然言語モードだと
	//   「線形代数」が「線形・形代・代数」のどれかを含めば一致してしまい、関係ない商品まで出る
	// - 1文字の語は ngram の索引に無いので、商品名の LIKE で探す
	// タグ: 本文に無くても、タグ（別名を含む・表記ゆれをそろえた形）に一致すれば見つける。
	//   語ごとに「本文に含む OR タグの鍵に一致（2文字以上は前方一致）」で、語どうしは AND
	const tagKey = "EXISTS (SELECT 1 FROM item_tag_keys k WHERE k.item_id = i.id AND k.norm LIKE ?)"
	for _, t := range usecase.SearchTerms(f.Query) {
		long := utf8.RuneCountInString(t) >= 2
		var text string
		if long {
			// 語の中の " は検索式を壊すので除く。値はプレースホルダで渡すので SQL には混ざらない
			text = "MATCH(i.title, i.description) AGAINST (? IN BOOLEAN MODE)"
			args = append(args, `+"`+strings.ReplaceAll(t, `"`, "")+`"`)
		} else {
			text = "i.title LIKE ?"
			args = append(args, "%"+likeEscape(t)+"%")
		}
		n := domain.NormalizeTag(t)
		if n == "" { // 記号だけの語はタグと比べない（空の前方一致は全件になる）
			where = append(where, text)
			continue
		}
		key := likeEscape(n)
		if long {
			key += "%"
		}
		where = append(where, "("+text+" OR "+tagKey+")")
		args = append(args, key)
	}
	if f.Tag != "" {
		where = append(where, "EXISTS (SELECT 1 FROM item_tag_keys k WHERE k.item_id = i.id AND k.norm = ?)")
		args = append(args, f.Tag)
	}
	if f.SellerID != "" {
		where = append(where, "i.seller_id = ?")
		args = append(args, f.SellerID)
	}
	if f.ExcludeSellerID != "" {
		where = append(where, "i.seller_id <> ?")
		args = append(args, f.ExcludeSellerID)
	}
	if f.ExcludeBlockedBy != "" {
		where = append(where, "NOT EXISTS (SELECT 1 FROM blocks b WHERE b.blocker_id = ? AND b.blocked_id = i.seller_id)")
		args = append(args, f.ExcludeBlockedBy)
	}
	if f.CategoryID != "" {
		where = append(where, "i.category_id = ?")
		args = append(args, f.CategoryID)
	}
	if f.Campus != "" {
		where = append(where, "i.campus = ?")
		args = append(args, f.Campus)
	}
	if f.MinPrice > 0 {
		where = append(where, "i.price >= ?")
		args = append(args, f.MinPrice)
	}
	if f.MaxPrice > 0 {
		where = append(where, "i.price <= ?")
		args = append(args, f.MaxPrice)
	}
	tail := listItemsTail
	if f.Auctions {
		where = append(where, "i.status = 'on_sale'", "i.sale_type = 'auction'", "i.auction_closed_at IS NULL", "i.auction_ends_at > ?")
		args = append(args, f.Now)
		tail, f.Cursor = listAuctionsTail, nil
	}
	if f.Cursor != nil {
		where = append(where, "(i.created_at, i.id) < (?, ?)")
		args = append(args, f.Cursor.CreatedAt, f.Cursor.ID)
	}
	args = append(args, f.Limit)

	// where の各要素は上で定義した固定文字列だけ。利用者の入力は args（プレースホルダ）でのみ渡る。
	q := listItemsHead + strings.Join(where, " AND ") + tail //nolint:gosec // 連結するのは固定文字列のみ
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.ItemSummary, 0, f.Limit)
	for rows.Next() {
		var it domain.ItemSummary
		var sale domain.SaleType
		var ends sql.NullTime
		if err := rows.Scan(&it.ID, &it.Title, &it.Price, &it.Status, &it.Thumbnail, &it.LikeCount, &it.CreatedAt, &it.CategoryID, &it.Condition, &it.Payer,
			&sale, &ends, &it.BidCount); err != nil {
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

func (s *Store) GetItem(ctx context.Context, id string) (domain.Item, error) {
	var it domain.Item
	var au auctionCols
	err := s.db.QueryRowContext(ctx, `SELECT id, seller_id, category_id, title, description, price, item_condition, status,
campus, course_code, like_count, shipping_payer, shipping_method, ship_from, ship_days, created_at, updated_at,
sale_type, start_price, auction_ends_at, auction_closed_at, bid_count, top_bidder_id FROM items WHERE id = ?`, id).
		Scan(&it.ID, &it.SellerID, &it.CategoryID, &it.Title, &it.Description, &it.Price, &it.Condition, &it.Status,
			&it.Campus, &it.CourseCode, &it.LikeCount, &it.Payer, &it.Method, &it.From, &it.Days, &it.CreatedAt, &it.UpdatedAt,
			&it.SaleType, &au.start, &au.ends, &au.closed, &au.count, &au.top)
	if err != nil {
		return domain.Item{}, notFound(err)
	}
	it.Auction = au.toDomain(it.SaleType)
	rows, err := s.db.QueryContext(ctx, `SELECT position, url FROM item_images WHERE item_id = ? ORDER BY position`, id)
	if err != nil {
		return domain.Item{}, err
	}
	defer func() { _ = rows.Close() }()
	it.Images = []string{}
	for rows.Next() {
		var pos int
		var u string
		if err := rows.Scan(&pos, &u); err != nil {
			return domain.Item{}, err
		}
		if pos == thumbPosition {
			it.Thumbnail = u
		} else {
			it.Images = append(it.Images, u)
		}
	}
	if err := rows.Err(); err != nil {
		return domain.Item{}, err
	}
	tags, err := s.readTags(ctx, id)
	if err != nil {
		return domain.Item{}, err
	}
	it.Tags = tags
	return it, nil
}

func (s *Store) CreateItem(ctx context.Context, it domain.Item) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		start, ends := auctionArgs(it)
		_, err := tx.ExecContext(ctx, `INSERT INTO items (id, seller_id, category_id, title, description, price, item_condition,
status, campus, course_code, shipping_payer, shipping_method, ship_from, ship_days, created_at, updated_at, sale_type, start_price, auction_ends_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			it.ID, it.SellerID, it.CategoryID, it.Title, it.Description, it.Price, it.Condition,
			it.Status, it.Campus, it.CourseCode, it.Payer, it.Method, it.From, it.Days, it.CreatedAt, it.UpdatedAt, saleType(it), start, ends)
		if err != nil {
			return err
		}
		if err := writeTags(ctx, tx, it.ID, it.TagRows); err != nil {
			return err
		}
		return insertImages(ctx, tx, it)
	})
}

func (s *Store) UpdateItem(ctx context.Context, it domain.Item) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// 出品中・本人・入札なしのときだけ。購入や入札と同時に押されても、どちらか一方だけが通る
		// （購入と入札は FOR UPDATE で行をロックし、この UPDATE も同じ行のロックを取るので、順に処理される）
		start, ends := auctionArgs(it)
		res, err := tx.ExecContext(ctx, `UPDATE items SET category_id = ?, title = ?, description = ?, price = ?, item_condition = ?,
shipping_payer = ?, shipping_method = ?, ship_from = ?, ship_days = ?, updated_at = ?,
sale_type = ?, start_price = ?, auction_ends_at = ?, auction_closed_at = NULL
WHERE id = ? AND seller_id = ? AND status = 'on_sale' AND bid_count = 0`,
			it.CategoryID, it.Title, it.Description, it.Price, it.Condition, it.Payer, it.Method, it.From, it.Days, it.UpdatedAt,
			saleType(it), start, ends, it.ID, it.SellerID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_images WHERE item_id = ?`, it.ID); err != nil {
			return err
		}
		if err := writeTags(ctx, tx, it.ID, it.TagRows); err != nil {
			return err
		}
		return insertImages(ctx, tx, it)
	})
}

func (s *Store) ChangePrice(ctx context.Context, id, sellerID string, from, to int, at time.Time) error {
	// 見ていた価格（from）のときだけ変える。購入は FOR UPDATE で行をロックするので、購入と同時でもどちらか一方だけが通る
	res, err := s.db.ExecContext(ctx, `UPDATE items SET price = ?, updated_at = ?
WHERE id = ? AND seller_id = ? AND status = 'on_sale' AND sale_type = 'fixed' AND price = ?`, to, at, id, sellerID, from)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var price int
		err := s.db.QueryRowContext(ctx, `SELECT price FROM items WHERE id = ? AND seller_id = ? AND status = 'on_sale' AND sale_type = 'fixed'`,
			id, sellerID).Scan(&price)
		if err == nil && price != from {
			return domain.ErrPriceChanged
		}
		return domain.ErrConflict
	}
	return nil
}

func (s *Store) HideItem(ctx context.Context, id, sellerID string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE items SET status = 'hidden', updated_at = ? WHERE id = ? AND seller_id = ? AND status = 'on_sale' AND bid_count = 0`,
		at, id, sellerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrConflict
	}
	return nil
}

// ---- transactions ----

func (s *Store) Purchase(ctx context.Context, t domain.Transaction) (domain.Transaction, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var status domain.ItemStatus
		var sale domain.SaleType
		var ends sql.NullTime
		var top sql.NullString
		// FOR UPDATE で商品行をロックし、同時購入（と、同時の編集・入札）を直列化する。
		err := tx.QueryRowContext(ctx, `SELECT seller_id, price, status, shipping_method, sale_type, auction_ends_at, top_bidder_id
FROM items WHERE id = ? FOR UPDATE`, t.ItemID).
			Scan(&t.SellerID, &t.Price, &status, &t.ShippingMethod, &sale, &ends, &top)
		if err != nil {
			return notFound(err)
		}
		switch {
		case status == domain.ItemDraft || status == domain.ItemHidden:
			return domain.ErrNotFound
		case t.SellerID == t.BuyerID:
			return domain.ErrForbidden
		case status != domain.ItemOnSale:
			return domain.ErrConflict
		case sale == domain.SaleAuction && ends.Valid && t.CreatedAt.Before(ends.Time):
			return domain.ErrConflict // まだ入札を受け付けている
		case sale == domain.SaleAuction && top.String != t.BuyerID:
			return domain.ErrForbidden // 落札者だけが買える
		case t.ExpectedPrice != 0 && t.ExpectedPrice != t.Price:
			return domain.ErrPriceChanged // 見ていた価格と違う額では買わせない
		}
		var a domain.ShippingAddress
		if t.Address != nil {
			a = *t.Address
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO transactions (id, item_id, buyer_id, seller_id, price, status, payment_method, delivery_place,
shipping_method, ship_name, ship_postal, ship_prefecture, ship_address, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.ItemID, t.BuyerID, t.SellerID, t.Price, t.Status, t.PaymentMethod, t.DeliveryPlace,
			t.ShippingMethod, a.Name, a.PostalCode, a.Prefecture, a.Address, t.CreatedAt, t.UpdatedAt)
		if isDuplicate(err) {
			return domain.ErrConflict // UNIQUE(active_item_id) が最後の砦
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE items SET status = 'trading', updated_at = ? WHERE id = ?`, t.UpdatedAt, t.ItemID)
		return err
	})
	if err != nil {
		return domain.Transaction{}, err
	}
	return t, nil
}

func (s *Store) GetTransaction(ctx context.Context, id string) (domain.Transaction, error) {
	var t domain.Transaction
	var a domain.ShippingAddress
	err := s.db.QueryRowContext(ctx, `SELECT id, item_id, buyer_id, seller_id, price, status, payment_method, delivery_place,
shipping_method, ship_name, ship_postal, ship_prefecture, ship_address, created_at, updated_at
FROM transactions WHERE id = ?`, id).
		Scan(&t.ID, &t.ItemID, &t.BuyerID, &t.SellerID, &t.Price, &t.Status, &t.PaymentMethod, &t.DeliveryPlace,
			&t.ShippingMethod, &a.Name, &a.PostalCode, &a.Prefecture, &a.Address, &t.CreatedAt, &t.UpdatedAt)
	if a.PostalCode != "" {
		t.Address = &a
	}
	return t, notFound(err)
}

// LastShippingAddress は最後に使った配送先（索引 buyer_id, created_at を後ろから1件）。
func (s *Store) LastShippingAddress(ctx context.Context, buyerID string) (domain.ShippingAddress, error) {
	var a domain.ShippingAddress
	err := s.db.QueryRowContext(ctx, `SELECT ship_name, ship_postal, ship_prefecture, ship_address FROM transactions
WHERE buyer_id = ? AND ship_postal <> '' ORDER BY created_at DESC LIMIT 1`, buyerID).
		Scan(&a.Name, &a.PostalCode, &a.Prefecture, &a.Address)
	return a, notFound(err)
}

func (s *Store) UpdateTransactionStatus(ctx context.Context, id string, from, to domain.TxStatus, item domain.ItemStatus, review *domain.Review) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		res, err := tx.ExecContext(ctx, `UPDATE transactions SET status = ?, updated_at = ? WHERE id = ? AND status = ?`, to, now, id, from)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return domain.ErrConflict // 他の操作が先に状態を変えた
		}
		if review != nil {
			_, err := tx.ExecContext(ctx, `INSERT INTO reviews (id, transaction_id, reviewer_id, reviewee_id, rating, comment, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, review.ID, review.TransactionID, review.ReviewerID, review.RevieweeID, review.Rating, review.Comment, review.CreatedAt)
			if isDuplicate(err) {
				return domain.ErrConflict
			}
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE items SET status = ?, updated_at = ? WHERE id = (SELECT item_id FROM transactions WHERE id = ?)`,
			item, now, id)
		return err
	})
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
