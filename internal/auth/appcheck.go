package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

const appCheckJWKSURL = "https://firebaseappcheck.googleapis.com/v1/jwks"

// AppCheckVerifier は Firebase App Check のトークンを検証する。
// 公式ドキュメント「カスタムバックエンドで App Check トークンを検証する」の手順を標準ライブラリで実装している:
// RS256・typ=JWT・署名（JWKS の公開鍵）・iss=https://firebaseappcheck.googleapis.com/<プロジェクト番号>・
// aud に projects/<プロジェクト番号> を含む・期限内。公開鍵はキャッシュするので、リクエストごとの外部通信は無い。
type AppCheckVerifier struct {
	projectNumber string
	jwksURL       string
	client        *http.Client
	now           func() time.Time

	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	expiresAt time.Time
	lastFetch time.Time
}

func NewAppCheckVerifier(projectNumber string) *AppCheckVerifier {
	return &AppCheckVerifier{
		projectNumber: projectNumber, jwksURL: appCheckJWKSURL,
		client: &http.Client{Timeout: 5 * time.Second}, now: time.Now,
	}
}

type appCheckHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

type appCheckClaims struct {
	Iss string          `json:"iss"`
	Aud json.RawMessage `json:"aud"`
	Sub string          `json:"sub"` // アプリ ID
	Exp int64           `json:"exp"`
	Iat int64           `json:"iat"`
}

// Verify は正しいトークンならアプリ ID を返す。
func (v *AppCheckVerifier) Verify(ctx context.Context, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(token) > 4096 {
		return "", ErrInvalidToken
	}
	var h appCheckHeader
	if err := decodeSegment(parts[0], &h); err != nil {
		return "", ErrInvalidToken
	}
	if h.Alg != "RS256" || h.Typ != "JWT" || h.Kid == "" {
		return "", ErrInvalidToken
	}
	key, err := v.key(ctx, h.Kid)
	if err != nil {
		return "", err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", ErrInvalidToken
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return "", ErrInvalidToken
	}
	var c appCheckClaims
	if err := decodeSegment(parts[1], &c); err != nil {
		return "", ErrInvalidToken
	}
	now := v.now()
	const leeway = 30 * time.Second
	switch {
	case c.Iss != "https://firebaseappcheck.googleapis.com/"+v.projectNumber:
	case !audienceContains(c.Aud, "projects/"+v.projectNumber):
	case c.Sub == "":
	case now.After(time.Unix(c.Exp, 0).Add(leeway)):
	case time.Unix(c.Iat, 0).After(now.Add(leeway)):
	default:
		return c.Sub, nil
	}
	return "", ErrInvalidToken
}

// audienceContains は aud（App Check では文字列の配列）に want が含まれるか。
func audienceContains(raw json.RawMessage, want string) bool {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, a := range list {
			if a == want {
				return true
			}
		}
		return false
	}
	var s string
	return json.Unmarshal(raw, &s) == nil && s == want
}

func (v *AppCheckVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.RLock()
	k, ok := v.keys[kid]
	fresh := v.now().Before(v.expiresAt)
	v.mu.RUnlock()
	if ok && fresh {
		return k, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok && v.now().Before(v.expiresAt) {
		return k, nil
	}
	// 未知の kid を大量に送られても、取得は1分に1回まで
	if v.now().Sub(v.lastFetch) < time.Minute && v.now().Before(v.expiresAt) {
		return nil, ErrInvalidToken
	}
	if err := v.fetch(ctx); err != nil {
		if k, ok := v.keys[kid]; ok {
			return k, nil
		}
		return nil, fmt.Errorf("fetch app check jwks: %w", err)
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, ErrInvalidToken
}

func (v *AppCheckVerifier) fetch(ctx context.Context) error {
	v.lastFetch = v.now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.jwksURL, nil)
	if err != nil {
		return err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty, Kid, N, E, Alg string
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return errors.New("no keys")
	}
	v.keys = keys
	// 公式の推奨は「6時間ごとに取り直す」。応答の max-age があればそちらに従う（短い方）
	ttl := 6 * time.Hour
	if m := maxAge(resp.Header.Get("Cache-Control")); resp.Header.Get("Cache-Control") != "" && m < ttl {
		ttl = m
	}
	v.expiresAt = v.now().Add(ttl)
	return nil
}
