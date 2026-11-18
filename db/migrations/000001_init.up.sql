-- 初期スキーマ。文字コードは utf8mb4、時刻はすべて UTC の DATETIME(6)。
-- ID は ULID（CHAR(26)）。

CREATE TABLE users (
  id           CHAR(26)     NOT NULL,
  firebase_uid VARCHAR(128) NOT NULL,
  nickname     VARCHAR(20)  NOT NULL,
  avatar_url   VARCHAR(1024) NOT NULL DEFAULT '',
  campus       ENUM('', 'komaba', 'hongo', 'kashiwa') NOT NULL DEFAULT '',
  bio          VARCHAR(500) NOT NULL DEFAULT '',
  created_at   DATETIME(6)  NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_firebase_uid (firebase_uid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE categories (
  id         CHAR(26)    NOT NULL,
  parent_id  CHAR(26)    NULL,
  name       VARCHAR(40) NOT NULL,
  sort_order INT         NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  KEY idx_categories_parent (parent_id),
  CONSTRAINT fk_categories_parent FOREIGN KEY (parent_id) REFERENCES categories (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE items (
  id             CHAR(26)      NOT NULL,
  seller_id      CHAR(26)      NOT NULL,
  category_id    CHAR(26)      NOT NULL,
  title          VARCHAR(80)   NOT NULL,
  description    TEXT          NOT NULL,
  price          INT UNSIGNED  NOT NULL,
  item_condition ENUM('new', 'like_new', 'good', 'fair', 'poor', 'bad') NOT NULL,
  status         ENUM('draft', 'on_sale', 'trading', 'sold', 'hidden') NOT NULL,
  campus         ENUM('', 'komaba', 'hongo', 'kashiwa') NOT NULL DEFAULT '',
  course_code    VARCHAR(32)   NOT NULL DEFAULT '',
  like_count     INT UNSIGNED  NOT NULL DEFAULT 0,
  created_at     DATETIME(6)   NOT NULL,
  updated_at     DATETIME(6)   NOT NULL,
  PRIMARY KEY (id),
  KEY idx_items_created (created_at, id),
  KEY idx_items_category_created (category_id, created_at, id),
  KEY idx_items_seller_created (seller_id, created_at),
  FULLTEXT KEY ft_items_text (title, description) WITH PARSER ngram,
  CONSTRAINT fk_items_seller FOREIGN KEY (seller_id) REFERENCES users (id),
  CONSTRAINT fk_items_category FOREIGN KEY (category_id) REFERENCES categories (id),
  CONSTRAINT chk_items_price CHECK (price BETWEEN 300 AND 9999999)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE item_images (
  item_id  CHAR(26)      NOT NULL,
  position TINYINT UNSIGNED NOT NULL,
  url      VARCHAR(1024) NOT NULL,
  PRIMARY KEY (item_id, position),
  CONSTRAINT fk_item_images_item FOREIGN KEY (item_id) REFERENCES items (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE likes (
  user_id    CHAR(26)    NOT NULL,
  item_id    CHAR(26)    NOT NULL,
  created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (user_id, item_id),
  KEY idx_likes_item (item_id),
  CONSTRAINT fk_likes_user FOREIGN KEY (user_id) REFERENCES users (id),
  CONSTRAINT fk_likes_item FOREIGN KEY (item_id) REFERENCES items (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE comments (
  id         CHAR(26)      NOT NULL,
  item_id    CHAR(26)      NOT NULL,
  user_id    CHAR(26)      NOT NULL,
  body       VARCHAR(1000) NOT NULL,
  created_at DATETIME(6)   NOT NULL,
  PRIMARY KEY (id),
  KEY idx_comments_item_created (item_id, created_at),
  CONSTRAINT fk_comments_item FOREIGN KEY (item_id) REFERENCES items (id) ON DELETE CASCADE,
  CONSTRAINT fk_comments_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 二重購入の防止: キャンセル以外の取引は1商品につき1件だけ。
-- active_item_id はキャンセル時に NULL になり、UNIQUE 制約の対象外になる（キャンセル後の再購入は可能）。
CREATE TABLE transactions (
  id              CHAR(26)     NOT NULL,
  item_id         CHAR(26)     NOT NULL,
  buyer_id        CHAR(26)     NOT NULL,
  seller_id       CHAR(26)     NOT NULL,
  price           INT UNSIGNED NOT NULL,
  status          ENUM('paid', 'handed_over', 'buyer_reviewed', 'completed', 'canceled') NOT NULL,
  handover_method ENUM('campus', 'shipping') NOT NULL DEFAULT 'campus',
  created_at      DATETIME(6)  NOT NULL,
  updated_at      DATETIME(6)  NOT NULL,
  active_item_id  CHAR(26) GENERATED ALWAYS AS (IF(status <> 'canceled', item_id, NULL)) STORED,
  PRIMARY KEY (id),
  UNIQUE KEY uq_transactions_active_item (active_item_id),
  KEY idx_transactions_item (item_id),
  KEY idx_transactions_buyer (buyer_id, created_at),
  KEY idx_transactions_seller (seller_id, created_at),
  CONSTRAINT fk_transactions_item FOREIGN KEY (item_id) REFERENCES items (id),
  CONSTRAINT fk_transactions_buyer FOREIGN KEY (buyer_id) REFERENCES users (id),
  CONSTRAINT fk_transactions_seller FOREIGN KEY (seller_id) REFERENCES users (id),
  CONSTRAINT chk_transactions_parties CHECK (buyer_id <> seller_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE transaction_messages (
  id             CHAR(26)      NOT NULL,
  transaction_id CHAR(26)      NOT NULL,
  sender_id      CHAR(26)      NOT NULL,
  body           VARCHAR(1000) NOT NULL,
  created_at     DATETIME(6)   NOT NULL,
  PRIMARY KEY (id),
  KEY idx_tx_messages_tx_created (transaction_id, created_at),
  CONSTRAINT fk_tx_messages_tx FOREIGN KEY (transaction_id) REFERENCES transactions (id),
  CONSTRAINT fk_tx_messages_sender FOREIGN KEY (sender_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE reviews (
  id             CHAR(26)         NOT NULL,
  transaction_id CHAR(26)         NOT NULL,
  reviewer_id    CHAR(26)         NOT NULL,
  reviewee_id    CHAR(26)         NOT NULL,
  rating         TINYINT UNSIGNED NOT NULL,
  comment        VARCHAR(500)     NOT NULL DEFAULT '',
  created_at     DATETIME(6)      NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_reviews_tx_reviewer (transaction_id, reviewer_id),
  KEY idx_reviews_reviewee (reviewee_id, created_at),
  CONSTRAINT fk_reviews_tx FOREIGN KEY (transaction_id) REFERENCES transactions (id),
  CONSTRAINT fk_reviews_reviewer FOREIGN KEY (reviewer_id) REFERENCES users (id),
  CONSTRAINT fk_reviews_reviewee FOREIGN KEY (reviewee_id) REFERENCES users (id),
  CONSTRAINT chk_reviews_rating CHECK (rating BETWEEN 1 AND 3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE notifications (
  id         CHAR(26)    NOT NULL,
  user_id    CHAR(26)    NOT NULL,
  type       VARCHAR(32) NOT NULL,
  payload    JSON        NOT NULL,
  read_at    DATETIME(6) NULL,
  created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_notifications_user (user_id, read_at, created_at),
  CONSTRAINT fk_notifications_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE ai_assessments (
  id         CHAR(26)    NOT NULL,
  item_id    CHAR(26)    NULL,
  kind       ENUM('price', 'risk', 'autofill', 'search') NOT NULL,
  input_hash CHAR(64)    NOT NULL,
  provider   ENUM('gemini', 'openai') NOT NULL,
  model      VARCHAR(64) NOT NULL,
  output     JSON        NOT NULL,
  ttft_ms    INT UNSIGNED NOT NULL,
  total_ms   INT UNSIGNED NOT NULL,
  created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_ai_kind_input (kind, input_hash),
  KEY idx_ai_item (item_id),
  KEY idx_ai_provider_created (provider, kind, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE perf_events (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  name       VARCHAR(32)  NOT NULL,
  value_ms   INT UNSIGNED NOT NULL,
  path       VARCHAR(128) NOT NULL,
  created_at DATETIME(6)  NOT NULL,
  PRIMARY KEY (id),
  KEY idx_perf_name_created (name, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO categories (id, parent_id, name, sort_order) VALUES
  ('01JD0000000000000000000001', NULL, '教科書・参考書', 1),
  ('01JD0000000000000000000002', NULL, '実験・製図用品', 2),
  ('01JD0000000000000000000003', NULL, 'PC・電子機器',   3),
  ('01JD0000000000000000000004', NULL, '電子部品・工作', 4),
  ('01JD0000000000000000000005', NULL, '家具・家電',     5),
  ('01JD0000000000000000000006', NULL, '衣類',           6),
  ('01JD0000000000000000000007', NULL, '本・雑誌',       7),
  ('01JD0000000000000000000008', NULL, 'その他',         8);
