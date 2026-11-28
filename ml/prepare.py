"""MerRec の行動ログ（1行=1つの操作）を、1行=1商品の表にまとめる。

使い方:
    python ml/prepare.py --data C:/Users/hirom/merrec --out ml/work/items.parquet

1つの商品について、最初に見られた時刻・価格・カテゴリ・状態・送料をどちらが払うか、と
「購入完了（buy_comp）まで進んだか」をまとめる。出品の時点で分かる項目だけを特徴量にする
（閲覧数やいいね数は、出品した瞬間には分からないので使わない）。
"""
import argparse
import glob
import os

import numpy as np
import pandas as pd

from common import COLUMNS, MAX_PRICE_USD, MIN_ITEMS_PER_CATEGORY, MIN_PRICE_USD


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
    intent_ids = set(ev.loc[ev["event_id"].isin(["item_add_to_cart_tap", "offer_make", "buy_start", "buy_comp"]), "item_id"].unique())
    items["intent"] = items.index.isin(intent_ids).astype(int)
    items["seller_pays"] = (items["shipper"].astype(str).str.lower() == "seller").astype(int)
    items = items[(items["price"] >= MIN_PRICE_USD) & (items["price"] <= MAX_PRICE_USD)]
    items = items[items["condition"].isin([1, 2, 3, 4, 5])]
    counts = items["c0"].value_counts()
    items = items[items["c0"].isin(counts[counts >= MIN_ITEMS_PER_CATEGORY].index)]
    items["log_price"] = np.log(items["price"])
    return items.reset_index()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", required=True, help="MerRec の parquet があるフォルダ")
    ap.add_argument("--out", default="ml/work/items.parquet")
    ap.add_argument("--limit", type=int, default=None, help="読むファイルの数（試すとき用）")
    a = ap.parse_args()
    ev = load(a.data, a.limit)
    print(f"events: {len(ev):,}  event types: {ev['event_id'].value_counts().to_dict()}")
    items = to_items(ev)
    os.makedirs(os.path.dirname(a.out), exist_ok=True)
    items.to_parquet(a.out, index=False)
    print(f"items: {len(items):,}  sold rate: {items['sold'].mean():.3%}  intent rate: {items['intent'].mean():.3%}")
    print(items.groupby("c0").agg(n=("sold", "size"), sold=("sold", "mean"), median_usd=("price", "median")).sort_values("n", ascending=False))


if __name__ == "__main__":
    main()
