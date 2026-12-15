// Package auth verifies auth-service EdDSA access tokens and obtains service tokens.
package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Options struct {
	JWKSURL    string
	Issuer     string
	Audience   string
	ClockSkew  time.Duration
	HTTPClient *http.Client
	Now        func() time.Time
}

type Verifier struct {
	opt          Options
	mu           sync.Mutex
	keys         map[string]ed25519.PublicKey
	fetched      time.Time
	lastAttempt  time.Time
	refreshMu    sync.Mutex
}

func NewVerifier(opt Options) *Verifier {
	if opt.HTTPClient == nil {
		opt.HTTPClient = &http.Client{Timeout: 3 * time.Second}
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	return &Verifier{opt: opt, keys: map[string]ed25519.PublicKey{}}
}

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
}
type jwks struct {
	Keys []jwk `json:"keys"`
}

func (v *Verifier) refresh(ctx context.Context) error {
	// Serialize fetches. A refresh that just finished also satisfies the
	// callers that queued behind it, instead of stampeding the JWKS endpoint.
	v.refreshMu.Lock()
	defer v.refreshMu.Unlock()
	now := v.opt.Now()
	v.mu.Lock()
	if !v.fetched.IsZero() && now.Sub(v.fetched) < 5*time.Minute {
		v.mu.Unlock()
		return nil
	}
	if !v.lastAttempt.IsZero() && now.Sub(v.lastAttempt) < time.Second {
		v.mu.Unlock()
		return fmt.Errorf("jwks refresh throttled")
	}
	v.lastAttempt = now
	v.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.opt.JWKSURL, nil)
	if err != nil {
		return err
	}
	resp, err := v.opt.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("jwks http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var set jwks
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return err
	}
	keys := map[string]ed25519.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.Kid == "" {
			continue
		}
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		keys[k.Kid] = ed25519.PublicKey(x)
	}
	if len(keys) == 0 {
		return fmt.Errorf("jwks has no usable Ed25519 keys")
	}
	v.mu.Lock()
	v.keys = keys
	v.fetched = v.opt.Now()
	v.mu.Unlock()
	return nil
}

func (v *Verifier) key(ctx context.Context, kid string) (ed25519.PublicKey, error) {
	v.mu.Lock()
	k := v.keys[kid]
	fetched := v.fetched
	v.mu.Unlock()
	if k != nil && v.opt.Now().Sub(fetched) < 5*time.Minute {
		return k, nil
	}
	if err := v.refresh(ctx); err != nil {
		if k != nil {
			return k, nil
		}
		return nil, err
	}
	v.mu.Lock()
	k = v.keys[kid]
	v.mu.Unlock()
	if k == nil {
		return nil, fmt.Errorf("unknown kid")
	}
	return k, nil
}

type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*a = []string{s}
		return nil
	}
	var xs []string
	if err := json.Unmarshal(b, &xs); err != nil {
		return err
	}
	*a = xs
	return nil
}

type Claims struct {
	Iss      string   `json:"iss"`
	Aud      audience `json:"aud"`
	Sub      string   `json:"sub"`
	UID      string   `json:"uid"`
	SID      string   `json:"sid"`
	CID      string   `json:"cid"`
	TokenUse string   `json:"token_use"`
	Scope    string   `json:"scope"`
	Iat      int64    `json:"iat"`
	Exp      int64    `json:"exp"`
	JTI      string   `json:"jti"`
	UserID   int64    `json:"-"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// VerifyError carries a stable API code so the HTTP layer can keep the contract.
type VerifyError struct {
	Code    int
	HTTP    int
	Message string
}

func (e *VerifyError) Error() string { return e.Message }

// Verify validates an access token. wantUse is "user" or "service"; scope is required for service calls.
func (v *Verifier) Verify(ctx context.Context, token, wantUse, scope string) (*Claims, *VerifyError) {
	if len(token) == 0 || len(token) > 8192 {
		return nil, &VerifyError{20001, 401, "缺少或非法的 access token"}
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, &VerifyError{20001, 401, "access token 格式错误"}
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, &VerifyError{20001, 401, "access token header 非法"}
	}
	pb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, &VerifyError{20001, 401, "access token payload 非法"}
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, &VerifyError{20001, 401, "access token 签名非法"}
	}
	var h jwtHeader
	if json.Unmarshal(hb, &h) != nil || h.Alg != "EdDSA" || (h.Typ != "" && h.Typ != "JWT") || h.Kid == "" {
		return nil, &VerifyError{20001, 401, "access token header 不受信任"}
	}
	var c Claims
	if json.Unmarshal(pb, &c) != nil {
		return nil, &VerifyError{20001, 401, "access token payload 非法"}
	}
	key, err := v.key(ctx, h.Kid)
	if err != nil {
		return nil, &VerifyError{20001, 401, "无法验证 access token 签名"}
	}
	if !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, &VerifyError{20001, 401, "access token 签名无效"}
	}
	now := v.opt.Now()
	skew := v.opt.ClockSkew
	if skew <= 0 {
		skew = 30 * time.Second
	}
	if c.Exp <= 0 || now.After(time.Unix(c.Exp, 0).Add(skew)) {
		return nil, &VerifyError{20002, 401, "access token 已过期"}
	}
	if c.Iat <= 0 || time.Unix(c.Iat, 0).After(now.Add(skew)) {
		return nil, &VerifyError{20001, 401, "access token iat 非法"}
	}
	if c.Iss != v.opt.Issuer {
		return nil, &VerifyError{20001, 401, "access token iss 不匹配"}
	}
	if !containsString(c.Aud, v.opt.Audience) {
		return nil, &VerifyError{20001, 401, "access token aud 不匹配"}
	}
	if c.Sub == "" || c.JTI == "" {
		return nil, &VerifyError{20001, 401, "access token 缺少必需 claims"}
	}
	if c.TokenUse != wantUse {
		return nil, &VerifyError{30001, 403, "access token 类型不匹配"}
	}
	if wantUse == "user" {
		uid, err := strconv.ParseInt(c.Sub, 10, 64)
		if err != nil || uid <= 0 || c.UID == "" || c.SID == "" {
			return nil, &VerifyError{20001, 401, "用户 access token claims 非法"}
		}
		c.UserID = uid
	} else {
		if c.CID == "" || c.Sub != "svc:"+c.CID {
			return nil, &VerifyError{20001, 401, "服务 access token claims 非法"}
		}
		if scope != "" && !hasScope(c.Scope, scope) {
			return nil, &VerifyError{30001, 403, "access token 缺少 scope: " + scope}
		}
	}
	return &c, nil
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
func hasScope(scope, want string) bool {
	for _, s := range strings.Fields(scope) {
		if s == want {
			return true
		}
	}
	return false
}

type TokenResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
		Scope       string `json:"scope"`
	} `json:"data"`
}

type TokenClient struct {
	URL, ClientID, ClientSecret string
	HTTPClient                  *http.Client
	Now                         func() time.Time
	mu                          sync.Mutex
	cached                      string
	exp                         time.Time
	scope                       string
}

func NewTokenClient(url, clientID, clientSecret string) *TokenClient {
	return &TokenClient{URL: url, ClientID: clientID, ClientSecret: clientSecret, HTTPClient: &http.Client{Timeout: 3 * time.Second}, Now: time.Now}
}

func (t *TokenClient) Invalidate(token string) {
	t.mu.Lock()
	if t.cached == token {
		t.cached = ""
		t.scope = ""
	}
	t.mu.Unlock()
}

func (t *TokenClient) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cached != "" && t.optNow().Before(t.exp.Add(-30*time.Second)) {
		return t.cached, nil
	}
	body, _ := json.Marshal(map[string]string{"client_id": t.ClientID, "client_secret": t.ClientSecret})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("service-token request failed: %w", err)
	}
	defer resp.Body.Close()
	var tr TokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr); err != nil {
		return "", fmt.Errorf("service-token invalid response (http %d)", resp.StatusCode)
	}
	if resp.StatusCode != 200 || tr.Code != 0 || tr.Data.AccessToken == "" {
		return "", fmt.Errorf("service-token rejected (http %d code %d)", resp.StatusCode, tr.Code)
	}
	ttl := time.Duration(tr.Data.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 900 * time.Second
	}
	t.cached = tr.Data.AccessToken
	t.exp = t.optNow().Add(ttl)
	t.scope = tr.Data.Scope
	return t.cached, nil
}

func (t *TokenClient) optNow() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}
