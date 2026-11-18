package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const project = "uttc-test"

type fixture struct {
	key     *rsa.PrivateKey
	other   *rsa.PrivateKey
	srv     *httptest.Server
	fetches atomic.Int32
	now     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{now: time.Unix(1_800_000_000, 0)}
	var err error
	if f.key, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		t.Fatal(err)
	}
	if f.other, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: f.now.Add(-time.Hour), NotAfter: f.now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &f.key.PublicKey, f.key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.fetches.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_ = json.NewEncoder(w).Encode(map[string]string{"kid1": certPEM})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) verifier() *FirebaseVerifier {
	v := NewFirebaseVerifier(project)
	v.certsURL = f.srv.URL
	v.now = func() time.Time { return f.now }
	return v
}

func sign(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(header) + "." + enc(claims)
	d := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (f *fixture) claims() map[string]any {
	return map[string]any{
		"iss": "https://securetoken.google.com/" + project, "aud": project, "sub": "user-1",
		"iat": f.now.Add(-time.Minute).Unix(), "exp": f.now.Add(time.Hour).Unix(),
		"auth_time": f.now.Add(-time.Minute).Unix(),
	}
}

var hdr = map[string]any{"alg": "RS256", "kid": "kid1"}

func TestVerify_Valid(t *testing.T) {
	f := newFixture(t)
	v := f.verifier()
	uid, err := v.Verify(context.Background(), sign(t, f.key, hdr, f.claims()))
	if err != nil || uid != "user-1" {
		t.Fatalf("got %q %v", uid, err)
	}
	// 2回目以降はキャッシュから（外部通信なし）
	for i := 0; i < 10; i++ {
		_, _ = v.Verify(context.Background(), sign(t, f.key, hdr, f.claims()))
	}
	if n := f.fetches.Load(); n != 1 {
		t.Fatalf("certs fetched %d times, want 1", n)
	}
}

func TestVerify_Rejects(t *testing.T) {
	f := newFixture(t)
	mod := func(k string, val any) map[string]any { c := f.claims(); c[k] = val; return c }
	cases := []struct {
		name   string
		key    *rsa.PrivateKey
		header map[string]any
		claims map[string]any
	}{
		{"wrong signer", f.other, hdr, f.claims()},
		{"alg none", f.key, map[string]any{"alg": "none", "kid": "kid1"}, f.claims()},
		{"alg HS256", f.key, map[string]any{"alg": "HS256", "kid": "kid1"}, f.claims()},
		{"unknown kid", f.key, map[string]any{"alg": "RS256", "kid": "zzz"}, f.claims()},
		{"expired", f.key, hdr, mod("exp", f.now.Add(-time.Hour).Unix())},
		{"issued in future", f.key, hdr, mod("iat", f.now.Add(time.Hour).Unix())},
		{"wrong audience", f.key, hdr, mod("aud", "other-project")},
		{"audience array", f.key, hdr, mod("aud", []string{project})},
		{"wrong issuer", f.key, hdr, mod("iss", "https://evil.example/"+project)},
		{"empty sub", f.key, hdr, mod("sub", "")},
		{"no auth_time", f.key, hdr, mod("auth_time", 0)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := f.verifier()
			if _, err := v.Verify(context.Background(), sign(t, c.key, c.header, c.claims)); err == nil {
				t.Fatal("must be rejected")
			}
		})
	}
	for _, junk := range []string{"", "a.b", "a.b.c", "....", string(make([]byte, 5000))} {
		if _, err := f.verifier().Verify(context.Background(), junk); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("junk %q accepted", junk)
		}
	}
}

func TestVerify_TamperedPayload(t *testing.T) {
	f := newFixture(t)
	tok := sign(t, f.key, hdr, f.claims())
	other := sign(t, f.key, hdr, func() map[string]any { c := f.claims(); c["sub"] = "admin"; return c }())
	// 署名はそのままで payload だけ差し替える
	parts := splitToken(tok)
	forged := parts[0] + "." + splitToken(other)[1] + "." + parts[2]
	if _, err := f.verifier().Verify(context.Background(), forged); err == nil {
		t.Fatal("tampered token accepted")
	}
}

func splitToken(s string) [3]string {
	var out [3]string
	i := 0
	start := 0
	for j := 0; j < len(s); j++ {
		if s[j] == '.' {
			out[i] = s[start:j]
			i++
			start = j + 1
		}
	}
	out[2] = s[start:]
	return out
}

func TestUnknownKidFetchIsRateLimited(t *testing.T) {
	f := newFixture(t)
	v := f.verifier()
	_, _ = v.Verify(context.Background(), sign(t, f.key, hdr, f.claims()))
	bad := map[string]any{"alg": "RS256", "kid": "nope"}
	for i := 0; i < 50; i++ {
		_, _ = v.Verify(context.Background(), sign(t, f.key, bad, f.claims()))
	}
	if n := f.fetches.Load(); n > 2 {
		t.Fatalf("unknown kids caused %d fetches", n)
	}
}

func TestDevVerifier(t *testing.T) {
	if uid, err := (DevVerifier{}).Verify(context.Background(), "dev:alice"); err != nil || uid != "alice" {
		t.Fatal("dev token")
	}
	if _, err := (DevVerifier{}).Verify(context.Background(), "alice"); err == nil {
		t.Fatal("must require prefix")
	}
}
