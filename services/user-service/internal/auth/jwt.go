// Package auth verifies auth-service EdDSA access tokens using its public JWKS.
// It does not issue, refresh, or decode refresh tokens and never trusts identity
// headers such as X-User-Id or X-Service.
package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Taler97/retain-the-word/services/user-service/internal/errs"
)

const (
	defaultKeyTTL        = 5 * time.Minute
	defaultClockSkew     = 30 * time.Second
	refreshThrottle      = time.Second
	requiredServiceScope = "users:settings:read"
)

var errRefreshThrottled = errors.New("jwks refresh throttled")

type Options struct {
	JWKSURL    string
	Issuer     string
	Audience   string
	ClockSkew  time.Duration
	HTTPClient *http.Client
	Now        func() time.Time
}

type Verifier struct {
	opt Options

	mu          sync.Mutex
	keys        map[string]ed25519.PublicKey
	expires     time.Time
	lastAttempt time.Time
	generation  uint64
	refreshMu   sync.Mutex
}

func NewVerifier(opt Options) *Verifier {
	if opt.HTTPClient == nil {
		opt.HTTPClient = &http.Client{Timeout: 3 * time.Second}
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.ClockSkew <= 0 {
		opt.ClockSkew = defaultClockSkew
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

func parseJWKS(body []byte) (map[string]ed25519.PublicKey, error) {
	var set jwks
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, err
	}
	keys := map[string]ed25519.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.Kid == "" {
			continue
		}
		if (k.Alg != "" && k.Alg != "EdDSA") || (k.Use != "" && k.Use != "sig") {
			continue
		}
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		keys[k.Kid] = ed25519.PublicKey(x)
	}
	if len(keys) == 0 {
		return nil, errors.New("jwks has no usable Ed25519 keys")
	}
	return keys, nil
}

// maxAge returns the JWKS Cache-Control max-age in seconds. The contract default
// is five minutes when the header is absent or malformed.
func maxAge(h http.Header) time.Duration {
	for _, part := range strings.Split(h.Get("Cache-Control"), ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if !strings.HasPrefix(part, "max-age=") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(part, "max-age=")))
		if err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
	}
	return defaultKeyTTL
}

// refresh fetches a new JWKS. observedGen is the generation seen by the
// caller before it decided the kid was missing or the cache had expired; if
// another request already replaced the key set, the queued caller reuses it.
func (v *Verifier) refresh(ctx context.Context, observedGen uint64) error {
	v.refreshMu.Lock()
	defer v.refreshMu.Unlock()

	now := v.opt.Now()
	v.mu.Lock()
	if v.generation != observedGen {
		v.mu.Unlock()
		return nil
	}
	if !v.lastAttempt.IsZero() && now.Sub(v.lastAttempt) < refreshThrottle {
		v.mu.Unlock()
		return errRefreshThrottled
	}
	v.lastAttempt = now
	v.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.opt.JWKSURL, nil)
	if err != nil {
		return errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
	}
	resp, err := v.opt.HTTPClient.Do(req)
	if err != nil {
		return errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
	}
	keys, err := parseJWKS(body)
	if err != nil {
		return errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
	}
	ttl := maxAge(resp.Header)
	now = v.opt.Now()
	v.mu.Lock()
	v.keys = keys
	v.expires = now.Add(ttl)
	v.generation++
	v.mu.Unlock()
	return nil
}

// key returns the Ed25519 key for kid. A miss or expired cache triggers one
// refresh, serialized with all other refreshes. On refresh failure an
// unexpired cached key can still be used, but expired keys and missing kids
// never are.
func (v *Verifier) key(ctx context.Context, kid string) (ed25519.PublicKey, *errs.E) {
	now := v.opt.Now()
	v.mu.Lock()
	k := v.keys[kid]
	gen := v.generation
	expires := v.expires
	usable := k != nil && now.Before(expires)
	v.mu.Unlock()
	if usable {
		return k, nil
	}
	if err := v.refresh(ctx, gen); err != nil {
		v.mu.Lock()
		defer v.mu.Unlock()
		if errors.Is(err, errRefreshThrottled) {
			if v.opt.Now().Before(v.expires) {
				if cached, ok := v.keys[kid]; ok {
					return cached, nil
				}
				return nil, errs.Unauthorizedf(errs.Unauthorized, "access token kid 未知")
			}
			return nil, errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
		}
		if k != nil && v.opt.Now().Before(v.expires) {
			return k, nil
		}
		if e, ok := err.(*errs.E); ok {
			return nil, e
		}
		return nil, errs.New(errs.Unavailable, 503, "鉴权公钥服务暂不可用")
	}
	v.mu.Lock()
	k = v.keys[kid]
	expires = v.expires
	v.mu.Unlock()
	if k == nil {
		return nil, errs.Unauthorizedf(errs.Unauthorized, "access token kid 未知")
	}
	if !v.opt.Now().Before(expires) {
		return nil, errs.Unauthorizedf(errs.Unauthorized, "鉴权公钥已过期")
	}
	return k, nil
}

// installKeys is a narrow test seam for pure verification tests. Production
// always obtains keys from the auth-service JWKS URL.
func (v *Verifier) installKeys(keys map[string]ed25519.PublicKey, expires time.Time) {
	v.mu.Lock()
	v.keys = keys
	v.expires = expires
	v.generation++
	v.mu.Unlock()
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
	ClientID string   `json:"-"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

func invalidToken(msg string) *errs.E { return errs.Unauthorizedf(errs.Unauthorized, msg) }

// Verify validates an access token. wantUse is "user" or "service"; scope is
// required for service calls. Only the verified signed payload is trusted.
func (v *Verifier) Verify(ctx context.Context, token, wantUse, scope string) (*Claims, *errs.E) {
	if token == "" || len(token) > 8192 {
		return nil, invalidToken("缺少或非法的 access token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, invalidToken("access token 格式错误")
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, invalidToken("access token header 非法")
	}
	pb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, invalidToken("access token payload 非法")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, invalidToken("access token 签名非法")
	}
	var h jwtHeader
	if json.Unmarshal(hb, &h) != nil || h.Alg != "EdDSA" || (h.Typ != "" && h.Typ != "JWT") || h.Kid == "" {
		return nil, invalidToken("access token header 不受信任")
	}
	var c Claims
	if json.Unmarshal(pb, &c) != nil {
		return nil, invalidToken("access token payload 非法")
	}
	key, ke := v.key(ctx, h.Kid)
	if ke != nil {
		return nil, ke
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, invalidToken("access token 签名无效")
	}
	now := v.opt.Now()
	skew := v.opt.ClockSkew
	if skew <= 0 {
		skew = defaultClockSkew
	}
	if c.Exp <= 0 || now.After(time.Unix(c.Exp, 0).Add(skew)) {
		return nil, errs.Unauthorizedf(errs.TokenExpired, "access token 已过期")
	}
	if c.Iat <= 0 || time.Unix(c.Iat, 0).After(now.Add(skew)) {
		return nil, invalidToken("access token iat 非法")
	}
	if c.Exp <= c.Iat {
		return nil, invalidToken("access token exp 非法")
	}
	if c.Iss != v.opt.Issuer {
		return nil, invalidToken("access token iss 不匹配")
	}
	if !containsString(c.Aud, v.opt.Audience) {
		return nil, invalidToken("access token aud 不匹配")
	}
	if c.Sub == "" || c.JTI == "" {
		return nil, invalidToken("access token 缺少必需 claims")
	}
	if c.TokenUse != wantUse {
		return nil, errs.Forbiddenf("access token 类型不匹配")
	}
	if wantUse == "user" {
		uid, err := strconv.ParseInt(c.Sub, 10, 64)
		if err != nil || uid <= 0 || c.UID == "" || c.SID == "" {
			return nil, invalidToken("用户 access token claims 非法")
		}
		c.UserID = uid
	} else {
		if c.CID == "" || c.Sub != "svc:"+c.CID {
			return nil, invalidToken("服务 access token claims 非法")
		}
		if scope == "" {
			scope = requiredServiceScope
		}
		if !hasScope(c.Scope, scope) {
			return nil, errs.Forbiddenf("access token 缺少 scope: %s", scope)
		}
		c.ClientID = c.CID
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
