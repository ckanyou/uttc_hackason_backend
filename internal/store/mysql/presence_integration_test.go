//go:build integration

package mysql_test

import (
	"context"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

func TestPresenceMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := user(t, s)
	if until, seen, err := s.Presence(ctx, u.ID); err != nil || until != nil || seen != nil {
		t.Fatalf("初めは空: %v %v %v", until, seen, err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := s.TouchPresence(ctx, u.ID, now, now.Add(45*time.Second)); err != nil {
		t.Fatal(err)
	}
	until, seen, _ := s.Presence(ctx, u.ID)
	if until == nil || !until.Equal(now.Add(45*time.Second)) || !seen.Equal(now) {
		t.Fatalf("touch: %v %v", until, seen)
	}
	later := now.Add(10 * time.Second)
	if err := s.SetOffline(ctx, u.ID, later); err != nil {
		t.Fatal(err)
	}
	until, seen, _ = s.Presence(ctx, u.ID)
	if !until.Equal(later) || !seen.Equal(later) {
		t.Fatalf("offline: %v %v", until, seen)
	}
}

func TestNegotiationTurnsMySQL(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)
	c, err := s.CreateConversation(ctx, domain.Conversation{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, SellerID: seller.ID, LastMessageAt: now, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	var turns []domain.NegotiationTurn
	for i := range 5 {
		turns = append(turns, domain.NegotiationTurn{ID: domain.NewID(), Role: []string{"user", "ai"}[i%2], Text: string(rune('a' + i)), CreatedAt: now.Add(time.Duration(i) * time.Microsecond)})
	}
	if err := s.AddNegotiationTurns(ctx, c.ID, buyer.ID, turns); err != nil {
		t.Fatal(err)
	}
	got, err := s.NegotiationTurns(ctx, c.ID, buyer.ID, 3)
	if err != nil || len(got) != 3 || got[0].Text != "c" || got[2].Text != "e" || got[1].Role != "ai" {
		t.Fatalf("新しい3件を古い順に: %+v %v", got, err)
	}
	if other, _ := s.NegotiationTurns(ctx, c.ID, seller.ID, 10); len(other) != 0 {
		t.Fatal("相手の履歴は別")
	}
	if err := s.ClearNegotiationTurns(ctx, c.ID, buyer.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.NegotiationTurns(ctx, c.ID, buyer.ID, 10); len(got) != 0 {
		t.Fatal("消えた")
	}
}
