package ai

// 利用者が画面を英語にしているときは、AI の答え（説明文・回答・理由・下書き）も英語で書かせる。
// 指示文そのものは日本語のまま（モデルは指示の言語と出力の言語を分けて扱える）で、最後に出力の言語だけ足す。

// LangEN は英語。空（既定）は日本語。
const LangEN = "en"

const englishNote = `

出力の言語: 利用者は英語で使っている。利用者に見せる文（説明文・回答・理由・下書きなど）は、すべて自然な英語で書く。
ただし、決められた印（【不明】【要確認】）と、JSON の項目名・決まった値はそのまま使う。`

// withLang は、英語なら指示文に出力の言語を足す。
func withLang(prompt, lang string) string {
	if lang == LangEN {
		return prompt + englishNote
	}
	return prompt
}
