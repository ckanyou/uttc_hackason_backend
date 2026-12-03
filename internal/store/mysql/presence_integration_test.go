//go:build integration

package mysql_test

import (
	"context"
	"testing"
	"time"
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
