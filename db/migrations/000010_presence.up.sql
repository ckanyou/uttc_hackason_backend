-- オンライン表示。online_until は「この時刻まではオンラインとみなす」（画面を見ている間、通信のたびに延びる）。
-- 画面を閉じる・別のタブに移ると、すぐ now にして「オフライン」にする。last_seen_at は最後に見えた時刻（「◯分前」に使う）。
-- 何台のサーバーで動いても同じ答えになるよう、メモリでなく DB に持つ（書き込みは1人15秒に1回まで）。
ALTER TABLE users
  ADD COLUMN online_until DATETIME(6) NULL,
  ADD COLUMN last_seen_at DATETIME(6) NULL;
