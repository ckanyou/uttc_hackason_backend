package memory

import (
	"context"
	"sort"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// PlaceBid は MySQL 版と同じ確かめ方を、ストア全体のロックの中で行う。
func (s *Store) PlaceBid(_ context.Context, b domain.Bid, now time.Time) (domain.BidResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[b.ItemID]
	if !ok || it.Status == domain.ItemDraft || it.Status == domain.ItemHidden {
		return domain.BidResult{}, domain.ErrNotFound
	}
	a := it.Auction
	switch {
	case a == nil:
		return domain.BidResult{}, domain.ErrConflict
	case it.SellerID == b.BidderID:
		return domain.BidResult{}, domain.ErrForbidden
	case it.Status != domain.ItemOnSale || !now.Before(a.EndsAt):
		return domain.BidResult{}, domain.ErrAuctionEnded
	case a.BidCount > 0 && a.TopBidderID == b.BidderID:
		return domain.BidResult{}, domain.AlreadyTop()
	}
	if min := domain.NextMinBid(a.BidCount, a.StartPrice, it.Price); b.Amount < min {
		return domain.BidResult{}, domain.BidTooLow(min)
	}
	res := domain.BidResult{Bid: b, SellerID: it.SellerID, Title: it.Title, PrevTopID: a.TopBidderID}
	na := *a
	na.BidCount++
	na.TopBidderID = b.BidderID
	na.EndsAt = domain.ExtendedEnd(a.EndsAt, now)
	it.Auction, it.Price, it.UpdatedAt = &na, b.Amount, now
	s.items[it.ID] = it
	s.bids[it.ID] = append(s.bids[it.ID], b)
	res.Price, res.EndsAt, res.BidCount = it.Price, na.EndsAt, na.BidCount
	return res, nil
}

func (s *Store) ListBids(_ context.Context, itemID string, limit int) ([]domain.Bid, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.bids[itemID]
	out := make([]domain.Bid, 0, len(src))
	for _, b := range src {
		b.BidderLabel = s.users[b.BidderID].Nickname
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Amount > out[j].Amount })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) CloseEndedAuctions(_ context.Context, now time.Time, limit int) ([]domain.ClosedAuction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.ClosedAuction{}
	for id, it := range s.items {
		a := it.Auction
		if a == nil || a.ClosedAt != nil || now.Before(a.EndsAt) || it.Status != domain.ItemOnSale {
			continue
		}
		na := *a
		at := now
		na.ClosedAt = &at
		it.Auction = &na
		s.items[id] = it
		out = append(out, domain.ClosedAuction{ItemID: id, SellerID: it.SellerID, Title: it.Title, WinnerID: na.TopBidderID, Price: it.Price})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
