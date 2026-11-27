-- DM（商品ごとの、購入希望者と出品者の会話）。
-- 000001 の transaction_messages（取引ごとのメッセージ）はコードから使っておらず空なので、
-- 会話の仕組みを1つにするため削除し、購入前の質問から取引後の連絡までを conversations にまとめる。
DROP TABLE IF EXISTS transaction_messages;

CREATE TABLE conversations (
  id              CHAR(26)     NOT NULL,
  item_id         CHAR(26)     NOT NULL,
  buyer_id        CHAR(26)     NOT NULL, -- 話しかけた側（購入を検討している人）
  seller_id       CHAR(26)     NOT NULL,
  -- 一覧を JOIN なしで速く出すため、最後のメッセージを持っておく
  last_message    VARCHAR(100) NOT NULL DEFAULT '',
  last_sender_id  CHAR(26)     NULL,
  last_message_at DATETIME(6)  NOT NULL,
  buyer_read_at   DATETIME(6)  NULL,
  seller_read_at  DATETIME(6)  NULL,
  created_at      DATETIME(6)  NOT NULL,
  PRIMARY KEY (id),
  -- 同じ商品について同じ人との会話は1つだけ（2回押しても増えない）
  UNIQUE KEY uq_conversations_item_buyer (item_id, buyer_id),
  KEY idx_conversations_buyer_last (buyer_id, last_message_at),
  KEY idx_conversations_seller_last (seller_id, last_message_at),
  CONSTRAINT fk_conversations_item FOREIGN KEY (item_id) REFERENCES items (id),
  CONSTRAINT fk_conversations_buyer FOREIGN KEY (buyer_id) REFERENCES users (id),
  CONSTRAINT fk_conversations_seller FOREIGN KEY (seller_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE messages (
  id              CHAR(26)      NOT NULL,
  conversation_id CHAR(26)      NOT NULL,
  sender_id       CHAR(26)      NOT NULL,
  body            VARCHAR(1000) NOT NULL,
  created_at      DATETIME(6)   NOT NULL,
  PRIMARY KEY (id),
  -- 「この会話の、この時刻より後」を索引だけで引く（新着の確認が毎回速い）
  KEY idx_messages_conv_created (conversation_id, created_at, id),
  CONSTRAINT fk_messages_conversation FOREIGN KEY (conversation_id) REFERENCES conversations (id) ON DELETE CASCADE,
  CONSTRAINT fk_messages_sender FOREIGN KEY (sender_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
