// Command server はフリマアプリの API サーバー。
//
// 環境変数は .env.example を参照。
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/middleware"
	"github.com/ckanyou/uttc_hackason_backend/internal/ml"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/mysql"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("server stopped", "err", err.Error())
		os.Exit(1)
	}
}

type config struct {
	port           string
	production     bool
	dsn            string
	firebaseProj   string
	appCheckMode   string // off / monitor / enforce
	projectNum     string // App Check の検証に使う Firebase のプロジェクト番号（数字）
	imageBucket    string
	allowedOrigins []string
	aiProject      string // Vertex AI を呼ぶプロジェクト。空なら本番では AI 無効、開発では固定文を返す
	aiLocation     string
	aiModel        string
}

func loadConfig() (config, error) {
	c := config{
		port:         getenv("PORT", "8080"),
		production:   getenv("APP_ENV", "development") == "production",
		dsn:          os.Getenv("DATABASE_DSN"),
		firebaseProj: os.Getenv("FIREBASE_PROJECT_ID"),
		appCheckMode: getenv("APP_CHECK_MODE", "off"),
		projectNum:   os.Getenv("FIREBASE_PROJECT_NUMBER"),
		imageBucket:  os.Getenv("IMAGE_BUCKET"),
		aiProject:    os.Getenv("AI_PROJECT"),
		aiLocation:   getenv("AI_LOCATION", "global"),
		aiModel:      getenv("AI_MODEL", "gemini-3.5-flash-lite"),
	}
	for _, o := range strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			c.allowedOrigins = append(c.allowedOrigins, o)
		}
	}
	if c.production {
		// 本番で開発用の設定が紛れ込まないよう、必須項目が欠けていたら起動しない。
		switch {
		case c.dsn == "":
			return c, errors.New("DATABASE_DSN is required in production")
		case c.firebaseProj == "":
			return c, errors.New("FIREBASE_PROJECT_ID is required in production")
		case c.imageBucket == "":
			return c, errors.New("IMAGE_BUCKET is required in production")
		case len(c.allowedOrigins) == 0:
			return c, errors.New("ALLOWED_ORIGINS is required in production")
		}
	}
	switch c.appCheckMode {
	case "off":
	case "monitor", "enforce":
		if c.projectNum == "" || strings.Trim(c.projectNum, "0123456789") != "" {
			return c, errors.New("FIREBASE_PROJECT_NUMBER (digits) is required when APP_CHECK_MODE is monitor or enforce")
		}
	default:
		return c, errors.New("APP_CHECK_MODE must be off, monitor or enforce")
	}
	if c.dsn != "" && (!strings.Contains(c.dsn, "parseTime=true") || !strings.Contains(c.dsn, "loc=UTC")) {
		return c, errors.New("DATABASE_DSN must contain parseTime=true and loc=UTC")
	}
	return c, nil
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var store usecase.Store
	if cfg.dsn != "" {
		db, err := sql.Open("mysql", cfg.dsn)
		if err != nil {
			return fmt.Errorf("open db: %w", err)
		}
		defer func() { _ = db.Close() }()
		mysql.ConfigurePool(db)
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = db.PingContext(pctx)
		cancel()
		if err != nil {
			return fmt.Errorf("ping db: %w", err)
		}
		store = mysql.New(db)
	} else {
		log.Warn("DATABASE_DSN is empty: using in-memory store with demo data (development only)")
		store = demoStore()
	}

	var verifier auth.Verifier
	if cfg.firebaseProj != "" {
		verifier = auth.NewFirebaseVerifier(cfg.firebaseProj)
	} else {
		log.Warn("FIREBASE_PROJECT_ID is empty: accepting 'dev:<uid>' tokens (development only)")
		verifier = auth.DevVerifier{}
	}

	isOwnImage := func(u string) bool { return strings.HasPrefix(u, "https://") } // 開発用
	if cfg.imageBucket != "" {
		prefix := "https://firebasestorage.googleapis.com/v0/b/" + cfg.imageBucket + "/o/"
		isOwnImage = func(u string) bool { return strings.HasPrefix(u, prefix) }
	}

	if len(cfg.allowedOrigins) == 0 {
		cfg.allowedOrigins = []string{"http://localhost:5173", "http://localhost:4173"}
	}

	// 外部への通信（Gemini・画像の取得）は必ず期限付き。期限なしの既定クライアントは使わない。
	outbound := &http.Client{Timeout: 20 * time.Second}
	var aiDeps *httpapi.AIDeps
	switch {
	case cfg.aiProject != "":
		v := &ai.Vertex{
			Project: cfg.aiProject, Location: cfg.aiLocation, Model: cfg.aiModel,
			Token: &ai.MetadataToken{HTTP: &http.Client{Timeout: 3 * time.Second}},
			HTTP:  outbound,
		}
		aiDeps = &httpapi.AIDeps{Gen: v, Attrs: v, Market: v, Negotiator: v, QA: v, Search: v, Checker: v, Tagger: v, Planner: v, Translator: v, Images: ai.NewImageFetcher(&http.Client{Timeout: 5 * time.Second}, isOwnImage)}
		log.Info("ai enabled", "model", cfg.aiModel, "location", cfg.aiLocation)
	case !cfg.production:
		log.Warn("AI_PROJECT is empty: AI returns fixed text (development only)")
		fake := ai.Fake{Delay: 30 * time.Millisecond}
		aiDeps = &httpapi.AIDeps{Gen: fake, Attrs: fake, Market: fake, Negotiator: fake, QA: fake, Search: fake, Checker: fake, Tagger: fake, Planner: fake, Translator: fake, Images: ai.NewImageFetcher(outbound, isOwnImage)}
	default:
		log.Warn("AI_PROJECT is empty: AI endpoints are disabled")
	}

	models, err := ml.Load() // 埋め込んだモデルが壊れていたら起動しない（CI で気づく）
	if err != nil {
		log.Error("ml models", "err", err)
		os.Exit(1)
	}
	svc := usecase.NewService(store, isOwnImage)
	if aiDeps != nil && aiDeps.Tagger != nil {
		svc.SetTagAliasAI(httpapi.AliasFunc(aiDeps.Tagger)) // 出品者が自分で作ったタグにも、読み・英語の綴りなどの言い換えを付ける
	}
	// 終わったオークションを30秒ごとに締める（落札のお知らせ）。商品ページを開いたときにも締める
	go svc.RunAuctionCloser(ctx, 30*time.Second, log)
	h := server.Handler(ctx, server.Options{
		ML:             models,
		Service:        svc,
		Verifier:       verifier,
		Logger:         log,
		AllowedOrigins: cfg.allowedOrigins,
		Production:     cfg.production,
		AI:             aiDeps,
		AppCheckMode:   cfg.appCheckMode,
		AppCheck:       appCheckVerifier(cfg),
	})
	srv := &http.Server{
		Addr:              ":" + cfg.port,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second, // AI のストリーミングを見越して長め
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "port", cfg.port, "production", cfg.production)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	// Cloud Run は停止前に SIGTERM を送り、10秒待つ。処理中のリクエストを終えてから止める。
	sctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// demoStore は DB なしで画面を作るためのデモデータ入りストア。
func demoStore() *memory.Store {
	cats := []domain.Category{
		{ID: "01JD0000000000000000000001", Name: "本・雑誌・漫画", SortOrder: 1},
		{ID: "01JD0000000000000000000006", Name: "ファッション", SortOrder: 2},
		{ID: "01JD0000000000000000000003", Name: "家電・スマホ・カメラ", SortOrder: 3},
		{ID: "01JD0000000000000000000002", Name: "おもちゃ・ホビー・グッズ", SortOrder: 5},
	}
	st := memory.New(cats)
	ctx := context.Background()
	seller := domain.User{ID: domain.NewID(), FirebaseUID: "demo-seller", Nickname: "デモの出品者", CreatedAt: time.Now().UTC()}
	_ = st.CreateUser(ctx, seller)
	titles := []struct {
		t   string
		p   int
		cat string
	}{
		{"文庫本 まとめ売り 10冊", 1800, cats[0].ID}, {"料理のレシピ本", 900, cats[0].ID},
		{"デニムジャケット Mサイズ", 2500, cats[1].ID}, {"スニーカー 26.5cm", 4000, cats[1].ID},
		{"ワイヤレスイヤホン", 3500, cats[2].ID}, {"ミラーレス一眼 レンズキット", 38000, cats[2].ID},
		{"ジグソーパズル 1000ピース", 1200, cats[3].ID}, {"ボードゲーム 2〜4人用", 2000, cats[3].ID},
	}
	base := time.Now().UTC().Truncate(time.Microsecond)
	for i, x := range titles {
		created := base.Add(-time.Duration(i) * time.Minute)
		_ = st.CreateItem(ctx, domain.Item{
			ID: domain.NewID(), SellerID: seller.ID, CategoryID: x.cat, Title: x.t,
			Description: "デモ用の商品です。", Price: x.p, Condition: domain.CondGood,
			Status: domain.ItemOnSale, Images: []string{},
			Shipping:  domain.Shipping{Payer: domain.PayerSeller, Method: domain.ShipAnonymous, From: "東京都", Days: domain.Ship1to2},
			CreatedAt: created, UpdatedAt: created,
		})
	}
	return st
}

// appCheckVerifier は off のとき nil（検証しない）。
func appCheckVerifier(cfg config) middleware.AppCheckVerifier {
	if cfg.appCheckMode == "off" {
		return nil
	}
	return auth.NewAppCheckVerifier(cfg.projectNum)
}
