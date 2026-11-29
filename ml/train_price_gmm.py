"""教師なし学習: カテゴリごとの価格の分布を混合ガウスモデル（GMM）で学び、
  1) 価格帯のまとまり（安め・標準・高め など）を見つける
  2) 分布からとても外れた価格（入力ミス・詐欺の疑い）を見つける

使い方:
    python ml/train_price_gmm.py --items ml/work/items.parquet

ラベルは使わない（価格の並びだけから構造を見つける）。成分の数はカテゴリごとに BIC で 1〜4 から選ぶ。
外れの判定: 学習データの対数尤度の下位 1% を境目にする（それより低い＝めったにない価格）。
出力:
  internal/ml/models/price_gmm.json  Go で読むモデル
  internal/ml/testdata/price_gmm_cases.json  Python と Go の値が一致するかのテスト用
  ml/results/price_gmm.json  評価の数字
"""
import argparse
import json
import os

import numpy as np
import pandas as pd
from sklearn.mixture import GaussianMixture

OUTLIER_QUANTILE = 0.01


def fit(x: np.ndarray) -> GaussianMixture:
    best, best_bic = None, np.inf
    for k in range(1, 5):
        g = GaussianMixture(n_components=k, covariance_type="full", random_state=0, n_init=2).fit(x)
        bic = g.bic(x)
        if bic < best_bic:
            best, best_bic = g, bic
    return best


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--items", default="ml/work/items.parquet")
    ap.add_argument("--model", default="internal/ml/models/price_gmm.json")
    ap.add_argument("--cases", default="internal/ml/testdata/price_gmm_cases.json")
    ap.add_argument("--results", default="ml/results/price_gmm.json")
    a = ap.parse_args()
    items = pd.read_parquet(a.items).sort_values("first_seen").reset_index(drop=True)
    cut = int(len(items) * 0.8)
    train, test = items.iloc[:cut], items.iloc[cut:]

    model = {"version": 1, "trained_on": "MerRec 2023 (Mercari US, CC BY-NC 4.0)", "categories": {}}
    results, cases = {}, []
    rng = np.random.default_rng(0)
    for c, grp in train.groupby("c0"):
        x = grp["log_price"].values.reshape(-1, 1)
        g = fit(x)
        ll = g.score_samples(x)
        thr = float(np.quantile(ll, OUTLIER_QUANTILE))
        order = np.argsort(g.means_[:, 0])  # 価格の安い順に並べる（価格帯の名前を付けやすくする）
        comps = [{"w": float(g.weights_[i]), "mu": float(g.means_[i, 0]), "var": float(g.covariances_[i, 0, 0])} for i in order]
        # 「よくある価格」の範囲: 対数尤度が境目以上になる価格の幅（画面で「通常は ¥◯〜¥◯」と出す）
        grid = np.linspace(np.log(0.5), np.log(20000), 4000).reshape(-1, 1)
        ok = grid[g.score_samples(grid) >= thr, 0]
        model["categories"][c] = {"components": comps, "threshold": thr, "medianUSD": float(np.exp(np.median(x))),
                                  "typicalUSD": [float(np.exp(ok.min())), float(np.exp(ok.max()))]}
        tx = test.loc[test["c0"] == c, "log_price"].values.reshape(-1, 1)
        tll = g.score_samples(tx) if len(tx) else np.array([])
        results[c] = {
            "components": len(comps),
            "tiers_usd": [round(float(np.exp(cp["mu"])), 2) for cp in comps],
            "train_items": int(len(x)),
            "test_outlier_rate": float((tll < thr).mean()) if len(tll) else None,
            # わざと価格を 1/5・5倍にした商品を「外れ」と言えた割合（外れ検知の見逃しにくさ）
            "detect_price_x0_2": float((g.score_samples(tx + np.log(0.2)) < thr).mean()) if len(tx) else None,
            "detect_price_x5": float((g.score_samples(tx + np.log(5.0)) < thr).mean()) if len(tx) else None,
            "typical_usd": [round(float(np.exp(ok.min())), 2), round(float(np.exp(ok.max())), 2)],
        }
        for v in rng.choice(np.concatenate([tx[:, 0], np.log([0.5, 5000.0])]) if len(tx) else np.log([0.5, 5000.0]), size=8):
            cases.append({"c0": c, "logPrice": float(v), "ll": float(g.score_samples([[v]])[0]),
                          "tier": int(np.argsort(order)[g.predict([[v]])[0]])})
    print(json.dumps(results, indent=1, ensure_ascii=False))
    for path, obj in [(a.model, model), (a.results, results), (a.cases, cases)]:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            json.dump(obj, f, ensure_ascii=False, indent=None if path != a.results else 1)


if __name__ == "__main__":
    main()
