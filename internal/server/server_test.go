package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

const origin = "https://uttc.example"

var catID = domain.NewID()

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "教科書"}})
	svc := usecase.NewService(st, func(s string) bool { return strings.HasPrefix(s, "https://img.test/") })
	h := server.Handler(ctx, server.Options{
		Service: svc, Verifier: auth.DevVerifier{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AllowedOrigins: []string{origin, "https://front-*.vercel.app"},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// result は応答のうちテストで見る部分。*http.Response を返さないので本文の閉じ忘れが起きない。
type result struct {
	StatusCode int
	Header     http.Header
}

func do(t *testing.T, srv *httptest.Server, method, path, token string, body any, hdr map[string]string) (result, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return result{StatusCode: resp.StatusCode, Header: resp.Header}, b
}

func register(t *testing.T, srv *httptest.Server, tok string) {
	t.Helper()
	if resp, b := do(t, srv, "POST", "/api/v1/users/me", tok, map[string]string{"nickname": "taro"}, nil); resp.StatusCode != 200 {
		t.Fatalf("register: %d %s", resp.StatusCode, b)
	}
}

func createItem(t *testing.T, srv *httptest.Server, tok string) string {
	t.Helper()
	resp, b := do(t, srv, "POST", "/api/v1/items", tok, map[string]any{
		"categoryId": catID, "title": "微積分の教科書", "price": 1000, "condition": "good",
		"images": []string{"https://img.test/a.webp"},
	}, nil)
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %s", resp.StatusCode, b)
	}
	var it domain.Item
	_ = json.Unmarshal(b, &it)
	return it.ID
}

func TestHappyPath(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	id := createItem(t, srv, "dev:seller")

	resp, b := do(t, srv, "GET", "/api/v1/items", "", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), id) {
		t.Fatalf("list: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", pinBody, nil); resp.StatusCode != 201 {
		t.Fatalf("purchase: %d %s", resp.StatusCode, b)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", pinBody, nil); resp.StatusCode != 409 {
		t.Fatalf("second purchase must be 409, got %d", resp.StatusCode)
	}
}

// 配列は空でも null ではなく [] で返す（フロントが配列として扱えるように）。
func TestEmptyArraysAreNotNull(t *testing.T) {
	srv := newServer(t)
	resp, b := do(t, srv, "GET", "/api/v1/items", "", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"items":[]`) {
		t.Fatalf("empty list must be [], got %s", b)
	}
	register(t, srv, "dev:seller")
	id := createItem(t, srv, "dev:seller")
	_, b = do(t, srv, "GET", "/api/v1/items/"+id, "", nil, nil)
	if strings.Contains(string(b), "null") {
		t.Fatalf("detail must not contain null: %s", b)
	}
}

func TestAuthAndAuthorization(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	id := createItem(t, srv, "dev:seller")

	cases := []struct {
		name, method, path, token string
		want                      int
	}{
		{"no token", "POST", "/api/v1/items/" + id + "/purchase", "", 401},
		{"bad token", "POST", "/api/v1/items/" + id + "/purchase", "forged", 401},
		{"not registered", "POST", "/api/v1/items/" + id + "/purchase", "dev:newbie", 403},
		{"own item", "POST", "/api/v1/items/" + id + "/purchase", "dev:seller", 403},
		{"me without token", "GET", "/api/v1/users/me", "", 401},
		{"unknown item", "GET", "/api/v1/items/" + domain.NewID(), "", 404},
		{"malformed id", "GET", "/api/v1/items/' OR 1=1 --", "", 404},
		{"unknown action", "POST", "/api/v1/transactions/" + domain.NewID() + "/steal", "dev:seller", 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var body any
			if strings.HasSuffix(c.path, "/purchase") {
				body = pinBody
			}
			resp, b := do(t, srv, c.method, strings.ReplaceAll(c.path, " ", "%20"), c.token, body, nil)
			if resp.StatusCode != c.want {
				t.Fatalf("got %d want %d: %s", resp.StatusCode, c.want, b)
			}
		})
	}
}

func TestStrictJSON(t *testing.T) {
	srv := newServer(t)
	req, _ := http.NewRequestWithContext(context.Background(), "POST", srv.URL+"/api/v1/users/me", strings.NewReader(`{"nickname":"a"}`))
	req.Header.Set("Authorization", "Bearer dev:x")
	req.Header.Set("Content-Type", "text/plain") // フォーム送信を装った CSRF 的なリクエスト
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Fatalf("non-JSON content type must be rejected, got %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/users/me", "dev:x", map[string]any{"nickname": "a", "isAdmin": true}, nil); resp.StatusCode != 400 {
		t.Fatalf("unknown fields must be rejected, got %d", resp.StatusCode)
	}
	huge := map[string]string{"nickname": strings.Repeat("a", 2<<20)}
	if resp, _ := do(t, srv, "POST", "/api/v1/users/me", "dev:x", huge, nil); resp.StatusCode != 413 {
		t.Fatalf("huge body must be rejected, got %d", resp.StatusCode)
	}
}

func TestSecurityHeadersAndCORS(t *testing.T) {
	srv := newServer(t)
	resp, _ := do(t, srv, "GET", "/api/v1/categories", "", nil, map[string]string{"Origin": origin})
	for k, v := range map[string]string{
		"X-Content-Type-Options":      "nosniff",
		"X-Frame-Options":             "DENY",
		"Access-Control-Allow-Origin": origin,
	} {
		if got := resp.Header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if resp.Header.Get("Server-Timing") == "" {
		t.Error("Server-Timing missing")
	}

	pre := map[string]string{"Origin": "https://front-abc-123.vercel.app", "Access-Control-Request-Method": "POST"}
	resp, _ = do(t, srv, "OPTIONS", "/api/v1/items", "", nil, pre)
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Max-Age") != "7200" {
		t.Fatalf("preview origin preflight: %d", resp.StatusCode)
	}
	for _, evil := range []string{"https://evil.example", "https://front-a.b.vercel.app", "https://front-.vercel.app.evil.com"} {
		resp, _ = do(t, srv, "OPTIONS", "/api/v1/items", "", nil, map[string]string{"Origin": evil, "Access-Control-Request-Method": "POST"})
		if resp.StatusCode != 403 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s must be rejected (got %d)", evil, resp.StatusCode)
		}
	}
}

func TestETagAndGzip(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	for i := 0; i < 8; i++ { // 書き込み制限（瞬間10回）以内
		createItem(t, srv, "dev:seller")
	}
	resp, _ := do(t, srv, "GET", "/api/v1/items", "", nil, map[string]string{"Accept-Encoding": "gzip"})
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Error("large list should be gzipped")
	}
	etag := resp.Header.Get("ETag")
	resp, b := do(t, srv, "GET", "/api/v1/items", "", nil, map[string]string{"If-None-Match": etag})
	if resp.StatusCode != 304 || len(b) != 0 {
		t.Fatalf("want 304 with empty body, got %d (%d bytes)", resp.StatusCode, len(b))
	}
}

func TestRateLimit(t *testing.T) {
	srv := newServer(t)
	got429 := false
	for i := 0; i < 100; i++ {
		if resp, _ := do(t, srv, "GET", "/health", "", nil, nil); resp.StatusCode == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("rate limit never triggered")
	}
}

// サーバーを止めたあと goroutine が残らないこと（何度リクエストしても溜まらない）。
func TestNoGoroutineLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	func() {
		srv := newServer(t)
		for i := 0; i < 30; i++ {
			do(t, srv, "GET", "/api/v1/categories", "", nil, nil)
		}
		srv.Close()
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("goroutines: before %d, after %d", before, runtime.NumGoroutine())
}

// Cloud Run は末尾が z のパスを予約していて、アプリに届かず 404 になる。
// そうしたパスを API に作らないことを確かめる（/healthz で一度本番の確認が失敗した）。
func TestNoRoutesEndingInZ(t *testing.T) {
	srv := newServer(t)
	if resp, _ := do(t, srv, "GET", "/health", "", nil, nil); resp.StatusCode != 200 {
		t.Fatalf("/health = %d", resp.StatusCode)
	}
	src, err := os.ReadFile("../httpapi/api.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`"(?:GET|POST|PUT|PATCH|DELETE) (/[^"]*)"`)
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		if strings.HasSuffix(m[1], "z") {
			t.Errorf("route %q ends in z (reserved on Cloud Run)", m[1])
		}
	}
}

func TestLikesCommentsNotificationsHTTP(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:fan")
	id := createItem(t, srv, "dev:seller")

	if resp, _ := do(t, srv, "PUT", "/api/v1/items/"+id+"/like", "", nil, nil); resp.StatusCode != 401 {
		t.Fatalf("like without login: %d", resp.StatusCode)
	}
	resp, b := do(t, srv, "PUT", "/api/v1/items/"+id+"/like", "dev:fan", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"liked":true`) || !strings.Contains(string(b), `"likeCount":1`) {
		t.Fatalf("like: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/items/"+id+"/like", "dev:fan", nil, nil); !strings.Contains(string(b), `"liked":true`) {
		t.Fatalf("like state: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/likes", "dev:fan", nil, nil); !strings.Contains(string(b), id) {
		t.Fatalf("my likes: %s", b)
	}

	if resp, _ := do(t, srv, "POST", "/api/v1/items/"+id+"/comments", "dev:fan", map[string]string{"body": ""}, nil); resp.StatusCode != 400 {
		t.Fatalf("empty comment: %d", resp.StatusCode)
	}
	resp, b = do(t, srv, "POST", "/api/v1/items/"+id+"/comments", "dev:fan", map[string]string{"body": "<script>x</script>"}, nil)
	if resp.StatusCode != 201 {
		t.Fatalf("comment: %d %s", resp.StatusCode, b)
	}
	var c struct{ ID string }
	_ = json.Unmarshal(b, &c)
	// 誰でも読める。本文は JSON の文字列としてそのまま（HTML にしない）
	if _, b := do(t, srv, "GET", "/api/v1/items/"+id+"/comments", "", nil, nil); !strings.Contains(string(b), `"nickname":"taro"`) {
		t.Fatalf("comments: %s", b)
	}

	register(t, srv, "dev:stranger")
	if resp, _ := do(t, srv, "DELETE", "/api/v1/comments/"+c.ID, "dev:stranger", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("stranger delete: %d", resp.StatusCode)
	}

	resp, b = do(t, srv, "GET", "/api/v1/users/me/badges", "dev:seller", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"notifications":2`) {
		t.Fatalf("badges: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/notifications", "dev:seller", nil, nil); !strings.Contains(string(b), `"type":"comment"`) || !strings.Contains(string(b), `"type":"like"`) {
		t.Fatalf("notifications: %s", b)
	}
	if resp, _ := do(t, srv, "POST", "/api/v1/notifications/read", "dev:seller", nil, nil); resp.StatusCode != 204 {
		t.Fatalf("read: %d", resp.StatusCode)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/badges", "dev:seller", nil, nil); !strings.Contains(string(b), `"notifications":0`) {
		t.Fatalf("badges after read: %s", b)
	}
	if resp, _ := do(t, srv, "DELETE", "/api/v1/comments/"+c.ID, "dev:fan", nil, nil); resp.StatusCode != 204 {
		t.Fatalf("author delete: %d", resp.StatusCode)
	}
	resp, b = do(t, srv, "DELETE", "/api/v1/items/"+id+"/like", "dev:fan", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"likeCount":0`) {
		t.Fatalf("unlike: %d %s", resp.StatusCode, b)
	}
}

func TestProfileHTTP(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:alice")
	resp, b := do(t, srv, "PATCH", "/api/v1/users/me", "dev:alice", map[string]string{"nickname": "アリス", "bio": "よろしく"}, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"nickname":"アリス"`) {
		t.Fatalf("update: %d %s", resp.StatusCode, b)
	}
	var me struct{ ID string }
	_ = json.Unmarshal(b, &me)
	if resp, _ := do(t, srv, "PATCH", "/api/v1/users/me", "", map[string]string{"nickname": "x"}, nil); resp.StatusCode != 401 {
		t.Fatalf("no login: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "PATCH", "/api/v1/users/me", "dev:alice", map[string]string{"nickname": "x", "avatarUrl": "javascript:alert(1)"}, nil); resp.StatusCode != 400 {
		t.Fatalf("bad avatar: %d", resp.StatusCode)
	}
	// 他人からも見える。Firebase の UID は出さない
	resp, b = do(t, srv, "GET", "/api/v1/users/"+me.ID, "", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"bio":"よろしく"`) || !strings.Contains(string(b), `"comments":0`) || strings.Contains(string(b), "alice") {
		t.Fatalf("profile: %d %s", resp.StatusCode, b)
	}
	for _, p := range []string{"/items", "/reviews"} {
		if resp, b := do(t, srv, "GET", "/api/v1/users/"+me.ID+p, "", nil, nil); resp.StatusCode != 200 || strings.Contains(string(b), "null") {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, b)
		}
	}
}

// pinBody は購入のときの選択（テスト共通）。
var pinAddr = map[string]string{"name": "山田 太郎", "postalCode": "100-0001", "prefecture": "東京都", "address": "千代田区千代田1-1"}

var pinBody = map[string]any{"paymentMethod": "card", "shippingAddress": pinAddr}

func TestPurchaseRequiresPaymentAndPlace(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	id := createItem(t, srv, "dev:seller")
	for _, body := range []any{
		nil,
		map[string]any{"paymentMethod": "card"},
		map[string]any{"paymentMethod": "cash", "shippingAddress": pinAddr},
		map[string]any{"paymentMethod": "card", "shippingAddress": map[string]string{"name": "山田", "postalCode": "12", "prefecture": "東京都", "address": "x"}},
	} {
		if resp, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", body, nil); resp.StatusCode != 400 && resp.StatusCode != 415 {
			t.Fatalf("%v: %d %s", body, resp.StatusCode, b)
		}
	}
	resp, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", map[string]any{"paymentMethod": "convenience", "shippingAddress": pinAddr}, nil)
	if resp.StatusCode != 201 || !strings.Contains(string(b), `"paymentMethod":"convenience"`) || !strings.Contains(string(b), `"postalCode":"1000001"`) {
		t.Fatalf("purchase: %d %s", resp.StatusCode, b)
	}
	var tx struct{ ID string }
	_ = json.Unmarshal(b, &tx)
	// 当事者は取引画面で見られる。他人には存在も見せない
	if _, b := do(t, srv, "GET", "/api/v1/transactions/"+tx.ID, "dev:seller", nil, nil); !strings.Contains(string(b), "千代田区千代田1-1") {
		t.Fatalf("seller view: %s", b)
	}
	register(t, srv, "dev:other")
	if resp, _ := do(t, srv, "GET", "/api/v1/transactions/"+tx.ID, "dev:other", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("other: %d", resp.StatusCode)
	}
}

// 匿名配送では、出品者は購入者の氏名・住所を見られない（購入者は自分の分を見られる）。最後に使った配送先は本人だけが引ける。
func TestAnonymousShippingHidesAddressFromSeller(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
		"categoryId": catID, "title": "腕時計", "price": 5000, "condition": "good",
		"images": []string{"https://img.test/a.webp"}, "shippingPayer": "seller", "shippingMethod": "anonymous", "shipFrom": "大阪府", "shipDays": "1-2",
	}, nil)
	if resp.StatusCode != 201 || !strings.Contains(string(b), `"shippingMethod":"anonymous"`) || !strings.Contains(string(b), `"shipFrom":"大阪府"`) {
		t.Fatalf("create: %d %s", resp.StatusCode, b)
	}
	var it domain.Item
	_ = json.Unmarshal(b, &it)
	if resp, b := do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{
		"categoryId": catID, "title": "腕時計", "price": 5000, "condition": "good",
		"images": []string{"https://img.test/a.webp"}, "shippingPayer": "buyer", "shippingMethod": "anonymous",
	}, nil); resp.StatusCode != 400 {
		t.Fatalf("anonymous + 着払い must be rejected: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/address", "dev:buyer", nil, nil); string(b) != `{"address":null}` {
		t.Fatalf("no address yet: %s", b)
	}
	resp, b = do(t, srv, "POST", "/api/v1/items/"+it.ID+"/purchase", "dev:buyer", pinBody, nil)
	if resp.StatusCode != 201 {
		t.Fatalf("purchase: %d %s", resp.StatusCode, b)
	}
	var tx struct{ ID string }
	_ = json.Unmarshal(b, &tx)
	if _, b := do(t, srv, "GET", "/api/v1/transactions/"+tx.ID, "dev:seller", nil, nil); strings.Contains(string(b), "千代田") || !strings.Contains(string(b), `"addressHidden":true`) {
		t.Fatalf("seller must not see the address: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/transactions/"+tx.ID, "dev:buyer", nil, nil); !strings.Contains(string(b), "千代田") {
		t.Fatalf("buyer view: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/address", "dev:buyer", nil, nil); !strings.Contains(string(b), "千代田区千代田1-1") {
		t.Fatalf("last address: %s", b)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/address", "dev:seller", nil, nil); string(b) != `{"address":null}` {
		t.Fatalf("other user's address leaked: %s", b)
	}
}

// 取引が終わった商品は「さがす」の一覧に出ない（商品ページは開ける）。
func TestSoldItemsLeaveTheList(t *testing.T) {
	srv := newServer(t)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	id := createItem(t, srv, "dev:seller")
	_, b := do(t, srv, "POST", "/api/v1/items/"+id+"/purchase", "dev:buyer", pinBody, nil)
	var tx struct{ ID string }
	_ = json.Unmarshal(b, &tx)
	if _, b := do(t, srv, "GET", "/api/v1/items", "", nil, nil); !strings.Contains(string(b), id) {
		t.Fatalf("trading item should still be listed: %s", b)
	}
	for _, step := range []struct{ tok, act string }{{"dev:seller", "handover"}, {"dev:buyer", "complete"}} {
		if resp, b := do(t, srv, "POST", "/api/v1/transactions/"+tx.ID+"/"+step.act, step.tok, nil, nil); resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", step.act, resp.StatusCode, b)
		}
	}
	if _, b := do(t, srv, "GET", "/api/v1/items", "", nil, nil); strings.Contains(string(b), id) {
		t.Fatalf("sold item must leave the list: %s", b)
	}
	if resp, _ := do(t, srv, "GET", "/api/v1/items/"+id, "", nil, nil); resp.StatusCode != 200 {
		t.Fatalf("detail: %d", resp.StatusCode)
	}
	if _, b := do(t, srv, "GET", "/api/v1/users/me/items", "dev:seller", nil, nil); !strings.Contains(string(b), id) {
		t.Fatalf("my items keep sold: %s", b)
	}
}
