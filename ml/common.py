"""MerRec を扱う共通の決まり。アプリ（Go）側の internal/ml と同じ値を使う。"""

# MerRec の状態（item_condition_id）: 1 New, 2 Like new, 3 Good, 4 Fair, 5 Poor
CONDITIONS = [1, 2, 3, 4, 5]

# 1ドル = 150円 として、アプリの円の価格を MerRec のドルにそろえる（Go 側も同じ値）
JPY_PER_USD = 150.0

# 学習に使う列（12.7億行のうち必要な列だけ読む）
COLUMNS = [
    "user_id", "item_id", "stime", "event_id", "price",
    "c0_name", "item_condition_id", "shipper_name",
]

MIN_PRICE_USD = 3.0       # これより安い・高い出品は外れ値として学習から除く（入力ミス・テスト出品など）
MAX_PRICE_USD = 2000.0
MIN_ITEMS_PER_CATEGORY = 500  # これより少ないカテゴリは学習に使わない

# 購入につながる行動（学習のラベル）。購入完了だけだと少なすぎて学習が不安定なので広げる
INTENT_EVENTS = ["item_add_to_cart_tap", "offer_make", "buy_start", "buy_comp"]
