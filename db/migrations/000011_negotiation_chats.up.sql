-- 値下げ交渉の AI との相談の履歴。本人だけが見る（相手には見えない）。会話ごと・本人ごとに残す。
CREATE TABLE negotiation_chats (
  id              CHAR(26)      NOT NULL PRIMARY KEY,
  conversation_id CHAR(26)      NOT NULL,
  user_id         CHAR(26)      NOT NULL,
  role            ENUM('user', 'ai') NOT NULL,
  body            VARCHAR(2000) NOT NULL,
  created_at      DATETIME(6)   NOT NULL,
  KEY idx_negotiation_chats_owner (conversation_id, user_id, created_at),
  CONSTRAINT fk_negotiation_chats_conv FOREIGN KEY (conversation_id) REFERENCES conversations (id) ON DELETE CASCADE,
  CONSTRAINT fk_negotiation_chats_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
