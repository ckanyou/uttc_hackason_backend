DROP TABLE IF EXISTS bids;
ALTER TABLE items
  DROP KEY idx_items_auction_open,
  DROP COLUMN top_bidder_id,
  DROP COLUMN bid_count,
  DROP COLUMN auction_closed_at,
  DROP COLUMN auction_ends_at,
  DROP COLUMN start_price,
  DROP COLUMN sale_type;
