-- 商品名・説明の翻訳（画面を英語にしたとき）。元の文の SHA-256（先頭16バイト）で引く。
-- 文で引くので、出品者が商品名を直せば別の行になり、古い翻訳が出ることはない（古い行は使われなくなるだけ）。
CREATE TABLE text_translations (
  lang       VARCHAR(8)  NOT NULL,
  src_hash   CHAR(32)    NOT NULL,
  translated TEXT        NOT NULL,
  created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (lang, src_hash)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
