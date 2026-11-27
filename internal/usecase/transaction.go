package usecase

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const maxTransactions = 50

// TransactionView は取引画面に必要なものをまとめたもの（画面から何度も問い合わせなくて済む）。
type TransactionView struct {
	Transaction   domain.Transaction `json:"transaction"`
	Role          domain.Role        `json:"role"`
	WaitingOn     domain.Role        `json:"waitingOn,omitempty"`
	ItemTitle     string             `json:"itemTitle"`
	ItemThumbnail string             `json:"itemThumbnail"`
	OtherID       string             `json:"otherId"`
	OtherNickname string             `json:"otherNickname"`
	Reviews       []domain.Review    `json:"reviews"`
}

func (s *Service) TransactionView(ctx context.Context, u domain.User, id string) (TransactionView, error) {
	tx, err := s.Transaction(ctx, u, id)
	if err != nil {
		return TransactionView{}, err
	}
	role, _ := tx.RoleOf(u.ID)
	other := tx.SellerID
	if role == domain.RoleSeller {
		other = tx.BuyerID
	}
	v := TransactionView{Transaction: tx, Role: role, WaitingOn: tx.Status.WaitingOn(), OtherID: other}
	// 取引中の商品は一覧から消えることがあるので、状態を問わずストアから直接引く
	if it, err := s.store.GetItem(ctx, tx.ItemID); err == nil {
		v.ItemTitle = it.Title
		if len(it.Images) > 0 {
			v.ItemThumbnail = it.Images[0]
		}
	}
	if ou, err := s.store.UserByID(ctx, other); err == nil {
		v.OtherNickname = ou.Nickname
	}
	if v.Reviews, err = s.store.ListReviews(ctx, tx.ID); err != nil {
		return TransactionView{}, err
	}
	return v, nil
}

func (s *Service) Transactions(ctx context.Context, u domain.User, role domain.Role) ([]domain.TransactionSummary, error) {
	if role != domain.RoleBuyer && role != domain.RoleSeller {
		return nil, &domain.ValidationError{Field: "role", Message: "buying か selling を指定してください"}
	}
	return s.store.ListTransactions(ctx, u.ID, role, maxTransactions)
}

// TransactionConversation は取引の当事者同士の会話を開く（なければ作る）。
// 購入前に質問していればその会話の続きになる。出品者からも開ける。
func (s *Service) TransactionConversation(ctx context.Context, u domain.User, id string) (domain.Conversation, error) {
	tx, err := s.Transaction(ctx, u, id)
	if err != nil {
		return domain.Conversation{}, err
	}
	now := s.now().UTC()
	return s.store.CreateConversation(ctx, domain.Conversation{
		ID: domain.NewID(), ItemID: tx.ItemID, BuyerID: tx.BuyerID, SellerID: tx.SellerID,
		LastMessageAt: now, CreatedAt: now,
	})
}
