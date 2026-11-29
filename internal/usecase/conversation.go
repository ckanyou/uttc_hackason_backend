package usecase

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

const (
	maxConversations = 50
	defaultMessages  = 50
	maxMessages      = 100
)

// StartConversation は商品について出品者との会話を始める（既にあればそれを返す）。
// 話しかけられるのは出品者以外。出品者は届いた会話に返信する。
func (s *Service) StartConversation(ctx context.Context, u domain.User, itemID string) (domain.Conversation, error) {
	if !domain.IsValidID(itemID) {
		return domain.Conversation{}, domain.ErrNotFound
	}
	it, err := s.store.GetItem(ctx, itemID)
	if err != nil {
		return domain.Conversation{}, err
	}
	if it.Status == domain.ItemDraft || it.Status == domain.ItemHidden {
		return domain.Conversation{}, domain.ErrNotFound
	}
	if it.SellerID == u.ID {
		return domain.Conversation{}, domain.ErrForbidden
	}
	if err := s.checkBlock(ctx, u.ID, it.SellerID); err != nil {
		return domain.Conversation{}, err
	}
	now := s.now()
	return s.store.CreateConversation(ctx, domain.Conversation{
		ID: domain.NewID(), ItemID: it.ID, BuyerID: u.ID, SellerID: it.SellerID,
		LastMessageAt: now, CreatedAt: now,
	})
}

func (s *Service) Conversations(ctx context.Context, u domain.User) ([]domain.ConversationSummary, error) {
	return s.store.ListConversations(ctx, u.ID, maxConversations)
}

// member は当事者なら会話と立場を返す。当事者でなければ「存在しない」と同じ扱いにする
// （他人の会話 ID を総当たりしても、存在するかどうかが分からない）。
func (s *Service) member(ctx context.Context, u domain.User, id string) (domain.Conversation, domain.Role, error) {
	if !domain.IsValidID(id) {
		return domain.Conversation{}, "", domain.ErrNotFound
	}
	c, err := s.store.GetConversation(ctx, id)
	if err != nil {
		return domain.Conversation{}, "", err
	}
	role, ok := c.RoleIn(u.ID)
	if !ok {
		return domain.Conversation{}, "", domain.ErrNotFound
	}
	return c, role, nil
}

// ConversationMember は当事者なら会話を返す（WebSocket で購読してよいかの確認）。当事者でなければ ErrNotFound。
func (s *Service) ConversationMember(ctx context.Context, u domain.User, id string) (domain.Conversation, error) {
	c, _, err := s.member(ctx, u, id)
	return c, err
}

// ConversationView は会話を開いたときの情報。
type ConversationView struct {
	Conversation domain.Conversation `json:"conversation"`
	Role         domain.Role         `json:"role"`
	Messages     []domain.Message    `json:"messages"`
}

// Messages は after より後のメッセージ（after が空なら最新分）を返し、相手からの新着があれば既読にする。
// 新着の確認は数秒おきに呼ばれるので、何も変わらなければ書き込みをしない。
func (s *Service) Messages(ctx context.Context, u domain.User, id, after string, limit int) (ConversationView, error) {
	c, role, err := s.member(ctx, u, id)
	if err != nil {
		return ConversationView{}, err
	}
	if after != "" && !domain.IsValidID(after) {
		return ConversationView{}, domain.ErrNotFound
	}
	if limit <= 0 || limit > maxMessages {
		limit = defaultMessages
	}
	ms, err := s.store.ListMessages(ctx, id, after, limit)
	if err != nil {
		return ConversationView{}, err
	}
	if c.UnreadFor(u.ID) {
		if err := s.store.MarkRead(ctx, id, role, s.now()); err != nil {
			return ConversationView{}, err
		}
	}
	return ConversationView{Conversation: c, Role: role, Messages: ms}, nil
}

func (s *Service) SendMessage(ctx context.Context, u domain.User, id, body string) (domain.Message, error) {
	c, role, err := s.member(ctx, u, id)
	if err != nil {
		return domain.Message{}, err
	}
	other := c.SellerID
	if role == domain.RoleSeller {
		other = c.BuyerID
	}
	if err := s.checkBlock(ctx, u.ID, other); err != nil {
		return domain.Message{}, err
	}
	body, err = domain.NormalizeMessage(body)
	if err != nil {
		return domain.Message{}, err
	}
	m := domain.Message{ID: domain.NewID(), ConversationID: id, SenderID: u.ID, Body: body, CreatedAt: s.now()}
	if err := s.store.AddMessage(ctx, m, role); err != nil {
		return domain.Message{}, err
	}
	if s.onMessage != nil {
		s.onMessage(m)
	}
	return m, nil
}

func (s *Service) Badges(ctx context.Context, u domain.User) (domain.Badges, error) {
	return s.store.CountBadges(ctx, u.ID)
}

// NegotiationContext は値下げ交渉の相談に使う材料（当事者だけ。商品が出品中のときだけ）。
type NegotiationContext struct {
	Conversation domain.Conversation
	Role         domain.Role
	Item         domain.Item
	Messages     []domain.Message
}

// negotiationMessages は相談に使う直近のメッセージの数。
const negotiationMessages = 20

func (s *Service) NegotiationContext(ctx context.Context, u domain.User, id string) (NegotiationContext, error) {
	c, role, err := s.member(ctx, u, id)
	if err != nil {
		return NegotiationContext{}, err
	}
	it, err := s.store.GetItem(ctx, c.ItemID)
	if err != nil {
		return NegotiationContext{}, err
	}
	if it.Status != domain.ItemOnSale {
		return NegotiationContext{}, domain.ErrConflict // 売れた後は交渉しない
	}
	ms, err := s.store.ListMessages(ctx, id, "", negotiationMessages)
	if err != nil {
		return NegotiationContext{}, err
	}
	return NegotiationContext{Conversation: c, Role: role, Item: it, Messages: ms}, nil
}
