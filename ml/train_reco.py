"""おすすめ: セッションの中の「次に見る商品」から、カテゴリの移り変わりと価格の近さを学ぶ。

使い方:
    python ml/train_reco.py --data C:/Users/hirom/merrec

1つのセッションで続けて見た2つの商品（a → b）の組から、
  P(b のカテゴリ | a のカテゴリ)   … カテゴリの移り変わり（マルコフ連鎖。足し1で平滑化）
  log(b の価格) - log(a の価格)     … 価格の差の広がり（同じカテゴリ・違うカテゴリで別々の正規分布）
を学ぶ。商品の点数は  log P(カテゴリ) + log N(価格の差; 0, σ)。アプリでは、いいね・購入・問い合わせをした
商品を手がかりに、出品中の商品へ点数を付けて並べる。

評価（時間で分ける: 最初の 80% で学習、残りで試す）:
  - 次に見るカテゴリの的中率（上位1・上位3）。人気のカテゴリ順に当てる方法と比べる
  - 次に見た商品を、テスト期間の商品から無作為に選んだ 99 個に混ぜて並べたときの上位10件に入る割合（HitRate@10）
出力: internal/ml/models/reco.json, ml/results/reco.json
"""
import argparse
import glob
import json
import os

import numpy as np
import pandas as pd


def load_pairs(data: str) -> pd.DataFrame:
    files = sorted(glob.glob(os.path.join(data, "**", "*.parquet"), recursive=True))
    ev = pd.concat([pd.read_parquet(f, columns=["session_id", "stime", "event_id", "item_id", "c0_name", "price"]) for f in files])
    ev = ev[(ev["event_id"] == "item_view") & ev["c0_name"].notna() & (ev["price"] >= 3) & (ev["price"] <= 2000)]
    ev = ev.sort_values(["session_id", "stime"])
    nxt = ev.groupby("session_id").shift(-1)
    pairs = pd.DataFrame({
        "t": ev["stime"].values, "a_cat": ev["c0_name"].values, "a_lp": np.log(ev["price"].values), "a_item": ev["item_id"].values,
        "b_cat": nxt["c0_name"].values, "b_lp": np.log(nxt["price"].values), "b_item": nxt["item_id"].values,
    }).dropna()
    return pairs[pairs["a_item"] != pairs["b_item"]].sort_values("t").reset_index(drop=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", required=True)
    ap.add_argument("--model", default="internal/ml/models/reco.json")
    ap.add_argument("--results", default="ml/results/reco.json")
    a = ap.parse_args()
    pairs = load_pairs(a.data)
    cut = int(len(pairs) * 0.8)
    train, test = pairs.iloc[:cut], pairs.iloc[cut:]
    cats = sorted(set(train["a_cat"]) | set(train["b_cat"]))
    ix = {c: i for i, c in enumerate(cats)}
    test = test[test["a_cat"].isin(ix) & test["b_cat"].isin(ix)]

    # カテゴリの移り変わり（足し1で平滑化）
    cnt = np.ones((len(cats), len(cats)))
    np.add.at(cnt, (train["a_cat"].map(ix).values, train["b_cat"].map(ix).values), 1)
    trans = cnt / cnt.sum(axis=1, keepdims=True)
    pop = np.bincount(train["b_cat"].map(ix).values, minlength=len(cats)) / len(train)

    # 価格の差の広がり（同じカテゴリ・違うカテゴリ）
    d = train["b_lp"] - train["a_lp"]
    same = train["a_cat"] == train["b_cat"]
    sigma_same, sigma_cross = float(d[same].std()), float(d[~same].std())

    def score(a_cat, a_lp, b_cat, b_lp):
        sg = np.where(a_cat == b_cat, sigma_same, sigma_cross)
        return np.log(trans[a_cat, b_cat]) - 0.5 * ((b_lp - a_lp) / sg) ** 2 - np.log(sg)

    # 評価1: 次のカテゴリ
    ta, tb = test["a_cat"].map(ix).values, test["b_cat"].map(ix).values
    top = np.argsort(-trans[ta], axis=1)
    pop_rank = np.argsort(-pop)
    res = {
        "pairs": {"train": int(len(train)), "test": int(len(test))},
        "sigma_log_price": {"same_category": sigma_same, "different_category": sigma_cross},
        "next_category_top1": {"markov": float((top[:, 0] == tb).mean()), "popularity": float((pop_rank[0] == tb).mean())},
        "next_category_top3": {"markov": float((top[:, :3] == tb[:, None]).any(1).mean()), "popularity": float(np.isin(tb, pop_rank[:3]).mean())},
    }
    # 評価2: 次に見た商品を 99 個の無作為な商品に混ぜたときの HitRate@10
    rng = np.random.default_rng(0)
    sample = test.sample(min(20000, len(test)), random_state=0)
    pool_cat, pool_lp = test["b_cat"].map(ix).values, test["b_lp"].values
    hits = {"model": 0, "category_only": 0, "price_only": 0, "popularity": 0}
    for r in sample.itertuples():
        neg = rng.integers(0, len(pool_cat), 99)
        cc = np.concatenate([[ix[r.b_cat]], pool_cat[neg]])
        lp = np.concatenate([[r.b_lp], pool_lp[neg]])
        ac = ix[r.a_cat]
        variants = {
            "model": score(ac, r.a_lp, cc, lp),
            "category_only": np.log(trans[ac, cc]),
            "price_only": -np.abs(lp - r.a_lp),
            "popularity": np.log(pop[cc]),
        }
        for k, s in variants.items():
            hits[k] += int((s > s[0]).sum() + 0.5 * ((s == s[0]).sum() - 1) < 10)  # 同点は半分に数える
    res["hit_rate_at_10_of_100"] = {k: v / len(sample) for k, v in hits.items()}
    res["hit_rate_at_10_random"] = 0.10
    print(json.dumps(res, indent=1))
    model = {"version": 1, "trained_on": "MerRec 2023 (Mercari US, CC BY-NC 4.0)", "categories": cats,
             "logTrans": np.log(trans).round(5).tolist(), "sigmaSame": sigma_same, "sigmaCross": sigma_cross,
             "hitRate10": res["hit_rate_at_10_of_100"]["model"]}
    for path, obj in [(a.model, model), (a.results, res)]:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            json.dump(obj, f, indent=None if path == a.model else 1)


if __name__ == "__main__":
    main()
