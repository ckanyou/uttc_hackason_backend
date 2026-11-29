package memory

import (
	"context"
	"sort"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) SetLike(_ context.Context, userID, itemID string, on bool, at time.Time) (int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[itemID]
	if !ok {
		return 0, false, domain.ErrNotFound
	}
	key := [2]string{userID, itemID}
	_, had := s.likes[key]
	changed := had != on
	if changed {
		if on {
			s.likes[key] = at
			it.LikeCount++
		} else {
			delete(s.likes, key)
			it.LikeCount = max(it.LikeCount-1, 0)
		}
		s.items[itemID] = it
	}
	return it.LikeCount, changed, nil
}

func (s *Store) IsLiked(_ context.Context, userID, itemID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.likes[[2]string{userID, itemID}]
	return ok, nil
}

func (s *Store) LikedItems(_ context.Context, userID string, limit int) ([]domain.ItemSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type liked struct {
		at time.Time
		it domain.Item
	}
	var ls []liked
	for k, at := range s.likes {
		if k[0] != userID {
			continue
		}
		if it, ok := s.items[k[1]]; ok && it.Status != domain.ItemHidden && it.Status != domain.ItemDraft {
			ls = append(ls, liked{at, it})
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].at.After(ls[j].at) })
	out := []domain.ItemSummary{}
	for _, l := range ls {
		if len(out) == limit {
			break
		}
		out = append(out, summarize(l.it))
	}
	return out, nil
}

func (s *Store) AddComment(_ context.Context, c domain.Comment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[c.ItemID]; !ok {
		return domain.ErrNotFound
	}
	c.Nickname = "" // 表示名は読むときにユーザーから引く（MySQL 実装と同じ）
	s.comments[c.ID] = c
	return nil
}

func (s *Store) GetComment(_ context.Context, id string) (domain.Comment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.comments[id]
	if !ok {
		return domain.Comment{}, domain.ErrNotFound
	}
	c.Nickname = s.users[c.UserID].Nickname
	return c, nil
}

func (s *Store) DeleteComment(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.comments[id]; !ok {
		return domain.ErrNotFound
	}
	delete(s.comments, id)
	return nil
}

func (s *Store) ListComments(_ context.Context, itemID string, limit int) ([]domain.Comment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.Comment{}
	for _, c := range s.comments {
		if c.ItemID == itemID {
			c.Nickname = s.users[c.UserID].Nickname
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (s *Store) AddNotification(_ context.Context, n domain.Notification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifs[n.UserID] = append(s.notifs[n.UserID], n)
	return nil
}

func (s *Store) ListNotifications(_ context.Context, userID string, limit int) ([]domain.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ns := s.notifs[userID]
	out := []domain.Notification{}
	for i := len(ns) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, ns[i])
	}
	return out, nil
}

func (s *Store) MarkNotificationsRead(_ context.Context, userID string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.notifs[userID] {
		s.notifs[userID][i].Read = true
	}
	return nil
}

func (s *Store) Likers(_ context.Context, itemID, sellerID string, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type liker struct {
		id string
		at time.Time
	}
	var ls []liker
	for k, at := range s.likes {
		_, b1 := s.blocks[[2]string{sellerID, k[0]}]
		_, b2 := s.blocks[[2]string{k[0], sellerID}]
		if k[1] == itemID && k[0] != sellerID && !b1 && !b2 {
			ls = append(ls, liker{k[0], at})
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].at.After(ls[j].at) })
	out := []string{}
	for _, l := range ls[:min(len(ls), limit)] {
		out = append(out, l.id)
	}
	return out, nil
}

func (s *Store) AddNotifications(_ context.Context, ns []domain.Notification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range ns {
		s.notifs[n.UserID] = append(s.notifs[n.UserID], n)
	}
	return nil
}
