package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/cache"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const (
	defaultLimit = 30
	maxLimit     = 60
)

type Service struct {
	store      Store
	isOwnImage domain.ImageURLChecker
	now        func() time.Time

	// 速さのためのプロセス内キャッシュ（件数上限付き）。
	categories *cache.TTL[string, []domain.Category]
	firstPage  *cache.TTL[string, []domain.ItemSummary]
	perfCache  *cache.TTL[string, []domain.PerfStat]
	userByUID  *cache.TTL[string, domain.User]
}

func NewService(store Store, isOwnImage domain.ImageURLChecker) *Service {
	return &Service{
		store:      store,
		isOwnImage: isOwnImage,
		// DB の DATETIME(6) に合わせてマイクロ秒に丸める（カーソルの比較がずれないように）。
		now:        func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) },
		categories: cache.NewTTL[string, []domain.Category](time.Hour, 1),
		firstPage:  cache.NewTTL[string, []domain.ItemSummary](10*time.Second, 1),
		perfCache:  cache.NewTTL[string, []domain.PerfStat](time.Minute, 1),
		userByUID:  cache.NewTTL[string, domain.User](5*time.Minute, 10_000),
	}
}

// ---- ユーザー ----

// CurrentUser は Firebase UID から登録済みユーザーを引く。未登録なら domain.ErrNotFound。
func (s *Service) CurrentUser(ctx context.Context, firebaseUID string) (domain.User, error) {
	if u, ok := s.userByUID.Get(firebaseUID); ok {
		return u, nil
	}
	u, err := s.store.UserByFirebaseUID(ctx, firebaseUID)
	if err != nil {
		return domain.User{}, err
	}
	s.userByUID.Set(firebaseUID, u)
	return u, nil
}

// Register は初回ログイン時のユーザー作成。登録済みなら既存ユーザーを返す（何度呼んでも安全）。
func (s *Service) Register(ctx context.Context, firebaseUID string, in domain.RegisterInput) (domain.User, error) {
	if u, err := s.CurrentUser(ctx, firebaseUID); err == nil {
		return u, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return domain.User{}, err
	}
	if err := in.Validate(); err != nil {
		return domain.User{}, err
	}
	u := domain.User{ID: domain.NewID(), FirebaseUID: firebaseUID, Nickname: in.Nickname, Campus: in.Campus, CreatedAt: s.now().UTC()}
	if err := s.store.CreateUser(ctx, u); err != nil {
		if errors.Is(err, domain.ErrConflict) { // 同時に2回呼ばれた場合
			return s.store.UserByFirebaseUID(ctx, firebaseUID)
		}
		return domain.User{}, err
	}
	return u, nil
}

func (s *Service) User(ctx context.Context, id string) (domain.User, error) {
	if !domain.IsValidID(id) {
		return domain.User{}, domain.ErrNotFound
	}
	return s.store.UserByID(ctx, id)
}

// Profile は誰でも見られるプロフィール（評価と実績つき）。
func (s *Service) Profile(ctx context.Context, id string) (domain.Profile, error) {
	u, err := s.User(ctx, id)
	if err != nil {
		return domain.Profile{}, err
	}
	r, sold, onSale, err := s.store.UserStats(ctx, id)
	if err != nil {
		return domain.Profile{}, err
	}
	return domain.Profile{User: u, Ratings: r, Sold: sold, OnSale: onSale}, nil
}

func (s *Service) UpdateProfile(ctx context.Context, u domain.User, in domain.ProfileInput) (domain.User, error) {
	if err := in.Validate(s.isOwnImage); err != nil {
		return domain.User{}, err
	}
	if err := s.store.UpdateProfile(ctx, u.ID, in); err != nil {
		return domain.User{}, err
	}
	u.Nickname, u.Bio, u.AvatarURL = in.Nickname, in.Bio, in.AvatarURL
	s.userByUID.Set(u.FirebaseUID, u) // 次のリクエストから新しい名前で動く
	return u, nil
}

// UserItems はその人の出品（出品中・取引中・売り切れ）。
func (s *Service) UserItems(ctx context.Context, id string) ([]domain.ItemSummary, error) {
	if !domain.IsValidID(id) {
		return nil, domain.ErrNotFound
	}
	return s.store.ListItems(ctx, ItemFilter{SellerID: id, Limit: maxLimit})
}

func (s *Service) ReceivedReviews(ctx context.Context, id string) ([]domain.ReceivedReview, error) {
	if _, err := s.User(ctx, id); err != nil {
		return nil, err
	}
	return s.store.ReceivedReviews(ctx, id, 30)
}

// ---- 商品 ----

func (s *Service) Categories(ctx context.Context) ([]domain.Category, error) {
	if c, ok := s.categories.Get(""); ok {
		return c, nil
	}
	c, err := s.store.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	s.categories.Set("", c)
	return c, nil
}

func (s *Service) ListItems(ctx context.Context, f ItemFilter) ([]domain.ItemSummary, error) {
	if f.Limit <= 0 || f.Limit > maxLimit {
		f.Limit = defaultLimit
	}
	if f.CategoryID != "" && !domain.IsValidID(f.CategoryID) {
		return []domain.ItemSummary{}, nil
	}
	// トップページ（条件なしの1ページ目）は最も叩かれるので10秒キャッシュ。
	plain := f == ItemFilter{Limit: defaultLimit}
	if plain {
		if v, ok := s.firstPage.Get(""); ok {
			return v, nil
		}
	}
	items, err := s.store.ListItems(ctx, f)
	if err != nil {
		return nil, err
	}
	if plain {
		s.firstPage.Set("", items)
	}
	return items, nil
}

func (s *Service) GetItem(ctx context.Context, id string) (domain.Item, error) {
	if !domain.IsValidID(id) {
		return domain.Item{}, domain.ErrNotFound
	}
	it, err := s.store.GetItem(ctx, id)
	if err != nil {
		return domain.Item{}, err
	}
	if it.Status == domain.ItemDraft || it.Status == domain.ItemHidden {
		return domain.Item{}, domain.ErrNotFound
	}
	return it, nil
}

func (s *Service) CreateItem(ctx context.Context, seller domain.User, in domain.NewItemInput) (domain.Item, error) {
	if err := in.Validate(s.isOwnImage); err != nil {
		return domain.Item{}, err
	}
	now := s.now().UTC()
	it := domain.Item{
		ID: domain.NewID(), SellerID: seller.ID, CategoryID: in.CategoryID,
		Title: in.Title, Description: in.Description, Price: in.Price, Condition: in.Condition,
		Status: domain.ItemOnSale, Campus: in.Campus, CourseCode: in.CourseCode,
		Images: in.Images, Thumbnail: in.Thumbnail, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.CreateItem(ctx, it); err != nil {
		return domain.Item{}, err
	}
	s.firstPage.Clear()
	return it, nil
}

// UpdateItem は出品中の商品を、出品者本人だけが直せる（取引中・売り切れは直せない。買った人との約束が変わるため）。
func (s *Service) UpdateItem(ctx context.Context, seller domain.User, id string, in domain.NewItemInput) (domain.Item, error) {
	it, err := s.ownItem(ctx, seller, id)
	if err != nil {
		return domain.Item{}, err
	}
	if err := in.Validate(s.isOwnImage); err != nil {
		return domain.Item{}, err
	}
	it.CategoryID, it.Title, it.Description, it.Price, it.Condition, it.Images, it.Thumbnail =
		in.CategoryID, in.Title, in.Description, in.Price, in.Condition, in.Images, in.Thumbnail
	it.UpdatedAt = s.now().UTC()
	if err := s.store.UpdateItem(ctx, it); err != nil {
		return domain.Item{}, err
	}
	s.firstPage.Clear()
	return it, nil
}

// HideItem は出品を取り下げる（一覧・詳細に出なくなる）。
func (s *Service) HideItem(ctx context.Context, seller domain.User, id string) error {
	if _, err := s.ownItem(ctx, seller, id); err != nil {
		return err
	}
	if err := s.store.HideItem(ctx, id, seller.ID, s.now().UTC()); err != nil {
		return err
	}
	s.firstPage.Clear()
	return nil
}

// ownItem は本人の出品中の商品。他人の商品は 404 と同じ扱い（他人の商品を操作できるか試せないように）。
func (s *Service) ownItem(ctx context.Context, seller domain.User, id string) (domain.Item, error) {
	it, err := s.GetItem(ctx, id)
	if err != nil {
		return domain.Item{}, err
	}
	if it.SellerID != seller.ID {
		return domain.Item{}, domain.ErrNotFound
	}
	if it.Status != domain.ItemOnSale {
		return domain.Item{}, domain.ErrConflict
	}
	return it, nil
}

// MyItems は自分の出品（出品中・取引中・売り切れ。取り下げたものは除く）。
func (s *Service) MyItems(ctx context.Context, u domain.User) ([]domain.ItemSummary, error) {
	return s.store.ListItems(ctx, ItemFilter{SellerID: u.ID, Limit: maxLimit})
}

// ---- 取引 ----

func (s *Service) Purchase(ctx context.Context, buyer domain.User, itemID string, in domain.PurchaseInput) (domain.Transaction, error) {
	if !domain.IsValidID(itemID) {
		return domain.Transaction{}, domain.ErrNotFound
	}
	if err := in.Validate(); err != nil {
		return domain.Transaction{}, err
	}
	now := s.now().UTC()
	tx, err := s.store.Purchase(ctx, domain.Transaction{
		ID: domain.NewID(), ItemID: itemID, BuyerID: buyer.ID,
		Status: domain.TxPaid, PaymentMethod: in.PaymentMethod, DeliveryPlace: in.DeliveryPlace,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return domain.Transaction{}, err
	}
	s.firstPage.Clear()
	if it, err := s.store.GetItem(ctx, itemID); err == nil {
		s.notify(ctx, it.SellerID, buyer, domain.Notification{Type: domain.NotifyPurchase, ItemID: it.ID, ItemTitle: it.Title, TransactionID: tx.ID})
	}
	return tx, nil
}

// Transaction は当事者だけが見られる。他人には存在自体を隠す（404）。
func (s *Service) Transaction(ctx context.Context, user domain.User, id string) (domain.Transaction, error) {
	if !domain.IsValidID(id) {
		return domain.Transaction{}, domain.ErrNotFound
	}
	tx, err := s.store.GetTransaction(ctx, id)
	if err != nil {
		return domain.Transaction{}, err
	}
	if _, err := tx.RoleOf(user.ID); err != nil {
		return domain.Transaction{}, domain.ErrNotFound
	}
	return tx, nil
}

// Act は取引を進める。評価（ActReview）は in が必須で、状態の更新と同じトランザクションで保存する。
func (s *Service) Act(ctx context.Context, user domain.User, id string, action domain.TxAction, in *domain.ReviewInput) (domain.Transaction, error) {
	tx, err := s.Transaction(ctx, user, id)
	if err != nil {
		return domain.Transaction{}, err
	}
	role, _ := tx.RoleOf(user.ID)
	next, err := domain.NextStatus(tx.Status, action, role)
	if err != nil {
		return domain.Transaction{}, err
	}
	var review *domain.Review
	if action == domain.ActReview {
		if in == nil {
			return domain.Transaction{}, &domain.ValidationError{Field: "rating", Message: "評価を選んでください"}
		}
		if err := in.Validate(); err != nil {
			return domain.Transaction{}, err
		}
		reviewee := tx.SellerID
		if role == domain.RoleSeller {
			reviewee = tx.BuyerID
		}
		review = &domain.Review{
			ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: user.ID, RevieweeID: reviewee,
			Rating: in.Rating, Comment: in.Comment, CreatedAt: s.now().UTC(),
		}
	}
	if err := s.store.UpdateTransactionStatus(ctx, tx.ID, tx.Status, next, domain.ItemStatusAfter(next), review); err != nil {
		return domain.Transaction{}, err
	}
	tx.Status, tx.UpdatedAt = next, s.now().UTC()
	s.firstPage.Clear()
	// キャンセルは片方だけで決まるので、相手に必ず知らせる（評価は評価された人に知らせる）
	if action == domain.ActCancel {
		other := tx.SellerID
		if role == domain.RoleSeller {
			other = tx.BuyerID
		}
		n := domain.Notification{Type: domain.NotifyCancel, ItemID: tx.ItemID, TransactionID: tx.ID}
		if it, err := s.store.GetItem(ctx, tx.ItemID); err == nil {
			n.ItemTitle = it.Title
		}
		s.notify(ctx, other, user, n)
	}
	if review != nil {
		n := domain.Notification{Type: domain.NotifyReview, ItemID: tx.ItemID, TransactionID: tx.ID}
		if it, err := s.store.GetItem(ctx, tx.ItemID); err == nil {
			n.ItemTitle = it.Title
		}
		s.notify(ctx, review.RevieweeID, user, n)
	}
	return tx, nil
}
