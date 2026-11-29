# 小さい画像の作り直し（backfill）

11/28 より前に出品した商品には、一覧用の小さい画像（長辺480pxの WebP、`item_images` の position 255）がありません。
その商品は一覧で元の画像（長辺1280px）を読むので、初回の転送量が増えます。このスクリプトは、ブラウザで出品したときと
同じ大きさ・同じ画質（WebP、品質 0.82）の小さい画像を作って Storage に置き、DB に登録します。

- 既定は「確認だけ」で、何も書き換えません。`--apply` を付けたときだけ書き込みます
- 自分のバケット以外の画像（デモ用の placehold.co など）は飛ばします
- 2回流しても、小さい画像がある商品は対象になりません（何度流しても同じ結果）

## 手順（Cloud Shell）

```bash
# 1. リポジトリを最新にして、スクリプトの依存を入れる
cd ~/uttc_hackason_backend && git pull
cd scripts/thumbnails && npm ci

# 2. Cloud SQL Auth Proxy を別の窓（または & で裏）で起動する（3307 番で待ち受け）
gcloud sql instances list --format='value(connectionName)'   # 接続名（例 project:asia-northeast1:instance）を確かめる
cloud-sql-proxy --port 3307 <接続名> &

# 3. 接続情報を入れる（パスワードは画面に出さない）
export MYSQL_USER=root
read -s MYSQL_PWD && export MYSQL_PWD
export MYSQL_DATABASE=<DB 名>
export IMAGE_BUCKET=<バケット名（例 xxx.firebasestorage.app）>

# 4. まず確認だけ（対象の数と、作り直したときの大きさが出る）
node backfill.mjs

# 5. 問題なければ書き込む
node backfill.mjs --apply

# 6. 後片付け
kill %1
```

`Could not load the default credentials` と出たら `gcloud auth application-default login` を実行してから 4 をやり直します。

## テスト

```bash
node --test backfill.test.mjs
```
