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

	// onMessage は DM が保存されたあとに呼ぶ（WebSocket で相手にすぐ届けるため。nil なら何もしない）
	onMessage func(domain.Message)
	// aliasAI はタグの言い換えを AI に尋ねる（nil なら尋ねない）
	aliasAI AliasFunc
	// オンライン表示と既読の通知先（nil なら何もしない）
	presence   presenceState
	onPresence func(userID string, p domain.Presence)
	onRead     func(convID, readerID string, at time.Time)
}

// OnMessage は DM が保存されたときの通知先を登録する（配信の仕組みは外側が持ち、ここは知らない）。
func (s *Service) OnMessage(f func(domain.Message)) { s.onMessage = f }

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
	comments, sold, onSale, err := s.store.UserStats(ctx, id)
	if err != nil {
		return domain.Profile{}, err
	}
	followers, following, err := s.store.FollowCounts(ctx, id)
	if err != nil {
		return domain.Profile{}, err
	}
	return domain.Profile{User: u, Comments: comments, Sold: sold, OnSale: onSale, Followers: followers, Following: following}, nil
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
	plain := f == ItemFilter{Limit: defaultLimit, HideSold: true}
	if plain {
		if v, ok := s.firstPage.Get(""); ok {
			return v, nil
		}
	}
	f.Now = s.now().UTC()
	f.Tag = domain.NormalizeTag(f.Tag)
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
	now := s.now().UTC()
	if a := it.Auction; a != nil {
		// 終わっているのにまだ締めていなければ、ここで締める（落札のお知らせを、見に来た時点で必ず出す）
		if a.ClosedAt == nil && !now.Before(a.EndsAt) {
			s.CloseEndedAuctions(ctx)
		}
		a.Fill(now, it.Price)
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
		Shipping: in.Shipping, Images: in.Images, Thumbnail: in.Thumbnail, CreatedAt: now, UpdatedAt: now,
	}
	applySaleType(&it, in, now)
	it.TagRows = s.tagRows(ctx, in.Tags)
	it.Tags = tagLabels(it.TagRows)
	if err := s.store.CreateItem(ctx, it); err != nil {
		return domain.Item{}, err
	}
	s.firstPage.Clear()
	s.notifyFollowers(ctx, seller, it)
	if it.Auction != nil {
		it.Auction.Fill(now, it.Price)
	}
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
	// 入札が入ったオークションは直せない（入札した人との約束が変わるため。ストアでも bid_count = 0 を条件に更新する）
	if it.Auction != nil && it.Auction.BidCount > 0 {
		return domain.Item{}, domain.ErrConflict
	}
	prev, wasFixed := it.Price, it.SaleType != domain.SaleAuction
	now := s.now().UTC()
	it.CategoryID, it.Title, it.Description, it.Price, it.Condition, it.Images, it.Thumbnail, it.Shipping =
		in.CategoryID, in.Title, in.Description, in.Price, in.Condition, in.Images, in.Thumbnail, in.Shipping
	it.UpdatedAt = now
	applySaleType(&it, in, now)
	it.TagRows = nil // 省略なら今のタグのまま
	if in.Tags != nil {
		it.TagRows = s.tagRows(ctx, in.Tags)
		it.Tags = tagLabels(it.TagRows)
	}
	if err := s.store.UpdateItem(ctx, it); err != nil {
		return domain.Item{}, err
	}
	s.firstPage.Clear()
	if it.Auction != nil {
		it.Auction.Fill(now, it.Price)
	}
	if wasFixed && it.SaleType == domain.SaleFixed && it.Price < prev {
		s.notifyPriceDrop(ctx, seller, it, prev)
	}
	return it, nil
}

// ChangePrice は値下げ交渉の画面から、出品者が価格だけを変える（値上げも値下げもできる）。
// expected は出品者が見ていた価格。そのあいだに変わっていれば domain.ErrPriceChanged（ほかの画面で直した値を上書きしない）。
// 買い手の購入も「見ていた価格」と比べるので、値上げした直後に古い価格の画面から買われても、新しい価格で決まることはない。
func (s *Service) ChangePrice(ctx context.Context, seller domain.User, id string, price, expected int) (domain.Item, error) {
	if price < domain.MinPrice || price > domain.MaxPrice {
		return domain.Item{}, &domain.ValidationError{Field: "price", Message: "300〜9,999,999円で入力してください"}
	}
	it, err := s.ownItem(ctx, seller, id)
	if err != nil {
		return domain.Item{}, err
	}
	if it.SaleType == domain.SaleAuction {
		return domain.Item{}, domain.ErrConflict // オークションの価格は入札で決まる
	}
	if expected != 0 && it.Price != expected {
		return domain.Item{}, domain.ErrPriceChanged
	}
	if price == it.Price {
		return it, nil
	}
	now := s.now().UTC()
	if err := s.store.ChangePrice(ctx, it.ID, seller.ID, it.Price, price, now); err != nil {
		return domain.Item{}, err
	}
	prev := it.Price
	it.Price, it.UpdatedAt = price, now
	s.firstPage.Clear()
	if price < prev {
		s.notifyPriceDrop(ctx, seller, it, prev)
	}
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

// applySaleType は売り方を商品に写す。オークションは今から AuctionMinutes 分で終わる（入札なしで終わったものを直すと、もう一度始まる）。
func applySaleType(it *domain.Item, in domain.NewItemInput, now time.Time) {
	it.SaleType = in.SaleType
	if in.SaleType != domain.SaleAuction {
		it.SaleType, it.Auction = domain.SaleFixed, nil
		return
	}
	it.Auction = &domain.Auction{StartPrice: in.Price, EndsAt: now.Add(time.Duration(in.AuctionMinutes) * time.Minute)}
}

// MyItems は自分の出品（出品中・取引中・売り切れ。取り下げたものは除く）。
func (s *Service) MyItems(ctx context.Context, u domain.User) ([]domain.ItemSummary, error) {
	return s.store.ListItems(ctx, ItemFilter{SellerID: u.ID, Limit: maxLimit})
}

// ---- 取引 ----

// LastShippingAddress は本人が最後に使った配送先。まだ無ければ nil（エラーにしない）。
func (s *Service) LastShippingAddress(ctx context.Context, u domain.User) (*domain.ShippingAddress, error) {
	a, err := s.store.LastShippingAddress(ctx, u.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Service) Purchase(ctx context.Context, buyer domain.User, itemID string, in domain.PurchaseInput) (domain.Transaction, error) {
	if !domain.IsValidID(itemID) {
		return domain.Transaction{}, domain.ErrNotFound
	}
	if err := in.Validate(); err != nil {
		return domain.Transaction{}, err
	}
	if it, err := s.store.GetItem(ctx, itemID); err == nil {
		if err := s.checkBlock(ctx, buyer.ID, it.SellerID); err != nil {
			return domain.Transaction{}, err
		}
	}
	now := s.now().UTC()
	addr := in.Address
	// 配送方法はストアが商品行をロックしたうえで写す（購入と同時の編集で食い違わないように）
	tx, err := s.store.Purchase(ctx, domain.Transaction{
		ID: domain.NewID(), ItemID: itemID, BuyerID: buyer.ID,
		Status: domain.TxPaid, PaymentMethod: in.PaymentMethod, Address: &addr,
		CreatedAt: now, UpdatedAt: now, ExpectedPrice: in.ExpectedPrice,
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
	return tx.ForViewer(user.ID), nil
}

// Act は取引を進める（受け渡し・受け取り・キャンセル）。取引コメントは別の操作（Comment）。
func (s *Service) Act(ctx context.Context, user domain.User, id string, action domain.TxAction) (domain.Transaction, error) {
	tx, err := s.Transaction(ctx, user, id)
	if err != nil {
		return domain.Transaction{}, err
	}
	role, _ := tx.RoleOf(user.ID)
	next, err := domain.NextStatus(tx.Status, action, role)
	if err != nil {
		return domain.Transaction{}, err
	}
	if err := s.store.UpdateTransactionStatus(ctx, tx.ID, tx.Status, next, domain.ItemStatusAfter(next), nil); err != nil {
		return domain.Transaction{}, err
	}
	tx.Status, tx.UpdatedAt = next, s.now().UTC()
	s.firstPage.Clear()
	// 相手の番になる操作は、相手に知らせる（発送 → 購入者、受け取り → 出品者、キャンセル → 相手）
	types := map[domain.TxAction]domain.NotificationType{
		domain.ActCancel: domain.NotifyCancel, domain.ActHandover: domain.NotifyShipped, domain.ActComplete: domain.NotifyReceived,
	}
	if typ, ok := types[action]; ok {
		other := tx.SellerID
		if role == domain.RoleSeller {
			other = tx.BuyerID
		}
		n := domain.Notification{Type: typ, ItemID: tx.ItemID, TransactionID: tx.ID}
		if it, err := s.store.GetItem(ctx, tx.ItemID); err == nil {
			n.ItemTitle = it.Title
		}
		s.notify(ctx, other, user, n)
	}
	return tx, nil
}

// Comment は取引相手へのコメント。当事者が、受け渡しが済んだ後に1つずつ書ける。相手のプロフィールで誰でも読める。
func (s *Service) Comment(ctx context.Context, user domain.User, id string, in domain.CommentInput) (domain.Review, error) {
	tx, err := s.Transaction(ctx, user, id)
	if err != nil {
		return domain.Review{}, err
	}
	if !tx.Status.CanComment() {
		return domain.Review{}, domain.ErrConflict
	}
	if err := in.Validate(); err != nil {
		return domain.Review{}, err
	}
	role, _ := tx.RoleOf(user.ID)
	reviewee := tx.SellerID
	if role == domain.RoleSeller {
		reviewee = tx.BuyerID
	}
	r := domain.Review{ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: user.ID, RevieweeID: reviewee, Comment: in.Comment, CreatedAt: s.now()}
	if err := s.store.AddReview(ctx, r); err != nil {
		return domain.Review{}, err
	}
	n := domain.Notification{Type: domain.NotifyReview, ItemID: tx.ItemID, TransactionID: tx.ID}
	if it, err := s.store.GetItem(ctx, tx.ItemID); err == nil {
		n.ItemTitle = it.Title
	}
	s.notify(ctx, reviewee, user, n)
	return r, nil
}

func tagLabels(rows []domain.ItemTag) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Label
	}
	return out
}
