// Package server は依存関係を組み立て、ミドルウェアを重ねた http.Handler を作る。
package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/cache"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
	"github.com/ckanyou/uttc_hackason_backend/internal/ws"
)

type Options struct {
	Service        *usecase.Service
	Verifier       auth.Verifier
	Logger         *slog.Logger
	AllowedOrigins []string
	Production     bool // HSTS と X-Forwarded-For の信頼
	// AI は nil なら無効。Limits が nil ならここで既定値を入れる。
	AI *httpapi.AIDeps
	// ML は独自モデル（MerRec で学習）。nil なら /ml は 503
	ML *ml.Models
	// AppCheckMode は off / monitor / enforce。AppCheck は検証器（off なら nil でよい）
	AppCheckMode string
	AppCheck     middleware.AppCheckVerifier
}

// Handler は外側から:
// Recover → セキュリティヘッダ → 計測/ログ → CORS → IP単位のレート制限 → 本文サイズ上限 → 期限 → 認証 → ルーティング
func Handler(ctx context.Context, o Options) http.Handler {
	ipLimits := middleware.NewRateLimiter(20, 40, 100_000)   // 1 IP あたり毎秒20回・瞬間40回
	writeLimits := middleware.NewRateLimiter(2, 10, 100_000) // 書き込みは1ユーザー毎秒2回・瞬間10回
	limiters := []*middleware.RateLimiter{ipLimits, writeLimits}
	if o.AI != nil && o.AI.Limits == nil {
		o.AI.Limits = middleware.NewRateLimiter(0.2, 5, 100_000) // AI は1ユーザー瞬間5回、その後は5秒に1回
	}
	if o.AI != nil {
		limiters = append(limiters, o.AI.Limits)
		if o.AI.QACache == nil {
			o.AI.QACache = cache.NewTTL[string, string](10*time.Minute, 2000) // 同じ商品への同じ質問を10分覚える（上限2000件）
		}
		if o.AI.MarketCache == nil {
			o.AI.MarketCache = cache.NewTTL[string, ai.MarketPrice](30*time.Minute, 2000) // 同じ商品の相場を30分覚える
		}
		if o.AI.SearchCache == nil {
			o.AI.SearchCache = cache.NewTTL[string, ai.SearchIntent](10*time.Minute, 2000) // 同じ検索文を10分覚える（誰が送っても同じ答え）
		}
	}

	api := httpapi.New(o.Service, o.Logger, writeLimits, o.AI)
	api.TrustProxy = o.Production
	allowed := map[string]bool{}
	for _, origin := range o.AllowedOrigins {
		allowed[origin] = true
	}
	if o.ML != nil {
		api.SetML(o.ML)
	}
	api.SetSockets(&httpapi.SocketDeps{
		Verifier: o.Verifier,
		OriginOK: func(origin string) bool { return allowed[origin] }, // CORS と同じ許可リスト（Origin なしも断る）
		Hub:      ws.NewHub[domain.Message](20),
	})
	limiters = append(limiters, api.PerfLimits())
	go sweep(ctx, limiters...)
	rest := middleware.Chain(middleware.RecordRoute(api.Routes()),
		middleware.Recover(o.Logger),
		middleware.SecurityHeaders(o.Production),
		middleware.Observe(o.Logger),
		middleware.CORS(o.AllowedOrigins),
		middleware.RateLimit(ipLimits, o.Production),
		middleware.AppCheck(o.AppCheckMode, o.AppCheck, o.Logger),
		middleware.LimitBody(1<<20),
		middleware.Timeout(10*time.Second),
		middleware.Authenticate(o.Verifier),
	)
	// WebSocket は長くつなぐので、期限・本文サイズ・ヘッダーでの認証は通さない（認証は最初の1通で行う）
	socket := middleware.Chain(http.HandlerFunc(api.ChatSocket),
		middleware.Recover(o.Logger),
		middleware.Observe(o.Logger),
		middleware.RateLimit(ipLimits, o.Production),
	)
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/conversations/{id}/ws", socket)
	mux.Handle("/", rest)
	return mux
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
