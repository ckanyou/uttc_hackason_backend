-- フォロー。新しいテーブルの追加だけなので、古いコードのままでも動く（コードより先に流してよい）。
-- follower が followee をフォローしている。「その人のフォロワー」（出品のお知らせ）を引くので followee_id にも索引。
CREATE TABLE follows (
  follower_id CHAR(26)    NOT NULL,
  followee_id CHAR(26)    NOT NULL,
  created_at  DATETIME(6) NOT NULL,
  PRIMARY KEY (follower_id, followee_id),
  KEY idx_follows_followee (followee_id, created_at),
  CONSTRAINT fk_follows_follower FOREIGN KEY (follower_id) REFERENCES users (id),
  CONSTRAINT fk_follows_followee FOREIGN KEY (followee_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
