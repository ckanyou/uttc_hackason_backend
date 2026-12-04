package usecase

import (
	"context"
	"time"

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
	// PartnerReadAt は相手が最後に読んだ時刻（これ以前に自分が送ったメッセージは「既読」）
	PartnerReadAt *time.Time `json:"partnerReadAt,omitempty"`
	// Partner は相手のオンライン表示
	Partner domain.Presence `json:"partner"`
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
		now := s.now()
		if err := s.store.MarkRead(ctx, id, role, now); err != nil {
			return ConversationView{}, err
		}
		if s.onRead != nil {
			s.onRead(id, u.ID, now)
		}
	}
	v := ConversationView{Conversation: c, Role: role, Messages: ms, PartnerReadAt: c.SellerReadAt}
	partner := c.SellerID
	if role == domain.RoleSeller {
		v.PartnerReadAt, partner = c.BuyerReadAt, c.BuyerID
	}
	if p, err := s.PresenceOf(ctx, partner); err == nil {
		v.Partner = p
	}
	return v, nil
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

// AppMarket は「このアプリの相場」。商品名の先頭の語で似た商品（売れたものも含む）を探し、
// 3件に満たなければ同じカテゴリの商品で代える。元の商品そのものは除く。
func (s *Service) AppMarket(ctx context.Context, it domain.Item) domain.AppMarket {
	pick := func(f ItemFilter) []domain.ItemSummary {
		f.Limit = 30
		items, err := s.store.ListItems(ctx, f)
		if err != nil {
			return nil
		}
		out := items[:0]
		for _, x := range items {
			if x.ID != it.ID {
				out = append(out, x)
			}
		}
		return out
	}
	if terms := SearchTerms(it.Title); len(terms) > 0 {
		q := terms[0]
		if len(terms) > 1 {
			q += " " + terms[1]
		}
		if items := pick(ItemFilter{Query: q, CategoryID: it.CategoryID}); len(items) >= 3 {
			return domain.BuildAppMarket("similar", items)
		}
	}
	return domain.BuildAppMarket("category", pick(ItemFilter{CategoryID: it.CategoryID}))
}

// negotiationHistoryLimit は画面に出す相談の履歴の件数（AI に渡すのはこのうち新しい12件）。
const negotiationHistoryLimit = 100

// NegotiationHistory は本人の相談の履歴（当事者だけ）。
func (s *Service) NegotiationHistory(ctx context.Context, u domain.User, convID string) ([]domain.NegotiationTurn, error) {
	if _, err := s.ConversationMember(ctx, u, convID); err != nil {
		return nil, err
	}
	return s.store.NegotiationTurns(ctx, convID, u.ID, negotiationHistoryLimit)
}

// SaveNegotiationTurns は質問と AI の答えを残す（答えが出たときだけ。失敗した質問は残さない）。
func (s *Service) SaveNegotiationTurns(ctx context.Context, u domain.User, convID, question, reply string) ([]domain.NegotiationTurn, error) {
	now := s.now().UTC()
	turns := []domain.NegotiationTurn{
		{ID: domain.NewID(), Role: "user", Text: question, CreatedAt: now},
		{ID: domain.NewID(), Role: "ai", Text: reply, CreatedAt: now.Add(time.Microsecond)},
	}
	return turns, s.store.AddNegotiationTurns(ctx, convID, u.ID, turns)
}

// ClearNegotiationHistory は本人の相談の履歴を消す。
func (s *Service) ClearNegotiationHistory(ctx context.Context, u domain.User, convID string) error {
	if _, err := s.ConversationMember(ctx, u, convID); err != nil {
		return err
	}
	return s.store.ClearNegotiationTurns(ctx, convID, u.ID)
}
