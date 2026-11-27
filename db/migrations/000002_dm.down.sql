DROP TABLE IF EXISTS messages;
DROP TABLE IF EXISTS conversations;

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
