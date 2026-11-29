import assert from "node:assert/strict";
import { test } from "node:test";
import sharp from "sharp";
import { downloadURL, isOwnImage, makeThumbnail, THUMB_EDGE } from "./backfill.mjs";

test("長辺 480px 以下の WebP にし、位置情報を残さない", async () => {
  const src = await sharp({ create: { width: 1280, height: 960, channels: 3, noise: { type: "gaussian", mean: 128, sigma: 40 } } })
    .jpeg().withMetadata({ exif: { IFD0: { Copyright: "test" } } }).toBuffer();
  const out = await makeThumbnail(src);
  const m = await sharp(out).metadata();
  assert.equal(m.format, "webp");
  assert.equal(Math.max(m.width, m.height), THUMB_EDGE);
  assert.equal(m.width / m.height, 4 / 3);
  assert.equal(m.exif, undefined);
  assert.ok(out.length < src.length / 3, `${out.length} vs ${src.length}`);
});

test("小さい画像は大きくしない", async () => {
  const src = await sharp({ create: { width: 300, height: 200, channels: 3, background: "#888" } }).png().toBuffer();
  const m = await sharp(await makeThumbnail(src)).metadata();
  assert.deepEqual([m.width, m.height], [300, 200]);
});

test("自分のバケットの画像だけを読む", () => {
  assert.ok(isOwnImage("https://firebasestorage.googleapis.com/v0/b/my.app/o/items%2Fa.webp?alt=media", "my.app"));
  assert.ok(!isOwnImage("https://firebasestorage.googleapis.com/v0/b/other.app/o/x", "my.app"));
  assert.ok(!isOwnImage("https://placehold.co/600x600.webp", "my.app"));
});

test("Firebase の URL の形", () => {
  assert.equal(downloadURL("my.app", "items/u1/a b.webp", "t"),
    "https://firebasestorage.googleapis.com/v0/b/my.app/o/items%2Fu1%2Fa%20b.webp?alt=media&token=t");
});
