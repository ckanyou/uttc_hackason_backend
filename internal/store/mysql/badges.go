package mysql

import (
	"context"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// 未読: 最後のメッセージが相手からで、自分の既読がそれより前（または未読）。
// buyer / seller それぞれの索引で引けるよう、OR でまとめずに2つの条件を足す。
const countUnreadSQL = `SELECT
 (SELECT COUNT(*) FROM conversations WHERE buyer_id = ? AND last_sender_id IS NOT NULL AND last_sender_id <> ?
   AND (buyer_read_at IS NULL OR buyer_read_at < last_message_at))
+(SELECT COUNT(*) FROM conversations WHERE seller_id = ? AND last_sender_id IS NOT NULL AND last_sender_id <> ?
   AND (seller_read_at IS NULL OR seller_read_at < last_message_at))`

// 自分の番: 出品者は「支払済（受け渡し）」「購入者の評価済（出品者の評価）」、購入者は「受け渡し済（評価）」。
// domain.TxStatus.WaitingOn と同じ表。
const countMyTurnSQL = `SELECT
 (SELECT COUNT(*) FROM transactions WHERE seller_id = ? AND status IN ('paid', 'buyer_reviewed'))
+(SELECT COUNT(*) FROM transactions WHERE buyer_id = ? AND status = 'handed_over')`

func (s *Store) CountBadges(ctx context.Context, userID string) (domain.Badges, error) {
	var b domain.Badges
	if err := s.db.QueryRowContext(ctx, countUnreadSQL, userID, userID, userID, userID).Scan(&b.UnreadMessages); err != nil {
		return b, err
	}
	if err := s.db.QueryRowContext(ctx, countMyTurnSQL, userID, userID).Scan(&b.MyTurn); err != nil {
		return b, err
	}
	// 未読のお知らせ: 索引 (user_id, read_at, created_at) の先頭2列で数えられる
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id = ? AND read_at IS NULL`, userID).Scan(&b.Notifications)
	return b, err
}
