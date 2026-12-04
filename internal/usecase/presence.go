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
	presenceWindow   = 90 * time.Second
	presenceThrottle = 15 * time.Second
	// offlineGuard: 直前に「オンラインです」と言われたばかりなら、遅れて届いた「オフライン」は無視する
	// （ページを更新すると、古いページのオフラインと新しいページのオンラインがほぼ同時に届き、順番が入れ替わることがある）
	offlineGuard = 3 * time.Second
)

type presenceState struct {
	mu      sync.Mutex
	written map[string]time.Time // ユーザー ID → 最後に期限を書いた時刻（このサーバーの中だけ）
	opened  map[string]time.Time // ユーザー ID → 最後に「画面を開いた」と言われた時刻（遅れて届くオフラインを無視するため）
}

// OnPresence は、オンライン・オフラインが変わったときの通知先を登録する（WebSocket で相手にすぐ見せるため）。
func (s *Service) OnPresence(f func(userID string, p domain.Presence)) { s.onPresence = f }

// OnRead は、相手が会話を読んだときの通知先を登録する（既読をすぐ見せるため）。
func (s *Service) OnRead(f func(convID, readerID string, at time.Time)) { s.onRead = f }

// Touch はオンラインの期限を延ばす（ログインした通信のたびに呼ぶ。書き込みは間引く）。
func (s *Service) Touch(ctx context.Context, u domain.User) { s.touch(ctx, u, false) }

// Online は「いま画面を開いた・戻ってきた」。間引かずにすぐオンラインにして相手に知らせる
// （間引きはサーバーごとなので、別のサーバーが直前に書いていても待たない）。
func (s *Service) Online(ctx context.Context, u domain.User) { s.touch(ctx, u, true) }

func (s *Service) touch(ctx context.Context, u domain.User, force bool) {
	now := s.now()
	ps := &s.presence
	ps.mu.Lock()
	if ps.written == nil {
		ps.written, ps.opened = map[string]time.Time{}, map[string]time.Time{}
	}
	if force {
		ps.opened[u.ID] = now
	}
	last, ok := ps.written[u.ID]
	if !force && ok && now.Sub(last) < presenceThrottle {
		ps.mu.Unlock()
		return
	}
	ps.written[u.ID] = now
	if len(ps.written) > 100_000 { // 長く動かしてもメモリが増え続けないように
		ps.written, ps.opened = map[string]time.Time{u.ID: now}, map[string]time.Time{}
	}
	ps.mu.Unlock()
	if err := s.store.TouchPresence(ctx, u.ID, now, now.Add(presenceWindow)); err != nil {
		slog.WarnContext(ctx, "touch presence failed", "err", err.Error())
		return
	}
	// 書いたときは毎回知らせる（受け取る側が「変わったときだけ」画面に出す）。
	// 「前がオフラインだったときだけ」にすると、期限切れで自然にオフラインになった後や、
	// ほかのサーバーでオフラインにされた後に戻ってきたとき、知らせが出ず相手の表示が遅れていた
	if s.onPresence != nil {
		s.onPresence(u.ID, domain.Presence{Online: true, LastSeenAt: &now})
	}
}

// Offline は「画面を閉じた・別のタブに移った」。すぐオフラインにする。
func (s *Service) Offline(ctx context.Context, u domain.User) error {
	now := s.now()
	ps := &s.presence
	ps.mu.Lock()
	if at, ok := ps.opened[u.ID]; ok && now.Sub(at) < offlineGuard {
		ps.mu.Unlock()
		return nil // 新しいページが直前にオンラインと言ってきた（古いページのオフラインが遅れて届いた）
	}
	if ps.written != nil {
		delete(ps.written, u.ID) // 戻ってきたら、次の通信ですぐオンラインに戻す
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
