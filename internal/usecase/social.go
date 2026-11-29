package usecase

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const (
	maxComments      = 100
	maxNotifications = 50
	maxLikedItems    = 60
)

// visibleItem は一覧・詳細に出ている商品（出品中・取引中・売り切れ）。取り下げ・下書きは存在しない扱い。
func (s *Service) visibleItem(ctx context.Context, id string) (domain.Item, error) {
	return s.GetItem(ctx, id)
}

// ---- いいね ----

func (s *Service) LikeState(ctx context.Context, u domain.User, itemID string) (domain.LikeState, error) {
	it, err := s.visibleItem(ctx, itemID)
	if err != nil {
		return domain.LikeState{}, err
	}
	liked, err := s.store.IsLiked(ctx, u.ID, itemID)
	if err != nil {
		return domain.LikeState{}, err
	}
	return domain.LikeState{Liked: liked, LikeCount: it.LikeCount}, nil
}

// SetLike は何度呼んでも同じ結果になる（PUT / DELETE）。新しく付いたときだけ出品者にお知らせする。
func (s *Service) SetLike(ctx context.Context, u domain.User, itemID string, on bool) (domain.LikeState, error) {
	it, err := s.visibleItem(ctx, itemID)
	if err != nil {
		return domain.LikeState{}, err
	}
	count, changed, err := s.store.SetLike(ctx, u.ID, itemID, on, s.now())
	if err != nil {
		return domain.LikeState{}, err
	}
	if changed {
		s.firstPage.Clear() // 一覧のいいね数を古いまま出さない
		if on {
			s.notify(ctx, it.SellerID, u, domain.Notification{Type: domain.NotifyLike, ItemID: it.ID, ItemTitle: it.Title})
		}
	}
	return domain.LikeState{Liked: on, LikeCount: count}, nil
}

func (s *Service) LikedItems(ctx context.Context, u domain.User) ([]domain.ItemSummary, error) {
	return s.store.LikedItems(ctx, u.ID, maxLikedItems)
}

// ---- コメント ----

func (s *Service) Comments(ctx context.Context, itemID string) ([]domain.Comment, error) {
	if _, err := s.visibleItem(ctx, itemID); err != nil {
		return nil, err
	}
	return s.store.ListComments(ctx, itemID, maxComments)
}

// AddComment は出品中の商品にだけ書ける（売り切れた商品で質問しても答えが返らないため）。
func (s *Service) AddComment(ctx context.Context, u domain.User, itemID, body string) (domain.Comment, error) {
	it, err := s.visibleItem(ctx, itemID)
	if err != nil {
		return domain.Comment{}, err
	}
	if it.Status != domain.ItemOnSale {
		return domain.Comment{}, domain.ErrConflict
	}
	if err := s.checkBlock(ctx, u.ID, it.SellerID); err != nil {
		return domain.Comment{}, err
	}
	body, err = domain.NormalizeComment(body)
	if err != nil {
		return domain.Comment{}, err
	}
	c := domain.Comment{ID: domain.NewID(), ItemID: itemID, UserID: u.ID, Nickname: u.Nickname, Body: body, CreatedAt: s.now()}
	if err := s.store.AddComment(ctx, c); err != nil {
		return domain.Comment{}, err
	}
	s.notify(ctx, it.SellerID, u, domain.Notification{Type: domain.NotifyComment, ItemID: it.ID, ItemTitle: it.Title})
	return c, nil
}

// DeleteComment は書いた本人か、その商品の出品者だけが消せる。それ以外には存在を隠す（404）。
func (s *Service) DeleteComment(ctx context.Context, u domain.User, id string) error {
	if !domain.IsValidID(id) {
		return domain.ErrNotFound
	}
	c, err := s.store.GetComment(ctx, id)
	if err != nil {
		return err
	}
	if c.UserID != u.ID {
		it, err := s.store.GetItem(ctx, c.ItemID)
		if err != nil {
			return err
		}
		if it.SellerID != u.ID {
			return domain.ErrNotFound
		}
	}
	return s.store.DeleteComment(ctx, id)
}

// ---- お知らせ ----

func (s *Service) Notifications(ctx context.Context, u domain.User) ([]domain.Notification, error) {
	return s.store.ListNotifications(ctx, u.ID, maxNotifications)
}

func (s *Service) MarkNotificationsRead(ctx context.Context, u domain.User) error {
	return s.store.MarkNotificationsRead(ctx, u.ID, s.now())
}

// notify はお知らせを作る。自分の操作は自分に知らせない。
// お知らせは付随する記録なので、保存に失敗しても元の操作（いいね・購入など）は取り消さない。
func (s *Service) notify(ctx context.Context, to string, actor domain.User, n domain.Notification) {
	if to == "" || (actor.ID != "" && to == actor.ID) {
		return
	}
	n.ID, n.UserID, n.ActorID, n.ActorNickname, n.CreatedAt = domain.NewID(), to, actor.ID, actor.Nickname, s.now()
	_ = s.store.AddNotification(ctx, n)
}

// maxPriceDropNotices は1回の値下げで知らせる人数の上限（いいねが多い商品でも、編集の応答を遅くしない）。
const maxPriceDropNotices = 200

// notifyPriceDrop は、値下げされた商品にいいねしていた人へ知らせる（出品者本人と、出品者とブロックし合っている人は除く）。
// お知らせは付随する記録なので、失敗しても編集は取り消さない。
func (s *Service) notifyPriceDrop(ctx context.Context, seller domain.User, it domain.Item, prev int) {
	ids, err := s.store.Likers(ctx, it.ID, seller.ID, maxPriceDropNotices)
	if err != nil || len(ids) == 0 {
		return
	}
	ns := make([]domain.Notification, 0, len(ids))
	now := s.now()
	for _, id := range ids {
		ns = append(ns, domain.Notification{ID: domain.NewID(), UserID: id, Type: domain.NotifyPriceDrop, ItemID: it.ID, ItemTitle: it.Title,
			Price: it.Price, PrevPrice: prev, ActorID: seller.ID, ActorNickname: seller.Nickname, CreatedAt: now})
	}
	_ = s.store.AddNotifications(ctx, ns)
}
