-- タグ（出品者が付ける短い語）と、表記ゆれを吸収した検索用の鍵。
--
-- item_tags     … 表示用。商品ごとに最大10個。label は出品者が書いたまま、norm は正規化形（domain.NormalizeTag）
-- item_tag_keys … 検索用。タグの正規化形と、その言い換え（「iPhone」なら iphone・あいふぉん・あいほん）の正規化形。
--                  検索語を同じ規則で正規化して、ここに一致（2文字以上は前方一致）すれば見つかる
-- tag_aliases   … タグの言い換えの覚え書き（正規化形 → 別名の JSON 配列）。AI に1回尋ねたタグは、
--                  次からほかの出品者のぶんも AI を呼ばずに済む
CREATE TABLE item_tags (
  item_id  CHAR(26)    NOT NULL,
  position TINYINT UNSIGNED NOT NULL,
  label    VARCHAR(40) NOT NULL,
  norm     VARCHAR(80) COLLATE utf8mb4_bin NOT NULL, -- 正規化済みなので、そのまま（バイト列で）比べる
  PRIMARY KEY (item_id, position),
  KEY idx_item_tags_norm (norm),
  CONSTRAINT fk_item_tags_item FOREIGN KEY (item_id) REFERENCES items (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE item_tag_keys (
  item_id CHAR(26)    NOT NULL,
  norm    VARCHAR(80) COLLATE utf8mb4_bin NOT NULL,
  PRIMARY KEY (item_id, norm),
  KEY idx_item_tag_keys_norm (norm, item_id),
  CONSTRAINT fk_item_tag_keys_item FOREIGN KEY (item_id) REFERENCES items (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE tag_aliases (
  norm       VARCHAR(80) COLLATE utf8mb4_bin NOT NULL PRIMARY KEY,
  aliases    JSON        NOT NULL,
  updated_at DATETIME(6) NOT NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
