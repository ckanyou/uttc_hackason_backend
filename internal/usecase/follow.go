package usecase

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const (
	maxFollowing = 500
	// maxNewItemNotices は1回の出品で知らせるフォロワーの上限。お知らせは1回の INSERT にまとめて書き、
	// 人数が増えても DB との往復は1回のまま（出品の応答を遅くしない）。
	maxNewItemNotices = 500
)

// SetFollow は相手をフォローする / やめる。自分自身と、ブロックし合っている相手はフォローできない。
func (s *Service) SetFollow(ctx context.Context, u domain.User, targetID string, on bool) (bool, error) {
	if !domain.IsValidID(targetID) {
		return false, domain.ErrNotFound
	}
	if targetID == u.ID {
		return false, domain.ErrForbidden
	}
	if _, err := s.store.UserByID(ctx, targetID); err != nil {
		return false, err
	}
	if on {
		if err := s.checkBlock(ctx, u.ID, targetID); err != nil {
			return false, err
		}
	}
	if err := s.store.SetFollow(ctx, u.ID, targetID, on, s.now().UTC()); err != nil {
		return false, err
	}
	return on, nil
}

// IsFollowing は u が相手をフォローしているか。
func (s *Service) IsFollowing(ctx context.Context, u domain.User, targetID string) (bool, error) {
	if !domain.IsValidID(targetID) {
		return false, domain.ErrNotFound
	}
	return s.store.IsFollowing(ctx, u.ID, targetID)
}

// Following はフォローしている相手の一覧。
func (s *Service) Following(ctx context.Context, u domain.User) ([]domain.FollowedUser, error) {
	return s.store.ListFollowing(ctx, u.ID, maxFollowing)
}

// notifyFollowers は、出品した人のフォロワーに「新しく出品しました」と知らせる。
// ブロックするとフォローは両方向とも外れるので、ここでブロックを調べ直す必要はない。
// お知らせは付随する記録なので、失敗しても出品は取り消さない。
func (s *Service) notifyFollowers(ctx context.Context, seller domain.User, it domain.Item) {
	ids, err := s.store.Followers(ctx, seller.ID, maxNewItemNotices)
	if err != nil || len(ids) == 0 {
		return
	}
	ns := make([]domain.Notification, 0, len(ids))
	now := s.now()
	for _, id := range ids {
		ns = append(ns, domain.Notification{ID: domain.NewID(), UserID: id, Type: domain.NotifyNewItem,
			ItemID: it.ID, ItemTitle: it.Title, Price: it.Price, ActorID: seller.ID, ActorNickname: seller.Nickname, CreatedAt: now})
	}
	_ = s.store.AddNotifications(ctx, ns)
}
