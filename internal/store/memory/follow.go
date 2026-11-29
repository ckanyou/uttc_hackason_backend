package memory

import (
	"context"
	"sort"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) SetFollow(_ context.Context, followerID, followeeID string, on bool, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := [2]string{followerID, followeeID}
	if !on {
		delete(s.follows, k)
	} else if _, ok := s.follows[k]; !ok {
		s.follows[k] = at
	}
	return nil
}

func (s *Store) IsFollowing(_ context.Context, followerID, followeeID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.follows[[2]string{followerID, followeeID}]
	return ok, nil
}

func (s *Store) ListFollowing(_ context.Context, followerID string, limit int) ([]domain.FollowedUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.FollowedUser{}
	for k, at := range s.follows {
		if k[0] != followerID {
			continue
		}
		u := s.users[k[1]]
		n := 0
		for _, it := range s.items {
			if it.SellerID == u.ID && it.Status == domain.ItemOnSale {
				n++
			}
		}
		out = append(out, domain.FollowedUser{ID: u.ID, Nickname: u.Nickname, AvatarURL: u.AvatarURL, OnSale: n, FollowedAt: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FollowedAt.After(out[j].FollowedAt) })
	return out[:min(len(out), limit)], nil
}

func (s *Store) Followers(_ context.Context, followeeID string, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type f struct {
		id string
		at time.Time
	}
	var fs []f
	for k, at := range s.follows {
		if k[1] == followeeID {
			fs = append(fs, f{k[0], at})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].at.After(fs[j].at) })
	out := []string{}
	for _, x := range fs[:min(len(fs), limit)] {
		out = append(out, x.id)
	}
	return out, nil
}

func (s *Store) FollowCounts(_ context.Context, userID string) (followers, following int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.follows {
		if k[1] == userID {
			followers++
		}
		if k[0] == userID {
			following++
		}
	}
	return followers, following, nil
}
