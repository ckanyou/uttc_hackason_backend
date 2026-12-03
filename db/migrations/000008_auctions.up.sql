-- オークション。既定値つきの列と新しいテーブルの追加だけなので、古いコードのままでも動く（コードより先に流してよい）。
-- 現在の価格は items.price に持つ（入札が無ければ開始価格）。一覧と検索はこれまで通り price で並べ・絞れる。
-- 競合の防ぎ方:
--   - 入札は商品行を SELECT … FOR UPDATE でロックしてから「最小額・終了時刻・最高入札者」を確かめて書くので、同時の入札は1件ずつ順に処理される
--   - UNIQUE(item_id, amount) で同じ金額の入札が2件入ることはない（ロックの外れた書き込みがあっても DB が止める）
--   - 締め切りは auction_closed_at が NULL の行だけを更新するので、何台のサーバーが同時に走っても知らせは1回だけ
ALTER TABLE items
  ADD COLUMN sale_type         ENUM('fixed', 'auction') NOT NULL DEFAULT 'fixed',
  ADD COLUMN start_price       INT UNSIGNED NULL,
  ADD COLUMN auction_ends_at   DATETIME(6)  NULL,
  ADD COLUMN auction_closed_at DATETIME(6)  NULL,
  ADD COLUMN bid_count         INT UNSIGNED NOT NULL DEFAULT 0,
  ADD COLUMN top_bidder_id     CHAR(26)     NULL,
  ADD KEY idx_items_auction_open (sale_type, auction_closed_at, auction_ends_at);

CREATE TABLE bids (
  id         CHAR(26)     NOT NULL,
  item_id    CHAR(26)     NOT NULL,
  bidder_id  CHAR(26)     NOT NULL,
  amount     INT UNSIGNED NOT NULL,
  created_at DATETIME(6)  NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_bids_item_amount (item_id, amount),
  KEY idx_bids_bidder (bidder_id, created_at),
  CONSTRAINT fk_bids_item FOREIGN KEY (item_id) REFERENCES items (id),
  CONSTRAINT fk_bids_bidder FOREIGN KEY (bidder_id) REFERENCES users (id),
  CONSTRAINT chk_bids_amount CHECK (amount BETWEEN 300 AND 9999999)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
