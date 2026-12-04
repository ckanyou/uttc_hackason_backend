package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestPresence(t *testing.T) {
	svc, seller, _ := setup(t)
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	svc.SetClock(c.now)
	var events []bool
	svc.OnPresence(func(_ string, p domain.Presence) { events = append(events, p.Online) })

	if p, _ := svc.PresenceOf(ctx, seller.ID); p.Online {
		t.Fatal("まだ一度も来ていない人はオフライン")
	}
	svc.Touch(ctx, seller)
	c.add(5 * time.Second)
	svc.Touch(ctx, seller) // 15秒以内は書かない・知らせない
	if p, _ := svc.PresenceOf(ctx, seller.ID); !p.Online || len(events) != 1 {
		t.Fatalf("オンライン: %+v %v", p, events)
	}
	c.add(100 * time.Second) // 通信が途切れたまま90秒を過ぎた
	if p, _ := svc.PresenceOf(ctx, seller.ID); p.Online || p.LastSeenAt == nil {
		t.Fatalf("期限切れでオフライン（最後に見えた時刻は残る）: %+v", p)
	}
	svc.Touch(ctx, seller)
	if err := svc.Offline(ctx, seller); err != nil {
		t.Fatal(err)
	}
	if p, _ := svc.PresenceOf(ctx, seller.ID); p.Online {
		t.Fatal("画面を閉じたらすぐオフライン")
	}
	svc.Touch(ctx, seller) // 戻ってきたら、間引かずにすぐオンライン
	if p, _ := svc.PresenceOf(ctx, seller.ID); !p.Online {
		t.Fatal("戻ったらオンライン")
	}
	// ページを更新: 新しいページの「開いた」の直後に、古いページの「オフライン」が遅れて届いても無視する
	svc.Online(ctx, seller)
	if err := svc.Offline(ctx, seller); err != nil {
		t.Fatal(err)
	}
	if p, _ := svc.PresenceOf(ctx, seller.ID); !p.Online {
		t.Fatal("開いた直後の遅れたオフラインは無視")
	}
	c.add(5 * time.Second)
	_ = svc.Offline(ctx, seller)
	if p, _ := svc.PresenceOf(ctx, seller.ID); p.Online {
		t.Fatal("少し経ってからのオフラインは効く")
	}
	// 書くたび・オフラインにするたびに知らせる（受け取る側が変化だけを画面に出す）
	if len(events) < 4 || events[len(events)-1] {
		t.Fatalf("知らせ: %v", events)
	}
}
