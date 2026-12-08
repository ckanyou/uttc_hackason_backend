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
	OnSale     bool   // 販売中だけ（取引中・売り切れを除く）
	SellerID   string // その人の出品だけ（マイページ用。索引 seller_id, created_at）
	// ExcludeSellerID はその人の出品を除く（「さがす」で自分の出品を出さない。ユーザー ID は公開情報なのでログイン不要）
	ExcludeSellerID string
	// HideSold は取引が終わった（売り切れの）商品を除く。「さがす」の一覧用。プロフィール・マイページ・AI の価格の参考には含める
	HideSold bool
	// ExcludeBlockedBy はその人がブロックした出品者の商品を除く（「さがす」とおすすめ用）
	ExcludeBlockedBy string
	// Tag は正規化したタグ（domain.NormalizeTag）。そのタグか別名を持つ商品だけ
	Tag string
	// Auctions は開催中のオークションだけを、終わるのが早い順に（オークションの画面用。ページ送りなし）
	Auctions bool
	// Now は「販売中だけ」のときに、終わったオークションを除くための現在時刻（usecase が埋める）
	Now    time.Time
	Limit  int
	Cursor *Cursor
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
	// UpdateProfile はニックネーム・自己紹介・アイコンを更新する。
	UpdateProfile(ctx context.Context, userID string, in domain.ProfileInput) error
	// UserStats は受け取った取引コメントの数（本文のあるもの）と、出品の実績を数える。
	UserStats(ctx context.Context, userID string) (comments, sold, onSale int, err error)
	// AddReview は取引コメントを保存する。同じ取引・同じ書き手の2つ目は domain.ErrConflict。
	AddReview(ctx context.Context, r domain.Review) error
	// ReceivedReviews は受け取った取引コメント（本文のあるもの）を新しい順に返す（書いた人の名前と商品名つき）。
	ReceivedReviews(ctx context.Context, userID string, limit int) ([]domain.ReceivedReview, error)

	ListCategories(ctx context.Context) ([]domain.Category, error)

	ListItems(ctx context.Context, f ItemFilter) ([]domain.ItemSummary, error)
	GetItem(ctx context.Context, id string) (domain.Item, error)
	CreateItem(ctx context.Context, it domain.Item) error
	// CreateItem・UpdateItem は it.TagRows も同じトランザクションで保存する（UpdateItem で TagRows が nil なら今のタグのまま）。
	// UpdateItem は出品中で、出品者が本人のときだけ更新する（画像は入れ替え）。条件に合わなければ domain.ErrConflict。
	UpdateItem(ctx context.Context, it domain.Item) error
	// HideItem は出品中で本人のときだけ取り下げる（status を hidden に。取引の記録は残す）。
	HideItem(ctx context.Context, id, sellerID string, at time.Time) error
	// ChangePrice は定額の出品中で本人の商品の価格を from から to に変える。価格が from でなければ domain.ErrPriceChanged、
	// 出品中でない・本人でない・オークションなら domain.ErrConflict。
	ChangePrice(ctx context.Context, id, sellerID string, from, to int, at time.Time) error
	// Translations は覚えている翻訳（元の文のハッシュ → 訳）。無いものは map に入らない。
	Translations(ctx context.Context, lang string, hashes []string) (map[string]string, error)
	// SaveTranslations は翻訳を覚える（同じハッシュがあれば上書き）。
	SaveTranslations(ctx context.Context, lang string, byHash map[string]string, at time.Time) error
	// TagAliases は、覚えてあるタグの言い換え（正規化形 → 別名）。無いものは返さない。
	TagAliases(ctx context.Context, norms []string) (map[string][]string, error)
	// SaveTagAliases は AI から得た言い換えを覚える（次からは AI を呼ばずに済む。ほかの出品者も使う）。
	SaveTagAliases(ctx context.Context, m map[string][]string, at time.Time) error
	// PopularTags は販売中の商品に多く付いているタグ。prefix（正規化形）があれば、それで始まるものだけ。
	PopularTags(ctx context.Context, prefix string, limit int) ([]domain.TagCount, error)
	// ItemsSharingTags は、keys（タグの検索用の鍵）を多く共有する商品を、共有する数の多い順に返す。
	// f の OnSale・ExcludeSellerID・ExcludeBlockedBy・Now・Limit を使う。excludeID の商品は除く。
	// TouchPresence はオンラインの期限を until に延ばし、最後に見えた時刻を seen にする。
	TouchPresence(ctx context.Context, userID string, seen, until time.Time) error
	// SetOffline はオンラインの期限を at にする（画面を閉じた・別のタブに移った）。
	SetOffline(ctx context.Context, userID string, at time.Time) error
	// Presence は保存してある期限と最後に見えた時刻。
	Presence(ctx context.Context, userID string) (onlineUntil, lastSeen *time.Time, err error)
	// AddNegotiationTurns は相談の発言を残す（本人ごと）。NegotiationTurns は古い順に最大 limit 件（新しい方から）。
	AddNegotiationTurns(ctx context.Context, convID, userID string, turns []domain.NegotiationTurn) error
	NegotiationTurns(ctx context.Context, convID, userID string, limit int) ([]domain.NegotiationTurn, error)
	ClearNegotiationTurns(ctx context.Context, convID, userID string) error
	ItemsSharingTags(ctx context.Context, keys []string, excludeID string, f ItemFilter) ([]domain.SharedTagItem, error)

	// Purchase は「出品中か確認→取引作成→商品を取引中に」を1つのトランザクションで行う。
	// 出品中でなければ domain.ErrConflict、自分の商品なら domain.ErrForbidden。
	// tx.ExpectedPrice が 0 でなく、ロックした時点の価格と違えば domain.ErrPriceChanged。
	// オークションは、終わっていて（tx.CreatedAt が終了時刻以降）、買う人が最高入札者のときだけ落札価格で買える。
	Purchase(ctx context.Context, tx domain.Transaction) (domain.Transaction, error)

	// PlaceBid は商品行をロックして入札を確かめて記録し、現在の価格・件数・最高入札者・終了時刻を更新する。
	// 同時の入札は1件ずつ順に処理される。終わっていれば domain.ErrAuctionEnded、低すぎれば ValidationError。
	PlaceBid(ctx context.Context, b domain.Bid, now time.Time) (domain.BidResult, error)
	// ListBids は入札を高い順に返す（入札者のニックネームつき。表示のときに伏せる）。
	ListBids(ctx context.Context, itemID string, limit int) ([]domain.Bid, error)
	// CloseEndedAuctions は終了時刻を過ぎて、まだ締めていないオークションを締めて返す。
	// 1件は1回だけ返る（複数のサーバーが同時に呼んでも、知らせが二重にならない）。
	CloseEndedAuctions(ctx context.Context, now time.Time, limit int) ([]domain.ClosedAuction, error)
	// LastShippingAddress はその人が最後に使った配送先（購入画面に最初から入れておく）。無ければ ErrNotFound
	LastShippingAddress(ctx context.Context, buyerID string) (domain.ShippingAddress, error)
	GetTransaction(ctx context.Context, id string) (domain.Transaction, error)
	// UpdateTransactionStatus は現在の状態が from のときだけ更新する（同時操作の取りこぼし防止）。
	// review が nil でなければ、同じトランザクションで評価も保存する（状態だけ進んで評価が消える、を起こさない）。
	UpdateTransactionStatus(ctx context.Context, id string, from, to domain.TxStatus, item domain.ItemStatus, review *domain.Review) error
	// ListTransactions は userID が role の立場の取引を、新しい順に返す。
	ListTransactions(ctx context.Context, userID string, role domain.Role, limit int) ([]domain.TransactionSummary, error)
	ListReviews(ctx context.Context, transactionID string) ([]domain.Review, error)

	// CreateConversation は作成する。同じ商品・同じ購入希望者の会話が既にあれば、それを返す。
	CreateConversation(ctx context.Context, c domain.Conversation) (domain.Conversation, error)
	GetConversation(ctx context.Context, id string) (domain.Conversation, error)
	// ListConversations は userID が当事者の会話を、新しいメッセージ順に返す。
	ListConversations(ctx context.Context, userID string, limit int) ([]domain.ConversationSummary, error)
	// AddMessage はメッセージの保存と、会話の「最後のメッセージ」「送信者の既読」の更新を1つのトランザクションで行う。
	AddMessage(ctx context.Context, m domain.Message, senderRole domain.Role) error
	// ListMessages は古い順に返す。after が空なら最新 limit 件、あればその ID より後のもの。
	ListMessages(ctx context.Context, conversationID, after string, limit int) ([]domain.Message, error)
	MarkRead(ctx context.Context, conversationID string, role domain.Role, at time.Time) error

	InsertPerfEvents(ctx context.Context, es []domain.PerfEvent) error
	// PerfValues は name の計測値を since 以降から新しい順に最大 limit 件返す。
	PerfValues(ctx context.Context, name string, since time.Time, limit int) ([]int, error)
	// CountBadges は未読の会話と、自分の番の取引を数える（ヘッダーが数十秒ごとに呼ぶので、索引だけで数える）。
	CountBadges(ctx context.Context, userID string) (domain.Badges, error)

	// SetLike はいいねを付ける（on）/外す。商品の like_count も同じトランザクションで増減する。
	// changed は状態が実際に変わったか（同じ操作の2回目は false。お知らせを重ねて出さないため）。
	SetLike(ctx context.Context, userID, itemID string, on bool, at time.Time) (count int, changed bool, err error)
	IsLiked(ctx context.Context, userID, itemID string) (bool, error)
	// Likers はその商品にいいねした人の ID を、新しい順に最大 limit 人返す（値下げのお知らせ用）。
	// 出品者 sellerID とブロックし合っている人は除く。
	Likers(ctx context.Context, itemID, sellerID string, limit int) ([]string, error)
	// LikedItems はいいねした商品を、いいねした新しい順に返す（取り下げられた商品は除く）。
	LikedItems(ctx context.Context, userID string, limit int) ([]domain.ItemSummary, error)

	AddComment(ctx context.Context, c domain.Comment) error
	GetComment(ctx context.Context, id string) (domain.Comment, error)
	DeleteComment(ctx context.Context, id string) error
	// ListComments は最新 limit 件を古い順に返す（ニックネーム付き）。
	ListComments(ctx context.Context, itemID string, limit int) ([]domain.Comment, error)

	AddNotification(ctx context.Context, n domain.Notification) error
	// ListNotifications は新しい順に返す。
	ListNotifications(ctx context.Context, userID string, limit int) ([]domain.Notification, error)
	MarkNotificationsRead(ctx context.Context, userID string, at time.Time) error
	// AddNotifications は複数のお知らせを1回で保存する（フォロワー全員への出品のお知らせなど）。
	AddNotifications(ctx context.Context, ns []domain.Notification) error

	// AddReport は通報を保存し、その対象を通報した人の数（今回を含む）を返す。同じ人の2回目は domain.ErrConflict。
	AddReport(ctx context.Context, r domain.Report) (reporters int, err error)
	// SetBlock は blocker が blocked をブロックする（on）/解除する。同じ操作の2回目は何もしない。
	SetBlock(ctx context.Context, blockerID, blockedID string, on bool, at time.Time) error
	// BlockedBetween は a と b のどちらかが相手をブロックしているか。
	BlockedBetween(ctx context.Context, a, b string) (bool, error)
	// IsBlocking は blocker が blocked をブロックしているか（プロフィールのボタンの表示用）。
	IsBlocking(ctx context.Context, blockerID, blockedID string) (bool, error)
	// ListBlocks はブロックした相手を、新しい順に返す。
	ListBlocks(ctx context.Context, blockerID string, limit int) ([]domain.BlockedUser, error)

	// SetFollow は follower が followee をフォローする（on）/やめる。同じ操作の2回目は何もしない。
	SetFollow(ctx context.Context, followerID, followeeID string, on bool, at time.Time) error
	IsFollowing(ctx context.Context, followerID, followeeID string) (bool, error)
	// ListFollowing はフォローしている相手を、新しい順に返す。
	ListFollowing(ctx context.Context, followerID string, limit int) ([]domain.FollowedUser, error)
	// Followers はその人をフォローしている人の ID を、新しい順に最大 limit 人返す。
	Followers(ctx context.Context, followeeID string, limit int) ([]string, error)
	// FollowCounts はフォローされている人数とフォローしている人数。
	FollowCounts(ctx context.Context, userID string) (followers, following int, err error)
}
