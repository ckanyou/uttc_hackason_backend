DELETE FROM categories WHERE id IN ('01JD0000000000000000000009', '01JD000000000000000000000A', '01JD000000000000000000000B');
UPDATE categories SET name = '教科書・参考書', sort_order = 1 WHERE id = '01JD0000000000000000000001';
UPDATE categories SET name = '実験・製図用品', sort_order = 2 WHERE id = '01JD0000000000000000000002';
UPDATE categories SET name = 'PC・電子機器',   sort_order = 3 WHERE id = '01JD0000000000000000000003';
UPDATE categories SET name = '電子部品・工作', sort_order = 4 WHERE id = '01JD0000000000000000000004';
UPDATE categories SET name = '家具・家電',     sort_order = 5 WHERE id = '01JD0000000000000000000005';
UPDATE categories SET name = '衣類',           sort_order = 6 WHERE id = '01JD0000000000000000000006';
UPDATE categories SET name = '本・雑誌',       sort_order = 7 WHERE id = '01JD0000000000000000000007';
UPDATE categories SET name = 'その他',         sort_order = 8 WHERE id = '01JD0000000000000000000008';
ALTER TABLE transactions
  DROP COLUMN ship_address,
  DROP COLUMN ship_prefecture,
  DROP COLUMN ship_postal,
  DROP COLUMN ship_name,
  DROP COLUMN shipping_method;
ALTER TABLE items
  DROP COLUMN ship_days,
  DROP COLUMN ship_from,
  DROP COLUMN shipping_method,
  DROP COLUMN shipping_payer;
