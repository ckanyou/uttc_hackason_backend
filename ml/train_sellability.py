"""教師あり学習: 出品の時点の情報から「購入完了まで進むか」を予測する（2値分類, LightGBM）。

使い方:
    python ml/train_sellability.py --items ml/work/items.parquet

特徴量（どれもアプリの出品画面で分かる）:
  c0          カテゴリ（MerRec の最上位カテゴリ）
  condition   状態 1〜5
  seller_pays 送料を出品者が払うか
  log_price   価格（ドル）の対数
  rel_price   同じカテゴリの中央値との比（対数）。カテゴリの相場より高いか安いか

評価は「時間で分ける」: 最初に見られた時刻が早い 80% で学習し、遅い 20% で試す（未来を当てる形にする）。
出力:
  internal/ml/models/sellability.json  Go で読むモデル（決定木をそのまま書き出す）
  internal/ml/testdata/sellability_cases.json  Python と Go の予測が一致するかのテスト用
  ml/results/sellability.json  評価の数字
"""
import argparse
import json
import os

import lightgbm as lgb
import numpy as np
import pandas as pd
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import log_loss, roc_auc_score

FEATURES = ["c0", "condition", "seller_pays", "log_price", "rel_price"]


def features(items: pd.DataFrame, cats: list[str], log_median: dict[str, float]) -> pd.DataFrame:
    x = pd.DataFrame({
        "c0": items["c0"].map({c: i for i, c in enumerate(cats)}).astype("int32"),
        "condition": items["condition"].astype("int32"),
        "seller_pays": items["seller_pays"].astype("int32"),
        "log_price": items["log_price"].astype("float64"),
    })
    x["rel_price"] = x["log_price"] - items["c0"].map(log_median).astype("float64")
    return x[FEATURES]


def export_tree(node: dict) -> dict:
    """LightGBM の木を、Go で読みやすい小さな形にする。"""
    if "leaf_value" in node:
        return {"v": node["leaf_value"]}
    out = {"f": node["split_feature"], "dl": node["default_left"], "l": export_tree(node["left_child"]), "r": export_tree(node["right_child"])}
    if node["decision_type"] == "==":
        out["in"] = [int(c) for c in str(node["threshold"]).split("||")]
    else:
        out["t"] = node["threshold"]
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--items", default="ml/work/items.parquet")
    ap.add_argument("--model", default="internal/ml/models/sellability.json")
    ap.add_argument("--cases", default="internal/ml/testdata/sellability_cases.json")
    ap.add_argument("--results", default="ml/results/sellability.json")
    ap.add_argument("--label", default="intent", choices=["intent", "sold"], help="intent: 購入につながる行動, sold: 購入完了")
    a = ap.parse_args()

    items = pd.read_parquet(a.items).sort_values("first_seen").reset_index(drop=True)
    cut = int(len(items) * 0.8)
    train, test = items.iloc[:cut], items.iloc[cut:]
    cats = sorted(train["c0"].unique())
    test = test[test["c0"].isin(cats)]
    log_median = train.groupby("c0")["log_price"].median().to_dict()
    xtr, xte = features(train, cats, log_median), features(test, cats, log_median)
    ytr, yte = train[a.label].values, test[a.label].values
    sold_te = test["sold"].values  # 購入完了だけを正解にしたときの評価にも使う

    # 学習の最後の 10% を早期打ち切りの確認用にする（テストは最後まで使わない）
    vcut = int(len(xtr) * 0.9)
    dtr = lgb.Dataset(xtr.iloc[:vcut], ytr[:vcut], categorical_feature=["c0"])
    dva = lgb.Dataset(xtr.iloc[vcut:], ytr[vcut:], categorical_feature=["c0"], reference=dtr)
    params = dict(objective="binary", learning_rate=0.05, num_leaves=31, min_data_in_leaf=200,
                  feature_fraction=0.9, bagging_fraction=0.8, bagging_freq=1, lambda_l2=1.0,
                  cat_smooth=10, verbose=-1, seed=42,
                  # ほかの条件が同じなら、高いほど売れにくい（価格を勧める用途なので、この性質を必ず守らせる）
                  monotone_constraints=[0, 0, 0, -1, -1], monotone_constraints_method="advanced")
    model = lgb.train(params, dtr, num_boost_round=600, valid_sets=[dva],
                      callbacks=[lgb.early_stopping(50, verbose=False)])
    p = model.predict(xte, num_iteration=model.best_iteration)

    # 比べる相手: カテゴリごとの売れた割合だけで当てる方法、ロジスティック回帰
    prior = train.groupby("c0")[a.label].mean()
    p_prior = test["c0"].map(prior).fillna(ytr.mean()).values
    lr_x = lambda x: np.column_stack([pd.get_dummies(x["c0"].astype("category").cat.set_categories(range(len(cats)))).values,
                                      x[["condition", "seller_pays", "log_price", "rel_price"]].values])
    lr = LogisticRegression(max_iter=1000).fit(lr_x(xtr), ytr)
    p_lr = lr.predict_proba(lr_x(xte))[:, 1]

    results = {
        "rows": {"train": int(len(xtr)), "test": int(len(xte))},
        "positive_rate": {"train": float(ytr.mean()), "test": float(yte.mean())},
        "auc": {"lightgbm": roc_auc_score(yte, p), "logistic": roc_auc_score(yte, p_lr), "category_prior": roc_auc_score(yte, p_prior)},
        "logloss": {"lightgbm": log_loss(yte, p), "logistic": log_loss(yte, p_lr), "category_prior": log_loss(yte, p_prior)},
        "label": a.label,
        # 同じモデルで「購入完了まで進んだか」を当てられるか（学習のラベルとは別の、より厳しい正解）
        "auc_on_purchase_completed": {"lightgbm": roc_auc_score(sold_te, p), "category_prior": roc_auc_score(sold_te, p_prior)},
        "trees": int(model.best_iteration),
        "feature_importance_gain": dict(zip(FEATURES, [float(v) for v in model.feature_importance("gain")])),
    }
    # 価格を変えたときの予測の動き（相場との比ごとの平均）。アプリの「◯円下げると」の根拠
    rel_bins = pd.cut(xte["rel_price"], [-9, -0.5, -0.2, 0, 0.2, 0.5, 9])
    results["sold_rate_by_rel_price"] = {str(k): {"actual": float(v_a), "predicted": float(v_p)} for (k, v_a), v_p in
                                         zip(pd.Series(yte).groupby(rel_bins.values, observed=True).mean().items(),
                                             pd.Series(p).groupby(rel_bins.values, observed=True).mean().values)}
    print(json.dumps(results, indent=1, ensure_ascii=False))

    dump = model.dump_model(num_iteration=model.best_iteration)
    out = {
        "version": 1,
        "trained_on": "MerRec 2023 (Mercari US, CC BY-NC 4.0)",
        "features": FEATURES,
        "categories": cats,
        "logMedian": [log_median[c] for c in cats],
        # カテゴリの平均の割合（画面では「平均の何倍か」で見せる。確率そのものは数%で分かりにくいので）
        "prior": [float(prior[c]) for c in cats],
        "trees": [export_tree(t["tree_structure"]) for t in dump["tree_info"]],
        "auc": results["auc"]["lightgbm"],
    }
    for path, obj in [(a.model, out), (a.results, results)]:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            json.dump(obj, f, ensure_ascii=False, separators=(",", ":") if path == a.model else None, indent=None if path == a.model else 1)
    # Go の実装が同じ値を出すかのテスト用（テストデータから 50 件）
    idx = np.random.default_rng(0).choice(len(xte), size=min(50, len(xte)), replace=False)
    cases = [{"x": [float(v) for v in xte.iloc[i].values], "p": float(p[i])} for i in idx]
    os.makedirs(os.path.dirname(a.cases), exist_ok=True)
    with open(a.cases, "w") as f:
        json.dump(cases, f)
    print(f"model: {a.model} ({os.path.getsize(a.model):,} bytes, {out['trees'].__len__()} trees)")


if __name__ == "__main__":
    main()
