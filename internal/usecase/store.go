// Package usecase は業務ロジック。永続化は Store インターフェース越しに行うので、
// DB なしでテストでき、MySQL 実装とメモリ実装を差し替えられる。
package usecase

import (
	"context"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

type ItemFilter struct {
	Query      string
	CategoryID string
	Campus     string
	MinPrice   int
	MaxPrice   int
	Limit      int
	Cursor     *Cursor
}

// Cursor は (created_at, id) の組で次ページの開始位置を表す。OFFSET を使わないので深いページでも遅くならない。
type Cursor struct {
	CreatedAt time.Time
	ID        string
}

type Store interface {
	CreateUser(ctx context.Context, u domain.User) error
	UserByFirebaseUID(ctx context.Context, firebaseUID string) (domain.User, error)
	UserByID(ctx context.Context, id string) (domain.User, error)

	ListCategories(ctx context.Context) ([]domain.Category, error)

	ListItems(ctx context.Context, f ItemFilter) ([]domain.ItemSummary, error)
	GetItem(ctx context.Context, id string) (domain.Item, error)
	CreateItem(ctx context.Context, it domain.Item) error

	// Purchase は「出品中か確認→取引作成→商品を取引中に」を1つのトランザクションで行う。
	// 出品中でなければ domain.ErrConflict、自分の商品なら domain.ErrForbidden。
	Purchase(ctx context.Context, tx domain.Transaction) (domain.Transaction, error)
	GetTransaction(ctx context.Context, id string) (domain.Transaction, error)
	// UpdateTransactionStatus は現在の状態が from のときだけ更新する（同時操作の取りこぼし防止）。
	UpdateTransactionStatus(ctx context.Context, id string, from, to domain.TxStatus, item domain.ItemStatus) error
}
