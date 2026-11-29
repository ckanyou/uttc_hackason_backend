// デモの商品画像を Gemini の画像生成モデルで生成し、出品と同じ形（本体 WebP＋一覧用の長辺480px）にして Storage に置く。
//
//   node images.mjs            … 確認だけ（生成する枚数と、かかる費用の目安を出す。何もしない）
//   node images.mjs --apply    … 生成してアップロードする。結果は out/urls.json に書く
//   node images.mjs --apply --redo e2,x6 … 指定した商品だけ画像を作り直す（古い画像と URL を捨てる）
//
// 生成した画像は out/<key>.png に残すので、2回目以降は生成しない（お金がかからない）。
// 気に入らない画像は out/<key>.png を消して --apply をやり直せば、その商品だけ作り直す。
// 環境変数: IMAGE_BUCKET（例 xxx.firebasestorage.app）, GOOGLE_CLOUD_PROJECT（省略時は gcloud の設定）,
//           IMAGE_MODEL（最初に試すモデル。だめなら残りも試す）, IMAGE_TIMEOUT_MS（1回の待ち時間、既定 180000）
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { execSync } from "node:child_process";
import { parseArgs } from "node:util";
import { GoogleAuth } from "google-auth-library";
import { Storage } from "@google-cloud/storage";
import sharp from "sharp";
import { items } from "./data.mjs";

// Imagen 4 は 2026-06-30 で提供終了（後継は Gemini の画像生成）。安い順に試し、404 なら次へ。
const DEFAULT_MODELS = ["gemini-3.1-flash-lite-image", "gemini-3.1-flash-image", "gemini-2.5-flash-image"];
// IMAGE_MODEL は「最初に試すモデル」。だめなときは残りのモデルにも切り替える
export const MODELS = process.env.IMAGE_MODEL
  ? [process.env.IMAGE_MODEL, ...DEFAULT_MODELS.filter((m) => m !== process.env.IMAGE_MODEL)]
  : DEFAULT_MODELS;
// 1枚あたりの上限の目安（出力 約1,100トークン × $60/100万トークン）。安いモデルならこれより下がる
export const USD_PER_IMAGE = 0.07;
const MAIN_EDGE = 1280, THUMB_EDGE = 480, QUALITY = 82; // ブラウザでの出品と同じ値
const OUT = new URL("./out/", import.meta.url).pathname;

export const downloadURL = (bucket, path, token) =>
  `https://firebasestorage.googleapis.com/v0/b/${bucket}/o/${encodeURIComponent(path)}?alt=media&token=${token}`;

/** 出品と同じ大きさ・形式にする（位置情報などのメタデータは残さない）。 */
export async function toListingImages(png) {
  const base = sharp(png).rotate();
  const main = await base.clone().resize(MAIN_EDGE, MAIN_EDGE, { fit: "inside", withoutEnlargement: true }).webp({ quality: QUALITY }).toBuffer();
  const thumb = await base.clone().resize(THUMB_EDGE, THUMB_EDGE, { fit: "inside", withoutEnlargement: true }).webp({ quality: QUALITY }).toBuffer();
  return { main, thumb };
}

const TIMEOUT_MS = Number(process.env.IMAGE_TIMEOUT_MS) || 180_000; // 1回の待ち時間の上限（応答の本文を読み終えるまで）
let usable = null; // 使えたモデル（2枚目からはこれだけを使う）

async function callModel(auth, project, model, prompt) {
  const url = `https://aiplatform.googleapis.com/v1/projects/${project}/locations/global/publishers/google/models/${model}:generateContent`;
  const token = await auth.getAccessToken();
  return fetch(url, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: JSON.stringify({
      contents: [{ role: "user", parts: [{ text: prompt }] }],
      generationConfig: { responseModalities: ["IMAGE"], imageConfig: { aspectRatio: "1:1" } },
    }),
    signal: AbortSignal.timeout(TIMEOUT_MS),
  });
}

/** 画像の中身を返す。 */
export function imageFromResponse(body) {
  const part = body.candidates?.[0]?.content?.parts?.find((p) => p.inlineData?.data);
  if (!part) throw new Error("画像が返りませんでした（安全フィルタで止められた可能性。prompt を変えてください）");
  return Buffer.from(part.inlineData.data, "base64");
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// 混雑・時間切れ・一時的なエラーは、同じモデルでもう1回だけやり直す
const RETRY_WAIT = [5_000];
const retryable = (status) => status === 429 || status >= 500;

/** 1つのモデルで1枚作る。本文を読み終えるまでを時間切れの対象にする。 */
async function generateWith(auth, project, model, prompt) {
  for (let attempt = 0; ; attempt++) {
    const again = async (why) => {
      console.log(`  … ${model}: ${why}。${RETRY_WAIT[attempt] / 1000}秒後にやり直します`);
      await sleep(RETRY_WAIT[attempt]);
    };
    try {
      const res = await callModel(auth, project, model, prompt);
      if (res.ok) return { ok: true, image: imageFromResponse(await res.json()) };
      const text = (await res.text()).slice(0, 300);
      if (retryable(res.status) && attempt < RETRY_WAIT.length) { await again(`HTTP ${res.status}`); continue; }
      return { ok: false, status: res.status, error: `HTTP ${res.status}: ${text}` };
    } catch (e) {
      if (attempt < RETRY_WAIT.length) { await again(e.message); continue; }
      return { ok: false, status: 0, error: e.message };
    }
  }
}

/** 使えたモデルを先に、だめなら残りのモデルで作る。 */
export async function generate(auth, project, prompt) {
  const order = usable ? [usable, ...MODELS.filter((m) => m !== usable)] : MODELS;
  const errors = [];
  for (const model of order) {
    const r = await generateWith(auth, project, model, prompt);
    if (r.ok) {
      if (usable !== model) console.log(`  使うモデル: ${model}`);
      usable = model;
      return r.image;
    }
    console.log(`  ${model} では作れませんでした（${r.error.slice(0, 120)}）。次のモデルを試します`);
    errors.push(`${model}: ${r.error.slice(0, 120)}`);
  }
  throw new Error(`どのモデルでも作れませんでした（${errors.join(" / ")}）`);
}

async function main() {
  const { values: args } = parseArgs({ options: { apply: { type: "boolean", default: false }, redo: { type: "string", default: "" } } });
  mkdirSync(OUT, { recursive: true });
  const urlsPath = OUT + "urls.json";
  const urls = existsSync(urlsPath) ? JSON.parse(readFileSync(urlsPath, "utf8")) : {};
  const redo = args.redo.split(",").map((k) => k.trim()).filter(Boolean);
  const unknown = redo.filter((k) => !items.some((it) => it.key === k));
  if (unknown.length) throw new Error(`知らない商品: ${unknown.join(", ")}`);
  if (redo.length && args.apply) {
    for (const k of redo) {
      if (existsSync(OUT + k + ".png")) renameSync(OUT + k + ".png", OUT + k + ".old.png"); // 前の画像は .old.png に残す
      delete urls[k];
    }
    writeFileSync(urlsPath, JSON.stringify(urls, null, 1));
    console.log(`作り直す商品: ${redo.join(", ")}（前の画像は out/<key>.old.png に残しました）`);
  }
  const toGenerate = items.filter((it) => redo.includes(it.key) || !existsSync(OUT + it.key + ".png"));
  const toUpload = items.filter((it) => redo.includes(it.key) || !urls[it.key]);
  console.log(`画像を生成する商品: ${toGenerate.length} 件（費用の目安 最大 $${(toGenerate.length * USD_PER_IMAGE).toFixed(2)}、約 ${Math.round(toGenerate.length * USD_PER_IMAGE * 150)} 円）`);
  console.log(`Storage に上げる商品: ${toUpload.length} 件 / 全 ${items.length} 件`);
  if (!args.apply) {
    console.log("確認だけです。--apply を付けると生成・アップロードします。");
    return;
  }
  const bucketName = process.env.IMAGE_BUCKET;
  if (!bucketName) throw new Error("IMAGE_BUCKET が空です");
  const project = process.env.GOOGLE_CLOUD_PROJECT || execSync("gcloud config get-value project", { encoding: "utf8" }).trim();
  const auth = new GoogleAuth({ scopes: ["https://www.googleapis.com/auth/cloud-platform"] });
  const bucket = new Storage().bucket(bucketName);
  let made = 0, failed = 0;
  for (const it of items) {
    if (failed >= 3 && failed > made) {
      console.log("失敗が続いているので止めます（上のエラーを確認してください。もう一度流すと、できた分の続きから再開します）");
      break;
    }
    try {
      const pngPath = OUT + it.key + ".png";
      if (!existsSync(pngPath)) {
        writeFileSync(pngPath, await generate(auth, project, it.prompt));
        made++;
        // 1分あたりの上限（150回）に余裕を持たせる
        await new Promise((r) => setTimeout(r, 500));
      }
      if (urls[it.key]) continue;
      const { main, thumb } = await toListingImages(readFileSync(pngPath));
      const put = async (buf) => {
        const path = `items/demo/${it.key}-${randomUUID()}.webp`;
        const token = randomUUID();
        await bucket.file(path).save(buf, {
          resumable: false,
          metadata: { contentType: "image/webp", cacheControl: "public, max-age=31536000, immutable", metadata: { firebaseStorageDownloadTokens: token } },
        });
        return downloadURL(bucketName, path, token);
      };
      urls[it.key] = { main: await put(main), thumb: await put(thumb), mainKB: Math.round(main.length / 1024), thumbKB: Math.round(thumb.length / 1024) };
      writeFileSync(urlsPath, JSON.stringify(urls, null, 1)); // 途中で止まっても、できた分は残す
      console.log(`  ok   ${it.key} ${it.title}: ${urls[it.key].mainKB}KB / 一覧用 ${urls[it.key].thumbKB}KB`);
    } catch (e) {
      failed++;
      console.log(`  fail ${it.key} ${it.title}: ${e.message}`);
    }
  }
  const sum = (k) => Object.values(urls).reduce((s, u) => s + u[k], 0);
  console.log(`\n生成: ${made} 枚（最大 $${(made * USD_PER_IMAGE).toFixed(2)}）/ 失敗: ${failed} 件 / 用意できた商品: ${Object.keys(urls).length} / ${items.length} 件`);
  console.log(`画像の合計: 本体 ${sum("mainKB")}KB、一覧用 ${sum("thumbKB")}KB`);
  if (failed) process.exitCode = 1;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  main().catch((e) => {
    console.error(e.message);
    process.exit(1);
  });
}
