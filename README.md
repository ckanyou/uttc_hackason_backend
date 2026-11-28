# uttc_hackason_backend

UTTC10期ハッカソンのフリマアプリ API（Go）。設計書は claude.ai の「フリマアプリ設計書（UTTCハッカソン）」。
独自の強みは **速さ** と **セキュリティ**。

## 最初に1回だけ

```sh
go mod tidy   # go.sum を生成（MySQL ドライバのチェックサムを記録）
git add go.sum && git commit -m "Add go.sum" && git push
```

`go.sum` が無いと CI と Docker ビルドは失敗します。

## 動かす

```sh
make run-mem            # DB 不要。デモデータ入りのメモリモードで :8080 に起動
make db-up              # ローカル MySQL（マイグレーション自動適用）
cp .env.example .env    # DATABASE_DSN などを設定して
make run
make test               # 単体テスト（-race）
make test-integration   # 実 MySQL を使う結合テスト（同時購入など）
```

メモリモードでは `Authorization: Bearer dev:<任意のID>` でログイン扱いになります（本番では起動時に拒否）。

## 構成

```
cmd/server/            起動・設定・依存の組み立て
internal/domain/       エンティティ、入力検証、取引の状態遷移（DB/HTTP に依存しない）
internal/usecase/      業務ロジック（Store インターフェース越しに永続化）
internal/store/mysql/  MySQL 実装（プレースホルダのみ、FOR UPDATE で同時購入を直列化）
internal/store/memory/ メモリ実装（テスト・ローカル開発用）
internal/httpapi/      ルーティング、JSON 入出力、ETag/gzip、エラー変換
internal/middleware/   セキュリティヘッダ、CORS、レート制限、認証、Server-Timing、ログ
internal/auth/         Firebase ID トークン検証（公開鍵キャッシュ、alg 固定）
internal/cache/        件数上限つき TTL キャッシュ
db/migrations/         スキーマ（golang-migrate 形式）
```

外部依存は MySQL ドライバだけです（ルーティングは Go 1.22+ の `net/http`）。

## API（/api/v1）

| メソッド | パス | 認証 | 内容 |
| --- | --- | --- | --- |
| GET | /categories | 不要 | カテゴリ一覧（1時間キャッシュ可） |
| GET | /items?q=&category=&campus=&min=&max=&limit=&cursor= | 不要 | 一覧・検索（カーソルページング） |
| GET | /items/{id} | 不要 | 詳細 |
| POST | /items | 要 | 出品 |
| POST | /items/{id}/purchase | 要 | 購入 |
| GET / POST | /users/me | 要 | 自分の情報 / 初回登録 |
| GET | /users/{id} | 不要 | ユーザー |
| GET | /transactions/{id} | 要（当事者のみ） | 取引 |
| POST | /transactions/{id}/{handover\|review\|cancel} | 要（当事者のみ） | 取引の状態遷移 |

## 速さの仕組み

- 公開鍵キャッシュでトークン検証に外部通信なし／トップ一覧とカテゴリをプロセス内キャッシュ
- 一覧は SQL 1本（サムネイルは JOIN）、OFFSET を使わないカーソルページング
- GET は ETag で 304、1KB 超は gzip
- `Server-Timing` ヘッダでサーバー処理時間を常に計測
- Cloud Run は既定で最小0台（無料枠内）。審査・デモの日はリポジトリ変数 `MIN_INSTANCES=1` でコールドスタートをなくす

## セキュリティの仕組み

| 脅威 | 対策 | テスト |
| --- | --- | --- |
| なりすまし | ID トークンの署名・alg・期限・発行元・対象を検証 | `internal/auth` |
| 他人の取引の閲覧・操作 | 当事者以外には 404 | `internal/usecase`, `internal/server` |
| 二重購入 | `SELECT … FOR UPDATE` + 有効取引の UNIQUE 制約 | 50並列の結合テスト |
| SQL インジェクション | プレースホルダのみ、ID は形式検証 | 結合テスト |
| CSRF | Cookie を使わず Bearer、`Content-Type: application/json` 必須 | `internal/server` |
| 乱用 | IP・ユーザー単位のレート制限、本文 1MB 上限、10秒タイムアウト | `internal/middleware` |
| 外部画像の埋め込み | 自分の Storage バケットの URL だけ許可 | `internal/domain` |
| 情報漏えい | エラーの中身を返さない、ログにトークン・クエリを出さない | — |
| 本物の画面以外からの書き込み・AI の乱用 | Firebase App Check（書き込みと AI だけ。読み取りは対象外）。`APP_CHECK_MODE` で off → monitor（記録だけ）→ enforce（拒否）と段階的に入れる | `internal/auth`, `internal/middleware` |

CI では golangci-lint（gosec）、govulncheck、gitleaks も実行します（CodeQL は非公開リポジトリでは有料機能のため外しています）。

## App Check の入れ方

App Check は「リクエストがこのアプリの本物の画面から来たか」を確かめる仕組みです（ログインとは別）。
スクリプトから API を直接叩く大量の出品や、AI の乱用を防ぎます。

1. Google Cloud コンソールの reCAPTCHA で、スコアベースのウェブ用キーを作る（ドメインは Vercel の本番ドメインだけ。localhost は入れない）。新しい v3（クラシック）のキーは2024年から作れない
2. Firebase コンソール →「App Check」→ ウェブアプリに **reCAPTCHA Enterprise** を登録し、1 のキーを入れる。Firebase 側の「適用（Enforce）」は押さない（守るのはこの API。Storage などを強制すると画像のアップロードが失敗しうる）
3. Vercel の環境変数 `VITE_APPCHECK_SITE_KEY` に 1 のキーを入れて再デプロイ（フロント）
4. GitHub のリポジトリ変数に `FIREBASE_PROJECT_NUMBER`（Firebase のプロジェクト設定にある数字）と `APP_CHECK_MODE=monitor` を入れて、バックエンドを再デプロイ
5. Cloud Run のログで `app check` の `result=ok` だけになったのを確かめてから、`APP_CHECK_MODE=enforce` にする

| | 優れている点 | 優れていない点 |
| --- | --- | --- |
| 導入した場合 | 盗んだ ID トークンや自作スクリプトから書き込めない。AI の費用の乱用を防げる | 書き込み・AI を初めて使うときに reCAPTCHA（Google の外部スクリプト）を読む。初回表示には影響しないが、その瞬間に数百 ms かかる |

## デプロイ設定（Cloud Run）

GCP 側で一度だけ準備し、GitHub のリポジトリ変数（Settings → Secrets and variables → Actions → Variables）を登録すると、
`main` へのマージで自動デプロイされます。鍵ファイルは使いません（Workload Identity 連携）。

1. Artifact Registry（Docker, asia-northeast1）、Cloud SQL（MySQL 8.0）、Secret Manager を有効化
2. Secret Manager に `database-dsn` を作成（値は `.env.example` の Cloud SQL 形式）
3. サービスアカウントを2つ作成
   - デプロイ用: `roles/run.admin`, `roles/artifactregistry.writer`, `roles/iam.serviceAccountUser`
   - 実行用: `roles/cloudsql.client`, `roles/secretmanager.secretAccessor`
4. Workload Identity プール/プロバイダを作り、このリポジトリからデプロイ用 SA を使えるようにする
5. 変数を登録

| 変数 | 例 |
| --- | --- |
| GCP_PROJECT_ID | uttc-hackason |
| GCP_WIF_PROVIDER | projects/123/locations/global/workloadIdentityPools/github/providers/github |
| GCP_DEPLOY_SA | deployer@uttc-hackason.iam.gserviceaccount.com |
| GCP_RUNTIME_SA | api-runtime@uttc-hackason.iam.gserviceaccount.com |
| APP_CHECK_MODE（任意） | off（既定）/ monitor / enforce |
| FIREBASE_PROJECT_NUMBER（App Check を使うとき） | 123456789012 |
| ARTIFACT_REPO | api |
| CLOUD_RUN_SERVICE | uttc-api |
| CLOUDSQL_INSTANCE | uttc-hackason:asia-northeast1:uttc-db |
| FIREBASE_PROJECT_ID | uttc-hackason |
| IMAGE_BUCKET | uttc-hackason.firebasestorage.app |
| ALLOWED_ORIGINS | https://uttc-hackason-frontend.vercel.app,https://uttc-hackason-frontend-*-ckanyou.vercel.app |
| MIN_INSTANCES（任意） | 0（既定）。デモの日だけ 1 にする |

マイグレーションは Cloud SQL へ `db/migrations/` の `*.up.sql` を番号順に適用してください（`000001` は初回、`000002` は DM の追加、`000003` は購入時の支払方法・受け取り場所、`000004` は評価をやめて取引コメントだけにする、`000005` は配送（配送料の負担・配送方法・発送元・発送までの日数、配送先）と一般的なカテゴリ。列の追加は既定値つきなので、コードより先に流してよい）。
