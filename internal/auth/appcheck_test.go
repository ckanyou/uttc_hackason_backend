package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppCheckVerifier(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		enc := base64.RawURLEncoding.EncodeToString
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": enc(key.N.Bytes()), "e": enc(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	defer srv.Close()
	v := NewAppCheckVerifier("123456789")
	v.jwksURL, v.client = srv.URL, srv.Client()

	now := time.Now()
	hdr := map[string]any{"alg": "RS256", "typ": "JWT", "kid": "k1"}
	good := map[string]any{
		"iss": "https://firebaseappcheck.googleapis.com/123456789",
		"aud": []string{"projects/123456789", "projects/my-project"},
		"sub": "1:123456789:web:abc", "exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
	}
	with := func(k string, val any) map[string]any {
		c := map[string]any{}
		for kk, vv := range good {
			c[kk] = vv
		}
		c[k] = val
		return c
	}
	if app, err := v.Verify(context.Background(), sign(t, key, hdr, good)); err != nil || app != "1:123456789:web:abc" {
		t.Fatalf("valid token: %q %v", app, err)
	}
	bad := map[string]string{
		"wrong issuer":    sign(t, key, hdr, with("iss", "https://firebaseappcheck.googleapis.com/999")),
		"wrong audience":  sign(t, key, hdr, with("aud", []string{"projects/999"})),
		"expired":         sign(t, key, hdr, with("exp", now.Add(-time.Hour).Unix())),
		"issued later":    sign(t, key, hdr, with("iat", now.Add(time.Hour).Unix())),
		"no subject":      sign(t, key, hdr, with("sub", "")),
		"other key":       sign(t, other, hdr, good),
		"alg none":        sign(t, key, map[string]any{"alg": "none", "typ": "JWT", "kid": "k1"}, good),
		"typ not JWT":     sign(t, key, map[string]any{"alg": "RS256", "typ": "x", "kid": "k1"}, good),
		"unknown kid":     sign(t, key, map[string]any{"alg": "RS256", "typ": "JWT", "kid": "k2"}, good),
		"not a jwt":       "abc",
		"firebase id tok": sign(t, key, hdr, with("iss", "https://securetoken.google.com/my-project")),
	}
	for name, tok := range bad {
		if _, err := v.Verify(context.Background(), tok); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
	// 公開鍵はキャッシュ。未知の kid でも取得し直すのは1分に1回まで
	if n := fetches.Load(); n != 1 {
		t.Fatalf("jwks fetched %d times", n)
	}
}
