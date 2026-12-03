package usecase

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// オンライン表示。
//
// 「オンライン」= いまアプリの画面を見ている。ログインした通信（ヘッダーの未読の確認は30秒おき）のたびに、
// オンラインの期限を「今から45秒後」に延ばす。画面を閉じる・別のタブに移ると、画面がすぐ知らせてきて期限を今にする。
// 知らせが届かなくても（電波が切れた等）、45秒で自然にオフラインになる。
// DB への書き込みは1人15秒に1回まで（通信のたびに書かない）。
const (
	presenceWindow   = 45 * time.Second
	presenceThrottle = 15 * time.Second
)

type presenceState struct {
	mu      sync.Mutex
	written map[string]time.Time // ユーザー ID → 最後に期限を書いた時刻（このサーバーの中だけ）
	online  map[string]bool      // ユーザー ID → 最後に知らせた状態（変わったときだけ知らせる）
}

// OnPresence は、オンライン・オフラインが変わったときの通知先を登録する（WebSocket で相手にすぐ見せるため）。
func (s *Service) OnPresence(f func(userID string, p domain.Presence)) { s.onPresence = f }

// OnRead は、相手が会話を読んだときの通知先を登録する（既読をすぐ見せるため）。
func (s *Service) OnRead(f func(convID, readerID string, at time.Time)) { s.onRead = f }

// Touch はオンラインの期限を延ばす（ログインした通信のたびに呼ぶ。書き込みは間引く）。
func (s *Service) Touch(ctx context.Context, u domain.User) {
	now := s.now()
	ps := &s.presence
	ps.mu.Lock()
	if ps.written == nil {
		ps.written, ps.online = map[string]time.Time{}, map[string]bool{}
	}
	last, ok := ps.written[u.ID]
	if ok && now.Sub(last) < presenceThrottle {
		ps.mu.Unlock()
		return
	}
	ps.written[u.ID] = now
	wasOnline := ps.online[u.ID]
	ps.online[u.ID] = true
	if len(ps.written) > 100_000 { // 長く動かしてもメモリが増え続けないように
		ps.written, ps.online = map[string]time.Time{}, map[string]bool{}
	}
	ps.mu.Unlock()
	if err := s.store.TouchPresence(ctx, u.ID, now, now.Add(presenceWindow)); err != nil {
		slog.WarnContext(ctx, "touch presence failed", "err", err.Error())
		return
	}
	if !wasOnline && s.onPresence != nil {
		s.onPresence(u.ID, domain.Presence{Online: true, LastSeenAt: &now})
	}
}

// Offline は「画面を閉じた・別のタブに移った」。すぐオフラインにする。
func (s *Service) Offline(ctx context.Context, u domain.User) error {
	now := s.now()
	ps := &s.presence
	ps.mu.Lock()
	if ps.written != nil {
		delete(ps.written, u.ID) // 戻ってきたら、次の通信ですぐオンラインに戻す
		ps.online[u.ID] = false
	}
	ps.mu.Unlock()
	if err := s.store.SetOffline(ctx, u.ID, now); err != nil {
		return err
	}
	if s.onPresence != nil {
		s.onPresence(u.ID, domain.Presence{Online: false, LastSeenAt: &now})
	}
	return nil
}

// PresenceOf は相手のいまの状態。
func (s *Service) PresenceOf(ctx context.Context, userID string) (domain.Presence, error) {
	until, seen, err := s.store.Presence(ctx, userID)
	if err != nil {
		return domain.Presence{}, err
	}
	return domain.PresenceOf(until, seen, s.now()), nil
}
