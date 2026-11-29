package usecase

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const maxBlocks = 200

// Report は商品かユーザーを通報する。自分の商品・自分自身は通報できない。
// 出品中の商品が別々の ReportHideThreshold 人から通報されたら、自動で非公開にして出品者に知らせる
// （1人の通報では消さない。嫌がらせで他人の出品を消せないように）。
func (s *Service) Report(ctx context.Context, u domain.User, in domain.ReportInput) error {
	if err := in.Validate(); err != nil {
		return err
	}
	var item domain.Item
	switch in.TargetType {
	case domain.ReportItem:
		it, err := s.GetItem(ctx, in.TargetID)
		if err != nil {
			return err
		}
		if it.SellerID == u.ID {
			return domain.ErrForbidden
		}
		item = it
	case domain.ReportUser:
		if in.TargetID == u.ID {
			return domain.ErrForbidden
		}
		if _, err := s.store.UserByID(ctx, in.TargetID); err != nil {
			return err
		}
	}
	n, err := s.store.AddReport(ctx, domain.Report{
		ID: domain.NewID(), ReporterID: u.ID, TargetType: in.TargetType, TargetID: in.TargetID,
		Reason: in.Reason, Detail: in.Detail, CreatedAt: s.now().UTC(),
	})
	if err != nil {
		return err
	}
	if in.TargetType == domain.ReportItem && n >= domain.ReportHideThreshold && item.Status == domain.ItemOnSale {
		if err := s.store.HideItem(ctx, item.ID, item.SellerID, s.now().UTC()); err == nil {
			s.firstPage.Clear()
			// 誰が通報したかは出品者に知らせない（actor を空にする）
			s.notify(ctx, item.SellerID, domain.User{}, domain.Notification{Type: domain.NotifyHidden, ItemID: item.ID, ItemTitle: item.Title})
		}
	}
	return nil
}

// SetBlock は相手をブロックする / 解除する。自分自身はブロックできない。
func (s *Service) SetBlock(ctx context.Context, u domain.User, targetID string, on bool) (bool, error) {
	if !domain.IsValidID(targetID) {
		return false, domain.ErrNotFound
	}
	if targetID == u.ID {
		return false, domain.ErrForbidden
	}
	if _, err := s.store.UserByID(ctx, targetID); err != nil {
		return false, err
	}
	if err := s.store.SetBlock(ctx, u.ID, targetID, on, s.now().UTC()); err != nil {
		return false, err
	}
	if on { // ブロックしたら、お互いのフォローも外す（ブロックした相手の出品のお知らせが届かないように）
		_ = s.store.SetFollow(ctx, u.ID, targetID, false, s.now().UTC())
		_ = s.store.SetFollow(ctx, targetID, u.ID, false, s.now().UTC())
	}
	return on, nil
}

// IsBlocking は u が相手をブロックしているか。
func (s *Service) IsBlocking(ctx context.Context, u domain.User, targetID string) (bool, error) {
	if !domain.IsValidID(targetID) {
		return false, domain.ErrNotFound
	}
	return s.store.IsBlocking(ctx, u.ID, targetID)
}

// Blocks はブロックした相手の一覧。
func (s *Service) Blocks(ctx context.Context, u domain.User) ([]domain.BlockedUser, error) {
	return s.store.ListBlocks(ctx, u.ID, maxBlocks)
}

// checkBlock は a と b のどちらかが相手をブロックしていれば domain.ErrBlocked。
// ブロックされた側から、購入・コメント・メッセージができないようにする（どちらがブロックしたかは言わない）。
func (s *Service) checkBlock(ctx context.Context, a, b string) error {
	blocked, err := s.store.BlockedBetween(ctx, a, b)
	if err != nil {
		return err
	}
	if blocked {
		return domain.ErrBlocked
	}
	return nil
}
