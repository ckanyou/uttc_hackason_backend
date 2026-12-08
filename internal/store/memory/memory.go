// Package memory は usecase.Store のメモリ実装。テストと、DB なしでのローカル開発に使う。
package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

type Store struct {
	mu           sync.Mutex
	users        map[string]domain.User // key: ID
	byFirebase   map[string]string
	categories   []domain.Category
	items        map[string]domain.Item
	translations map[string]string // key: lang|hash
	txs          map[string]domain.Transaction
	txByItem     map[string]string
	convs        map[string]domain.Conversation
	convByKey    map[string]string                      // item_id + buyer_id → 会話 ID
	messages     map[string][]domain.Message            // 会話 ID → 古い順
	reviews      map[string][]domain.Review             // 取引 ID → 古い順
	perf         []domain.PerfEvent                     // 古い順。上限つき
	likes        map[[2]string]time.Time                // {user, item} → いいねした時刻
	comments     map[string]domain.Comment              // ID → コメント
	notifs       map[string][]domain.Notification       // ユーザー ID → 古い順
	bids         map[string][]domain.Bid                // 商品 ID → 入札（古い順）
	reports      map[string]domain.Report               // ID → 通報
	blocks       map[[2]string]time.Time                // {blocker, blocked} → ブロックした時刻
	follows      map[[2]string]time.Time                // {follower, followee} → フォローした時刻
	aliases      map[string][]string                    // タグの正規化形 → 言い換え
	presence     map[string][2]time.Time                // ユーザー ID → {オンラインの期限, 最後に見えた時刻}
	negoChats    map[[2]string][]domain.NegotiationTurn // {会話 ID, 本人 ID} → AI との相談の履歴
}

func New(categories []domain.Category) *Store {
	return &Store{
		users: map[string]domain.User{}, byFirebase: map[string]string{},
		categories: categories, items: map[string]domain.Item{},
		txs: map[string]domain.Transaction{}, txByItem: map[string]string{},
		convs: map[string]domain.Conversation{}, convByKey: map[string]string{}, messages: map[string][]domain.Message{},
		reviews: map[string][]domain.Review{},
		likes:   map[[2]string]time.Time{}, comments: map[string]domain.Comment{}, notifs: map[string][]domain.Notification{},
		reports: map[string]domain.Report{}, blocks: map[[2]string]time.Time{}, follows: map[[2]string]time.Time{},
		bids: map[string][]domain.Bid{}, aliases: map[string][]string{},
	}
}

func (s *Store) CreateUser(_ context.Context, u domain.User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byFirebase[u.FirebaseUID]; ok {
		return domain.ErrConflict
	}
	s.users[u.ID] = u
	s.byFirebase[u.FirebaseUID] = u.ID
	return nil
}

func (s *Store) UserByFirebaseUID(_ context.Context, fuid string) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byFirebase[fuid]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return s.users[id], nil
}

func (s *Store) UserByID(_ context.Context, id string) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (s *Store) ListCategories(context.Context) ([]domain.Category, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.Category(nil), s.categories...), nil
}

func (s *Store) ListItems(_ context.Context, f usecase.ItemFilter) ([]domain.ItemSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]domain.Item, 0, len(s.items))
	for _, it := range s.items {
		all = append(all, it)
	}
	sort.Slice(all, func(i, j int) bool {
		if f.Auctions && all[i].Auction != nil && all[j].Auction != nil && !all[i].Auction.EndsAt.Equal(all[j].Auction.EndsAt) {
			return all[i].Auction.EndsAt.Before(all[j].Auction.EndsAt) // 終わるのが早い順
		}
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	if f.Auctions {
		f.Cursor = nil
	}
	out := []domain.ItemSummary{}
	for _, it := range all {
		switch {
		case it.Status == domain.ItemDraft || it.Status == domain.ItemHidden:
		case f.CategoryID != "" && it.CategoryID != f.CategoryID:
		case f.Campus != "" && it.Campus != f.Campus:
		case f.MinPrice > 0 && it.Price < f.MinPrice:
		case f.MaxPrice > 0 && it.Price > f.MaxPrice:
		case f.OnSale && it.Status != domain.ItemOnSale:
		case f.OnSale && it.Auction != nil && !f.Now.Before(it.Auction.EndsAt):
		case f.Auctions && (it.Auction == nil || it.Status != domain.ItemOnSale || !f.Now.Before(it.Auction.EndsAt)):
		case f.HideSold && it.Status == domain.ItemSold:
		case f.SellerID != "" && it.SellerID != f.SellerID:
		case f.ExcludeSellerID != "" && it.SellerID == f.ExcludeSellerID:
		case f.ExcludeBlockedBy != "" && !s.blocks[[2]string{f.ExcludeBlockedBy, it.SellerID}].IsZero():
		case f.Tag != "" && !hasTagKey(it, f.Tag, false):
		case !matchesAll(it, usecase.SearchTerms(f.Query)):
		case f.Cursor != nil && !beforeCursor(it, f.Cursor):
		default:
			out = append(out, summarize(it))
		}
		if len(out) >= f.Limit {
			break
		}
	}
	return out, nil
}

// beforeCursor は (created_at, id) の並びでカーソルより後ろ（次のページ側）にあるか。
func beforeCursor(it domain.Item, c *usecase.Cursor) bool {
	if it.CreatedAt.Equal(c.CreatedAt) {
		return it.ID < c.ID
	}
	return it.CreatedAt.Before(c.CreatedAt)
}

func summarize(it domain.Item) domain.ItemSummary {
	thumb := it.Thumbnail
	if thumb == "" && len(it.Images) > 0 {
		thumb = it.Images[0]
	}
	sum := domain.ItemSummary{ID: it.ID, Title: it.Title, Price: it.Price, Status: it.Status,
		Thumbnail: thumb, LikeCount: it.LikeCount, CreatedAt: it.CreatedAt, CategoryID: it.CategoryID,
		Condition: it.Condition, Payer: it.Payer}
	if a := it.Auction; a != nil {
		ends := a.EndsAt
		sum.Auction, sum.EndsAt, sum.BidCount = true, &ends, a.BidCount
	}
	return sum
}

// copyAuction は保存している状態を呼び出し側と共有しないよう、オークションの中身を複製する。
func copyAuction(it *domain.Item) {
	if it.Auction != nil {
		a := *it.Auction
		if a.ClosedAt != nil {
			c := *a.ClosedAt
			a.ClosedAt = &c
		}
		it.Auction = &a
	}
}

func (s *Store) GetItem(_ context.Context, id string) (domain.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return domain.Item{}, domain.ErrNotFound
	}
	it.Images = append(make([]string, 0, len(it.Images)), it.Images...) // 0枚でも JSON は null でなく []
	copyAuction(&it)
	copyTags(&it)
	return it, nil
}

func (s *Store) CreateItem(_ context.Context, it domain.Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[it.SellerID]; !ok {
		return domain.ErrNotFound
	}
	it.Images = append([]string(nil), it.Images...)
	copyAuction(&it)
	copyTags(&it)
	s.items[it.ID] = it
	return nil
}

func (s *Store) Purchase(_ context.Context, tx domain.Transaction) (domain.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[tx.ItemID]
	if !ok || it.Status == domain.ItemDraft || it.Status == domain.ItemHidden {
		return domain.Transaction{}, domain.ErrNotFound
	}
	if it.SellerID == tx.BuyerID {
		return domain.Transaction{}, domain.ErrForbidden
	}
	if it.Status != domain.ItemOnSale || s.txByItem[it.ID] != "" && s.txs[s.txByItem[it.ID]].Status != domain.TxCanceled {
		return domain.Transaction{}, domain.ErrConflict
	}
	if a := it.Auction; a != nil {
		switch {
		case tx.CreatedAt.Before(a.EndsAt):
			return domain.Transaction{}, domain.ErrConflict // まだ入札を受け付けている
		case a.TopBidderID != tx.BuyerID:
			return domain.Transaction{}, domain.ErrForbidden // 落札者だけが買える
		}
	}
	if tx.ExpectedPrice != 0 && tx.ExpectedPrice != it.Price {
		return domain.Transaction{}, domain.ErrPriceChanged
	}
	tx.SellerID, tx.Price, tx.ShippingMethod = it.SellerID, it.Price, it.Method
	if tx.Address != nil {
		a := *tx.Address // 呼び出し側と共有しない
		tx.Address = &a
	}
	s.txs[tx.ID] = tx
	s.txByItem[it.ID] = tx.ID
	it.Status = domain.ItemTrading
	s.items[it.ID] = it
	return tx, nil
}

func (s *Store) GetTransaction(_ context.Context, id string) (domain.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, ok := s.txs[id]
	if !ok {
		return domain.Transaction{}, domain.ErrNotFound
	}
	if tx.Address != nil {
		a := *tx.Address
		tx.Address = &a
	}
	return tx, nil
}

func (s *Store) LastShippingAddress(_ context.Context, buyerID string) (domain.ShippingAddress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var last domain.Transaction
	for _, t := range s.txs {
		if t.BuyerID == buyerID && t.Address != nil && (last.Address == nil || t.CreatedAt.After(last.CreatedAt)) {
			last = t
		}
	}
	if last.Address == nil {
		return domain.ShippingAddress{}, domain.ErrNotFound
	}
	return *last.Address, nil
}

func (s *Store) UpdateTransactionStatus(_ context.Context, id string, from, to domain.TxStatus, item domain.ItemStatus, review *domain.Review) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, ok := s.txs[id]
	if !ok {
		return domain.ErrNotFound
	}
	if tx.Status != from {
		return domain.ErrConflict
	}
	if review != nil {
		for _, r := range s.reviews[id] {
			if r.ReviewerID == review.ReviewerID {
				return domain.ErrConflict // UNIQUE(transaction_id, reviewer_id) と同じ
			}
		}
		s.reviews[id] = append(s.reviews[id], *review)
	}
	tx.Status = to
	s.txs[id] = tx
	it := s.items[tx.ItemID]
	it.Status = item
	s.items[tx.ItemID] = it
	if to == domain.TxCanceled {
		delete(s.txByItem, tx.ItemID)
	}
	return nil
}

// ---- conversations ----

func (s *Store) CreateConversation(_ context.Context, c domain.Conversation) (domain.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := c.ItemID + "/" + c.BuyerID
	if id, ok := s.convByKey[key]; ok {
		return s.convs[id], nil
	}
	s.convs[c.ID] = c
	s.convByKey[key] = c.ID
	return c, nil
}

func (s *Store) GetConversation(_ context.Context, id string) (domain.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return domain.Conversation{}, domain.ErrNotFound
	}
	return c, nil
}

func (s *Store) ListConversations(_ context.Context, userID string, limit int) ([]domain.ConversationSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.ConversationSummary{}
	for _, c := range s.convs {
		role, ok := c.RoleIn(userID)
		if !ok {
			continue
		}
		other := c.SellerID
		if role == domain.RoleSeller {
			other = c.BuyerID
		}
		it := s.items[c.ItemID]
		out = append(out, domain.ConversationSummary{
			ID: c.ID, ItemID: c.ItemID, ItemTitle: it.Title, ItemThumbnail: summarize(it).Thumbnail,
			OtherID: other, OtherNickname: s.users[other].Nickname, Role: role,
			LastMessage: c.LastMessage, LastMessageAt: c.LastMessageAt, Unread: c.UnreadFor(userID),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastMessageAt.Equal(out[j].LastMessageAt) {
			return out[i].LastMessageAt.After(out[j].LastMessageAt)
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) AddMessage(_ context.Context, m domain.Message, senderRole domain.Role) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[m.ConversationID]
	if !ok {
		return domain.ErrNotFound
	}
	s.messages[m.ConversationID] = append(s.messages[m.ConversationID], m)
	c.LastMessage, c.LastSenderID, c.LastMessageAt = domain.Preview(m.Body), m.SenderID, m.CreatedAt
	at := m.CreatedAt
	if senderRole == domain.RoleBuyer {
		c.BuyerReadAt = &at
	} else {
		c.SellerReadAt = &at
	}
	s.convs[c.ID] = c
	return nil
}

func (s *Store) ListMessages(_ context.Context, convID, after string, limit int) ([]domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.messages[convID]
	start := 0
	if after == "" {
		start = max(0, len(all)-limit)
	} else {
		start = len(all) // after が見つからなければ空
		for i, m := range all {
			if m.ID == after {
				start = i + 1
				break
			}
		}
	}
	end := min(len(all), start+limit)
	return append([]domain.Message{}, all[start:end]...), nil
}

func (s *Store) MarkRead(_ context.Context, convID string, role domain.Role, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[convID]
	if !ok {
		return domain.ErrNotFound
	}
	if role == domain.RoleBuyer {
		c.BuyerReadAt = &at
	} else {
		c.SellerReadAt = &at
	}
	s.convs[convID] = c
	return nil
}

func (s *Store) ListTransactions(_ context.Context, userID string, role domain.Role, limit int) ([]domain.TransactionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := []domain.Transaction{}
	for _, t := range s.txs {
		if (role == domain.RoleBuyer && t.BuyerID == userID) || (role == domain.RoleSeller && t.SellerID == userID) {
			all = append(all, t)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	out := []domain.TransactionSummary{}
	for _, t := range all {
		if len(out) >= limit {
			break
		}
		other := t.SellerID
		if role == domain.RoleSeller {
			other = t.BuyerID
		}
		it := s.items[t.ItemID]
		out = append(out, domain.TransactionSummary{
			ID: t.ID, ItemID: t.ItemID, ItemTitle: it.Title, ItemThumbnail: summarize(it).Thumbnail,
			OtherID: other, OtherNickname: s.users[other].Nickname, Role: role,
			Price: t.Price, Status: t.Status, UpdatedAt: t.UpdatedAt,
		})
	}
	return out, nil
}

func (s *Store) ListReviews(_ context.Context, txID string) ([]domain.Review, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.Review{}, s.reviews[txID]...), nil
}

// matchesAll は MySQL 版と同じく、すべての語を含むか（2文字以上は商品名か説明、1文字は商品名）。
func matchesAll(it domain.Item, terms []string) bool {
	title, all := strings.ToLower(it.Title), strings.ToLower(it.Title+" "+it.Description)
	for _, t := range terms {
		in := all
		if len([]rune(t)) < 2 {
			in = title
		}
		// 本文に無くても、タグ（別名を含む・表記ゆれをそろえた形）に一致すればよい
		if !strings.Contains(in, t) && !hasTagKey(it, domain.NormalizeTag(t), len([]rune(t)) >= 2) {
			return false
		}
	}
	return true
}

// hasTagKey はタグの鍵に n があるか（prefix なら n で始まる鍵でもよい）。MySQL 版の item_tag_keys と同じ。
func hasTagKey(it domain.Item, n string, prefix bool) bool {
	if n == "" {
		return false
	}
	for _, r := range it.TagRows {
		for _, k := range r.Keys {
			if k == n || prefix && strings.HasPrefix(k, n) {
				return true
			}
		}
	}
	return false
}

func copyTags(it *domain.Item) {
	it.TagRows = append([]domain.ItemTag{}, it.TagRows...)
	it.Tags = make([]string, len(it.TagRows))
	for i, r := range it.TagRows {
		it.Tags[i] = r.Label
	}
}

func (s *Store) TagAliases(_ context.Context, norms []string) (map[string][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]string{}
	for _, n := range norms {
		if a, ok := s.aliases[n]; ok {
			out[n] = append([]string{}, a...)
		}
	}
	return out, nil
}

func (s *Store) SaveTagAliases(_ context.Context, m map[string][]string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n, a := range m {
		s.aliases[n] = append([]string{}, a...)
	}
	return nil
}

func (s *Store) PopularTags(_ context.Context, prefix string, limit int) ([]domain.TagCount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := map[string]int{}
	label := map[string]string{}
	for _, it := range s.items {
		if it.Status != domain.ItemOnSale {
			continue
		}
		for _, r := range it.TagRows {
			if !strings.HasPrefix(r.Norm, prefix) {
				continue
			}
			count[r.Norm]++
			if l, ok := label[r.Norm]; !ok || r.Label < l {
				label[r.Norm] = r.Label
			}
		}
	}
	out := []domain.TagCount{}
	for n, c := range count {
		out = append(out, domain.TagCount{Label: label[n], Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) UpdateItem(_ context.Context, it domain.Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.items[it.ID]
	if !ok || cur.SellerID != it.SellerID || cur.Status != domain.ItemOnSale || cur.Auction != nil && cur.Auction.BidCount > 0 {
		return domain.ErrConflict
	}
	it.Status, it.CreatedAt, it.LikeCount = cur.Status, cur.CreatedAt, cur.LikeCount
	it.Images = append([]string(nil), it.Images...)
	copyAuction(&it)
	if it.TagRows == nil { // 省略なら今のタグのまま
		it.TagRows = cur.TagRows
	}
	copyTags(&it)
	s.items[it.ID] = it
	return nil
}

func (s *Store) ChangePrice(_ context.Context, id, sellerID string, from, to int, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || it.SellerID != sellerID || it.Status != domain.ItemOnSale || it.Auction != nil {
		return domain.ErrConflict
	}
	if it.Price != from {
		return domain.ErrPriceChanged
	}
	it.Price, it.UpdatedAt = to, at
	s.items[id] = it
	return nil
}

func (s *Store) HideItem(_ context.Context, id, sellerID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || it.SellerID != sellerID || it.Status != domain.ItemOnSale || it.Auction != nil && it.Auction.BidCount > 0 {
		return domain.ErrConflict
	}
	it.Status, it.UpdatedAt = domain.ItemHidden, at
	s.items[id] = it
	return nil
}

const maxPerfKept = 20_000 // メモリモードでも計測が増え続けない

func (s *Store) InsertPerfEvents(_ context.Context, es []domain.PerfEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.perf = append(s.perf, es...)
	if over := len(s.perf) - maxPerfKept; over > 0 {
		s.perf = append([]domain.PerfEvent(nil), s.perf[over:]...)
	}
	return nil
}

func (s *Store) PerfValues(_ context.Context, name string, since time.Time, limit int) ([]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []int{}
	for i := len(s.perf) - 1; i >= 0 && len(out) < limit; i-- {
		if e := s.perf[i]; e.Name == name && !e.CreatedAt.Before(since) {
			out = append(out, e.Ms)
		}
	}
	return out, nil
}

func (s *Store) CountBadges(_ context.Context, userID string) (domain.Badges, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b domain.Badges
	for _, c := range s.convs {
		if c.UnreadFor(userID) {
			b.UnreadMessages++
		}
	}
	for _, t := range s.txs {
		if role, err := t.RoleOf(userID); err == nil && t.Status.WaitingOn() == role {
			b.MyTurn++
		}
	}
	for _, n := range s.notifs[userID] {
		if !n.Read {
			b.Notifications++
		}
	}
	return b, nil
}

func (s *Store) ItemsSharingTags(_ context.Context, keys []string, excludeID string, f usecase.ItemFilter) ([]domain.SharedTagItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	out := []domain.SharedTagItem{}
	for _, it := range s.items {
		switch {
		case it.ID == excludeID, it.Status != domain.ItemOnSale:
			continue
		case it.Auction != nil && !f.Now.Before(it.Auction.EndsAt):
			continue
		case f.ExcludeSellerID != "" && it.SellerID == f.ExcludeSellerID:
			continue
		case f.ExcludeBlockedBy != "" && !s.blocks[[2]string{f.ExcludeBlockedBy, it.SellerID}].IsZero():
			continue
		}
		n := 0
		seen := map[string]bool{}
		for _, r := range it.TagRows {
			for _, k := range r.Keys {
				if want[k] && !seen[k] {
					seen[k] = true
					n++
				}
			}
		}
		if n > 0 {
			out = append(out, domain.SharedTagItem{ItemSummary: summarize(it), Shared: n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Shared != out[j].Shared {
			return out[i].Shared > out[j].Shared
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (s *Store) TouchPresence(_ context.Context, userID string, seen, until time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return domain.ErrNotFound
	}
	if s.presence == nil {
		s.presence = map[string][2]time.Time{}
	}
	s.presence[u.ID] = [2]time.Time{until, seen}
	return nil
}

func (s *Store) SetOffline(_ context.Context, userID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.presence[userID]; ok && p[0].After(at) {
		s.presence[userID] = [2]time.Time{at, at}
	}
	return nil
}

func (s *Store) Presence(_ context.Context, userID string) (*time.Time, *time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.presence[userID]
	if !ok {
		return nil, nil, nil
	}
	until, seen := p[0], p[1]
	return &until, &seen, nil
}

func (s *Store) AddNegotiationTurns(_ context.Context, convID, userID string, turns []domain.NegotiationTurn) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.negoChats == nil {
		s.negoChats = map[[2]string][]domain.NegotiationTurn{}
	}
	k := [2]string{convID, userID}
	s.negoChats[k] = append(s.negoChats[k], turns...)
	return nil
}

func (s *Store) NegotiationTurns(_ context.Context, convID, userID string, limit int) ([]domain.NegotiationTurn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.negoChats[[2]string{convID, userID}]
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return append([]domain.NegotiationTurn{}, all...), nil
}

func (s *Store) ClearNegotiationTurns(_ context.Context, convID, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.negoChats, [2]string{convID, userID})
	return nil
}

func (s *Store) Translations(_ context.Context, lang string, hashes []string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for _, h := range hashes {
		if v, ok := s.translations[lang+"|"+h]; ok {
			out[h] = v
		}
	}
	return out, nil
}

func (s *Store) SaveTranslations(_ context.Context, lang string, byHash map[string]string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.translations == nil {
		s.translations = map[string]string{}
	}
	for h, v := range byHash {
		s.translations[lang+"|"+h] = v
	}
	return nil
}
