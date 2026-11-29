package memory

import (
	"context"
	"sort"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func (s *Store) AddReport(_ context.Context, r domain.Report) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, x := range s.reports {
		if x.TargetType == r.TargetType && x.TargetID == r.TargetID {
			if x.ReporterID == r.ReporterID {
				return 0, domain.ErrConflict
			}
			n++
		}
	}
	s.reports[r.ID] = r
	return n + 1, nil
}

func (s *Store) SetBlock(_ context.Context, blockerID, blockedID string, on bool, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := [2]string{blockerID, blockedID}
	if !on {
		delete(s.blocks, k)
		return nil
	}
	if _, ok := s.blocks[k]; !ok {
		s.blocks[k] = at
	}
	return nil
}

func (s *Store) BlockedBetween(_ context.Context, a, b string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ab := s.blocks[[2]string{a, b}]
	_, ba := s.blocks[[2]string{b, a}]
	return ab || ba, nil
}

func (s *Store) IsBlocking(_ context.Context, blockerID, blockedID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.blocks[[2]string{blockerID, blockedID}]
	return ok, nil
}

func (s *Store) ListBlocks(_ context.Context, blockerID string, limit int) ([]domain.BlockedUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.BlockedUser{}
	for k, at := range s.blocks {
		if k[0] != blockerID {
			continue
		}
		u := s.users[k[1]]
		out = append(out, domain.BlockedUser{ID: u.ID, Nickname: u.Nickname, AvatarURL: u.AvatarURL, BlockedAt: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BlockedAt.After(out[j].BlockedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
