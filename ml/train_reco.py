"""おすすめ: セッションの中の「次に見る商品」から、何が次に見られやすいかを学ぶ。

使い方:
    python ml/train_reco.py --data C:/Users/hirom/merrec

1つのセッションで続けて見た2つの商品（a → b）の組から、次の4つを学ぶ（どれもアプリの商品にもある項目）。
  カテゴリ  P(b のカテゴリ | a のカテゴリ) ÷ P(b のカテゴリ)   … 移り変わり（マルコフ連鎖, 足し1で平滑化）
  価格      カテゴリごとに標準化した対数価格の、a と b の相関（同じカテゴリ / 違うカテゴリで別々）
  状態      P(b の状態 | a の状態) ÷ P(b の状態)
  送料      P(b の送料の負担 | a の送料の負担) ÷ P(b の送料の負担)
v2（11/29〜）は、どれも「全体の割合で割った比（lift）」にした。v1 は P(カテゴリ | a) そのものを使ったので、
もともと商品の多いカテゴリ（Women など）が何を見た人にも上に来やすかった。候補の商品は出品中の商品全体から
選ばれるので、「全体よりどれだけ見られやすいか」で比べる方が筋が通る。
4つの重みは、学習期間の最後の 10% で「本当に次に見た商品 1 個 対 無作為な商品 5 個」をロジスティック回帰で
見分けて決める。手がかりが複数あるときは「重み × 確率」の和（log-sum-exp）にする。

評価（時間で分ける: 最初の 80% で学習、残りで試す）:
  - 次に見るカテゴリの的中率（上位1・上位3）。人気のカテゴリ順に当てる方法と比べる
  - 次に見た商品を、テスト期間の商品から無作為に選んだ 99 個に混ぜて並べたときの上位10件に入る割合（HitRate@10）と
    順位の逆数の平均（MRR）。v1・カテゴリだけ・価格だけと比べる。直前の3つまでを手がかりにした場合も測る
出力: internal/ml/models/reco.json, ml/results/reco.json, internal/ml/testdata/reco_cases.json
"""
import argparse
import glob
import json
import os

import numpy as np
import pandas as pd
from sklearn.linear_model import LogisticRegression

PARTS = ["category", "price", "condition", "shipping"]
HISTORY_WEIGHTS = [1.0, 0.5, 0.25]  # 直前・その前・さらに前（評価で「手がかりが複数」の場合を試す）


def load_pairs(data: str) -> pd.DataFrame:
    files = sorted(glob.glob(os.path.join(data, "**", "*.parquet"), recursive=True))
    cols = ["session_id", "stime", "event_id", "item_id", "c0_name", "price", "item_condition_id", "shipper_name"]
    ev = pd.concat([pd.read_parquet(f, columns=cols) for f in files])
    ev = ev[(ev["event_id"] == "item_view") & ev["c0_name"].notna() & (ev["price"] >= 3) & (ev["price"] <= 2000)
            & ev["item_condition_id"].isin([1, 2, 3, 4, 5])]
    ev = ev.sort_values(["session_id", "stime"])
    ev["sp"] = (ev["shipper_name"].astype(str).str.lower() == "seller").astype(int)
    g = ev.groupby("session_id")
    nxt, p1, p2 = g.shift(-1), g.shift(1), g.shift(2)
    lp = lambda s: np.log(s.astype(float).values)
    pairs = pd.DataFrame({
        "t": ev["stime"].values,
        "a_cat": ev["c0_name"].values, "a_lp": lp(ev["price"]), "a_cond": ev["item_condition_id"].values, "a_sp": ev["sp"].values,
        "a_item": ev["item_id"].values,
        # 評価で「直前の3つまで」を手がかりにするため、その前の2つも持っておく
        "p1_cat": p1["c0_name"].values, "p1_lp": lp(p1["price"]), "p1_cond": p1["item_condition_id"].values, "p1_sp": p1["sp"].values,
        "p2_cat": p2["c0_name"].values, "p2_lp": lp(p2["price"]), "p2_cond": p2["item_condition_id"].values, "p2_sp": p2["sp"].values,
        "b_cat": nxt["c0_name"].values, "b_lp": lp(nxt["price"]), "b_cond": nxt["item_condition_id"].values, "b_sp": nxt["sp"].values,
        "b_item": nxt["item_id"].values,
    }).dropna(subset=["b_cat"])
    return pairs[pairs["a_item"] != pairs["b_item"]].sort_values("t").reset_index(drop=True)


class Model:
    def __init__(self, train: pd.DataFrame, cats: list[str]):
        self.cats = cats
        ix = {c: i for i, c in enumerate(cats)}
        K = len(cats)
        A, B = train["a_cat"].map(ix).values, train["b_cat"].map(ix).values
        cnt = np.ones((K, K))
        np.add.at(cnt, (A, B), 1)
        self.log_trans = np.log(cnt / cnt.sum(axis=1, keepdims=True))
        pop = np.bincount(B, minlength=K) + 1.0
        self.log_pop = np.log(pop / pop.sum())
        # v1 の価格の項（価格の差の広がり）
        d = train["b_lp"] - train["a_lp"]
        same = A == B
        self.sigma_same, self.sigma_cross = float(d[same].std()), float(d[~same].std())
        # v2 の価格の項: カテゴリごとに標準化した対数価格の相関
        lps = np.concatenate([train["a_lp"].values, train["b_lp"].values])
        cs = np.concatenate([A, B])
        self.mu = np.array([lps[cs == k].mean() for k in range(K)])
        self.sd = np.array([lps[cs == k].std() for k in range(K)])
        za, zb = (train["a_lp"].values - self.mu[A]) / self.sd[A], (train["b_lp"].values - self.mu[B]) / self.sd[B]
        self.rho_same = float(np.corrcoef(za[same], zb[same])[0, 1])
        self.rho_cross = float(np.corrcoef(za[~same], zb[~same])[0, 1])
        # 状態・送料の移り変わり
        self.log_cond_trans, self.log_cond_pop = self._markov(train["a_cond"].astype(int).values - 1, train["b_cond"].astype(int).values - 1, 5)
        self.log_ship_trans, self.log_ship_pop = self._markov(train["a_sp"].astype(int).values, train["b_sp"].astype(int).values, 2)
        self.weights = np.ones(len(PARTS))

    @staticmethod
    def _markov(a, b, n):
        cnt = np.ones((n, n))
        np.add.at(cnt, (a, b), 1)
        pop = np.bincount(b, minlength=n) + 1.0
        return np.log(cnt / cnt.sum(axis=1, keepdims=True)), np.log(pop / pop.sum())

    def parts(self, a, b) -> np.ndarray:
        """a（手がかり1つ）と b（候補, 配列）の4つの部品の点数。a, b は (cat, lp, cond, sp) の組。"""
        ac, alp, acond, asp = a
        bc, blp, bcond, bsp = b
        cat = self.log_trans[ac, bc] - self.log_pop[bc]
        za, zb = (alp - self.mu[ac]) / self.sd[ac], (blp - self.mu[bc]) / self.sd[bc]
        r = np.where(ac == bc, self.rho_same, self.rho_cross)
        # 2変量正規の条件付き密度 ÷ 標準正規の密度（価格の lift）
        price = -0.5 * (zb - r * za) ** 2 / (1 - r * r) - 0.5 * np.log(1 - r * r) + 0.5 * zb ** 2
        cond = self.log_cond_trans[acond - 1, bcond - 1] - self.log_cond_pop[bcond - 1]
        ship = self.log_ship_trans[asp, bsp] - self.log_ship_pop[bsp]
        return np.vstack([cat, price, cond, ship])

    def score(self, seeds, b) -> np.ndarray:
        """seeds: [(重み, a), ...]。重み × 確率 の和の対数。"""
        terms = [np.log(w) + self.weights @ self.parts(a, b) for w, a in seeds]
        return np.logaddexp.reduce(np.vstack(terms), axis=0)

    def score_v1(self, a, b) -> np.ndarray:
        ac, alp = a[0], a[1]
        bc, blp = b[0], b[1]
        sg = np.where(ac == bc, self.sigma_same, self.sigma_cross)
        return self.log_trans[ac, bc] - 0.5 * ((blp - alp) / sg) ** 2 - np.log(sg)

    def export(self) -> dict:
        r = lambda m: np.round(m, 5).tolist()
        return {"version": 2, "trained_on": "MerRec 2023 (Mercari US, CC BY-NC 4.0)", "categories": self.cats,
                "logTrans": r(self.log_trans), "logPop": r(self.log_pop),
                "mu": r(self.mu), "sd": r(self.sd), "rhoSame": self.rho_same, "rhoCross": self.rho_cross,
                "logCondTrans": r(self.log_cond_trans), "logCondPop": r(self.log_cond_pop),
                "logShipTrans": r(self.log_ship_trans), "logShipPop": r(self.log_ship_pop),
                "weights": dict(zip(PARTS, [float(w) for w in self.weights]))}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", required=True)
    ap.add_argument("--model", default="internal/ml/models/reco.json")
    ap.add_argument("--results", default="ml/results/reco.json")
    ap.add_argument("--cases", default="internal/ml/testdata/reco_cases.json")
    a = ap.parse_args()
    pairs = load_pairs(a.data)
    cut = int(len(pairs) * 0.8)
    train, test = pairs.iloc[:cut], pairs.iloc[cut:]
    cats = sorted(set(train["a_cat"]) | set(train["b_cat"]))
    ix = {c: i for i, c in enumerate(cats)}
    test = test[test["a_cat"].isin(ix) & test["b_cat"].isin(ix)]
    m = Model(train, cats)
    rng = np.random.default_rng(0)
    row = lambda r, p="a": (ix[getattr(r, p + "_cat")], getattr(r, p + "_lp"), int(getattr(r, p + "_cond")), int(getattr(r, p + "_sp")))

    # 重みを決める: 学習期間の最後の 10% で、正解 1 個と無作為な 5 個
    tail = train.iloc[int(len(train) * 0.9):]
    pool_t = (tail["b_cat"].map(ix).values, tail["b_lp"].values, tail["b_cond"].astype(int).values, tail["b_sp"].astype(int).values)
    X, Y = [], []
    for r in tail.sample(min(40000, len(tail)), random_state=1).itertuples():
        neg = rng.integers(0, len(pool_t[0]), 5)
        b = tuple(np.r_[v, p[neg]] for v, p in zip(row(r, "b"), pool_t))
        X.append(m.parts(row(r), b).T)
        Y.append(np.r_[1, np.zeros(5)])
    m.weights = LogisticRegression(max_iter=1000).fit(np.vstack(X), np.concatenate(Y)).coef_[0]

    # 評価1: 次のカテゴリ
    ta, tb = test["a_cat"].map(ix).values, test["b_cat"].map(ix).values
    top = np.argsort(-m.log_trans[ta], axis=1)
    pop_rank = np.argsort(-m.log_pop)
    res = {
        "pairs": {"train": int(len(train)), "test": int(len(test))},
        "weights": dict(zip(PARTS, [round(float(w), 3) for w in m.weights])),
        "price_correlation": {"same_category": m.rho_same, "different_category": m.rho_cross},
        "next_category_top1": {"markov": float((top[:, 0] == tb).mean()), "popularity": float((pop_rank[0] == tb).mean())},
        "next_category_top3": {"markov": float((top[:, :3] == tb[:, None]).any(1).mean()), "popularity": float(np.isin(tb, pop_rank[:3]).mean())},
    }
    # 評価2: 次に見た商品を 99 個の無作為な商品に混ぜたときの HitRate@10 と MRR
    pool = (test["b_cat"].map(ix).values, test["b_lp"].values, test["b_cond"].astype(int).values, test["b_sp"].astype(int).values)
    sample = test.sample(min(20000, len(test)), random_state=0)
    names = ["v2_history3", "v2", "v1", "category_only", "price_only"]
    hits, rr = dict.fromkeys(names, 0), dict.fromkeys(names, 0.0)
    for r in sample.itertuples():
        neg = rng.integers(0, len(pool[0]), 99)
        b = tuple(np.r_[v, p[neg]] for v, p in zip(row(r, "b"), pool))
        a0 = row(r)
        seeds = [(HISTORY_WEIGHTS[0], a0)]
        for k, p in [(1, "p1"), (2, "p2")]:
            if isinstance(getattr(r, p + "_cat"), str) and getattr(r, p + "_cat") in ix and not np.isnan(getattr(r, p + "_lp")):
                seeds.append((HISTORY_WEIGHTS[k], row(r, p)))
        s = {
            "v2_history3": m.score(seeds, b),
            "v2": m.score([(1.0, a0)], b),
            "v1": m.score_v1(a0, b),
            "category_only": m.log_trans[a0[0], b[0]],
            "price_only": -np.abs(b[1] - a0[1]),
        }
        for k, v in s.items():
            rank = (v > v[0]).sum() + 0.5 * ((v == v[0]).sum() - 1)  # 同点は半分に数える
            hits[k] += int(rank < 10)
            rr[k] += 1 / (rank + 1)
    res["hit_rate_at_10_of_100"] = {k: hits[k] / len(sample) for k in names}
    res["mrr_of_100"] = {k: rr[k] / len(sample) for k in names}
    res["hit_rate_at_10_random"] = 0.10
    print(json.dumps(res, indent=1))

    model = m.export()
    model["hitRate10"] = res["hit_rate_at_10_of_100"]["v2"]
    # Go の実装が同じ点数を出すかのテスト用
    cases = []
    for r in sample.head(40).itertuples():
        a0, b0 = row(r), row(r, "b")
        seeds = [(1.0, a0)] + ([(0.5, row(r, "p1"))] if isinstance(r.p1_cat, str) and r.p1_cat in ix and not np.isnan(r.p1_lp) else [])
        sc = float(m.score(seeds, tuple(np.array([v]) for v in b0))[0])
        cases.append({"seeds": [{"category": cats[s[1][0]], "priceUSD": float(np.exp(s[1][1])), "condition": s[1][2],
                                 "sellerPays": bool(s[1][3]), "weight": s[0]} for s in seeds],
                      "cand": {"category": cats[b0[0]], "priceUSD": float(np.exp(b0[1])), "condition": b0[2], "sellerPays": bool(b0[3])},
                      "score": sc})
    for path, obj in [(a.model, model), (a.results, res), (a.cases, cases)]:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            json.dump(obj, f, indent=None if path != a.results else 1)


if __name__ == "__main__":
    main()
