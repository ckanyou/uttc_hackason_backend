// Package server は依存関係を組み立て、ミドルウェアを重ねた http.Handler を作る。
package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

type Options struct {
	Service        *usecase.Service
	Verifier       auth.Verifier
	Logger         *slog.Logger
	AllowedOrigins []string
	Production     bool // HSTS と X-Forwarded-For の信頼
}

// Handler は外側から:
// Recover → セキュリティヘッダ → 計測/ログ → CORS → IP単位のレート制限 → 本文サイズ上限 → 期限 → 認証 → ルーティング
func Handler(ctx context.Context, o Options) http.Handler {
	ipLimits := middleware.NewRateLimiter(20, 40, 100_000)   // 1 IP あたり毎秒20回・瞬間40回
	writeLimits := middleware.NewRateLimiter(2, 10, 100_000) // 書き込みは1ユーザー毎秒2回・瞬間10回
	go sweep(ctx, ipLimits, writeLimits)

	api := httpapi.New(o.Service, o.Logger, writeLimits)
	return middleware.Chain(middleware.RecordRoute(api.Routes()),
		middleware.Recover(o.Logger),
		middleware.SecurityHeaders(o.Production),
		middleware.Observe(o.Logger),
		middleware.CORS(o.AllowedOrigins),
		middleware.RateLimit(ipLimits, o.Production),
		middleware.LimitBody(1<<20),
		middleware.Timeout(10*time.Second),
		middleware.Authenticate(o.Verifier),
	)
}

// sweep は使われなくなったレート制限のキーを1分ごとに消す。ctx が終われば止まる（goroutine を取り残さない）。
func sweep(ctx context.Context, ls ...*middleware.RateLimiter) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, l := range ls {
				l.Sweep()
			}
		}
	}
}
