// Package token 实现最小 EdDSA（Ed25519）JWT 签发/验签与 JWKS 输出。
//
// 只支持 EdDSA，不接受 none / HS256 等算法；签发私钥只在 auth-service 内使用。
package token

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
)

var (
	ErrInvalid = errors.New("invalid token")
	ErrExpired = errors.New("token expired")
)

const (
	UserTokenUse    = "user"
	ServiceTokenUse = "service"
	maxTokenLength  = 8 * 1024
)

// Claims 是 access token / service token 的共同 claims 结构。
type Claims struct {
	Iss      string `json:"iss"`
	Aud      string `json:"aud"`
	Sub      string `json:"sub"`
	UID      string `json:"uid,omitempty"`
	SID      string `json:"sid,omitempty"`
	CID      string `json:"cid,omitempty"`
	TokenUse string `json:"token_use"`
	Scope    string `json:"scope,omitempty"`
	Iat      int64  `json:"iat"`
	Exp      int64  `json:"exp"`
	JTI      string `json:"jti"`
}

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	KID string `json:"kid"`
}

// Manager 持有签发私钥与验签公钥集合。
type Manager struct {
	issuer    string
	audience  string
	activeKID string
	private   ed25519.PrivateKey
	keys      map[string]ed25519.PublicKey
	skew      time.Duration
	now       func() time.Time
}

// NewManager 构造 token manager。private 为 32 字节 seed 派生的私钥。
func NewManager(issuer, audience, activeKID string, private ed25519.PrivateKey, extra map[string]ed25519.PublicKey, skew time.Duration) (*Manager, error) {
	if issuer == "" || audience == "" || activeKID == "" {
		return nil, errors.New("issuer/audience/active kid 不能为空")
	}
	if len(private) != ed25519.PrivateKeySize {
		return nil, errors.New("无效的 Ed25519 私钥")
	}
	if skew < 0 {
		skew = 0
	}
	keys := make(map[string]ed25519.PublicKey, len(extra)+1)
	for kid, pub := range extra {
		if kid == "" || len(pub) != ed25519.PublicKeySize {
			return nil, errors.New("无效的额外验签公钥")
		}
		keys[kid] = pub
	}
	// 由私钥推导出的公钥始终可用于当前 kid；忽略 extra 中的同 kid 冲突。
	keys[activeKID] = private.Public().(ed25519.PublicKey)
	return &Manager{
		issuer:    issuer,
		audience:  audience,
		activeKID: activeKID,
		private:   private,
		keys:      keys,
		skew:      skew,
		now:       time.Now,
	}, nil
}

// SetClock 仅用于测试注入时钟。
func (m *Manager) SetClock(now func() time.Time) {
	if now == nil {
		m.now = time.Now
		return
	}
	m.now = now
}

// Issuer / Audience 供调用方校验配置。
func (m *Manager) Issuer() string   { return m.issuer }
func (m *Manager) Audience() string { return m.audience }

// SignUser 签发用户 access token。
func (m *Manager) SignUser(userID int64, userUID, familyID string, ttl time.Duration) (string, error) {
	if userID <= 0 || userUID == "" || familyID == "" || ttl <= 0 {
		return "", errors.New("非法用户 token 参数")
	}
	now := m.now().Unix()
	jti, err := id.RawURL(16)
	if err != nil {
		return "", err
	}
	return m.sign(Claims{
		Iss:      m.issuer,
		Aud:      m.audience,
		Sub:      strconv.FormatInt(userID, 10),
		UID:      userUID,
		SID:      familyID,
		TokenUse: UserTokenUse,
		Iat:      now,
		Exp:      now + int64(ttl/time.Second),
		JTI:      jti,
	})
}

// SignService 签发 service token。
func (m *Manager) SignService(clientID, scope string, ttl time.Duration) (string, error) {
	if clientID == "" || ttl <= 0 {
		return "", errors.New("非法 service token 参数")
	}
	now := m.now().Unix()
	jti, err := id.RawURL(16)
	if err != nil {
		return "", err
	}
	return m.sign(Claims{
		Iss:      m.issuer,
		Aud:      m.audience,
		Sub:      "svc:" + clientID,
		CID:      clientID,
		TokenUse: ServiceTokenUse,
		Scope:    scope,
		Iat:      now,
		Exp:      now + int64(ttl/time.Second),
		JTI:      jti,
	})
}

func (m *Manager) sign(c Claims) (string, error) {
	headerJSON, err := json.Marshal(header{Alg: "EdDSA", Typ: "JWT", KID: m.activeKID})
	if err != nil {
		return "", err
	}
	payloadJSON, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	h := base64.RawURLEncoding.EncodeToString(headerJSON)
	p := base64.RawURLEncoding.EncodeToString(payloadJSON)
	sig := ed25519.Sign(m.private, []byte(h+"."+p))
	return h + "." + p + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Verify 严格校验签名、iss/aud/exp 与 token 类型。
func (m *Manager) Verify(raw string) (Claims, error) {
	var out Claims
	if raw == "" || len(raw) > maxTokenLength {
		return out, ErrInvalid
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return out, ErrInvalid
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return out, ErrInvalid
	}
	var h header
	if err := json.Unmarshal(headerBytes, &h); err != nil {
		return out, ErrInvalid
	}
	if h.Alg != "EdDSA" || (h.Typ != "" && h.Typ != "JWT") || h.KID == "" {
		return out, ErrInvalid
	}
	pub, ok := m.keys[h.KID]
	if !ok {
		return out, ErrInvalid
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return out, ErrInvalid
	}
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return out, ErrInvalid
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return out, ErrInvalid
	}
	if err := json.Unmarshal(payloadBytes, &out); err != nil {
		return out, ErrInvalid
	}
	if out.Iss != m.issuer || out.Aud != m.audience {
		return out, ErrInvalid
	}
	if out.TokenUse != UserTokenUse && out.TokenUse != ServiceTokenUse {
		return out, ErrInvalid
	}
	if out.Iat == 0 || out.Exp == 0 || out.Sub == "" || out.JTI == "" {
		return out, ErrInvalid
	}
	now := m.now()
	skew := m.skew
	if now.After(time.Unix(out.Exp, 0).Add(skew)) {
		return out, ErrExpired
	}
	if time.Unix(out.Iat, 0).After(now.Add(skew)) {
		return out, ErrInvalid
	}
	switch out.TokenUse {
	case UserTokenUse:
		uid, err := strconv.ParseInt(out.Sub, 10, 64)
		if err != nil || uid <= 0 || out.UID == "" || out.SID == "" {
			return out, ErrInvalid
		}
	case ServiceTokenUse:
		if out.CID == "" || out.Sub != "svc:"+out.CID {
			return out, ErrInvalid
		}
	}
	return out, nil
}

// UserID 从 user token claims 解析数字 user_id。
func (c Claims) UserID() (int64, error) {
	if c.TokenUse != UserTokenUse {
		return 0, ErrInvalid
	}
	uid, err := strconv.ParseInt(c.Sub, 10, 64)
	if err != nil || uid <= 0 {
		return 0, ErrInvalid
	}
	return uid, nil
}

// HasScope 判断 service token 是否包含指定 scope。
func (c Claims) HasScope(scope string) bool {
	if c.TokenUse != ServiceTokenUse || scope == "" {
		return false
	}
	for _, s := range strings.Fields(c.Scope) {
		if s == scope {
			return true
		}
	}
	return false
}

// JWKS 返回包含 active 与额外旧公钥的 JWK Set。
func (m *Manager) JWKS() map[string]any {
	kids := make([]string, 0, len(m.keys))
	for kid := range m.keys {
		kids = append(kids, kid)
	}
	sort.Strings(kids)
	keys := make([]map[string]any, 0, len(kids))
	for _, kid := range kids {
		keys = append(keys, map[string]any{
			"kty": "OKP",
			"crv": "Ed25519",
			"x":   base64.RawURLEncoding.EncodeToString(m.keys[kid]),
			"kid": kid,
			"use": "sig",
			"alg": "EdDSA",
		})
	}
	return map[string]any{"keys": keys}
}

// DecodeEd25519Seed 解析环境变量中的 base64url 32 字节 seed。
func DecodeEd25519Seed(text string) (ed25519.PrivateKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.SeedSize {
		return nil, errors.New("Ed25519 私钥必须是 base64url 编码的 32 字节 seed")
	}
	return ed25519.NewKeyFromSeed(raw), nil
}

// DecodeEd25519Public 解析 base64url 32 字节公钥。
func DecodeEd25519Public(text string) (ed25519.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("Ed25519 公钥必须是 base64url 编码的 32 字节")
	}
	return ed25519.PublicKey(raw), nil
}
