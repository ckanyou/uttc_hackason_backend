"""MerRec の行動ログ（1行=1つの操作）を、学習用の2つの表にまとめる。

使い方:
    python ml/prepare.py --data C:/Users/hirom/merrec

  ml/work/items.parquet  1行=1商品（価格の分布の学習に使う）
  ml/work/views.parquet  1行=「ある人がある商品を見た」（売れやすさの学習に使う）

1つの商品について、最初に見られた時刻・価格・カテゴリ・状態・送料をどちらが払うか、と
「購入完了（buy_comp）まで進んだか」をまとめる。出品の時点で分かる項目だけを特徴量にする
（閲覧数やいいね数は、出品した瞬間には分からないので使わない）。
"""
import argparse
import glob
import os

import numpy as np
import pandas as pd

from common import COLUMNS, INTENT_EVENTS, MAX_PRICE_USD, MIN_ITEMS_PER_CATEGORY, MIN_PRICE_USD


def load(data_dir: str, limit: int | None) -> pd.DataFrame:
    files = sorted(glob.glob(os.path.join(data_dir, "**", "*.parquet"), recursive=True))
    if limit:
        files = files[:limit]
    if not files:
        raise SystemExit(f"parquet が見つかりません: {data_dir}")
    print(f"{len(files)} files")
    parts = []
    for f in files:
        df = pd.read_parquet(f, columns=COLUMNS)
        parts.append(df)
        print(f"  {os.path.basename(f)}: {len(df):,} rows")
    return pd.concat(parts, ignore_index=True)


def to_items(ev: pd.DataFrame) -> pd.DataFrame:
    ev = ev.dropna(subset=["item_id", "price", "c0_name", "item_condition_id"])
    ev = ev.sort_values("stime")
    g = ev.groupby("item_id", sort=False)
    items = g.agg(
        first_seen=("stime", "first"),
        price=("price", "first"),
        c0=("c0_name", "first"),
        condition=("item_condition_id", "first"),
        shipper=("shipper_name", "first"),
        events=("event_id", "size"),
    )
    # 購入完了まで進んだ商品（数百万商品でも速いよう、集合で引く）
    sold_ids = set(ev.loc[ev["event_id"] == "buy_comp", "item_id"].unique())
    items["sold"] = items.index.isin(sold_ids).astype(int)
    # 購入につながる行動（カート・値下げの申し出・購入開始・購入完了）が1つでもあったか。
    # 購入完了だけだと 0.2% ほどしかなく学習が不安定なので、学習のラベルはこちらを使う（sold でも評価する）
    intent_ids = set(ev.loc[ev["event_id"].isin(INTENT_EVENTS), "item_id"].unique())
    items["intent"] = items.index.isin(intent_ids).astype(int)
    items["seller_pays"] = (items["shipper"].astype(str).str.lower() == "seller").astype(int)
    items = items[(items["price"] >= MIN_PRICE_USD) & (items["price"] <= MAX_PRICE_USD)]
    items = items[items["condition"].isin([1, 2, 3, 4, 5])]
    counts = items["c0"].value_counts()
    items = items[items["c0"].isin(counts[counts >= MIN_ITEMS_PER_CATEGORY].index)]
    items["log_price"] = np.log(items["price"])
    return items.reset_index()


def to_views(ev: pd.DataFrame) -> pd.DataFrame:
    """1行=「ある人がある商品を初めて見た」。その人が同じ商品で購入につながる行動をしたかをラベルにする。

    商品単位のラベル（items の intent）は「何回見られたか」に強く引っぱられる（このデータでは7割の商品が1回しか
    見られておらず、その中で購入につながる行動は 0.1%。11回以上見られた商品では 56%）。見られた回数は出品の
    時点では分からないので、「1回見られたときに、買う方へ進む確率」を学ぶ方が、画面の「売れやすさ」の意味に合う。
    """
    ev = ev.dropna(subset=["user_id", "item_id", "price", "c0_name", "item_condition_id"])
    v = ev[ev["event_id"] == "item_view"].sort_values("stime")
    views = v.groupby(["user_id", "item_id"], sort=False).agg(
        t=("stime", "first"), price=("price", "first"), c0=("c0_name", "first"),
        condition=("item_condition_id", "first"), shipper=("shipper_name", "first"),
    ).reset_index()
    pos = ev.loc[ev["event_id"].isin(INTENT_EVENTS), ["user_id", "item_id"]].drop_duplicates().assign(intent=1)
    sold = ev.loc[ev["event_id"] == "buy_comp", ["user_id", "item_id"]].drop_duplicates().assign(sold=1)
    views = views.merge(pos, how="left").merge(sold, how="left").fillna({"intent": 0, "sold": 0})
    views[["intent", "sold"]] = views[["intent", "sold"]].astype(int)
    views["seller_pays"] = (views["shipper"].astype(str).str.lower() == "seller").astype(int)
    views = views[(views["price"] >= MIN_PRICE_USD) & (views["price"] <= MAX_PRICE_USD) & views["condition"].isin([1, 2, 3, 4, 5])]
    counts = views["c0"].value_counts()
    views = views[views["c0"].isin(counts[counts >= MIN_ITEMS_PER_CATEGORY].index)]
    views["log_price"] = np.log(views["price"])
    return views.sort_values("t").reset_index(drop=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", required=True, help="MerRec の parquet があるフォルダ")
    ap.add_argument("--out", default="ml/work/items.parquet")
    ap.add_argument("--views", default="ml/work/views.parquet")
    ap.add_argument("--limit", type=int, default=None, help="読むファイルの数（試すとき用）")
    a = ap.parse_args()
    ev = load(a.data, a.limit)
    print(f"events: {len(ev):,}  event types: {ev['event_id'].value_counts().to_dict()}")
    items = to_items(ev)
    os.makedirs(os.path.dirname(a.out), exist_ok=True)
    items.to_parquet(a.out, index=False)
    print(f"items: {len(items):,}  sold rate: {items['sold'].mean():.3%}  intent rate: {items['intent'].mean():.3%}")
    views = to_views(ev)
    views.to_parquet(a.views, index=False)
    print(f"views: {len(views):,}  people: {views['user_id'].nunique():,}  intent rate per view: {views['intent'].mean():.3%}")
    print(items.groupby("c0").agg(n=("sold", "size"), sold=("sold", "mean"), median_usd=("price", "median")).sort_values("n", ascending=False))


if __name__ == "__main__":
    main()
