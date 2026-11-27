package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// TokenSource は Google API 用のアクセストークンを返す。
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// MetadataToken は Cloud Run のメタデータサーバーから、実行中のサービスアカウント（api-runtime）の
// トークンを取る。鍵ファイルは使わない。期限の1分前まで使い回す（毎回取りに行くと遅い）。
type MetadataToken struct {
	HTTP *http.Client
	URL  string // テスト用。空なら Cloud Run のメタデータサーバー

	mu      sync.Mutex
	token   string
	expires time.Time
}

const metadataTokenURL = "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token" //nolint:gosec // URL であって資格情報ではない

func (m *MetadataToken) Token(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.token != "" && time.Until(m.expires) > time.Minute {
		return m.token, nil
	}
	url := m.URL
	if url == "" {
		url = metadataTokenURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("metadata token: %d", resp.StatusCode)
	}
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return "", err
	}
	if t.AccessToken == "" {
		return "", fmt.Errorf("metadata token: empty")
	}
	m.token = t.AccessToken
	m.expires = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	return m.token, nil
}
