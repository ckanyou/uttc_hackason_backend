# デモデータ（scripts/demo）

架空のユーザー9人・商品44件（出品中37・取引中2・取引完了5）と、コメント・いいね・フォロー・DM・取引コメントを本番に入れる。
商品画像は Gemini の画像生成モデル（gemini-3.1-flash-lite-image → 3.1-flash-image → 2.5-flash-image の順に、使えるものを自動で選ぶ）で生成し、出品と同じ形（本体 WebP と一覧用の長辺480px）にして Storage に置く。

- 中身は `data.mjs`。書き換えて流し直せば内容を変えられる
- デモのユーザーは `firebase_uid` が `demo:` で始まる（ログインはできない）。`--clean` はこの印でデモデータだけを消す
- どのスクリプトも、既定は「確認だけ」。`--apply` を付けたときだけ書き込む
- 画像は `out/<key>.png` に残すので、2回目以降は生成しない（費用は初回だけ。44枚で最大 約 $3）

## 手順（Cloud Shell）

```bash
cd ~/demo && npm install
INSTANCE=$(gcloud sql instances list --format='value(connectionName)' | head -1)
cloud-sql-proxy --port 3307 "$INSTANCE" > /tmp/proxy.log 2>&1 &
export MYSQL_USER=root MYSQL_DATABASE=uttc
read -s MYSQL_PWD && export MYSQL_PWD   # ← この行だけ単独で実行してパスワードを打つ
export IMAGE_BUCKET=$(gcloud storage buckets list --format='value(name)' | grep -E 'firebasestorage\.app$|appspot\.com$' | head -1)

node images.mjs            # 確認（生成する枚数と費用）
node images.mjs --apply    # 生成してアップロード
node check.mjs             # 画像の検査と一覧画像 out/sheet.jpg（--online で Storage の URL も確認）
node seed.mjs              # 確認（データの検査と件数）
node seed.mjs --apply      # 入れる
node seed.mjs --clean      # 消すとき
```

## テスト

```bash
node --test demo.test.mjs
```
