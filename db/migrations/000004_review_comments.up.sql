-- 評価（3段階）をやめ、取引コメントだけにする。新しいコメントは rating = 0。古い評価はそのまま残す。
-- CHECK を外して既定値を付けるだけなので、古いコードのままでも動く（先に流してよい）。
ALTER TABLE reviews DROP CHECK chk_reviews_rating;
ALTER TABLE reviews MODIFY rating TINYINT UNSIGNED NOT NULL DEFAULT 0;
