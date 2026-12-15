package token

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func testManager(t *testing.T, skew time.Duration) *Manager {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	m, err := NewManager("auth-service", "retain-the-word", "k1", priv, nil, skew)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return m
}

func TestUserTokenRoundTrip(t *testing.T) {
	m := testManager(t, 30*time.Second)
	raw, err := m.SignUser(42, "u_000042", "family-1", time.Hour)
	if err != nil {
		t.Fatalf("SignUser: %v", err)
	}
	c, err := m.Verify(raw)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if c.Sub != "42" || c.UID != "u_000042" || c.SID != "family-1" || c.TokenUse != UserTokenUse {
		t.Fatalf("unexpected claims: %+v", c)
	}
	uid, err := c.UserID()
	if err != nil || uid != 42 {
		t.Fatalf("UserID=%d err=%v", uid, err)
	}
}

func TestServiceTokenScope(t *testing.T) {
	m := testManager(t, 30*time.Second)
	raw, err := m.SignService("srs", "users:settings:read word:internal:read", time.Hour)
	if err != nil {
		t.Fatalf("SignService: %v", err)
	}
	c, err := m.Verify(raw)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if c.TokenUse != ServiceTokenUse || !c.HasScope("word:internal:read") || c.HasScope("train:compute") {
		t.Fatalf("scope check failed: %+v", c)
	}
}

func TestTokenRejectsTamperingAndWrongKey(t *testing.T) {
	m := testManager(t, 30*time.Second)
	raw, _ := m.SignUser(1, "u_000001", "f", time.Hour)
	parts := strings.Split(raw, ".")
	sig := parts[2]
	first := "A"
	if sig[0] == 'A' {
		first = "B"
	}
	if _, err := m.Verify(parts[0] + "." + parts[1] + "." + first + sig[1:]); err == nil {
		t.Fatal("tampered signature accepted")
	}
	otherSeed := make([]byte, ed25519.SeedSize)
	for i := range otherSeed {
		otherSeed[i] = 0xAA
	}
	other, err := NewManager("auth-service", "retain-the-word", "k1", ed25519.NewKeyFromSeed(otherSeed), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Verify(raw); err == nil {
		t.Fatal("token verified with wrong key")
	}
	if _, err := m.Verify("not.a.jwt"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestExpiredToken(t *testing.T) {
	m := testManager(t, 0)
	now := time.Now()
	m.SetClock(func() time.Time { return now })
	raw, err := m.SignUser(1, "u_000001", "f", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m.SetClock(func() time.Time { return now.Add(11 * time.Second) })
	if _, err := m.Verify(raw); !errors.Is(err, ErrExpired) {
		t.Fatalf("want ErrExpired, got %v", err)
	}
}

func TestAlgorithmConfusionRejected(t *testing.T) {
	m := testManager(t, time.Minute)
	// 手写 alg=none 的 token
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT","kid":"k1"}`))
	p := base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"auth-service","aud":"retain-the-word","sub":"1","uid":"u_000001","sid":"f","token_use":"user","iat":1,"exp":9999999999,"jti":"j"}`))
	if _, err := m.Verify(h + "." + p + "."); err == nil {
		t.Fatal("alg=none accepted")
	}
}

func TestWrongAudienceRejected(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	m1, _ := NewManager("auth-service", "other-aud", "k1", priv, nil, time.Minute)
	raw, _ := m1.SignUser(1, "u_000001", "f", time.Hour)
	m2, _ := NewManager("auth-service", "retain-the-word", "k1", priv, nil, time.Minute)
	if _, err := m2.Verify(raw); err == nil {
		t.Fatal("wrong audience accepted")
	}
}

func TestJWKSFormat(t *testing.T) {
	m := testManager(t, time.Minute)
	doc := m.JWKS()
	raw, _ := json.Marshal(doc)
	var parsed struct {
		Keys []struct {
			Kty, Crv, X, Kid, Use, Alg string
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("JWKS json: %v", err)
	}
	if len(parsed.Keys) != 1 || parsed.Keys[0].Kty != "OKP" || parsed.Keys[0].Crv != "Ed25519" || parsed.Keys[0].Kid != "k1" || parsed.Keys[0].X == "" {
		t.Fatalf("unexpected JWKS: %s", raw)
	}
}

func TestDecodeSeedRejectsBadInput(t *testing.T) {
	if _, err := DecodeEd25519Seed("abc"); err == nil {
		t.Fatal("invalid seed accepted")
	}
}
