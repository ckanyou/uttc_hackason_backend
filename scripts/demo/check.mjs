// 生成した商品画像を確かめる。
//
//   node check.mjs            … out/<key>.png を検査し、一覧画像 out/sheet.jpg を作る
//   node check.mjs --online   … さらに out/urls.json の URL が本当に開けるか（Storage に上がっているか）も確かめる
//
// 検査すること:
//   - 画像がそろっているか、正方形か、小さすぎないか
//   - 真っ白・真っ黒・ほぼ単色（生成の失敗）になっていないか
//   - ほぼ同じ画像が2つ以上ないか（16×16 に縮めた色の差）
//   - （--online）URL が 200 で、WebP が返るか
import { existsSync, readFileSync } from "node:fs";
import { parseArgs } from "node:util";
import sharp from "sharp";
import { items } from "./data.mjs";

const OUT = new URL("./out/", import.meta.url).pathname;
const TILE = 240, LABEL = 28, COLS = 6;

/** 16×16 に縮めた色の並び。商品写真は白背景・中央配置が多く、白黒のハッシュでは見分けられないため色で比べる。 */
export async function fingerprint(buf) {
  return sharp(buf).removeAlpha().resize(16, 16, { fit: "fill" }).raw().toBuffer();
}
/** 2枚の違い（画素ごとの差の平均、0〜255）。小さいほど似ている。 */
export const difference = (a, b) => a.reduce((n, v, i) => n + Math.abs(v - b[i]), 0) / a.length;
const SAME = 4; // これ未満は「ほぼ同じ画像」

/** 1枚の検査。問題があれば理由の配列を返す。 */
export async function inspect(buf) {
  const problems = [];
  const meta = await sharp(buf).metadata();
  if (meta.width !== meta.height) problems.push(`正方形ではない（${meta.width}×${meta.height}）`);
  if (Math.min(meta.width, meta.height) < 480) problems.push(`小さすぎる（${meta.width}×${meta.height}、一覧用の480pxに足りない）`);
  const { channels } = await sharp(buf).stats();
  const spread = Math.max(...channels.slice(0, 3).map((c) => c.stdev));
  const mean = channels.slice(0, 3).reduce((s, c) => s + c.mean, 0) / 3;
  if (spread < 12) problems.push(`ほぼ単色（濃淡のばらつき ${spread.toFixed(1)}）`);
  else if (mean > 248) problems.push(`ほぼ真っ白（明るさ ${mean.toFixed(0)}）`);
  else if (mean < 8) problems.push(`ほぼ真っ黒（明るさ ${mean.toFixed(0)}）`);
  return { width: meta.width, height: meta.height, spread, mean, problems };
}

async function tile(buf, label) {
  const img = await sharp(buf).resize(TILE, TILE, { fit: "cover" }).toBuffer();
  const svg = `<svg width="${TILE}" height="${LABEL}"><rect width="100%" height="100%" fill="#222"/>` +
    `<text x="8" y="20" font-family="sans-serif" font-size="18" fill="#fff">${label}</text></svg>`;
  return sharp({ create: { width: TILE, height: TILE + LABEL, channels: 3, background: "#222" } })
    .composite([{ input: img, top: 0, left: 0 }, { input: Buffer.from(svg), top: TILE, left: 0 }])
    .png().toBuffer();
}

async function main() {
  const { values: args } = parseArgs({ options: { online: { type: "boolean", default: false } } });
  const rows = [], hashes = [], tiles = [];
  let bad = 0;
  for (const it of items) {
    const path = OUT + it.key + ".png";
    if (!existsSync(path)) {
      rows.push(`  なし ${it.key} ${it.title}`);
      bad++;
      tiles.push(await tile(await sharp({ create: { width: TILE, height: TILE, channels: 3, background: "#900" } }).png().toBuffer(), `${it.key} (none)`));
      continue;
    }
    const buf = readFileSync(path);
    const r = await inspect(buf);
    hashes.push({ key: it.key, fp: await fingerprint(buf) });
    tiles.push(await tile(buf, it.key));
    if (r.problems.length) bad++;
    rows.push(`  ${r.problems.length ? "要確認" : "ok    "} ${it.key} ${it.title}（${r.width}px, ${Math.round(buf.length / 1024)}KB）${r.problems.length ? "：" + r.problems.join("、") : ""}`);
  }
  console.log(rows.join("\n"));

  // ほぼ同じ画像
  const dups = [];
  for (let i = 0; i < hashes.length; i++)
    for (let j = i + 1; j < hashes.length; j++) {
      const d = difference(hashes[i].fp, hashes[j].fp);
      if (d < SAME) dups.push(`${hashes[i].key} と ${hashes[j].key}（差 ${d.toFixed(1)}）`);
    }
  console.log(dups.length ? `\nほぼ同じ画像: ${dups.join(" / ")}` : "\nほぼ同じ画像: なし");

  if (args.online) {
    const urls = existsSync(OUT + "urls.json") ? JSON.parse(readFileSync(OUT + "urls.json", "utf8")) : {};
    let ok = 0;
    const ng = [];
    for (const it of items) {
      for (const kind of ["main", "thumb"]) {
        const url = urls[it.key]?.[kind];
        if (!url) { ng.push(`${it.key}/${kind}: URL なし`); continue; }
        // Cloud Shell からの通信はときどき詰まるので、60秒待って1回だけやり直す
        const get = () => fetch(url, { signal: AbortSignal.timeout(60_000) }).catch((e) => ({ ok: false, status: e.message }));
        let res = await get();
        if (!res.ok) res = await get();
        const type = res.headers?.get("content-type");
        if (res.ok && type === "image/webp") ok++;
        else ng.push(`${it.key}/${kind}: ${res.status} ${type ?? ""}`);
      }
    }
    console.log(`\nStorage: 開けた ${ok} / ${items.length * 2}${ng.length ? "\n  " + ng.join("\n  ") : ""}`);
    bad += ng.length;
  }

  // 一覧画像（6列）。商品の key は画像の下に出る
  const rowsN = Math.ceil(tiles.length / COLS);
  await sharp({ create: { width: COLS * TILE, height: rowsN * (TILE + LABEL), channels: 3, background: "#222" } })
    .composite(tiles.map((input, i) => ({ input, left: (i % COLS) * TILE, top: Math.floor(i / COLS) * (TILE + LABEL) })))
    .jpeg({ quality: 80 })
    .toFile(OUT + "sheet.jpg");
  console.log(`\n一覧画像: out/sheet.jpg（${COLS}列×${rowsN}行）`);
  console.log(bad ? `要確認: ${bad} 件` : "すべて問題なし");
  if (bad) process.exitCode = 1;
}

if (import.meta.url === `file://${process.argv[1]}`) main().catch((e) => {
  console.error(e.message);
  process.exitCode = 1;
});
