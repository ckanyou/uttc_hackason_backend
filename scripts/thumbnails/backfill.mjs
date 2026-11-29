// 以前に出品した商品に、一覧用の小さい画像（長辺480pxの WebP）を後から作って登録する。
//
// 11/28 より前の出品には小さい画像（item_images の position 255）が無く、一覧で元の画像（長辺1280px）を読んでいる。
// 初回の転送量（916KB）の大半はこの画像なので、ブラウザでの出品と同じ大きさ・形式の小さい画像を作って足す。
//
// 使い方（Cloud Shell。手順のすべては README.md）:
//   node backfill.mjs            … 確認だけ（何も書き換えない。対象の数と、作り直したときの大きさを出す）
//   node backfill.mjs --apply    … 実際に Storage へ上げて、DB に登録する
//   node backfill.mjs --limit 5  … 最初の5件だけ
//
// 環境変数: MYSQL_HOST（既定 127.0.0.1）, MYSQL_PORT（既定 3307 = Cloud SQL Auth Proxy）, MYSQL_USER, MYSQL_PWD,
//           MYSQL_DATABASE, IMAGE_BUCKET（例 xxx.firebasestorage.app）
import { randomUUID } from "node:crypto";
import { parseArgs } from "node:util";
import { Storage } from "@google-cloud/storage";
import mysql from "mysql2/promise";
import sharp from "sharp";

// ブラウザでの出品（フロントの src/lib/upload.ts と image.ts）と同じ値
export const THUMB_EDGE = 480;
export const WEBP_QUALITY = 82;
const THUMB_POSITION = 255;
const MAX_SOURCE_BYTES = 10 << 20; // 元の画像は 10MB まで（それ以上は読まない）

/** 自分のバケットの Firebase Storage の URL か（ほかの場所の画像は読みに行かない）。 */
export function isOwnImage(url, bucket) {
  return url.startsWith(`https://firebasestorage.googleapis.com/v0/b/${bucket}/o/`);
}

/** 画像を長辺 480px 以下の WebP にする（向きは EXIF のとおりに直し、位置情報などは残さない）。 */
export async function makeThumbnail(buf) {
  return sharp(buf).rotate().resize(THUMB_EDGE, THUMB_EDGE, { fit: "inside", withoutEnlargement: true })
    .webp({ quality: WEBP_QUALITY }).toBuffer();
}

/** Firebase の getDownloadURL と同じ形の URL（トークンつき）。 */
export function downloadURL(bucket, path, token) {
  return `https://firebasestorage.googleapis.com/v0/b/${bucket}/o/${encodeURIComponent(path)}?alt=media&token=${token}`;
}

async function fetchImage(url) {
  const res = await fetch(url, { signal: AbortSignal.timeout(15_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const len = Number(res.headers.get("content-length") ?? 0);
  if (len > MAX_SOURCE_BYTES) throw new Error(`too large: ${len}`);
  const buf = Buffer.from(await res.arrayBuffer());
  if (buf.length > MAX_SOURCE_BYTES) throw new Error(`too large: ${buf.length}`);
  return buf;
}

async function main() {
  const { values: args } = parseArgs({
    options: { apply: { type: "boolean", default: false }, limit: { type: "string", default: "1000" } },
  });
  const bucketName = process.env.IMAGE_BUCKET;
  if (!bucketName) throw new Error("IMAGE_BUCKET を設定してください（例: export IMAGE_BUCKET=xxx.firebasestorage.app）");
  const db = await mysql.createConnection({
    host: process.env.MYSQL_HOST ?? "127.0.0.1",
    port: Number(process.env.MYSQL_PORT ?? 3307),
    user: process.env.MYSQL_USER ?? "root",
    password: process.env.MYSQL_PWD,
    database: process.env.MYSQL_DATABASE,
  });
  const bucket = new Storage().bucket(bucketName);
  // 小さい画像が無く、1枚目の画像がある商品（取り下げたものは除く）
  const [rows] = await db.query(
    `SELECT i.id, im.url, u.firebase_uid
FROM items i
JOIN item_images im ON im.item_id = i.id AND im.position = 0
JOIN users u ON u.id = i.seller_id
LEFT JOIN item_images th ON th.item_id = i.id AND th.position = ?
WHERE th.item_id IS NULL AND i.status IN ('on_sale', 'trading', 'sold')
ORDER BY i.created_at DESC
LIMIT ?`,
    [THUMB_POSITION, Number(args.limit)],
  );
  console.log(`${args.apply ? "書き込みます" : "確認だけ（--apply で書き込み）"}: 対象 ${rows.length} 件`);
  let done = 0, skipped = 0, failed = 0, before = 0, after = 0;
  for (const r of rows) {
    if (!isOwnImage(r.url, bucketName)) {
      skipped++;
      console.log(`  skip ${r.id}: 自分のバケット以外の画像`);
      continue;
    }
    try {
      const src = await fetchImage(r.url);
      const thumb = await makeThumbnail(src);
      before += src.length;
      after += thumb.length;
      if (args.apply) {
        // 出品者のフォルダに、推測できない名前で置く（ブラウザからの出品と同じ場所・同じ設定）
        const path = `items/${r.firebase_uid}/${randomUUID()}.webp`;
        const token = randomUUID();
        await bucket.file(path).save(thumb, {
          resumable: false,
          metadata: {
            contentType: "image/webp",
            cacheControl: "public, max-age=31536000, immutable",
            metadata: { firebaseStorageDownloadTokens: token },
          },
        });
        // 同時に出品の編集で小さい画像が入っていたら、そちらを残す（INSERT IGNORE）
        await db.query(`INSERT IGNORE INTO item_images (item_id, position, url) VALUES (?, ?, ?)`,
          [r.id, THUMB_POSITION, downloadURL(bucketName, path, token)]);
      }
      done++;
      console.log(`  ${args.apply ? "ok  " : "plan"} ${r.id}: ${(src.length / 1024).toFixed(0)}KB → ${(thumb.length / 1024).toFixed(0)}KB`);
    } catch (e) {
      failed++;
      console.log(`  fail ${r.id}: ${e.message}`);
    }
  }
  await db.end();
  const pct = before ? ((1 - after / before) * 100).toFixed(0) : "0";
  console.log(`\n${args.apply ? "作った" : "作れる"}: ${done} 件 / 飛ばした: ${skipped} 件 / 失敗: ${failed} 件`);
  console.log(`一覧で読む画像の合計: ${(before / 1024).toFixed(0)}KB → ${(after / 1024).toFixed(0)}KB（${pct}% 減）`);
  if (failed) process.exitCode = 1;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  main().catch((e) => {
    console.error(e.message);
    process.exit(1);
  });
}
