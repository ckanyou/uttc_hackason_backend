// Package memory は usecase.Store のメモリ実装。テストと、DB なしでのローカル開発に使う。
package memory

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

type Store struct {
	mu         sync.Mutex
	users      map[string]domain.User // key: ID
	byFirebase map[string]string
	categories []domain.Category
	items      map[string]domain.Item
	txs        map[string]domain.Transaction
	txByItem   map[string]string
}

func New(categories []domain.Category) *Store {
	return &Store{
		users: map[string]domain.User{}, byFirebase: map[string]string{},
		categories: categories, items: map[string]domain.Item{},
		txs: map[string]domain.Transaction{}, txByItem: map[string]string{},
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
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	out := []domain.ItemSummary{}
	for _, it := range all {
		switch {
		case it.Status == domain.ItemDraft || it.Status == domain.ItemHidden:
		case f.CategoryID != "" && it.CategoryID != f.CategoryID:
		case f.Campus != "" && it.Campus != f.Campus:
		case f.MinPrice > 0 && it.Price < f.MinPrice:
		case f.MaxPrice > 0 && it.Price > f.MaxPrice:
		case f.Query != "" && !strings.Contains(it.Title+" "+it.Description, f.Query):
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
	thumb := ""
	if len(it.Images) > 0 {
		thumb = it.Images[0]
	}
	return domain.ItemSummary{ID: it.ID, Title: it.Title, Price: it.Price, Status: it.Status,
		Thumbnail: thumb, LikeCount: it.LikeCount, CreatedAt: it.CreatedAt}
}

func (s *Store) GetItem(_ context.Context, id string) (domain.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return domain.Item{}, domain.ErrNotFound
	}
	it.Images = append(make([]string, 0, len(it.Images)), it.Images...) // 0枚でも JSON は null でなく []
	return it, nil
}

func (s *Store) CreateItem(_ context.Context, it domain.Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[it.SellerID]; !ok {
		return domain.ErrNotFound
	}
	it.Images = append([]string(nil), it.Images...)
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
	tx.SellerID, tx.Price = it.SellerID, it.Price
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
	return tx, nil
}

func (s *Store) UpdateTransactionStatus(_ context.Context, id string, from, to domain.TxStatus, item domain.ItemStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, ok := s.txs[id]
	if !ok {
		return domain.ErrNotFound
	}
	if tx.Status != from {
		return domain.ErrConflict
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
