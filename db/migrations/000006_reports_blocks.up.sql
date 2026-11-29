-- 通報とブロック。どちらも新しいテーブルの追加だけなので、古いコードのままでも動く（コードより先に流してよい）。

-- 通報: 同じ人が同じ対象を通報できるのは1回（UNIQUE）。対象ごとの人数を数えるので (target_type, target_id) に索引。
CREATE TABLE reports (
  id          CHAR(26)     NOT NULL,
  reporter_id CHAR(26)     NOT NULL,
  target_type VARCHAR(8)   NOT NULL,
  target_id   CHAR(26)     NOT NULL,
  reason      VARCHAR(16)  NOT NULL,
  detail      VARCHAR(500) NOT NULL DEFAULT '',
  created_at  DATETIME(6)  NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_reports_once (reporter_id, target_type, target_id),
  KEY idx_reports_target (target_type, target_id),
  CONSTRAINT fk_reports_reporter FOREIGN KEY (reporter_id) REFERENCES users (id),
  CONSTRAINT chk_reports_type CHECK (target_type IN ('item', 'user'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ブロック: blocker が blocked をブロックしている。「どちらかがブロックしているか」を両方向から引くので blocked_id にも索引。
CREATE TABLE blocks (
  blocker_id CHAR(26)    NOT NULL,
  blocked_id CHAR(26)    NOT NULL,
  created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (blocker_id, blocked_id),
  KEY idx_blocks_blocked (blocked_id, blocker_id),
  CONSTRAINT fk_blocks_blocker FOREIGN KEY (blocker_id) REFERENCES users (id),
  CONSTRAINT fk_blocks_blocked FOREIGN KEY (blocked_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
