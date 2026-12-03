package usecase

import (
	"context"
	"log/slog"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// maxBidsShown は入札履歴に出す件数（高い順）。
const maxBidsShown = 20

// PlaceBid は入札する。確かめる順番:
//  1. 入力（金額の範囲）とブロック（出品者とブロックし合っていれば入札できない）
//  2. ストアが商品行をロックしたうえで、オークションか・出品中か・終わっていないか・自分の出品でないか・最小額以上か
//
// 2 をロックの中で行うので、同時に何件入札が来ても「同じ価格に2人が入札できた」「終了後に入札できた」は起きない。
func (s *Service) PlaceBid(ctx context.Context, bidder domain.User, itemID string, in domain.BidInput) (domain.Item, error) {
	if !domain.IsValidID(itemID) {
		return domain.Item{}, domain.ErrNotFound
	}
	if err := in.Validate(); err != nil {
		return domain.Item{}, err
	}
	if it, err := s.store.GetItem(ctx, itemID); err == nil {
		if err := s.checkBlock(ctx, bidder.ID, it.SellerID); err != nil {
			return domain.Item{}, err
		}
	}
	now := s.now().UTC()
	res, err := s.store.PlaceBid(ctx, domain.Bid{ID: domain.NewID(), ItemID: itemID, BidderID: bidder.ID, Amount: in.Amount, At: now}, now)
	if err != nil {
		return domain.Item{}, err
	}
	s.firstPage.Clear()
	// お知らせは付随する記録なので、失敗しても入札は取り消さない
	s.notify(ctx, res.SellerID, bidder, domain.Notification{Type: domain.NotifyBid, ItemID: itemID, ItemTitle: res.Title, Price: res.Price})
	if res.PrevTopID != "" && res.PrevTopID != bidder.ID {
		// 上回られた人には入札者の名前を出さない（誰が入札したかは伏せる）
		s.notify(ctx, res.PrevTopID, domain.User{}, domain.Notification{Type: domain.NotifyOutbid, ItemID: itemID, ItemTitle: res.Title, Price: res.Price})
	}
	return s.GetItem(ctx, itemID)
}

// Bids は入札の履歴（高い順）。入札者は伏せた名前で返し、見ている本人の入札には印を付ける。
func (s *Service) Bids(ctx context.Context, viewerID, itemID string) ([]domain.Bid, error) {
	if !domain.IsValidID(itemID) {
		return nil, domain.ErrNotFound
	}
	if _, err := s.GetItem(ctx, itemID); err != nil { // 取り下げた商品などの履歴は見せない
		return nil, err
	}
	bids, err := s.store.ListBids(ctx, itemID, maxBidsShown)
	if err != nil {
		return nil, err
	}
	for i := range bids {
		bids[i].Mine = viewerID != "" && bids[i].BidderID == viewerID
		bids[i].BidderLabel = domain.MaskName(bids[i].BidderLabel)
	}
	return bids, nil
}

// CloseEndedAuctions は終わったオークションを締め、落札者と出品者に知らせる。
// ストアが「まだ締めていない行」だけを返すので、何回・何台から呼んでも知らせは1回だけ。
func (s *Service) CloseEndedAuctions(ctx context.Context) int {
	closed, err := s.store.CloseEndedAuctions(ctx, s.now().UTC(), 50)
	if err != nil {
		return 0
	}
	for _, c := range closed {
		if c.WinnerID == "" {
			s.notify(ctx, c.SellerID, domain.User{}, domain.Notification{Type: domain.NotifyAuctionUnsold, ItemID: c.ItemID, ItemTitle: c.Title})
			continue
		}
		winner, _ := s.store.UserByID(ctx, c.WinnerID)
		seller, _ := s.store.UserByID(ctx, c.SellerID)
		s.notify(ctx, c.WinnerID, seller, domain.Notification{Type: domain.NotifyAuctionWon, ItemID: c.ItemID, ItemTitle: c.Title, Price: c.Price})
		s.notify(ctx, c.SellerID, winner, domain.Notification{Type: domain.NotifyAuctionSold, ItemID: c.ItemID, ItemTitle: c.Title, Price: c.Price})
	}
	if len(closed) > 0 {
		s.firstPage.Clear()
	}
	return len(closed)
}

// RunAuctionCloser は一定の間隔で終わったオークションを締める（ctx が終わるまで）。
// Cloud Run は使われていないと 0 台になるので、商品ページを開いたときにも締める（GetItem）。
func (s *Service) RunAuctionCloser(ctx context.Context, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n := s.CloseEndedAuctions(ctx); n > 0 && log != nil {
				log.Info("auctions closed", "count", n)
			}
		}
	}
}

// SetClock は現在時刻の取り方を差し替える（テストでオークションの終了を進めるため）。
func (s *Service) SetClock(now func() time.Time) { s.now = now }
