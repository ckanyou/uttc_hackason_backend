package mysql

import (
	"context"
	"database/sql"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// auctionCols は items のオークションの列（定額の商品では NULL か 0）。
type auctionCols struct {
	start  sql.NullInt64
	ends   sql.NullTime
	closed sql.NullTime
	count  int
	top    sql.NullString
}

func (c auctionCols) toDomain(sale domain.SaleType) *domain.Auction {
	if sale != domain.SaleAuction || !c.ends.Valid {
		return nil
	}
	a := &domain.Auction{StartPrice: int(c.start.Int64), EndsAt: c.ends.Time, BidCount: c.count, TopBidderID: c.top.String}
	if c.closed.Valid {
		t := c.closed.Time
		a.ClosedAt = &t
	}
	return a
}

func saleType(it domain.Item) domain.SaleType {
	if it.Auction != nil {
		return domain.SaleAuction
	}
	return domain.SaleFixed
}

// auctionArgs は INSERT・UPDATE に渡す開始価格と終了時刻（定額なら NULL）。
func auctionArgs(it domain.Item) (start, ends any) {
	if it.Auction == nil {
		return nil, nil
	}
	return it.Auction.StartPrice, it.Auction.EndsAt
}

// PlaceBid は商品行を FOR UPDATE でロックしてから確かめて書く。同じ商品への入札は、このロックで1件ずつ順に処理される。
// UNIQUE(item_id, amount) は最後の砦（ロックの外で同じ金額が入っても、2件目は DB が拒む）。
func (s *Store) PlaceBid(ctx context.Context, b domain.Bid, now time.Time) (domain.BidResult, error) {
	var res domain.BidResult
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var status domain.ItemStatus
		var sale domain.SaleType
		var price int
		var au auctionCols
		err := tx.QueryRowContext(ctx, `SELECT seller_id, title, price, status, sale_type, start_price, auction_ends_at, auction_closed_at, bid_count, top_bidder_id
FROM items WHERE id = ? FOR UPDATE`, b.ItemID).
			Scan(&res.SellerID, &res.Title, &price, &status, &sale, &au.start, &au.ends, &au.closed, &au.count, &au.top)
		if err != nil {
			return notFound(err)
		}
		a := au.toDomain(sale)
		switch {
		case status == domain.ItemDraft || status == domain.ItemHidden:
			return domain.ErrNotFound
		case a == nil:
			return domain.ErrConflict
		case res.SellerID == b.BidderID:
			return domain.ErrForbidden
		case status != domain.ItemOnSale || !now.Before(a.EndsAt):
			return domain.ErrAuctionEnded // 終了時刻はロックした行の値で判定するので、締め切りの直後に通ることはない
		case a.BidCount > 0 && a.TopBidderID == b.BidderID:
			return domain.AlreadyTop()
		}
		if min := domain.NextMinBid(a.BidCount, a.StartPrice, price); b.Amount < min {
			return domain.BidTooLow(min)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO bids (id, item_id, bidder_id, amount, created_at) VALUES (?, ?, ?, ?, ?)`,
			b.ID, b.ItemID, b.BidderID, b.Amount, b.At)
		if isDuplicate(err) {
			return domain.ErrConflict
		}
		if err != nil {
			return err
		}
		ends := domain.ExtendedEnd(a.EndsAt, now)
		if _, err := tx.ExecContext(ctx, `UPDATE items SET price = ?, bid_count = bid_count + 1, top_bidder_id = ?, auction_ends_at = ?, updated_at = ?
WHERE id = ?`, b.Amount, b.BidderID, ends, now, b.ItemID); err != nil {
			return err
		}
		res.Bid, res.PrevTopID, res.Price, res.EndsAt, res.BidCount = b, a.TopBidderID, b.Amount, ends, a.BidCount+1
		return nil
	})
	if err != nil {
		return domain.BidResult{}, err
	}
	return res, nil
}

func (s *Store) ListBids(ctx context.Context, itemID string, limit int) ([]domain.Bid, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.id, b.bidder_id, b.amount, b.created_at, u.nickname
FROM bids b JOIN users u ON u.id = b.bidder_id
WHERE b.item_id = ? ORDER BY b.amount DESC LIMIT ?`, itemID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Bid{}
	for rows.Next() {
		b := domain.Bid{ItemID: itemID}
		if err := rows.Scan(&b.ID, &b.BidderID, &b.Amount, &b.At, &b.BidderLabel); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// CloseEndedAuctions は「終了時刻を過ぎて、まだ締めていない」商品を1件ずつ締める。
//
// 1件ごとに「auction_closed_at IS NULL なら今の時刻を入れる」UPDATE を主キーで1回だけ実行し、変わった行が1なら
// このサーバーが締めた、0ならほかのサーバーが先に締めた（返さない）。複数の行をまとめてロックしないので、
// 何台が同時に締めてもデッドロックしない（以前の「まとめて FOR UPDATE」はほかの行の締めと索引のロックで
// デッドロックすることがあった）。入札（商品の行を FOR UPDATE）とは同じ行のロックで順番になり、
// 終了時刻の条件も UPDATE の中で見るので、延長された直後の商品を締めてしまうことはない。
func (s *Store) CloseEndedAuctions(ctx context.Context, now time.Time, limit int) ([]domain.ClosedAuction, error) {
	ids, err := s.endedAuctionIDs(ctx, now, limit)
	if err != nil {
		return nil, err
	}
	out := []domain.ClosedAuction{}
	for _, id := range ids {
		res, err := s.db.ExecContext(ctx, `UPDATE items SET auction_closed_at = ?
WHERE id = ? AND sale_type = 'auction' AND auction_closed_at IS NULL AND auction_ends_at <= ? AND status = 'on_sale'`, now, id, now)
		if err != nil {
			return out, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			continue // ほかのサーバーが先に締めた・入札で延長された
		}
		var c domain.ClosedAuction
		if err := s.db.QueryRowContext(ctx, `SELECT id, seller_id, title, price, COALESCE(top_bidder_id, '') FROM items WHERE id = ?`, id).
			Scan(&c.ItemID, &c.SellerID, &c.Title, &c.Price, &c.WinnerID); err != nil {
			return out, err
		}
		out = append(out, c)
	}
	return out, nil
}

// endedAuctionIDs は締める候補（ロックはしない。締めるかどうかは1件ずつの UPDATE で決める）。
func (s *Store) endedAuctionIDs(ctx context.Context, now time.Time, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM items
WHERE sale_type = 'auction' AND auction_closed_at IS NULL AND auction_ends_at <= ? AND status = 'on_sale'
ORDER BY auction_ends_at LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
