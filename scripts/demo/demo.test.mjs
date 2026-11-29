import assert from "node:assert/strict";
import { test } from "node:test";
import sharp from "sharp";
import { items } from "./data.mjs";
import { toListingImages } from "./images.mjs";
import { ulid, validate } from "./seed.mjs";

test("デモデータに矛盾がない（出品者・カテゴリ・価格・取引・DM）", () => {
  const urls = Object.fromEntries(items.map((it) => [it.key, { main: "m", thumb: "t" }]));
  assert.deepEqual(validate(urls), []);
});

test("画像が無い商品があれば止める", () => {
  assert.ok(validate({}).some((e) => e.includes("画像がありません")));
});

test("ULID はサーバーと同じ形で、時刻順に並ぶ", () => {
  const a = ulid(Date.UTC(2026, 10, 1)), b = ulid(Date.UTC(2026, 10, 2));
  assert.match(a, /^[0-9A-HJKMNP-TV-Z]{26}$/);
  assert.ok(a.slice(0, 10) < b.slice(0, 10));
});

test("生成した画像を、出品と同じ本体（長辺1280px以下）と一覧用（480px）の WebP にする", async () => {
  const png = await sharp({ create: { width: 1024, height: 1024, channels: 3, noise: { type: "gaussian", mean: 128, sigma: 30 } } }).png().toBuffer();
  const { main, thumb } = await toListingImages(png);
  const [m, t] = await Promise.all([sharp(main).metadata(), sharp(thumb).metadata()]);
  assert.deepEqual([m.format, m.width, t.format, t.width], ["webp", 1024, "webp", 480]);
});

test("Gemini の応答から画像を取り出す（文字の part が先にあっても）", async () => {
  const { imageFromResponse } = await import("./images.mjs");
  const body = { candidates: [{ content: { parts: [{ text: "ok" }, { inlineData: { mimeType: "image/png", data: Buffer.from("abc").toString("base64") } }] } }] };
  assert.equal(imageFromResponse(body).toString(), "abc");
  assert.throws(() => imageFromResponse({ candidates: [] }), /画像が返りませんでした/);
});
