package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Vertex は Gemini の streamGenerateContent を SSE で呼ぶ。
type Vertex struct {
	Project  string
	Location string // "global" を推奨（Flash-Lite は東京リージョンに無い。global は近い拠点に振り分けられる）
	Model    string
	Token    TokenSource
	HTTP     *http.Client
	BaseURL  string // テスト用。空なら Location から決める
}

func (v *Vertex) endpoint() string {
	base := v.BaseURL
	if base == "" {
		if v.Location == "global" {
			base = "https://aiplatform.googleapis.com"
		} else {
			base = "https://" + v.Location + "-aiplatform.googleapis.com"
		}
	}
	return fmt.Sprintf("%s/v1/projects/%s/locations/%s/publishers/google/models/%s:streamGenerateContent?alt=sse",
		base, v.Project, v.Location, v.Model)
}

type part struct {
	Text       string      `json:"text,omitempty"`
	InlineData *inlineData `json:"inlineData,omitempty"`
	Thought    bool        `json:"thought,omitempty"`
}

type inlineData struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

type content struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

type generateRequest struct {
	Contents          []content      `json:"contents"`
	SystemInstruction content        `json:"systemInstruction"`
	GenerationConfig  map[string]any `json:"generationConfig"`
}

type streamChunk struct {
	Candidates []struct {
		Content      content `json:"content"`
		FinishReason string  `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
}

func (v *Vertex) StreamDescription(ctx context.Context, in DescribeInput, emit func(string) error) error {
	return v.stream(ctx, withLang(systemPrompt, in.Lang), withImages(BuildUserText(in), in.Images), map[string]any{
		"temperature":     0.6,
		"maxOutputTokens": 1024,
		// 説明文は深い推論がいらないので、考える時間を最小にして最初の文字を早く出す
		"thinkingConfig": map[string]any{"thinkingLevel": "MINIMAL"},
	}, emit)
}

func withImages(text string, imgs []Image) []part {
	parts := []part{{Text: text}}
	for _, img := range imgs {
		parts = append(parts, part{InlineData: &inlineData{MIMEType: img.MIMEType, Data: base64.StdEncoding.EncodeToString(img.Data)}})
	}
	return parts
}

// stream は streamGenerateContent を SSE で呼び、本文の文字を順に emit に渡す。
func (v *Vertex) stream(ctx context.Context, system string, parts []part, cfg map[string]any, emit func(string) error) error {
	body, err := json.Marshal(generateRequest{
		Contents:          []content{{Role: "user", Parts: parts}},
		SystemInstruction: content{Parts: []part{{Text: system}}},
		GenerationConfig:  cfg,
	})
	if err != nil {
		return err
	}
	tok, err := v.Token.Token(ctx)
	if err != nil {
		return fmt.Errorf("token: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.endpoint(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")

	resp, err := v.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("vertex: %d %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return readSSE(resp.Body, emit)
}

// readSSE は Gemini の SSE（"data: {...}" の行が続く）から本文の文字だけを取り出す。
func readSSE(r io.Reader, emit func(string) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	got := false
	for sc.Scan() {
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		var ch streamChunk
		if err := json.Unmarshal([]byte(strings.TrimSpace(data)), &ch); err != nil {
			return fmt.Errorf("vertex: bad chunk: %w", err)
		}
		if ch.PromptFeedback != nil && ch.PromptFeedback.BlockReason != "" {
			return ErrBlocked
		}
		for _, c := range ch.Candidates {
			for _, p := range c.Content.Parts {
				if p.Thought || p.Text == "" {
					continue // 思考の過程は画面に出さない
				}
				got = true
				if err := emit(p.Text); err != nil {
					return err
				}
			}
			if c.FinishReason == "SAFETY" || c.FinishReason == "PROHIBITED_CONTENT" || c.FinishReason == "BLOCKLIST" {
				return ErrBlocked
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !got {
		return fmt.Errorf("vertex: empty response")
	}
	return nil
}

// Fake は開発用（メモリモード・テスト）。決まった文章を少しずつ返す。
type Fake struct{ Delay time.Duration }

func (f Fake) StreamDescription(ctx context.Context, in DescribeInput, emit func(string) error) error {
	title := in.Title
	if title == "" {
		title = "こちらの商品"
	}
	text := fmt.Sprintf("%sを出品します。写真%d枚を添付しています。状態は「%s」です。\nしばらく使っていたもので、大きな傷や汚れは見当たりません。\n【要確認】書き込みの有無を書き足してください。",
		title, len(in.Images), orDefault(in.Condition, "未選択"))
	for _, r := range splitEvery(text, 8) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(f.Delay):
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func splitEvery(s string, n int) []string {
	r := []rune(s)
	var out []string
	for i := 0; i < len(r); i += n {
		out = append(out, string(r[i:min(i+n, len(r))]))
	}
	return out
}
