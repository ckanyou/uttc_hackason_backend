-- 購入時の支払方法と受け取り場所。既定値つきの列の追加なので、古いコードのままでも動く（先に流してよい）。
ALTER TABLE transactions
  ADD COLUMN payment_method VARCHAR(16)  NOT NULL DEFAULT '' AFTER status,
  ADD COLUMN delivery_place VARCHAR(100) NOT NULL DEFAULT '' AFTER payment_method;
