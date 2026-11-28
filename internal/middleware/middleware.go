// Package middleware は全リクエストに共通の処理（セキュリティ・計測・認証・制限）。
package middleware

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
)

type Middleware func(http.Handler) http.Handler

// Chain は外側から順に適用する: Chain(h, a, b) == a(b(h))
func Chain(h http.Handler, ms ...Middleware) http.Handler {
	for i := len(ms) - 1; i >= 0; i-- {
		h = ms[i](h)
	}
	return h
}

// ---- 応答の記録（ステータスと Server-Timing） ----

type recorder struct {
	http.ResponseWriter
	status      int
	start       time.Time
	wroteHeader bool
}

func (r *recorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = code
	// Server-Timing: ブラウザの開発者ツールと計測コードからサーバー処理時間が見える。
	r.Header().Add("Server-Timing", fmt.Sprintf("app;dur=%.1f", float64(time.Since(r.start).Microseconds())/1000))
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(b)
}

// Flush は SSE（AI のストリーミング）のために必要。
func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		if !r.wroteHeader {
			r.WriteHeader(http.StatusOK)
		}
		f.Flush()
	}
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Observe はアクセスログと Server-Timing。ログにトークン・クエリ文字列・本文は出さない。
func Observe(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := &recorder{ResponseWriter: w, status: http.StatusOK, start: time.Now()}
			route := new(string)
			next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), routeKey, route)))
			log.LogAttrs(r.Context(), slog.LevelInfo, "request",
				slog.String("method", r.Method),
				slog.String("route", *route), // "GET /api/v1/items/{id}" の形（IDなどの値は含まない）
				slog.Int("status", rec.status),
				slog.Float64("ms", float64(time.Since(rec.start).Microseconds())/1000),
			)
		})
	}
}

// RecordRoute は ServeMux を包み、一致したルートのパターンを Observe に伝える。
func RecordRoute(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r)
		if p, ok := r.Context().Value(routeKey).(*string); ok {
			*p = r.Pattern
		}
	})
}

// Recover は panic を 500 に変え、内部情報をクライアントに返さない。
func Recover(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
						panic(v)
					}
					log.Error("panic", "value", fmt.Sprint(v), "stack", string(debug.Stack()))
					http.Error(w, `{"error":"internal"}`, http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// SecurityHeaders は API 応答に付けるセキュリティヘッダ。
func SecurityHeaders(hsts bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CORS は許可リストのオリジンだけを通す。
// "https://uttc-hackason-frontend-*.vercel.app" のように * を1つ含めると Vercel のプレビューURLも許可できる（* は英数字とハイフンのみに一致）。
// 事前確認（OPTIONS）の結果は2時間キャッシュさせ、往復を減らす。
func CORS(allowed []string) Middleware {
	match := func(origin string) bool {
		for _, a := range allowed {
			if a == origin {
				return true
			}
			if pre, suf, ok := strings.Cut(a, "*"); ok && strings.HasPrefix(origin, pre) && strings.HasSuffix(origin, suf) &&
				len(origin) > len(pre)+len(suf) {
				mid := origin[len(pre) : len(origin)-len(suf)]
				if strings.Trim(mid, "abcdefghijklmnopqrstuvwxyz0123456789-") == "" {
					return true
				}
			}
		}
		return false
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			w.Header().Add("Vary", "Origin")
			if origin != "" && match(origin) {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Expose-Headers", "ETag, Server-Timing")
				h.Set("Timing-Allow-Origin", origin)
				if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
					h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
					// X-After: DM の新着確認の起点。URL に入れると URL が毎回変わり、事前確認（OPTIONS）の
					// キャッシュが効かなくなるので、ヘッダーで受け取る（URL を固定して事前確認を2時間に1回にする）
					h.Set("Access-Control-Allow-Headers", "Accept-Language, Authorization, Content-Type, If-None-Match, X-After, X-Firebase-AppCheck")
					h.Set("Access-Control-Max-Age", "7200")
					w.WriteHeader(http.StatusNoContent)
					return
				}
			} else if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// LimitBody はリクエスト本文の大きさに上限を設ける。
func LimitBody(n int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, n)
			next.ServeHTTP(w, r)
		})
	}
}

// Timeout は処理に期限を付ける（DB 呼び出しなどが context を見て打ち切る）。
func Timeout(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ---- 認証 ----

type ctxKey int

const (
	firebaseUIDKey ctxKey = iota
	routeKey
)

// Authenticate は Authorization: Bearer <ID トークン> があれば検証し、UID を context に入れる。
// トークンが付いていて不正なら 401。付いていなければ未ログインとして通す（必須かどうかはハンドラが決める）。
func Authenticate(v auth.Verifier) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			if h == "" {
				next.ServeHTTP(w, r)
				return
			}
			tok, ok := strings.CutPrefix(h, "Bearer ")
			if !ok {
				writeErr(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			uid, err := v.Verify(r.Context(), tok)
			if err != nil {
				writeErr(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), firebaseUIDKey, uid)))
		})
	}
}

// FirebaseUID は認証済みならその UID を返す。
func FirebaseUID(ctx context.Context) (string, bool) {
	uid, ok := ctx.Value(firebaseUIDKey).(string)
	return uid, ok && uid != ""
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = fmt.Fprintf(w, `{"error":%q}`, msg)
}

// ---- レート制限 ----

// RateLimiter はキー（ログインユーザーまたは IP）ごとのトークンバケット。
// 使われなくなったキーは定期的に削除し、最大件数も設けるのでメモリが増え続けない。
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64 // 1秒あたりの補充数
	burst   float64
	max     int
	buckets map[string]*bucket
	now     func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func NewRateLimiter(perSecond, burst float64, maxKeys int) *RateLimiter {
	return &RateLimiter{rate: perSecond, burst: burst, max: maxKeys, buckets: map[string]*bucket{}, now: time.Now}
}

func (l *RateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.max {
			l.sweepLocked(now)
			if len(l.buckets) >= l.max {
				return false // 異常な数のキー（攻撃）では新規を拒否
			}
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweepLocked は満タンまで回復したバケット（＝しばらく使われていないキー）を消す。
func (l *RateLimiter) sweepLocked(now time.Time) {
	full := time.Duration(l.burst / l.rate * float64(time.Second))
	for k, b := range l.buckets {
		if now.Sub(b.last) > full {
			delete(l.buckets, k)
		}
	}
}

// Sweep を定期的に呼ぶと、使われなくなったキーが消える。
func (l *RateLimiter) Sweep() {
	l.mu.Lock()
	l.sweepLocked(l.now())
	l.mu.Unlock()
}

func (l *RateLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// RateLimit は IP 単位（ログイン時は UID 単位）で制限する。trustProxy が true のとき
// X-Forwarded-For の末尾（Cloud Run のフロントが付けた実際の接続元）を IP とみなす。
func RateLimit(l *RateLimiter, trustProxy bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := "ip:" + ClientIP(r, trustProxy)
			if uid, ok := FirebaseUID(r.Context()); ok {
				key = "uid:" + uid
			}
			if !l.Allow(key) {
				w.Header().Set("Retry-After", "1")
				writeErr(w, http.StatusTooManyRequests, "too many requests")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
