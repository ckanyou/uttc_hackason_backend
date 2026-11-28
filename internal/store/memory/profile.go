package memory

import (
	"context"
	"sort"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) UpdateProfile(_ context.Context, userID string, in domain.ProfileInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return domain.ErrNotFound
	}
	u.Nickname, u.Bio, u.AvatarURL = in.Nickname, in.Bio, in.AvatarURL
	s.users[userID] = u
	return nil
}

func (s *Store) UserStats(_ context.Context, userID string) (comments, sold, onSale int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rs := range s.reviews {
		for _, v := range rs {
			if v.RevieweeID == userID && v.Comment != "" {
				comments++
			}
		}
	}
	for _, t := range s.txs {
		if t.SellerID == userID && t.Status == domain.TxCompleted {
			sold++
		}
	}
	for _, it := range s.items {
		if it.SellerID == userID && it.Status == domain.ItemOnSale {
			onSale++
		}
	}
	return comments, sold, onSale, nil
}

func (s *Store) AddReview(_ context.Context, r domain.Review) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.reviews[r.TransactionID] {
		if v.ReviewerID == r.ReviewerID {
			return domain.ErrConflict
		}
	}
	s.reviews[r.TransactionID] = append(s.reviews[r.TransactionID], r)
	return nil
}

func (s *Store) ReceivedReviews(_ context.Context, userID string, limit int) ([]domain.ReceivedReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.ReceivedReview{}
	for txID, rs := range s.reviews {
		t := s.txs[txID]
		for _, v := range rs {
			if v.RevieweeID != userID || v.Comment == "" {
				continue
			}
			as := domain.RoleBuyer
			if t.SellerID == userID {
				as = domain.RoleSeller
			}
			out = append(out, domain.ReceivedReview{ID: v.ID, Comment: v.Comment, ReviewerID: v.ReviewerID,
				ReviewerNickname: s.users[v.ReviewerID].Nickname, ItemTitle: s.items[t.ItemID].Title, As: as, CreatedAt: v.CreatedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
