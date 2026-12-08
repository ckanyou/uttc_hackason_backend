//go:build integration

// 実際の MySQL に対するテスト。CI では MySQL コンテナを起動して実行する。
// ローカル: docker compose up -d db && TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3306)/uttc?parseTime=true&loc=UTC' go test -tags integration ./internal/store/mysql/
package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	store "github.com/ckanyou/uttc_hackason_backend/internal/store/mysql"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

const catID = "01JD0000000000000000000001" // マイグレーションで投入済み

func open(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	store.ConfigurePool(db)
	t.Cleanup(func() { db.Close() })
	return store.New(db)
}

func user(t *testing.T, s *store.Store) domain.User {
	t.Helper()
	u := domain.User{ID: domain.NewID(), FirebaseUID: domain.NewID(), Nickname: "test", CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
	if err := s.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func item(t *testing.T, s *store.Store, seller domain.User) domain.Item {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	it := domain.Item{ID: domain.NewID(), SellerID: seller.ID, CategoryID: catID, Title: "線形代数の教科書",
		Description: "テスト", Price: 1000, Condition: domain.CondGood, Status: domain.ItemOnSale,
		Images:    []string{"https://img.test/a.webp", "https://img.test/b.webp"},
		Shipping:  domain.Shipping{Payer: domain.PayerSeller, Method: domain.ShipAnonymous, From: "東京都", Days: domain.Ship1to2},
		CreatedAt: now, UpdatedAt: now}
	if err := s.CreateItem(context.Background(), it); err != nil {
		t.Fatal(err)
	}
	return it
}

func TestDuplicateFirebaseUID(t *testing.T) {
	s := open(t)
	u := user(t, s)
	dup := u
	dup.ID = domain.NewID()
	if err := s.CreateUser(context.Background(), dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
}

func TestItemRoundTrip(t *testing.T) {
	s := open(t)
	it := item(t, s, user(t, s))
	got, err := s.GetItem(context.Background(), it.ID)
	if err != nil || got.Title != it.Title || len(got.Images) != 2 || !got.CreatedAt.Equal(it.CreatedAt) {
		t.Fatalf("got %+v %v", got, err)
	}
}

// 50人が同時に同じ商品を買っても、成功は1件だけ（FOR UPDATE と UNIQUE 制約）。
func TestConcurrentPurchase(t *testing.T) {
	s := open(t)
	it := item(t, s, user(t, s))
	buyers := make([]domain.User, 50)
	for i := range buyers {
		buyers[i] = user(t, s)
	}
	var ok, conflict atomic.Int32
	var wg sync.WaitGroup
	for _, b := range buyers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := time.Now().UTC().Truncate(time.Microsecond)
			_, err := s.Purchase(context.Background(), domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: b.ID,
				Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now})
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, domain.ErrConflict):
				conflict.Add(1)
			default:
				t.Errorf("unexpected: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || conflict.Load() != 49 {
		t.Fatalf("ok=%d conflict=%d", ok.Load(), conflict.Load())
	}
}

func TestCancelThenRebuy(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	it := item(t, s, user(t, s))
	now := time.Now().UTC().Truncate(time.Microsecond)
	tx, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: user(t, s).ID, Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxCanceled, domain.ItemOnSale, nil); err != nil {
		t.Fatal(err)
	}
	// 古い状態からの更新は拒否される（楽観的ロック）
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxHandedOver, domain.ItemTrading, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale update must conflict, got %v", err)
	}
	if _, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: user(t, s).ID, Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("rebuy after cancel: %v", err)
	}
}

func TestListItemsCursorAndSearch(t *testing.T) {
	s := open(t)
	seller := user(t, s)
	for i := 0; i < 5; i++ {
		item(t, s, seller)
		time.Sleep(2 * time.Millisecond)
	}
	ctx := context.Background()
	first, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3})
	if err != nil || len(first) != 3 {
		t.Fatalf("%v %d", err, len(first))
	}
	if first[0].Thumbnail != "https://img.test/a.webp" {
		t.Fatalf("thumbnail = %q", first[0].Thumbnail)
	}
	last := first[2]
	next, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3, Cursor: &usecase.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}})
	if err != nil || len(next) == 0 {
		t.Fatalf("%v %d", err, len(next))
	}
	for _, n := range next {
		for _, f := range first {
			if n.ID == f.ID {
				t.Fatal("pages overlap")
			}
		}
	}
	// SQL として解釈されうる文字列でも普通の検索語として扱われる
	if _, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3, Query: "'; DROP TABLE items; --"}); err != nil {
		t.Fatalf("search with quotes: %v", err)
	}
	if got, err := s.ListItems(ctx, usecase.ItemFilter{Limit: 3, Query: "線形代数"}); err != nil || len(got) == 0 {
		t.Fatalf("ngram search: %v %d", err, len(got))
	}
}

func TestConversationsAndMessages(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)

	c, err := s.CreateConversation(ctx, domain.Conversation{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, SellerID: seller.ID, LastMessageAt: now, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	// 同じ組み合わせは既存のものが返る（UNIQUE(item_id, buyer_id)）
	again, err := s.CreateConversation(ctx, domain.Conversation{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, SellerID: seller.ID, LastMessageAt: now, CreatedAt: now})
	if err != nil || again.ID != c.ID {
		t.Fatalf("again=%v err=%v", again.ID, err)
	}

	// 同じミリ秒に複数送っても順番が崩れない（created_at, id の順）
	var ids []string
	for i := range 5 {
		m := domain.Message{ID: domain.NewID(), ConversationID: c.ID, SenderID: buyer.ID, Body: "m" + string(rune('0'+i)), CreatedAt: now.Add(time.Duration(i) * time.Microsecond)}
		if err := s.AddMessage(ctx, m, domain.RoleBuyer); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	latest, err := s.ListMessages(ctx, c.ID, "", 3)
	if err != nil || len(latest) != 3 || latest[0].Body != "m2" || latest[2].Body != "m4" {
		t.Fatalf("最新3件を古い順に: %+v %v", latest, err)
	}
	after, err := s.ListMessages(ctx, c.ID, ids[1], 10)
	if err != nil || len(after) != 3 || after[0].ID != ids[2] {
		t.Fatalf("after: %+v %v", after, err)
	}
	if none, _ := s.ListMessages(ctx, c.ID, ids[4], 10); len(none) != 0 {
		t.Fatal("最後より後は0件")
	}

	got, err := s.GetConversation(ctx, c.ID)
	if err != nil || got.LastMessage != "m4" || got.LastSenderID != buyer.ID || got.BuyerReadAt == nil || got.SellerReadAt != nil {
		t.Fatalf("last message / read: %+v %v", got, err)
	}
	if !got.UnreadFor(seller.ID) || got.UnreadFor(buyer.ID) {
		t.Fatal("出品者には未読、送った本人には既読")
	}

	for _, u := range []domain.User{buyer, seller} {
		list, err := s.ListConversations(ctx, u.ID, 10)
		if err != nil || len(list) != 1 || list[0].ItemTitle != it.Title || list[0].ItemThumbnail != it.Images[0] {
			t.Fatalf("list for %s: %+v %v", u.ID, list, err)
		}
	}
	if err := s.MarkRead(ctx, c.ID, domain.RoleSeller, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListConversations(ctx, seller.ID, 10)
	if list[0].Unread || list[0].OtherID != buyer.ID || list[0].Role != domain.RoleSeller {
		t.Fatalf("after read: %+v", list[0])
	}
}

func TestReviewsAndTransactionList(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)
	tx, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, Status: domain.TxPaid,
		PaymentMethod: domain.PayBank, DeliveryPlace: "柏キャンパス 図書館前", CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxHandedOver, domain.ItemTrading, nil); err != nil {
		t.Fatal(err)
	}
	r := &domain.Review{ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: buyer.ID, RevieweeID: seller.ID, Rating: 3, Comment: "良い", CreatedAt: now}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxHandedOver, domain.TxBuyerReviewed, domain.ItemTrading, r); err != nil {
		t.Fatal(err)
	}
	// 同じ人の2回目の評価は、状態が合っていても UNIQUE で弾かれ、状態も戻る（同じトランザクション）
	dup := &domain.Review{ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: buyer.ID, RevieweeID: seller.ID, Rating: 1, CreatedAt: now}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxBuyerReviewed, domain.TxCompleted, domain.ItemSold, dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("dup review: %v", err)
	}
	if got, _ := s.GetTransaction(ctx, tx.ID); got.Status != domain.TxBuyerReviewed {
		t.Fatalf("評価の保存に失敗したら状態も進まない: %s", got.Status)
	}
	// 評価（rating）の範囲の CHECK は 000004 で外した（新しい取引コメントは rating = 0。アプリはもう rating を受け付けない）
	rs, err := s.ListReviews(ctx, tx.ID)
	if err != nil || len(rs) != 1 || rs[0].Comment != "良い" {
		t.Fatalf("reviews: %+v %v", rs, err)
	}
	buying, err := s.ListTransactions(ctx, buyer.ID, domain.RoleBuyer, 10)
	if err != nil || len(buying) != 1 || buying[0].OtherID != seller.ID || buying[0].ItemThumbnail != it.Images[0] || buying[0].Status != domain.TxBuyerReviewed {
		t.Fatalf("buying: %+v %v", buying, err)
	}
	selling, _ := s.ListTransactions(ctx, seller.ID, domain.RoleSeller, 10)
	if len(selling) != 1 || selling[0].OtherID != buyer.ID {
		t.Fatalf("selling: %+v", selling)
	}
}

func TestJapaneseSearch(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller := user(t, s)
	tag := domain.NewID()[20:] // 他のテストの商品と混ざらないよう、説明に固有の語を入れる
	now := time.Now().UTC().Truncate(time.Microsecond)
	n := 0
	mk := func(title string, status domain.ItemStatus) string {
		n++ // 作った順に新しくする（同じ時刻だと並び順が ID の乱数部分で決まり、テストが不安定になる）
		at := now.Add(time.Duration(n) * time.Millisecond)
		it := domain.Item{ID: domain.NewID(), SellerID: seller.ID, CategoryID: catID, Title: title, Description: "検索テスト" + tag,
			Price: 1000, Condition: domain.CondGood, Status: status, Images: []string{"https://img.test/a.webp"}, CreatedAt: at, UpdatedAt: at}
		if err := s.CreateItem(ctx, it); err != nil {
			t.Fatal(err)
		}
		return it.Title
	}
	mk("線形代数の教科書", domain.ItemOnSale)
	mk("代数学入門", domain.ItemOnSale)
	mk("本棚 3段", domain.ItemOnSale)
	mk("Python Book", domain.ItemSold)

	search := func(q string, onSale bool) []string {
		t.Helper()
		got, err := s.ListItems(ctx, usecase.ItemFilter{Query: q + " " + "検索テスト" + tag, OnSale: onSale, Limit: 30})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var titles []string
		for _, it := range got {
			titles = append(titles, it.Title)
		}
		return titles
	}
	cases := []struct {
		q      string
		onSale bool
		want   []string
	}{
		{"線形代数", false, []string{"線形代数の教科書"}},         // 「代数学」は出ない（語の並びで一致）
		{"代数", false, []string{"代数学入門", "線形代数の教科書"}},  // 新しい順
		{"本", false, []string{"本棚 3段"}},               // 1文字の語は商品名の LIKE
		{"book", false, []string{"Python Book"}},      // 大文字小文字を区別しない
		{"book", true, nil},                           // 売り切れは「販売中のみ」で除く
		{`"代数`, false, []string{"代数学入門", "線形代数の教科書"}}, // 検索式を壊す記号は除く
		{"100%", false, nil},                          // LIKE の % は文字として扱う
	}
	for _, c := range cases {
		got := search(c.q, c.onSale)
		if len(got) != len(c.want) {
			t.Errorf("%q: got %v want %v", c.q, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: got %v want %v", c.q, got, c.want)
				break
			}
		}
	}
}

func TestUpdateAndHideItem(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, other := user(t, s), user(t, s)
	it := item(t, s, seller)
	it.Title, it.Price, it.Images = "改訂版", 900, []string{"https://img.test/c.webp"}
	it.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
	if err := s.UpdateItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetItem(ctx, it.ID)
	if got.Title != "改訂版" || got.Price != 900 || len(got.Images) != 1 || got.Images[0] != "https://img.test/c.webp" {
		t.Fatalf("画像は入れ替える: %+v", got)
	}
	wrong := it
	wrong.SellerID = other.ID
	if err := s.UpdateItem(ctx, wrong); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("本人以外: %v", err)
	}
	if err := s.HideItem(ctx, it.ID, other.ID, time.Now()); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("本人以外の取り下げ: %v", err)
	}
	if err := s.HideItem(ctx, it.ID, seller.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateItem(ctx, it); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("取り下げ後は直せない: %v", err)
	}
	mine, err := s.ListItems(ctx, usecase.ItemFilter{SellerID: seller.ID, Limit: 10})
	if err != nil || len(mine) != 0 {
		t.Fatalf("取り下げた商品は自分の一覧にも出ない: %+v %v", mine, err)
	}
}

func TestPerfEvents(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	name := "ai_qa_hit" // 他のテストと混ざらない名前
	es := []domain.PerfEvent{{Name: name, Ms: 10, Path: "/", CreatedAt: now.Add(-8 * 24 * time.Hour)}}
	for i := range 3 {
		es = append(es, domain.PerfEvent{Name: name, Ms: 100 + i, Path: "/items/$id", CreatedAt: now.Add(time.Duration(i) * time.Millisecond)})
	}
	if err := s.InsertPerfEvents(ctx, es); err != nil {
		t.Fatal(err)
	}
	got, err := s.PerfValues(ctx, name, now.Add(-7*24*time.Hour), 2)
	if err != nil || len(got) != 2 || got[0] != 102 || got[1] != 101 {
		t.Fatalf("期間内を新しい順に limit 件: %v %v", got, err)
	}
}

func TestCountBadges(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)
	c, _ := s.CreateConversation(ctx, domain.Conversation{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, SellerID: seller.ID, LastMessageAt: now, CreatedAt: now})
	if err := s.AddMessage(ctx, domain.Message{ID: domain.NewID(), ConversationID: c.ID, SenderID: buyer.ID, Body: "x", CreatedAt: now}, domain.RoleBuyer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	sb, err := s.CountBadges(ctx, seller.ID)
	if err != nil || sb != (domain.Badges{UnreadMessages: 1, MyTurn: 1}) {
		t.Fatalf("seller: %+v %v", sb, err)
	}
	if bb, _ := s.CountBadges(ctx, buyer.ID); bb != (domain.Badges{}) {
		t.Fatalf("buyer: %+v", bb)
	}
}

func TestLikesCommentsNotifications(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, fan := user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)

	// 同時に押しても like_count は行数と一致する
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := s.SetLike(ctx, fan.ID, it.ID, true, now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	n, changed, err := s.SetLike(ctx, fan.ID, it.ID, true, now)
	if err != nil || n != 1 || changed {
		t.Fatalf("like again: n=%d changed=%v %v", n, changed, err)
	}
	if ok, _ := s.IsLiked(ctx, fan.ID, it.ID); !ok {
		t.Fatal("IsLiked")
	}
	liked, err := s.LikedItems(ctx, fan.ID, 10)
	if err != nil || len(liked) != 1 || liked[0].Thumbnail != "https://img.test/a.webp" || liked[0].LikeCount != 1 {
		t.Fatalf("liked items: %+v %v", liked, err)
	}
	if n, changed, _ := s.SetLike(ctx, fan.ID, it.ID, false, now); n != 0 || !changed {
		t.Fatalf("unlike: %d %v", n, changed)
	}
	if n, changed, _ := s.SetLike(ctx, fan.ID, it.ID, false, now); n != 0 || changed {
		t.Fatalf("unlike twice must not go negative: %d %v", n, changed)
	}

	for i, body := range []string{"一つ目", "二つ目", "三つ目"} {
		c := domain.Comment{ID: domain.NewID(), ItemID: it.ID, UserID: fan.ID, Body: body, CreatedAt: now.Add(time.Duration(i) * time.Second)}
		if err := s.AddComment(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	cs, err := s.ListComments(ctx, it.ID, 2)
	if err != nil || len(cs) != 2 || cs[0].Body != "二つ目" || cs[1].Body != "三つ目" || cs[0].Nickname != "test" {
		t.Fatalf("latest 2, oldest first: %+v %v", cs, err)
	}
	if err := s.DeleteComment(ctx, cs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetComment(ctx, cs[0].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if err := s.DeleteComment(ctx, cs[0].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}

	for i, typ := range []domain.NotificationType{domain.NotifyLike, domain.NotifyComment} {
		n := domain.Notification{ID: domain.NewID(), UserID: seller.ID, Type: typ, ItemID: it.ID, ItemTitle: it.Title,
			ActorID: fan.ID, ActorNickname: "ファン", CreatedAt: now.Add(time.Duration(i) * time.Second)}
		if err := s.AddNotification(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := s.ListNotifications(ctx, seller.ID, 10)
	if err != nil || len(ns) != 2 || ns[0].Type != domain.NotifyComment || ns[0].ActorNickname != "ファン" || ns[0].ItemTitle != it.Title || ns[0].Read {
		t.Fatalf("notifications: %+v %v", ns, err)
	}
	if b, _ := s.CountBadges(ctx, seller.ID); b.Notifications != 2 {
		t.Fatalf("badge: %+v", b)
	}
	if err := s.MarkNotificationsRead(ctx, seller.ID, now); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.CountBadges(ctx, seller.ID); b.Notifications != 0 {
		t.Fatalf("badge after read: %+v", b)
	}
	if ns, _ := s.ListNotifications(ctx, seller.ID, 10); !ns[0].Read {
		t.Fatal("must be read")
	}
}

func TestProfileStatsAndReceivedReviews(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)
	tx, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, Status: domain.TxPaid, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxHandedOver, domain.ItemTrading, nil); err != nil {
		t.Fatal(err)
	}
	r1 := &domain.Review{ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: buyer.ID, RevieweeID: seller.ID, Rating: 3, Comment: "良い", CreatedAt: now}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxHandedOver, domain.TxBuyerReviewed, domain.ItemTrading, r1); err != nil {
		t.Fatal(err)
	}
	r2 := &domain.Review{ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: seller.ID, RevieweeID: buyer.ID, Rating: 2, CreatedAt: now}
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxBuyerReviewed, domain.TxCompleted, domain.ItemSold, r2); err != nil {
		t.Fatal(err)
	}
	comments, sold, onSale, err := s.UserStats(ctx, seller.ID)
	if err != nil || comments != 1 || sold != 1 || onSale != 1 {
		t.Fatalf("stats: comments=%d sold=%d onSale=%d %v", comments, sold, onSale, err)
	}
	rs, err := s.ReceivedReviews(ctx, seller.ID, 10)
	if err != nil || len(rs) != 1 || rs[0].As != domain.RoleSeller || rs[0].ItemTitle != it.Title || rs[0].ReviewerNickname != "test" {
		t.Fatalf("received: %+v %v", rs, err)
	}
	// 本文の無い古い評価（★だけ）は、プロフィールのコメントに出さない
	if rs, _ := s.ReceivedReviews(ctx, buyer.ID, 10); len(rs) != 0 {
		t.Fatalf("buyer received: %+v", rs)
	}
	if err := s.UpdateProfile(ctx, seller.ID, domain.ProfileInput{Nickname: "新しい", Bio: "自己紹介", AvatarURL: "https://img.test/a.webp"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByID(ctx, seller.ID); u.Nickname != "新しい" || u.Bio != "自己紹介" || u.AvatarURL != "https://img.test/a.webp" {
		t.Fatalf("updated: %+v", u)
	}
}

func TestThumbnailRow(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller := user(t, s)
	now := time.Now().UTC().Truncate(time.Microsecond)
	it := domain.Item{ID: domain.NewID(), SellerID: seller.ID, CategoryID: catID, Title: "小さい画像のテスト",
		Description: "x", Price: 1000, Condition: domain.CondGood, Status: domain.ItemOnSale,
		Images: []string{"https://img.test/a.webp", "https://img.test/b.webp"}, Thumbnail: "https://img.test/t.webp",
		CreatedAt: now, UpdatedAt: now}
	if err := s.CreateItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetItem(ctx, it.ID)
	if err != nil || len(got.Images) != 2 || got.Thumbnail != "https://img.test/t.webp" {
		t.Fatalf("get: %+v %v", got, err)
	}
	list, _ := s.ListItems(ctx, usecase.ItemFilter{SellerID: seller.ID, Limit: 10})
	if len(list) != 1 || list[0].Thumbnail != "https://img.test/t.webp" {
		t.Fatalf("list: %+v", list)
	}
	// 小さい画像を外して更新すると、一覧は1枚目に戻る
	it.Thumbnail, it.UpdatedAt = "", now.Add(time.Second)
	if err := s.UpdateItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListItems(ctx, usecase.ItemFilter{SellerID: seller.ID, Limit: 10}); list[0].Thumbnail != "https://img.test/a.webp" {
		t.Fatalf("fallback: %+v", list)
	}
}

func TestPurchaseDetailsRoundTrip(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	if got, err := s.GetItem(ctx, it.ID); err != nil || got.Shipping != it.Shipping {
		t.Fatalf("shipping round trip: %+v %v", got.Shipping, err)
	}
	if _, err := s.LastShippingAddress(ctx, buyer.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no address yet: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	addr := domain.ShippingAddress{Name: "山田 太郎", PostalCode: "1000001", Prefecture: "東京都", Address: "千代田区千代田1-1"}
	tx, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, Status: domain.TxPaid,
		PaymentMethod: domain.PayCard, Address: &addr, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTransaction(ctx, tx.ID)
	if err != nil || got.PaymentMethod != domain.PayCard || got.ShippingMethod != domain.ShipAnonymous || got.Address == nil || *got.Address != addr {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	if a, err := s.LastShippingAddress(ctx, buyer.ID); err != nil || a != addr {
		t.Fatalf("last address: %+v %v", a, err)
	}
	// 取引が終わったら「さがす」の一覧（HideSold）から消える
	if err := s.UpdateTransactionStatus(ctx, tx.ID, domain.TxPaid, domain.TxCompleted, domain.ItemSold, nil); err != nil {
		t.Fatal(err)
	}
	all, _ := s.ListItems(ctx, usecase.ItemFilter{SellerID: seller.ID, Limit: 10})
	hidden, _ := s.ListItems(ctx, usecase.ItemFilter{SellerID: seller.ID, HideSold: true, Limit: 10})
	if len(all) != 1 || len(hidden) != 0 {
		t.Fatalf("HideSold: all=%d hidden=%d", len(all), len(hidden))
	}
}

func TestAddReviewCommentOnly(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, buyer := user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)
	tx, err := s.Purchase(ctx, domain.Transaction{ID: domain.NewID(), ItemID: it.ID, BuyerID: buyer.ID, Status: domain.TxPaid,
		PaymentMethod: domain.PayCash, DeliveryPlace: "駒場", CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	r := domain.Review{ID: domain.NewID(), TransactionID: tx.ID, ReviewerID: buyer.ID, RevieweeID: seller.ID, Comment: "丁寧でした", CreatedAt: now}
	if err := s.AddReview(ctx, r); err != nil { // rating は 0（000004 で CHECK を外した）
		t.Fatal(err)
	}
	r.ID = domain.NewID()
	if err := s.AddReview(ctx, r); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second comment: %v", err)
	}
	rs, err := s.ReceivedReviews(ctx, seller.ID, 10)
	if err != nil || len(rs) != 1 || rs[0].Comment != "丁寧でした" || rs[0].As != domain.RoleSeller {
		t.Fatalf("received: %+v %v", rs, err)
	}
	if c, _, _, _ := s.UserStats(ctx, seller.ID); c != 1 {
		t.Fatalf("comments: %d", c)
	}
}

func TestListItemsExcludeSeller(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	me, other := user(t, s), user(t, s)
	mine, theirs := item(t, s, me), item(t, s, other)
	list, err := s.ListItems(ctx, usecase.ItemFilter{ExcludeSellerID: me.ID, Limit: 60})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, it := range list {
		seen[it.ID] = true
	}
	if seen[mine.ID] || !seen[theirs.ID] {
		t.Fatalf("exclude: mine=%v theirs=%v", seen[mine.ID], seen[theirs.ID])
	}
}

func TestReportsAndBlocks(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, a, b := user(t, s), user(t, s), user(t, s)
	it := item(t, s, seller)
	now := time.Now().UTC().Truncate(time.Microsecond)
	rep := func(by domain.User) (int, error) {
		return s.AddReport(ctx, domain.Report{ID: domain.NewID(), ReporterID: by.ID, TargetType: domain.ReportItem,
			TargetID: it.ID, Reason: domain.ReasonFraud, CreatedAt: now})
	}
	if n, err := rep(a); err != nil || n != 1 {
		t.Fatalf("first report: %d %v", n, err)
	}
	if _, err := rep(a); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same reporter twice: %v", err)
	}
	if n, err := rep(b); err != nil || n != 2 {
		t.Fatalf("second reporter: %d %v", n, err)
	}

	for range 2 { // 2回目は何もしない
		if err := s.SetBlock(ctx, a.ID, seller.ID, true, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]string{{a.ID, seller.ID}, {seller.ID, a.ID}} {
		if ok, err := s.BlockedBetween(ctx, pair[0], pair[1]); err != nil || !ok {
			t.Fatalf("blocked between %v: %v %v", pair, ok, err)
		}
	}
	if ok, _ := s.IsBlocking(ctx, seller.ID, a.ID); ok {
		t.Fatal("direction")
	}
	if bs, err := s.ListBlocks(ctx, a.ID, 10); err != nil || len(bs) != 1 || bs[0].ID != seller.ID {
		t.Fatalf("list blocks: %+v %v", bs, err)
	}
	list, err := s.ListItems(ctx, usecase.ItemFilter{ExcludeBlockedBy: a.ID, Limit: 60})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.ID == it.ID {
			t.Fatal("blocked seller's item must be excluded")
		}
	}
	if err := s.SetBlock(ctx, a.ID, seller.ID, false, now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.BlockedBetween(ctx, a.ID, seller.ID); ok {
		t.Fatal("unblock")
	}
}

func TestFollowsAndBatchNotifications(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a, b, c := user(t, s), user(t, s), user(t, s)
	now := time.Now().UTC().Truncate(time.Microsecond)
	for range 2 {
		if err := s.SetFollow(ctx, b.ID, a.ID, true, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetFollow(ctx, c.ID, a.ID, true, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	item(t, s, a)
	if ids, err := s.Followers(ctx, a.ID, 10); err != nil || len(ids) != 2 || ids[0] != c.ID {
		t.Fatalf("followers (newest first): %v %v", ids, err)
	}
	if fs, err := s.ListFollowing(ctx, b.ID, 10); err != nil || len(fs) != 1 || fs[0].ID != a.ID || fs[0].OnSale != 1 {
		t.Fatalf("following: %+v %v", fs, err)
	}
	if fr, fg, err := s.FollowCounts(ctx, a.ID); err != nil || fr != 2 || fg != 0 {
		t.Fatalf("counts: %d %d %v", fr, fg, err)
	}
	ns := []domain.Notification{
		{ID: domain.NewID(), UserID: b.ID, Type: domain.NotifyNewItem, ItemID: domain.NewID(), ItemTitle: "本", Price: 1200, CreatedAt: now},
		{ID: domain.NewID(), UserID: c.ID, Type: domain.NotifyNewItem, ItemID: domain.NewID(), ItemTitle: "本", Price: 1200, CreatedAt: now},
	}
	if err := s.AddNotifications(ctx, ns); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListNotifications(ctx, c.ID, 10)
	if err != nil || len(got) != 1 || got[0].Price != 1200 || got[0].Type != domain.NotifyNewItem {
		t.Fatalf("batch notification: %+v %v", got, err)
	}
	if err := s.SetFollow(ctx, b.ID, a.ID, false, now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.IsFollowing(ctx, b.ID, a.ID); ok {
		t.Fatal("unfollow")
	}
}

func TestChangePrice(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seller, other := user(t, s), user(t, s)
	it := item(t, s, seller)
	if err := s.ChangePrice(ctx, it.ID, seller.ID, it.Price, it.Price+500, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetItem(ctx, it.ID)
	if got.Price != it.Price+500 {
		t.Fatalf("値上げ: %d", got.Price)
	}
	if err := s.ChangePrice(ctx, it.ID, seller.ID, it.Price, 300, time.Now().UTC()); !errors.Is(err, domain.ErrPriceChanged) {
		t.Fatalf("見ていた価格と違えば変えない: %v", err)
	}
	if err := s.ChangePrice(ctx, it.ID, other.ID, it.Price+500, 300, time.Now().UTC()); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("本人以外: %v", err)
	}
}

func TestTranslations(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	h1, h2 := domain.NewID()+"012345", domain.NewID()+"abcdef" // 32文字
	if err := s.SaveTranslations(ctx, "en", map[string]string{h1: "Linear algebra", h2: "Earphones"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTranslations(ctx, "en", map[string]string{h1: "Linear Algebra"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Translations(ctx, "en", []string{h1, h2, "missing0000000000000000000000000"})
	if err != nil || len(got) != 2 || got[h1] != "Linear Algebra" || got[h2] != "Earphones" {
		t.Fatalf("%v %v", got, err)
	}
	if got, _ := s.Translations(ctx, "fr", []string{h1}); len(got) != 0 {
		t.Fatalf("言語ごとに分ける: %v", got)
	}
}
