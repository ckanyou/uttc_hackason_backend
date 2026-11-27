package domain

import (
	"regexp"
	"time"
)

// PerfMetrics は受け付ける計測の名前。ここに無い名前は捨てる（任意の名前で DB を埋めさせない）。
var PerfMetrics = []string{
	"nav",        // 画面遷移（クリック → 描画完了）
	"ttfb",       // 最初のバイトが届くまで（初回表示）
	"fcp",        // 最初の描画
	"lcp",        // 一番大きい要素の描画
	"api",        // API のサーバー処理時間（Server-Timing）
	"ai_desc",    // AI の説明文: ボタン → 最初の文字
	"ai_qa",      // AI の回答: 質問 → 最初の文字（以前の答えの再利用を除く）
	"ai_qa_hit",  // AI の回答: 以前の答えを再利用したとき
	"dm_deliver", // DM: 相手が送ってから画面に出るまでは測れないので、送信の往復時間
}

const MaxPerfMs = 60_000

var perfPath = regexp.MustCompile(`^/[a-z0-9/$_-]{0,63}$`)

// PerfEvent は1回の計測。path は実際の URL ではなく、ルートの形（/items/$id）だけを受け付ける（個人を特定できる値を残さない）。
type PerfEvent struct {
	Name      string    `json:"name"`
	Ms        int       `json:"ms"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"-"`
}

func (e PerfEvent) Valid() bool {
	ok := false
	for _, n := range PerfMetrics {
		ok = ok || n == e.Name
	}
	return ok && e.Ms >= 0 && e.Ms <= MaxPerfMs && (e.Path == "" || perfPath.MatchString(e.Path))
}

// PerfStat は1つの計測の集計。
type PerfStat struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	P50   int    `json:"p50"`
	P75   int    `json:"p75"`
	P95   int    `json:"p95"`
}
