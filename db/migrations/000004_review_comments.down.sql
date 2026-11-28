UPDATE reviews SET rating = 2 WHERE rating = 0;
ALTER TABLE reviews MODIFY rating TINYINT UNSIGNED NOT NULL;
ALTER TABLE reviews ADD CONSTRAINT chk_reviews_rating CHECK (rating BETWEEN 1 AND 3);
