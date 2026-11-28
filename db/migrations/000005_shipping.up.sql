-- 配送の取り決めを一般的なフリマアプリと同じ形にする（出品者が配送料の負担・方法・発送元・日数を決め、購入者が配送先を入れる）。
-- どれも既定値つきの列の追加なので、古いコードのままでも動く（コードより先に流してよい）。
ALTER TABLE items
  ADD COLUMN shipping_payer  VARCHAR(8)  NOT NULL DEFAULT 'seller'    AFTER like_count,
  ADD COLUMN shipping_method VARCHAR(16) NOT NULL DEFAULT 'undecided' AFTER shipping_payer,
  ADD COLUMN ship_from       VARCHAR(8)  NOT NULL DEFAULT ''          AFTER shipping_method,
  ADD COLUMN ship_days       VARCHAR(4)  NOT NULL DEFAULT '2-3'       AFTER ship_from;

-- 配送先は取引ごとに写す（あとで住所が変わっても、その取引の送り先は変わらない）。匿名配送では出品者に見せない。
ALTER TABLE transactions
  ADD COLUMN shipping_method VARCHAR(16)  NOT NULL DEFAULT '' AFTER delivery_place,
  ADD COLUMN ship_name       VARCHAR(50)  NOT NULL DEFAULT '' AFTER shipping_method,
  ADD COLUMN ship_postal     VARCHAR(7)   NOT NULL DEFAULT '' AFTER ship_name,
  ADD COLUMN ship_prefecture VARCHAR(8)   NOT NULL DEFAULT '' AFTER ship_postal,
  ADD COLUMN ship_address    VARCHAR(150) NOT NULL DEFAULT '' AFTER ship_prefecture;

-- カテゴリを学生向けから一般的なものにする（ID はそのまま。既存の商品は近いカテゴリに移る）。
UPDATE categories SET name = '本・雑誌・漫画',           sort_order = 1  WHERE id = '01JD0000000000000000000001';
UPDATE categories SET name = 'おもちゃ・ホビー・グッズ', sort_order = 5  WHERE id = '01JD0000000000000000000002';
UPDATE categories SET name = '家電・スマホ・カメラ',     sort_order = 3  WHERE id = '01JD0000000000000000000003';
UPDATE categories SET name = 'ハンドメイド',             sort_order = 8  WHERE id = '01JD0000000000000000000004';
UPDATE categories SET name = 'インテリア・住まい・小物', sort_order = 4  WHERE id = '01JD0000000000000000000005';
UPDATE categories SET name = 'ファッション',             sort_order = 2  WHERE id = '01JD0000000000000000000006';
UPDATE categories SET name = '音楽・ゲーム・映像',       sort_order = 6  WHERE id = '01JD0000000000000000000007';
UPDATE categories SET name = 'その他',                   sort_order = 11 WHERE id = '01JD0000000000000000000008';
INSERT INTO categories (id, parent_id, name, sort_order) VALUES
  ('01JD0000000000000000000009', NULL, 'スポーツ・レジャー',   7),
  ('01JD000000000000000000000A', NULL, 'コスメ・香水・美容',   9),
  ('01JD000000000000000000000B', NULL, 'ベビー・キッズ',       10);
