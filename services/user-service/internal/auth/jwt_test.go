package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/user-service/internal/errs"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func signParts(t *testing.T, priv ed25519.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	h := base64.RawURLEncoding.EncodeToString(hb)
	p := base64.RawURLEncoding.EncodeToString(pb)
	sig := ed25519.Sign(priv, []byte(h+"."+p))
	return h + "." + p + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func signEdDSA(t *testing.T, priv ed25519.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	return signParts(t, priv, map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": kid}, claims)
}

func userClaims(now int64) map[string]any {
	return map[string]any{
		"iss": "auth-service", "aud": "retain-the-word", "sub": "42",
		"uid": "u_000042", "sid": "family-1", "token_use": "user",
		"iat": now - 10, "exp": now + 600, "jti": "jti-1",
	}
}

func serviceClaims(now int64) map[string]any {
	return map[string]any{
		"iss": "auth-service", "aud": "retain-the-word", "sub": "svc:srs-service",
		"cid": "srs-service", "scope": "foo users:settings:read", "token_use": "service",
		"iat": now - 10, "exp": now + 600, "jti": "jti-2",
	}
}

func newPureVerifier(pub ed25519.PublicKey, now time.Time) *Verifier {
	v := NewVerifier(Options{
		JWKSURL: "https://auth.invalid/auth/.well-known/jwks.json",
		Issuer:  "auth-service", Audience: "retain-the-word",
		ClockSkew: 30 * time.Second, Now: func() time.Time { return now },
	})
	v.installKeys(map[string]ed25519.PublicKey{"k1": pub}, now.Add(5*time.Minute))
	return v
}

func TestVerifyValidUserAndService(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	v := newPureVerifier(pub, now)
	claims, e := v.Verify(context.Background(), signEdDSA(t, priv, "k1", userClaims(now.Unix())), "user", "")
	if e != nil {
		t.Fatalf("valid user token: %v", e)
	}
	if claims.UserID != 42 || claims.UID != "u_000042" || claims.SID != "family-1" {
		t.Fatalf("user claims = %+v", claims)
	}

	sc := serviceClaims(now.Unix())
	sclaims, e := v.Verify(context.Background(), signEdDSA(t, priv, "k1", sc), "service", "users:settings:read")
	if e != nil {
		t.Fatalf("valid service token: %v", e)
	}
	if sclaims.ClientID != "srs-service" {
		t.Fatalf("service claims = %+v", sclaims)
	}

	cl := userClaims(now.Unix())
	cl["aud"] = []string{"other", "retain-the-word"}
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv, "k1", cl), "user", ""); e != nil {
		t.Fatalf("audience array containing expected value: %v", e)
	}
}

func TestVerifyRejects(t *testing.T) {
	_, priv := testKey(t)
	_, otherPriv := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	v := newPureVerifier(priv.Public().(ed25519.PublicKey), now)
	nowUnix := now.Unix()

	change := func(mutate func(map[string]any)) string {
		c := userClaims(nowUnix)
		mutate(c)
		return signEdDSA(t, priv, "k1", c)
	}
	badClaims := []struct {
		name string
		tok  string
		code int
		http int
	}{
		{"expired beyond skew", change(func(c map[string]any) { c["exp"] = nowUnix - 100 }), errs.TokenExpired, 401},
		{"iat in the future", change(func(c map[string]any) { c["iat"] = nowUnix + 40 }), errs.Unauthorized, 401},
		{"wrong issuer", change(func(c map[string]any) { c["iss"] = "other" }), errs.Unauthorized, 401},
		{"wrong audience", change(func(c map[string]any) { c["aud"] = "other" }), errs.Unauthorized, 401},
		{"audience array without ours", change(func(c map[string]any) { c["aud"] = []string{"a", "b"} }), errs.Unauthorized, 401},
		{"missing jti", change(func(c map[string]any) { delete(c, "jti") }), errs.Unauthorized, 401},
		{"empty jti", change(func(c map[string]any) { c["jti"] = "" }), errs.Unauthorized, 401},
		{"missing sub", change(func(c map[string]any) { delete(c, "sub") }), errs.Unauthorized, 401},
		{"sub non numeric", change(func(c map[string]any) { c["sub"] = "u_42" }), errs.Unauthorized, 401},
		{"sub zero", change(func(c map[string]any) { c["sub"] = "0" }), errs.Unauthorized, 401},
		{"sub negative", change(func(c map[string]any) { c["sub"] = "-1" }), errs.Unauthorized, 401},
		{"missing uid", change(func(c map[string]any) { delete(c, "uid") }), errs.Unauthorized, 401},
		{"missing sid", change(func(c map[string]any) { delete(c, "sid") }), errs.Unauthorized, 401},
		{"refresh token use", change(func(c map[string]any) { c["token_use"] = "refresh" }), errs.Forbidden, 403},
		{"legacy token_use", change(func(c map[string]any) { c["token_use"] = "access" }), errs.Forbidden, 403},
		{"missing token_use", change(func(c map[string]any) { delete(c, "token_use") }), errs.Forbidden, 403},
	}
	for _, tc := range badClaims {
		t.Run(tc.name, func(t *testing.T) {
			_, e := v.Verify(context.Background(), tc.tok, "user", "")
			if e == nil || e.Code != tc.code || e.HTTP != tc.http {
				t.Fatalf("Verify() error = %+v, want code %d http %d", e, tc.code, tc.http)
			}
		})
	}

	headerCases := []struct {
		name   string
		header map[string]any
	}{
		{"alg none", map[string]any{"alg": "none", "typ": "JWT", "kid": "k1"}},
		{"alg HS256", map[string]any{"alg": "HS256", "typ": "JWT", "kid": "k1"}},
		{"kid missing", map[string]any{"alg": "EdDSA", "typ": "JWT"}},
		{"typ unsupported", map[string]any{"alg": "EdDSA", "typ": "JWE", "kid": "k1"}},
	}
	for _, tc := range headerCases {
		t.Run(tc.name, func(t *testing.T) {
			tok := signParts(t, priv, tc.header, userClaims(nowUnix))
			if _, e := v.Verify(context.Background(), tok, "user", ""); e == nil || e.Code != errs.Unauthorized || e.HTTP != 401 {
				t.Fatalf("error = %+v, want 401/%d", e, errs.Unauthorized)
			}
		})
	}

	badSignature := signEdDSA(t, otherPriv, "k1", userClaims(nowUnix))
	parts := strings.Split(badSignature, ".")
	parts[2] = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0}, ed25519.SignatureSize))
	tampered := strings.Join(parts, ".")
	for name, raw := range map[string]string{
		"empty token": "", "one segment": "abc", "two segments": "a.b",
		"non base64 header": "*.e30.c2ln", "huge token": strings.Repeat("a", 8193),
		"signature with other key": badSignature, "all zero signature": tampered,
	} {
		t.Run(name, func(t *testing.T) {
			if _, e := v.Verify(context.Background(), raw, "user", ""); e == nil || e.Code != errs.Unauthorized || e.HTTP != 401 {
				t.Fatalf("error = %+v, want 401/%d", e, errs.Unauthorized)
			}
		})
	}

	// A valid user token must not pass the service-only route.
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv, "k1", userClaims(nowUnix)), "service", "users:settings:read"); e == nil || e.Code != errs.Forbidden || e.HTTP != 403 {
		t.Fatalf("user token on service route = %+v", e)
	}
}

func TestVerifyServiceTokenClaimsAndScope(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	v := newPureVerifier(pub, now)
	sc := serviceClaims(now.Unix())
	sign := func(mutate func(map[string]any)) string {
		c := map[string]any{}
		for k, val := range sc {
			c[k] = val
		}
		if mutate != nil {
			mutate(c)
		}
		return signEdDSA(t, priv, "k1", c)
	}
	for name, tc := range map[string]struct {
		tok  string
		code int
	}{
		"missing scope":           {sign(func(c map[string]any) { delete(c, "scope") }), errs.Forbidden},
		"wrong scope":             {sign(func(c map[string]any) { c["scope"] = "users:settings:readx" }), errs.Forbidden},
		"missing cid":             {sign(func(c map[string]any) { delete(c, "cid") }), errs.Unauthorized},
		"sub not svc form":        {sign(func(c map[string]any) { c["sub"] = "service" }), errs.Unauthorized},
		"sub for a different cid": {sign(func(c map[string]any) { c["sub"] = "svc:other" }), errs.Unauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			_, e := v.Verify(context.Background(), tc.tok, "service", "users:settings:read")
			if e == nil || e.Code != tc.code {
				t.Fatalf("error = %+v, want code %d", e, tc.code)
			}
		})
	}
	// A service token is not a user token.
	if _, e := v.Verify(context.Background(), sign(nil), "user", ""); e == nil || e.Code != errs.Forbidden {
		t.Fatalf("service token on user route = %+v", e)
	}
}

func TestParseJWKSAndMaxAge(t *testing.T) {
	pub, _ := testKey(t)
	other, _ := testKey(t)
	x := base64.RawURLEncoding.EncodeToString(pub)
	body := map[string]any{"keys": []any{
		map[string]any{"kty": "OKP", "crv": "Ed25519", "x": x, "kid": "good", "use": "sig", "alg": "EdDSA"},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(other), "kid": "no-alg"},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "x": x, "kid": "wrong-alg", "alg": "HS256"},
		map[string]any{"kty": "RSA", "x": x, "kid": "bad-kty"},
		map[string]any{"kty": "OKP", "crv": "X25519", "x": x, "kid": "bad-crv"},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "x": "not-base64", "kid": "bad-x"},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "x": x, "kid": ""},
	}}
	raw, _ := json.Marshal(body)
	keys, err := parseJWKS(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys["good"] == nil || keys["no-alg"] == nil || keys["wrong-alg"] != nil {
		t.Fatalf("parseJWKS keys = %v", keys)
	}
	if _, err := parseJWKS([]byte("{}")); err == nil {
		t.Fatal("empty JWKS accepted")
	}
	if _, err := parseJWKS([]byte("not json")); err == nil {
		t.Fatal("invalid JWKS accepted")
	}
	for cc, want := range map[string]time.Duration{
		"":                     defaultKeyTTL,
		"public, max-age=60":   60 * time.Second,
		"max-age=0":            0,
		"MAX-AGE=15":           15 * time.Second,
		"max-age=-1":           defaultKeyTTL,
		"max-age=oops":         defaultKeyTTL,
		"no-store":             defaultKeyTTL,
		"max-age=7, max-age=2": 7 * time.Second,
	} {
		h := http.Header{}
		if cc != "" {
			h.Set("Cache-Control", cc)
		}
		if got := maxAge(h); got != want {
			t.Errorf("maxAge(%q) = %v, want %v", cc, got, want)
		}
	}
}

type stubJWKS struct {
	mu     sync.Mutex
	calls  int32
	status int
	header string
	body   []byte
}

func (s *stubJWKS) set(t *testing.T, cache string, status int, pubs map[string]ed25519.PublicKey) {
	t.Helper()
	keys := make([]map[string]any, 0, len(pubs))
	for kid, pub := range pubs {
		keys = append(keys, map[string]any{"kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(pub), "kid": kid, "use": "sig", "alg": "EdDSA"})
	}
	body, err := json.Marshal(map[string]any{"keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.status, s.header, s.body = status, cache, body
	s.mu.Unlock()
}

func (s *stubJWKS) RoundTrip(r *http.Request) (*http.Response, error) {
	atomic.AddInt32(&s.calls, 1)
	s.mu.Lock()
	status, header, body := s.status, s.header, append([]byte(nil), s.body...)
	s.mu.Unlock()
	if status == 0 {
		status = http.StatusOK
	}
	h := http.Header{}
	if header != "" {
		h.Set("Cache-Control", header)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(bytes.NewReader(body)), Header: h, Request: r}, nil
}

func (s *stubJWKS) callCount() int { return int(atomic.LoadInt32(&s.calls)) }

// TestJWKSRefreshCacheAndRotation exercises only the verifier's HTTP transport
// boundary. Real auth-service token compatibility is validated separately by
// the opt-in integration tests and deployment smoke; this is not an identity
// provider substitute.
func TestJWKSRefreshCacheAndRotation(t *testing.T) {
	pub1, priv1 := testKey(t)
	pub2, priv2 := testKey(t)
	_, priv3 := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	stub := &stubJWKS{}
	stub.set(t, "public, max-age=60", 200, map[string]ed25519.PublicKey{"k1": pub1})
	v := NewVerifier(Options{JWKSURL: "https://auth.invalid/jwks.json", Issuer: "auth-service", Audience: "retain-the-word", Now: func() time.Time { return now }, ClockSkew: 30 * time.Second, HTTPClient: &http.Client{Transport: stub}})
	tok1 := signEdDSA(t, priv1, "k1", userClaims(now.Unix()))
	if _, e := v.Verify(context.Background(), tok1, "user", ""); e != nil || stub.callCount() != 1 {
		t.Fatalf("first verify err=%v calls=%d, want 1 fetch", e, stub.callCount())
	}
	if _, e := v.Verify(context.Background(), tok1, "user", ""); e != nil || stub.callCount() != 1 {
		t.Fatalf("cached verify err=%v calls=%d, want still 1 fetch", e, stub.callCount())
	}

	// A new kid after the throttle window must force a JWKS refresh.
	now = now.Add(2 * time.Second)
	stub.set(t, "public, max-age=60", 200, map[string]ed25519.PublicKey{"k1": pub1, "k2": pub2})
	tok2 := signEdDSA(t, priv2, "k2", userClaims(now.Unix()))
	if _, e := v.Verify(context.Background(), tok2, "user", ""); e != nil || stub.callCount() != 2 {
		t.Fatalf("rotated kid err=%v calls=%d, want refresh to fetch k2", e, stub.callCount())
	}
	// Within one second a missing kid is rejected but does not stampede JWKS.
	tok3 := signEdDSA(t, priv3, "k3", userClaims(now.Unix()))
	if _, e := v.Verify(context.Background(), tok3, "user", ""); e == nil || e.Code != errs.Unauthorized || e.HTTP != 401 || stub.callCount() != 2 {
		t.Fatalf("throttled unknown kid err=%v calls=%d", e, stub.callCount())
	}
	now = now.Add(2 * time.Second)
	if _, e := v.Verify(context.Background(), tok3, "user", ""); e == nil || e.Code != errs.Unauthorized || stub.callCount() != 3 {
		t.Fatalf("refreshed unknown kid err=%v calls=%d", e, stub.callCount())
	}

	// Advancing past max-age must refresh; a previously cached old key alone is
	// not enough. The key set still includes k2, so the fresh token succeeds.
	now = now.Add(61 * time.Second)
	tok2b := signEdDSA(t, priv2, "k2", userClaims(now.Unix()))
	if _, e := v.Verify(context.Background(), tok2b, "user", ""); e != nil || stub.callCount() != 4 {
		t.Fatalf("expired cache err=%v calls=%d", e, stub.callCount())
	}
}

func TestJWKSRefreshFailureKeepsOnlyUnexpiredKeys(t *testing.T) {
	pub1, priv1 := testKey(t)
	_, priv2 := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	stub := &stubJWKS{}
	stub.set(t, "public, max-age=60", 200, map[string]ed25519.PublicKey{"k1": pub1})
	v := NewVerifier(Options{JWKSURL: "https://auth.invalid/jwks.json", Issuer: "auth-service", Audience: "retain-the-word", Now: func() time.Time { return now }, ClockSkew: 30 * time.Second, HTTPClient: &http.Client{Transport: stub}})
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv1, "k1", userClaims(now.Unix())), "user", ""); e != nil {
		t.Fatal(e)
	}
	now = now.Add(2 * time.Second)
	stub.set(t, "", 500, nil)
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv2, "k2", userClaims(now.Unix())), "user", ""); e == nil || e.Code != errs.Unavailable || e.HTTP != 503 || e.Msg != "鉴权公钥服务暂不可用" {
		t.Fatalf("unknown kid with failed refresh = %+v", e)
	}
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv1, "k1", userClaims(now.Unix())), "user", ""); e != nil {
		t.Fatalf("unexpired cached key should survive failed refresh: %v", e)
	}
	now = now.Add(61 * time.Second)
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv1, "k1", userClaims(now.Unix())), "user", ""); e == nil || e.Code != errs.Unavailable || e.HTTP != 503 {
		t.Fatalf("expired cached key after failed refresh = %+v", e)
	}
}

func TestJWKSConcurrentUnknownKidSingleRefresh(t *testing.T) {
	pub1, priv1 := testKey(t)
	pub2, priv2 := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	stub := &stubJWKS{}
	stub.set(t, "public, max-age=60", 200, map[string]ed25519.PublicKey{"k1": pub1})
	v := NewVerifier(Options{JWKSURL: "https://auth.invalid/jwks.json", Issuer: "auth-service", Audience: "retain-the-word", Now: func() time.Time { return now }, ClockSkew: 30 * time.Second, HTTPClient: &http.Client{Transport: stub}})
	if _, e := v.Verify(context.Background(), signEdDSA(t, priv1, "k1", userClaims(now.Unix())), "user", ""); e != nil {
		t.Fatal(e)
	}
	now = now.Add(2 * time.Second)
	stub.set(t, "public, max-age=60", 200, map[string]ed25519.PublicKey{"k1": pub1, "k2": pub2})
	tok := signEdDSA(t, priv2, "k2", userClaims(now.Unix()))
	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan *errs.E, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, e := v.Verify(context.Background(), tok, "user", ""); e != nil {
				errCh <- e
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Errorf("concurrent verify failed: %+v", e)
	}
	if stub.callCount() != 2 {
		t.Fatalf("JWKS fetches = %d, want initial + one coalesced refresh", stub.callCount())
	}
}

func TestInstallKeysStillRejectsTamperedClaims(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	v := newPureVerifier(pub, now)
	good := signEdDSA(t, priv, "k1", userClaims(now.Unix()))
	parts := strings.Split(good, ".")
	changed := userClaims(now.Unix())
	changed["uid"] = "u_attacker"
	pb, _ := json.Marshal(changed)
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString(pb) + "." + parts[2]
	if _, e := v.Verify(context.Background(), tampered, "user", ""); e == nil || e.Code != errs.Unauthorized {
		t.Fatalf("tampered payload error = %+v", e)
	}
}
