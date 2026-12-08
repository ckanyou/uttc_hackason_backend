// Package httpapi は HTTP の入出力（ルーティング・検証・応答）を担当する。業務判断は usecase に任せる。
package httpapi

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

type API struct {
	svc         *usecase.Service
	log         *slog.Logger
	writeLimits *middleware.RateLimiter
	perfLimits  *middleware.RateLimiter
	ai          *AIDeps
	sockets     *SocketDeps
	models      *ml.Models
	tr          *translator
	// TrustProxy は X-Forwarded-For を信じるか（Cloud Run の本番だけ true）。計測の IP ごとの回数制限に使う
	TrustProxy bool
}

// New の aiDeps は nil でもよい（AI のエンドポイントが 503 を返す）。
func New(svc *usecase.Service, log *slog.Logger, writeLimits *middleware.RateLimiter, aiDeps *AIDeps) *API {
	// 計測は1つの IP から瞬間5回、その後は5秒に1回まで（画面を閉じるたびに1回送る想定）
	perf := middleware.NewRateLimiter(0.2, 5, 100_000)
	a := &API{svc: svc, log: log, writeLimits: writeLimits, perfLimits: perf, ai: aiDeps}
	if aiDeps != nil && aiDeps.Translator != nil {
		a.tr = newTranslator(aiDeps.Translator, svc, func(msg string, args ...any) { log.Warn(msg, args...) })
	}
	return a
}

// Routes は全エンドポイント。Go 1.22 以降の ServeMux のメソッド・パス変数を使う。
func (a *API) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	// 書き込みはログインユーザー単位で制限する（未ログインはどのみちハンドラが 401 を返す）。
	write := func(h http.HandlerFunc) http.Handler {
		limited := middleware.RateLimit(a.writeLimits, false)(h)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := middleware.FirebaseUID(r.Context()); ok {
				limited.ServeHTTP(w, r)
				return
			}
			h(w, r)
		})
	}

	// Cloud Run は末尾が z のパス（/healthz など）を予約していてアプリに届かないので /health にする。
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok"))
	})

	mux.HandleFunc("GET /api/v1/categories", a.listCategories)
	mux.HandleFunc("GET /api/v1/items", a.listItems)
	mux.HandleFunc("GET /api/v1/items/{id}", a.getItem)
	mux.Handle("POST /api/v1/items", write(a.createItem))
	mux.Handle("PATCH /api/v1/items/{id}", write(a.updateItem))
	mux.Handle("DELETE /api/v1/items/{id}", write(a.hideItem))
	mux.Handle("PUT /api/v1/items/{id}/price", write(a.changePrice))
	mux.Handle("POST /api/v1/items/{id}/purchase", write(a.purchase))
	mux.HandleFunc("GET /api/v1/items/{id}/bids", a.listBids)
	mux.HandleFunc("GET /api/v1/items/{id}/similar", a.similarItems)
	mux.Handle("POST /api/v1/items/{id}/bids", write(a.placeBid))

	// いいね・コメント・お知らせ
	mux.HandleFunc("GET /api/v1/items/{id}/like", a.getLike)
	mux.Handle("PUT /api/v1/items/{id}/like", write(a.putLike))
	mux.Handle("DELETE /api/v1/items/{id}/like", write(a.deleteLike))
	mux.HandleFunc("GET /api/v1/items/{id}/comments", a.listComments)
	mux.Handle("POST /api/v1/items/{id}/comments", write(a.addComment))
	mux.Handle("DELETE /api/v1/comments/{id}", write(a.deleteComment))
	mux.HandleFunc("GET /api/v1/users/me/likes", a.likedItems)
	mux.HandleFunc("GET /api/v1/notifications", a.listNotifications)
	mux.Handle("POST /api/v1/notifications/read", write(a.readNotifications))

	mux.HandleFunc("GET /api/v1/users/me", a.getMe)
	mux.Handle("POST /api/v1/users/me", write(a.registerMe))
	mux.HandleFunc("GET /api/v1/users/me/items", a.myItems)
	mux.HandleFunc("GET /api/v1/users/me/address", a.myAddress)
	mux.HandleFunc("GET /api/v1/ml/estimate", a.mlEstimate)
	mux.HandleFunc("GET /api/v1/recommendations", a.recommendations)
	mux.HandleFunc("GET /api/v1/users/me/badges", a.badges)
	mux.Handle("PATCH /api/v1/users/me", write(a.updateMe))
	mux.Handle("POST /api/v1/users/me/offline", write(a.goOffline))
	mux.Handle("POST /api/v1/users/me/online", write(a.goOnline))
	mux.HandleFunc("GET /api/v1/users/{id}", a.getUser)
	mux.HandleFunc("GET /api/v1/users/{id}/items", a.userItems)
	mux.HandleFunc("GET /api/v1/users/{id}/reviews", a.userReviews)

	// 通報・ブロック
	mux.Handle("POST /api/v1/reports", write(a.addReport))
	mux.HandleFunc("GET /api/v1/users/me/blocks", a.myBlocks)
	mux.HandleFunc("GET /api/v1/users/{id}/block", a.getBlock)
	mux.Handle("PUT /api/v1/users/{id}/block", write(a.putBlock))
	mux.Handle("DELETE /api/v1/users/{id}/block", write(a.deleteBlock))

	// フォロー
	mux.HandleFunc("GET /api/v1/users/me/following", a.myFollowing)
	mux.HandleFunc("GET /api/v1/users/{id}/follow", a.getFollow)
	mux.Handle("PUT /api/v1/users/{id}/follow", write(a.putFollow))
	mux.Handle("DELETE /api/v1/users/{id}/follow", write(a.deleteFollow))

	// 速さの計測（送るのはログイン不要。集計は誰でも見られる）
	mux.HandleFunc("POST /api/v1/perf", a.recordPerf)
	mux.HandleFunc("GET /api/v1/perf/summary", a.perfSummary)

	// DM
	mux.Handle("POST /api/v1/conversations", write(a.startConversation))
	mux.HandleFunc("GET /api/v1/conversations", a.listConversations)
	mux.HandleFunc("GET /api/v1/conversations/{id}/messages", a.listMessages)
	mux.Handle("POST /api/v1/conversations/{id}/messages", write(a.sendMessage))
	mux.Handle("POST /api/v1/conversations/{id}/negotiation", write(a.aiNegotiation))
	mux.Handle("POST /api/v1/conversations/{id}/negotiation/plan", write(a.aiNegotiationPlan))
	mux.Handle("POST /api/v1/conversations/{id}/negotiation/chat", write(a.aiNegotiationChat))
	mux.HandleFunc("GET /api/v1/conversations/{id}/negotiation/chat", a.negotiationHistory)
	mux.Handle("DELETE /api/v1/conversations/{id}/negotiation/chat", write(a.clearNegotiationHistory))

	// AI（回数制限は aiDescribe の中で、ユーザーごとに別枠で行う）
	mux.HandleFunc("POST /api/v1/ai/item-description", a.aiDescribe)
	mux.HandleFunc("POST /api/v1/ai/item-qa", a.aiQA)
	mux.HandleFunc("POST /api/v1/ai/search", a.aiSearch)
	mux.HandleFunc("POST /api/v1/ai/item-check", a.aiItemCheck)
	mux.HandleFunc("POST /api/v1/ai/tags", a.aiTags)
	mux.HandleFunc("GET /api/v1/tags", a.listTags)

	mux.HandleFunc("GET /api/v1/transactions", a.listTransactions)
	mux.HandleFunc("GET /api/v1/transactions/{id}", a.getTransaction)
	mux.Handle("POST /api/v1/transactions/{id}/conversation", write(a.transactionConversation))
	mux.Handle("POST /api/v1/transactions/{id}/comment", write(a.commentTransaction))
	mux.Handle("POST /api/v1/transactions/{id}/{action}", write(a.actTransaction))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, http.StatusNotFound, errorBody{Error: "not found"}, private)
	})
	return mux
}

// currentUser はログイン済みかつ登録済みのユーザーを返す。
func (a *API) currentUser(r *http.Request) (domain.User, error) {
	uid, ok := middleware.FirebaseUID(r.Context())
	if !ok {
		return domain.User{}, domain.ErrUnauthorized
	}
	u, err := a.svc.CurrentUser(r.Context(), uid)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.User{}, errNotRegistered
	}
	if err == nil {
		a.svc.Touch(r.Context(), u) // オンライン表示（書き込みは1人15秒に1回まで）
	}
	return u, err
}

// goOnline は「画面を開いた・戻ってきた」の知らせ。間引かずにすぐオンラインにする。
func (a *API) goOnline(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.FirebaseUID(r.Context())
	if !ok {
		a.writeError(w, r, domain.ErrUnauthorized)
		return
	}
	u, err := a.svc.CurrentUser(r.Context(), uid)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	a.svc.Online(r.Context(), u)
	w.WriteHeader(http.StatusNoContent)
}

// goOffline は「画面を閉じた・別のタブに移った」の知らせ。すぐオフライン表示にする。
func (a *API) goOffline(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.FirebaseUID(r.Context())
	if !ok {
		a.writeError(w, r, domain.ErrUnauthorized)
		return
	}
	u, err := a.svc.CurrentUser(r.Context(), uid) // currentUser だと Touch でオンラインに戻ってしまう
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if err := a.svc.Offline(r.Context(), u); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- categories / items ----

func (a *API) listCategories(w http.ResponseWriter, r *http.Request) {
	cs, err := a.svc.Categories(r.Context())
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"categories": cs}, public1h)
}

type itemsResponse struct {
	Items      []domain.ItemSummary `json:"items"`
	NextCursor string               `json:"nextCursor,omitempty"`
}

func (a *API) listItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := usecase.ItemFilter{
		Query:      strings.TrimSpace(q.Get("q")),
		CategoryID: q.Get("category"),
		Campus:     q.Get("campus"),
		MinPrice:   atoi(q.Get("min")),
		MaxPrice:   atoi(q.Get("max")),
		OnSale:     q.Get("onSale") == "1",
		// exclude は ID の形だけ確かめる（不正な値は無視して、除かない）
		ExcludeSellerID: validIDOrEmpty(q.Get("exclude")),
		// 取引が終わった商品は「さがす」に出さない（もう買えないので）。商品ページ・プロフィールでは見られる
		HideSold: true,
		Limit:    atoi(q.Get("limit")),
		// tag はタグで絞り込む（表記ゆれは usecase がそろえる）
		Tag: strings.TrimSpace(q.Get("tag")),
		// auction=1 は開催中のオークションだけ（終わるのが早い順）
		Auctions: q.Get("auction") == "1",
	}
	if len([]rune(f.Query)) > 100 || len([]rune(f.Tag)) > domain.MaxTagRunes*2 {
		a.writeError(w, r, errBadRequest)
		return
	}
	if c := q.Get("cursor"); c != "" {
		cur, err := decodeCursor(c)
		if err != nil {
			a.writeError(w, r, errBadRequest)
			return
		}
		f.Cursor = cur
	}
	items, err := a.svc.ListItems(r.Context(), f)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	resp := itemsResponse{Items: a.localizeSummaries(r, items)}
	limit := f.Limit
	if limit <= 0 || limit > 60 {
		limit = 30
	}
	if len(items) == limit && !f.Auctions {
		last := items[len(items)-1]
		resp.NextCursor = encodeCursor(usecase.Cursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	writeJSON(w, r, http.StatusOK, resp, noCache)
}

func (a *API) getItem(w http.ResponseWriter, r *http.Request) {
	it, err := a.svc.GetItem(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, a.localizeItem(r, it), noCache)
}

func (a *API) createItem(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.NewItemInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	it, err := a.svc.CreateItem(r.Context(), u, in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, it, private)
}

func (a *API) updateItem(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.NewItemInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	it, err := a.svc.UpdateItem(r.Context(), u, r.PathValue("id"), in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, it, private)
}

// changePrice は PUT /api/v1/items/{id}/price。出品者が価格だけを変える（値下げ交渉の画面から。値上げもできる）。
func (a *API) changePrice(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in struct {
		Price         int `json:"price"`
		ExpectedPrice int `json:"expectedPrice"` // 出品者が見ていた価格
	}
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	it, err := a.svc.ChangePrice(r.Context(), u, r.PathValue("id"), in.Price, in.ExpectedPrice)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, it, private)
}

func (a *API) hideItem(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if err := a.svc.HideItem(r.Context(), u, r.PathValue("id")); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) myItems(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	items, err := a.svc.MyItems(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, itemsResponse{Items: a.localizeSummaries(r, items)}, privateRevalidate)
}

// myAddress は最後に使った配送先（購入画面に最初から入れておく）。まだ無ければ null。
func (a *API) myAddress(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	addr, err := a.svc.LastShippingAddress(r.Context(), u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Address *domain.ShippingAddress `json:"address"`
	}{addr}, private)
}

func (a *API) purchase(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.PurchaseInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	tx, err := a.svc.Purchase(r.Context(), u, r.PathValue("id"), in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, tx, private)
}

// ---- users ----

func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u, private)
}

func (a *API) registerMe(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.FirebaseUID(r.Context())
	if !ok {
		a.writeError(w, r, domain.ErrUnauthorized)
		return
	}
	var in domain.RegisterInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	u, err := a.svc.Register(r.Context(), uid, in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u, private)
}

func (a *API) getUser(w http.ResponseWriter, r *http.Request) {
	p, err := a.svc.Profile(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, p, noCache)
}

func (a *API) updateMe(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.ProfileInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	u, err = a.svc.UpdateProfile(r.Context(), u, in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, u, private)
}

func (a *API) userItems(w http.ResponseWriter, r *http.Request) {
	items, err := a.svc.UserItems(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, itemsResponse{Items: a.localizeSummaries(r, items)}, noCache)
}

func (a *API) userReviews(w http.ResponseWriter, r *http.Request) {
	rs, err := a.svc.ReceivedReviews(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"reviews": rs}, noCache)
}

// ---- transactions ----

func (a *API) getTransaction(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	v, err := a.svc.TransactionView(r.Context(), u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, v, privateRevalidate)
}

var actions = map[string]domain.TxAction{
	"handover": domain.ActHandover, "complete": domain.ActComplete, "cancel": domain.ActCancel,
}

func (a *API) actTransaction(w http.ResponseWriter, r *http.Request) {
	act, ok := actions[r.PathValue("action")]
	if !ok {
		a.writeError(w, r, domain.ErrNotFound)
		return
	}
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	tx, err := a.svc.Act(r.Context(), u, r.PathValue("id"), act)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, tx, private)
}

func (a *API) listTransactions(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	role := map[string]domain.Role{"buying": domain.RoleBuyer, "selling": domain.RoleSeller}[r.URL.Query().Get("role")]
	ts, err := a.svc.Transactions(r.Context(), u, role)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"transactions": ts}, privateRevalidate)
}

// commentTransaction は取引相手へのコメント（取引ごとに1つ）。
func (a *API) commentTransaction(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var in domain.CommentInput
	if err := decodeJSON(r, &in); err != nil {
		a.writeError(w, r, err)
		return
	}
	rv, err := a.svc.Comment(r.Context(), u, r.PathValue("id"), in)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, rv, private)
}

func (a *API) transactionConversation(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	c, err := a.svc.TransactionConversation(r.Context(), u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, c, private)
}

// ---- helpers ----

func validIDOrEmpty(s string) string {
	if domain.IsValidID(s) {
		return s
	}
	return ""
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func encodeCursor(c usecase.Cursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(c.CreatedAt.UnixMicro(), 10) + "|" + c.ID))
}

func decodeCursor(s string) (*usecase.Cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok || !domain.IsValidID(id) {
		return nil, errBadRequest
	}
	us, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return nil, err
	}
	return &usecase.Cursor{CreatedAt: time.UnixMicro(us).UTC(), ID: id}, nil
}

// PerfLimits は計測の回数制限（server が古いキーを定期的に掃除するため）。
func (a *API) PerfLimits() *middleware.RateLimiter { return a.perfLimits }
