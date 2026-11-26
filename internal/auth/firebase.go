// Package auth は Firebase Authentication の ID トークンを検証する。
//
// Firebase Admin SDK を使わず、Firebase 公式ドキュメント
// 「サードパーティの JWT ライブラリを使用して ID トークンを検証する」の手順を標準ライブラリで実装している。
// 公開鍵はキャッシュするので、リクエストごとの外部通信は発生しない（速さとの両立）。
package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const googleCertsURL = "https://www.googleapis.com/robot/v1/metadata/x509/securetoken@system.gserviceaccount.com"

var ErrInvalidToken = errors.New("invalid token")

// Verifier はトークンを検証して Firebase の UID を返す。
type Verifier interface {
	Verify(ctx context.Context, token string) (uid string, err error)
}

// FirebaseVerifier は本番用の検証器。
type FirebaseVerifier struct {
	projectID string
	certsURL  string
	client    *http.Client
	now       func() time.Time
	leeway    time.Duration

	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	expiresAt time.Time
	lastFetch time.Time
}

func NewFirebaseVerifier(projectID string) *FirebaseVerifier {
	return &FirebaseVerifier{
		projectID: projectID,
		certsURL:  googleCertsURL,
		client:    &http.Client{Timeout: 5 * time.Second},
		now:       time.Now,
		leeway:    30 * time.Second,
	}
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type jwtClaims struct {
	Iss      string          `json:"iss"`
	Aud      json.RawMessage `json:"aud"`
	Sub      string          `json:"sub"`
	Exp      int64           `json:"exp"`
	Iat      int64           `json:"iat"`
	AuthTime int64           `json:"auth_time"`
}

func (v *FirebaseVerifier) Verify(ctx context.Context, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(token) > 4096 {
		return "", ErrInvalidToken
	}
	var h jwtHeader
	if err := decodeSegment(parts[0], &h); err != nil {
		return "", ErrInvalidToken
	}
	// alg を固定して "none" や HS256 へのすり替え攻撃を防ぐ。
	if h.Alg != "RS256" || h.Kid == "" {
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

	var c jwtClaims
	if err := decodeSegment(parts[1], &c); err != nil {
		return "", ErrInvalidToken
	}
	now := v.now()
	switch {
	case c.Iss != "https://securetoken.google.com/"+v.projectID:
	case !audienceMatches(c.Aud, v.projectID):
	case c.Sub == "" || len(c.Sub) > 128:
	case now.After(time.Unix(c.Exp, 0).Add(v.leeway)):
	case time.Unix(c.Iat, 0).After(now.Add(v.leeway)):
	case c.AuthTime == 0 || time.Unix(c.AuthTime, 0).After(now.Add(v.leeway)):
	default:
		return c.Sub, nil
	}
	return "", ErrInvalidToken
}

func audienceMatches(raw json.RawMessage, projectID string) bool {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s == projectID
	}
	return false // Firebase の aud は常に文字列。配列は受け付けない。
}

func decodeSegment(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// key は kid に対応する公開鍵を返す。キャッシュ期限切れか未知の kid のときだけ取得し直す。
func (v *FirebaseVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.RLock()
	k, ok := v.keys[kid]
	fresh := v.now().Before(v.expiresAt)
	v.mu.RUnlock()
	if ok && fresh {
		return k, nil
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	// 他のゴルーチンが取得済みかもしれないので再確認。
	if k, ok := v.keys[kid]; ok && v.now().Before(v.expiresAt) {
		return k, nil
	}
	// 未知の kid を大量に送られても取得は1分に1回まで（Google への負荷と遅延の増幅を防ぐ）。
	if v.now().Sub(v.lastFetch) < time.Minute && v.now().Before(v.expiresAt) {
		return nil, ErrInvalidToken
	}
	if err := v.fetch(ctx); err != nil {
		if k, ok := v.keys[kid]; ok { // 取得失敗時は古い鍵で継続
			return k, nil
		}
		return nil, fmt.Errorf("fetch firebase certs: %w", err)
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, ErrInvalidToken
}

func (v *FirebaseVerifier) fetch(ctx context.Context) error {
	v.lastFetch = v.now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certsURL, nil)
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
	var certs map[string]string
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&certs); err != nil {
		return err
	}
	keys := make(map[string]*rsa.PublicKey, len(certs))
	for kid, p := range certs {
		block, _ := pem.Decode([]byte(p))
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		if pk, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			keys[kid] = pk
		}
	}
	if len(keys) == 0 {
		return errors.New("no keys")
	}
	v.keys = keys
	v.expiresAt = v.now().Add(maxAge(resp.Header.Get("Cache-Control")))
	return nil
}

func maxAge(cc string) time.Duration {
	for _, d := range strings.Split(cc, ",") {
		d = strings.TrimSpace(d)
		if s, ok := strings.CutPrefix(d, "max-age="); ok {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return time.Duration(n) * time.Second
			}
		}
	}
	return time.Hour
}

// DevVerifier はローカル開発専用。"dev:<uid>" 形式のトークンをそのまま受け入れる。
// main で APP_ENV=development のときだけ使われ、本番では起動時に拒否される。
type DevVerifier struct{}

func (DevVerifier) Verify(_ context.Context, token string) (string, error) {
	uid, ok := strings.CutPrefix(token, "dev:")
	if !ok || uid == "" || len(uid) > 128 {
		return "", ErrInvalidToken
	}
	return uid, nil
}
