"""MerRec と同じ列の合成データを作る（本物のデータが無いところで、仕組みが最後まで動くかを試す用）。"""
import os
import sys

import numpy as np
import pandas as pd

out = sys.argv[1] if len(sys.argv) > 1 else "ml/work/synthetic"
os.makedirs(out, exist_ok=True)
rng = np.random.default_rng(1)
cats = {"Women": 25, "Men": 30, "Electronics": 80, "Home": 30, "Toys & Collectibles": 20, "Beauty": 15, "Kids": 15, "Sports & Outdoors": 35}
rows = []
n_items = 60000
names = list(cats)
for item in range(n_items):
    c = names[rng.integers(len(names))]
    base = cats[c] * np.exp(rng.normal(0, 0.6))
    cond = int(rng.integers(1, 6))
    seller = rng.random() < 0.6
    rel = np.log(base / cats[c])
    p_sold = 1 / (1 + np.exp(-(-2.2 - 1.2 * rel + 0.5 * seller - 0.15 * (cond - 1))))
    t0 = pd.Timestamp("2023-05-01") + pd.Timedelta(seconds=int(rng.integers(0, 30 * 86400)))
    n_ev = int(rng.integers(1, 6))
    for k in range(n_ev):
        rows.append((item, t0 + pd.Timedelta(minutes=k), "item_view", base, c, cond, "Seller" if seller else "Buyer"))
    if rng.random() < p_sold:
        rows.append((item, t0 + pd.Timedelta(minutes=n_ev + 1), "buy_comp", base, c, cond, "Seller" if seller else "Buyer"))
df = pd.DataFrame(rows, columns=["item_id", "stime", "event_id", "price", "c0_name", "item_condition_id", "shipper_name"])
df = df.sample(frac=1, random_state=0).reset_index(drop=True)
for i in range(3):
    df.iloc[i::3].to_parquet(os.path.join(out, f"{i:012d}.parquet"), index=False)
print(len(df), "rows")
