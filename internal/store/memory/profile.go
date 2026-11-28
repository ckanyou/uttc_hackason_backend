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

func (s *Store) UserStats(_ context.Context, userID string) (domain.Ratings, int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r domain.Ratings
	for _, rs := range s.reviews {
		for _, v := range rs {
			if v.RevieweeID != userID {
				continue
			}
			switch v.Rating {
			case domain.RatingGood:
				r.Good++
			case domain.RatingNormal:
				r.Normal++
			case domain.RatingBad:
				r.Bad++
			}
		}
	}
	var sold, onSale int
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
	return r, sold, onSale, nil
}

func (s *Store) ReceivedReviews(_ context.Context, userID string, limit int) ([]domain.ReceivedReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.ReceivedReview{}
	for txID, rs := range s.reviews {
		t := s.txs[txID]
		for _, v := range rs {
			if v.RevieweeID != userID {
				continue
			}
			as := domain.RoleBuyer
			if t.SellerID == userID {
				as = domain.RoleSeller
			}
			out = append(out, domain.ReceivedReview{ID: v.ID, Rating: v.Rating, Comment: v.Comment, ReviewerID: v.ReviewerID,
				ReviewerNickname: s.users[v.ReviewerID].Nickname, ItemTitle: s.items[t.ItemID].Title, As: as, CreatedAt: v.CreatedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
