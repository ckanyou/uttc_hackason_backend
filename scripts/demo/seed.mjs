// デモデータ（data.mjs）を本番の DB に入れる / 消す。画像は先に images.mjs で用意しておく（out/urls.json）。
//
//   node seed.mjs            … 確認だけ（データの検査と、入れる件数を出す。DB は読むだけ）
//   node seed.mjs --apply    … 入れる（1つのトランザクション。途中で失敗したら何も入らない）
//   node seed.mjs --clean    … デモデータだけを消す（firebase_uid が "demo:" で始まる人と、その人に関わるもの）
//
// 環境変数: MYSQL_HOST（既定 127.0.0.1）, MYSQL_PORT（既定 3307 = Cloud SQL Auth Proxy）, MYSQL_USER, MYSQL_PWD, MYSQL_DATABASE
import { existsSync, readFileSync } from "node:fs";
import { randomBytes } from "node:crypto";
import { parseArgs } from "node:util";
import mysql from "mysql2/promise";
import { CATEGORY, comments, conversations, follows, items, likes, transactions, users } from "./data.mjs";

const OUT = new URL("./out/", import.meta.url).pathname;
const CONDITIONS = new Set(["new", "like_new", "good", "fair", "poor", "bad"]);
const METHODS = new Set(["anonymous", "post", "courier", "undecided"]);
const PAYMENTS = new Set(["card", "convenience", "carrier", "bank"]);
const DEMO_UID = (key) => `demo:${key}`;
// デモの購入者の配送先（架空）
const ADDRESS = { name: "見本 太郎", postal: "1000001", prefecture: "東京都", address: "千代田区千代田1-1 デモハイツ101" };

// ---- ULID（時刻順に並ぶ ID。サーバーと同じ形: 時刻48bit＋乱数80bit を Crockford Base32 で26文字） ----
const B32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ";
export function ulid(ms) {
  let t = "";
  for (let i = 0, x = ms; i < 10; i++, x = Math.floor(x / 32)) t = B32[x % 32] + t;
  const r = randomBytes(16);
  let s = "";
  for (let i = 0; i < 16; i++) s += B32[r[i] % 32];
  return t + s;
}

/** データの検査。問題があれば理由の一覧を返す（DB に触る前に止めるため）。 */
export function validate(urls) {
  const errs = [];
  const userKeys = new Set(users.map((u) => u.key));
  const itemByKey = new Map(items.map((it) => [it.key, it]));
  if (userKeys.size !== users.length) errs.push("ユーザーの key が重複しています");
  if (itemByKey.size !== items.length) errs.push("商品の key が重複しています");
  for (const u of users) if ([...u.nickname].length > 20) errs.push(`${u.key}: ニックネームは20文字まで`);
  for (const it of items) {
    const at = `商品 ${it.key}`;
    if (!userKeys.has(it.seller)) errs.push(`${at}: 出品者 ${it.seller} がいません`);
    if (!CATEGORY[it.category]) errs.push(`${at}: カテゴリ ${it.category} がありません`);
    if (!(it.price >= 300 && it.price <= 9999999)) errs.push(`${at}: 価格は300〜9,999,999円`);
    if ([...it.title].length > 80) errs.push(`${at}: 商品名は80文字まで`);
    if (!CONDITIONS.has(it.condition)) errs.push(`${at}: 状態 ${it.condition}`);
    if (!METHODS.has(it.method)) errs.push(`${at}: 配送の方法 ${it.method}`);
    if (it.method === "anonymous" && it.payer !== "seller") errs.push(`${at}: 匿名配送は送料込みのときだけ`);
    if (urls && !urls[it.key]) errs.push(`${at}: 画像がありません（images.mjs --apply を先に）`);
  }
  const traded = new Set();
  for (const t of transactions) {
    const it = itemByKey.get(t.item);
    if (!it) { errs.push(`取引 ${t.item}: 商品がありません`); continue; }
    if (traded.has(t.item)) errs.push(`取引 ${t.item}: 同じ商品に2つの取引`);
    traded.add(t.item);
    if (t.buyer === it.seller) errs.push(`取引 ${t.item}: 出品者と購入者が同じ`);
    if (!PAYMENTS.has(t.payment)) errs.push(`取引 ${t.item}: 支払い方法 ${t.payment}`);
    if (!["completed", "paid"].includes(t.status)) errs.push(`取引 ${t.item}: 状態 ${t.status}`);
    if (t.ageH >= it.ageH) errs.push(`取引 ${t.item}: 出品より前に取引しています`);
  }
  for (const c of comments) if (!itemByKey.has(c.item) || !userKeys.has(c.user)) errs.push(`コメント ${c.item}: 商品か人がいません`);
  for (const [item, ...who] of likes) {
    for (const u of who) if (u === itemByKey.get(item)?.seller) errs.push(`いいね ${item}: 自分の商品に ${u}`);
  }
  for (const [a, ...bs] of follows) for (const b of bs) if (a === b || !userKeys.has(b)) errs.push(`フォロー ${a}→${b}`);
  for (const c of conversations) {
    const it = itemByKey.get(c.item);
    if (!it || c.buyer === it.seller) errs.push(`DM ${c.item}: 商品がないか、出品者自身`);
    for (const [from] of c.messages) if (from !== c.buyer && from !== it?.seller) errs.push(`DM ${c.item}: 当事者でない ${from}`);
  }
  return errs;
}

async function connect() {
  return mysql.createConnection({
    host: process.env.MYSQL_HOST ?? "127.0.0.1",
    port: Number(process.env.MYSQL_PORT ?? 3307),
    user: process.env.MYSQL_USER ?? "root",
    password: process.env.MYSQL_PWD,
    database: process.env.MYSQL_DATABASE,
    dateStrings: false,
    timezone: "Z",
  });
}

async function demoIDs(db) {
  const [u] = await db.query(`SELECT id FROM users WHERE firebase_uid LIKE 'demo:%'`);
  const U = u.map((r) => r.id);
  if (U.length === 0) return { U, I: [] };
  const [i] = await db.query(`SELECT id FROM items WHERE seller_id IN (?)`, [U]);
  return { U, I: i.map((r) => r.id) };
}

async function clean(db) {
  const { U, I } = await demoIDs(db);
  if (U.length === 0) return console.log("デモデータはありません。");
  const I2 = I.length ? I : ["-"]; // IN () を空にしない
  await db.beginTransaction();
  try {
    const run = async (label, sql, args) => {
      const [r] = await db.query(sql, args);
      console.log(`  ${label}: ${r.affectedRows} 行`);
    };
    await run("DM", `DELETE FROM conversations WHERE item_id IN (?) OR buyer_id IN (?) OR seller_id IN (?)`, [I2, U, U]);
    const txWhere = `item_id IN (?) OR buyer_id IN (?) OR seller_id IN (?)`;
    await run("取引コメント", `DELETE FROM reviews WHERE reviewer_id IN (?) OR reviewee_id IN (?) OR transaction_id IN (SELECT id FROM (SELECT id FROM transactions WHERE ${txWhere}) t)`, [U, U, I2, U, U]);
    await run("取引", `DELETE FROM transactions WHERE ${txWhere}`, [I2, U, U]);
    await run("コメント", `DELETE FROM comments WHERE item_id IN (?) OR user_id IN (?)`, [I2, U]);
    await run("いいね", `DELETE FROM likes WHERE item_id IN (?) OR user_id IN (?)`, [I2, U]);
    await run("フォロー", `DELETE FROM follows WHERE follower_id IN (?) OR followee_id IN (?)`, [U, U]);
    await run("ブロック", `DELETE FROM blocks WHERE blocker_id IN (?) OR blocked_id IN (?)`, [U, U]);
    await run("通報", `DELETE FROM reports WHERE reporter_id IN (?) OR target_id IN (?) OR target_id IN (?)`, [U, U, I2]);
    await run("お知らせ", `DELETE FROM notifications WHERE user_id IN (?) OR JSON_UNQUOTE(JSON_EXTRACT(payload, '$.itemId')) IN (?)`, [U, I2]);
    await run("商品（画像の行も）", `DELETE FROM items WHERE seller_id IN (?)`, [U]);
    await run("ユーザー", `DELETE FROM users WHERE id IN (?)`, [U]);
    await db.commit();
    console.log("デモデータを消しました（Storage の画像は残します。次に入れるときに使い回します）。");
  } catch (e) {
    await db.rollback();
    throw e;
  }
}

async function apply(db, urls) {
  const now = Date.now();
  const at = (ageH) => new Date(now - ageH * 3600_000);
  const uid = {}, iid = {};
  const rows = { users: [], items: [], images: [], tx: [], reviews: [], comments: [], likes: [], follows: [], conv: [], msgs: [] };
  // ユーザーは、いちばん古い出品より前に登録したことにする
  const oldest = Math.max(...items.map((i) => i.ageH)) + 24;
  users.forEach((u, n) => {
    const t = at(oldest + n);
    uid[u.key] = ulid(t.getTime());
    rows.users.push([uid[u.key], DEMO_UID(u.key), u.nickname, "", u.bio, t]);
  });
  const txByItem = new Map(transactions.map((t) => [t.item, t]));
  const likeCount = new Map(likes.map(([item, ...who]) => [item, who.length]));
  for (const it of items) {
    const t = at(it.ageH);
    iid[it.key] = ulid(t.getTime());
    const tx = txByItem.get(it.key);
    const status = !tx ? "on_sale" : tx.status === "completed" ? "sold" : "trading";
    rows.items.push([iid[it.key], uid[it.seller], CATEGORY[it.category], it.title, it.description, it.price, it.condition, status,
      likeCount.get(it.key) ?? 0, it.payer, it.method, t, tx ? at(tx.ageH) : t]);
    rows.images.push([iid[it.key], 0, urls[it.key].main], [iid[it.key], 255, urls[it.key].thumb]);
  }
  for (const tx of transactions) {
    const it = items.find((i) => i.key === tx.item);
    const t = at(tx.ageH), id = ulid(t.getTime());
    rows.tx.push([id, iid[it.key], uid[tx.buyer], uid[it.seller], it.price, tx.status, tx.payment, "shipping", it.method,
      ADDRESS.name, ADDRESS.postal, ADDRESS.prefecture, ADDRESS.address, t, t]);
    if (tx.reviews) {
      const rt = at(Math.max(tx.ageH - 48, 0.1));
      rows.reviews.push([ulid(rt.getTime()), id, uid[tx.buyer], uid[it.seller], tx.reviews.buyer, rt]);
      rows.reviews.push([ulid(rt.getTime() + 1000), id, uid[it.seller], uid[tx.buyer], tx.reviews.seller, new Date(rt.getTime() + 1000)]);
    }
  }
  for (const c of comments) {
    const t = at(c.ageH);
    rows.comments.push([ulid(t.getTime()), iid[c.item], uid[c.user], c.body, t]);
  }
  for (const [item, ...who] of likes) {
    const base = items.find((i) => i.key === item).ageH;
    who.forEach((u, n) => rows.likes.push([uid[u], iid[item], at(base * (0.8 - n * 0.1))]));
  }
  for (const [a, ...bs] of follows) bs.forEach((b, n) => rows.follows.push([uid[a], uid[b], at(oldest - n)]));
  for (const c of conversations) {
    const it = items.find((i) => i.key === c.item);
    const step = 0.1; // 6分おき
    const first = at(c.ageH + step * c.messages.length);
    const id = ulid(first.getTime());
    c.messages.forEach(([from, body], n) => {
      const t = new Date(first.getTime() + n * step * 3600_000);
      rows.msgs.push([ulid(t.getTime()), id, uid[from], body, t]);
    });
    const [lastFrom, lastBody] = c.messages.at(-1);
    const lastAt = rows.msgs.at(-1)[4];
    rows.conv.push([id, iid[it.key], uid[c.buyer], uid[it.seller], [...lastBody].slice(0, 100).join(""), uid[lastFrom], lastAt, lastAt, lastAt, first]);
  }

  await db.beginTransaction();
  try {
    const ins = async (label, sql, values) => {
      if (values.length === 0) return;
      const [r] = await db.query(sql, [values]);
      console.log(`  ${label}: ${r.affectedRows} 行`);
    };
    await ins("ユーザー", `INSERT INTO users (id, firebase_uid, nickname, avatar_url, bio, created_at) VALUES ?`, rows.users);
    await ins("商品", `INSERT INTO items (id, seller_id, category_id, title, description, price, item_condition, status, like_count, shipping_payer, shipping_method, created_at, updated_at) VALUES ?`, rows.items);
    await ins("商品の画像（本体と一覧用）", `INSERT INTO item_images (item_id, position, url) VALUES ?`, rows.images);
    await ins("取引", `INSERT INTO transactions (id, item_id, buyer_id, seller_id, price, status, payment_method, handover_method, shipping_method, ship_name, ship_postal, ship_prefecture, ship_address, created_at, updated_at) VALUES ?`, rows.tx);
    await ins("取引コメント", `INSERT INTO reviews (id, transaction_id, reviewer_id, reviewee_id, comment, created_at) VALUES ?`, rows.reviews);
    await ins("コメント", `INSERT INTO comments (id, item_id, user_id, body, created_at) VALUES ?`, rows.comments);
    await ins("いいね", `INSERT INTO likes (user_id, item_id, created_at) VALUES ?`, rows.likes);
    await ins("フォロー", `INSERT INTO follows (follower_id, followee_id, created_at) VALUES ?`, rows.follows);
    await ins("DM（会話）", `INSERT INTO conversations (id, item_id, buyer_id, seller_id, last_message, last_sender_id, last_message_at, buyer_read_at, seller_read_at, created_at) VALUES ?`, rows.conv);
    await ins("DM（メッセージ）", `INSERT INTO messages (id, conversation_id, sender_id, body, created_at) VALUES ?`, rows.msgs);
    await db.commit();
  } catch (e) {
    await db.rollback();
    throw e;
  }
  return rows;
}

async function main() {
  const { values: args } = parseArgs({ options: { apply: { type: "boolean", default: false }, clean: { type: "boolean", default: false } } });
  const urlsPath = OUT + "urls.json";
  const urls = existsSync(urlsPath) ? JSON.parse(readFileSync(urlsPath, "utf8")) : null;
  if (args.clean) {
    const db = await connect();
    try { await clean(db); } finally { await db.end(); }
    return;
  }
  const errs = validate(urls ?? {});
  if (errs.length) {
    console.log("データに問題があります:\n" + errs.map((e) => "  - " + e).join("\n"));
    process.exitCode = 1;
    return;
  }
  const onSale = items.length - transactions.length;
  console.log(`入れるもの: ユーザー ${users.length} 人 / 商品 ${items.length} 件（出品中 ${onSale}・取引中 ${transactions.filter((t) => t.status === "paid").length}・取引完了 ${transactions.filter((t) => t.status === "completed").length}）`);
  console.log(`          コメント ${comments.length} / いいね ${likes.reduce((s, l) => s + l.length - 1, 0)} / フォロー ${follows.reduce((s, f) => s + f.length - 1, 0)} / DM ${conversations.length} 件`);
  const db = await connect();
  try {
    const { U } = await demoIDs(db);
    if (U.length) {
      console.log(`すでにデモデータ（${U.length} 人）が入っています。入れ直すときは先に --clean してください。`);
      process.exitCode = 1;
      return;
    }
    if (!args.apply) return console.log("確認だけです。--apply を付けると入れます。");
    await apply(db, urls);
    console.log("入れました。さがすの画面を開いて確かめてください。");
  } finally {
    await db.end();
  }
}

if (import.meta.url === `file://${process.argv[1]}`) {
  main().catch((e) => {
    console.error(e.message);
    process.exit(1);
  });
}
