package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/ws"
)

// DM の新着を WebSocket で届ける。
//
// 通信の使い分け: 送信・既読・履歴は今まで通り REST（App Check・回数制限・入力検証をそのまま使う）。
// WebSocket は「サーバーから届ける」ためだけに使う。ブラウザの WebSocket はヘッダーを付けられないので、
// つないだあと最初の1通で ID トークンを送ってもらい、検証してから購読させる（URL にトークンを載せない＝ログに残さない）。
//
//	→ {"token": "<Firebase ID トークン>"}
//	← {"type": "ready"}
//	← {"type": "message", "message": {...}}   … この会話に新しいメッセージが保存されるたび
//	← {"type": "read", "userId": "...", "readAt": "..."}   … 当事者が会話を読んだとき（既読の表示）
//	← {"type": "presence", "userId": "...", "online": true, "lastSeenAt": "..."}   … 相手のオンライン表示が変わったとき
const (
	socketAuthTimeout = 10 * time.Second // 最初の1通（認証）を待つ時間
	socketReadTimeout = 60 * time.Second // ping は25秒ごと。pong が60秒届かなければ切る
	socketPing        = 25 * time.Second
	socketMaxLife     = 30 * time.Minute // 長くつなぎっぱなしにしない（ブラウザがつなぎ直す）
	socketMaxFrame    = 4096
	// socketPresence は相手のオンライン表示を DB で確かめる間隔（主キーで1行読むだけなので短めにする）（ほかのサーバーで起きた変化や、
	// 知らせが届かずに期限切れでオフラインになった分も、この間隔で拾う）
	socketPresence = 4 * time.Second
)

// ChatEvent は WebSocket で届けるもの。話題は会話 ID（メッセージ・既読）か "p:"+ユーザー ID（オンライン表示）。
type ChatEvent struct {
	Type       string          `json:"type"`
	Message    *domain.Message `json:"message,omitempty"`
	UserID     string          `json:"userId,omitempty"`
	ReadAt     *time.Time      `json:"readAt,omitempty"`
	Online     *bool           `json:"online,omitempty"`
	LastSeenAt *time.Time      `json:"lastSeenAt,omitempty"`
}

func presenceTopic(userID string) string { return "p:" + userID }

// SocketDeps は WebSocket に要るもの。server が作って渡す。
type SocketDeps struct {
	Verifier auth.Verifier
	OriginOK func(string) bool
	Hub      *ws.Hub[ChatEvent]
}

// SetSockets は WebSocket を使えるようにし、DM が保存されたら購読者に配るよう登録する。
func (a *API) SetSockets(d *SocketDeps) {
	a.sockets = d
	a.svc.OnMessage(func(m domain.Message) { d.Hub.Publish(m.ConversationID, ChatEvent{Type: "message", Message: &m}) })
	a.svc.OnRead(func(convID, readerID string, at time.Time) {
		d.Hub.Publish(convID, ChatEvent{Type: "read", UserID: readerID, ReadAt: &at})
	})
	a.svc.OnPresence(func(userID string, p domain.Presence) {
		online := p.Online
		d.Hub.Publish(presenceTopic(userID), ChatEvent{Type: "presence", UserID: userID, Online: &online, LastSeenAt: p.LastSeenAt})
	})
}

// ChatSocket は GET /api/v1/conversations/{id}/ws。期限・本文サイズの制限・認証の middleware は通さない（長くつなぐため）。
func (a *API) ChatSocket(w http.ResponseWriter, r *http.Request) {
	if a.sockets == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if !domain.IsValidID(id) {
		http.NotFound(w, r)
		return
	}
	c, err := ws.Upgrade(w, r, a.sockets.OriginOK)
	if err != nil {
		return // 応答は Upgrade が返している
	}
	defer func() { _ = c.Close() }()
	// 乗っ取った接続は、リクエストの context が閉じても気づけないので、自分で寿命を持つ
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), socketMaxLife)
	defer cancel()

	u, conv, code := a.socketAuth(ctx, c, id)
	if code != 0 {
		_ = c.WriteClose(code, "")
		return
	}
	ch, unsubscribe, ok := a.sockets.Hub.Subscribe(id)
	if !ok {
		_ = c.WriteClose(1013, "try again later") // この会話を開いている数が多すぎる
		return
	}
	defer unsubscribe()
	partner := conv.SellerID
	if partner == u.ID {
		partner = conv.BuyerID
	}
	// 相手のオンライン表示の変化も購読する（上限に達していたら、下の定期の確認だけで続ける）
	pch, punsub, _ := a.sockets.Hub.Subscribe(presenceTopic(partner))
	defer punsub()
	if err := c.WriteText([]byte(`{"type":"ready"}`)); err != nil {
		return
	}
	a.svc.Touch(ctx, u) // 会話を開いている間はオンライン
	var lastOnline *bool
	sendPresence := func(p domain.Presence) error {
		if lastOnline != nil && *lastOnline == p.Online {
			return nil
		}
		online := p.Online
		lastOnline = &online
		b, _ := json.Marshal(ChatEvent{Type: "presence", UserID: partner, Online: &online, LastSeenAt: p.LastSeenAt})
		return c.WriteText(b)
	}
	if p, err := a.svc.PresenceOf(ctx, partner); err == nil {
		if sendPresence(p) != nil {
			return
		}
	}
	a.log.InfoContext(ctx, "chat socket open", "conversation", id, "user", u.ID)

	// 読む側: pong と close を処理する。切れたら done が閉じる
	c.SetReadTimeout(socketReadTimeout)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := c.ReadText(socketMaxFrame); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(socketPing)
	defer ping.Stop()
	pres := time.NewTicker(socketPresence)
	defer pres.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			_ = c.WriteClose(ws.CloseGoingAway, "reconnect")
			return
		case ev := <-ch:
			if ev.Type == "read" && ev.UserID == u.ID {
				continue // 自分が読んだ知らせは要らない
			}
			b, _ := json.Marshal(ev)
			if err := c.WriteText(b); err != nil {
				return
			}
		case ev := <-pch:
			if ev.Online != nil && sendPresence(domain.Presence{Online: *ev.Online, LastSeenAt: ev.LastSeenAt}) != nil {
				return
			}
		case <-pres.C:
			if p, err := a.svc.PresenceOf(ctx, partner); err == nil && sendPresence(p) != nil {
				return
			}
		case <-ping.C:
			a.svc.Touch(ctx, u)
			if err := c.WritePing(); err != nil {
				return
			}
		}
	}
}

// socketAuth は最初の1通のトークンを確かめ、会話の当事者かを見る。だめなら close の理由コードを返す。
func (a *API) socketAuth(ctx context.Context, c *ws.Conn, id string) (domain.User, domain.Conversation, int) {
	_ = c.SetReadDeadline(time.Now().Add(socketAuthTimeout))
	b, err := c.ReadText(socketMaxFrame)
	if err != nil {
		return domain.User{}, domain.Conversation{}, ws.CloseUnauthorized
	}
	var hello struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(b, &hello) != nil || hello.Token == "" {
		return domain.User{}, domain.Conversation{}, ws.CloseUnauthorized
	}
	uid, err := a.sockets.Verifier.Verify(ctx, hello.Token)
	if err != nil {
		return domain.User{}, domain.Conversation{}, ws.CloseUnauthorized
	}
	u, err := a.svc.CurrentUser(ctx, uid)
	if err != nil {
		return domain.User{}, domain.Conversation{}, ws.CloseUnauthorized
	}
	conv, err := a.svc.ConversationMember(ctx, u, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.User{}, domain.Conversation{}, ws.CloseNotFound // 他人の会話は存在も見せない
		}
		return domain.User{}, domain.Conversation{}, ws.CloseGoingAway
	}
	return u, conv, 0
}
