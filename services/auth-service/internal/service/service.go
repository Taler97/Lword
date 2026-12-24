// Package service 实现 auth-service 的业务用例与事务编排。
package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/config"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/password"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/store"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
)

var (
	ErrInvalidInput       = errors.New("参数错误")
	ErrInvalidCredentials = errors.New("凭据错误")
	ErrEmailExists        = errors.New("邮箱已注册")
	ErrAccountDisabled    = errors.New("账号已禁用")
	ErrAccountNotFound    = errors.New("用户不存在")
	ErrRefreshInvalid     = errors.New("refresh token 无效")
	ErrRateLimited        = errors.New("尝试过于频繁")
	ErrForbidden          = errors.New("无权限")
	ErrEmailCodeInvalid   = errors.New("邮箱验证码无效或已过期")
	ErrEmailCodeSend      = errors.New("邮箱验证码发送失败")
)

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

type Store interface {
	CreateAccountWithSession(ctx context.Context, email, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, expiresAt time.Time) (store.Account, error)
	IssueEmailCode(ctx context.Context, email, codeHash string, now, expiresAt time.Time, cooldown time.Duration, hourlyLimit int, deliver func(context.Context) error) (bool, error)
	CreateAccountWithEmailCode(ctx context.Context, email, codeHash, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, now, expiresAt time.Time, maxAttempts int) (store.Account, error)
	GetAccountByEmail(ctx context.Context, email string) (store.Account, error)
	GetAccountByID(ctx context.Context, userID int64) (store.Account, error)
	CreateSessionAndClearFailures(ctx context.Context, userID int64, sessionID, familyID, refreshHash string, expiresAt time.Time) error
	RecordLoginFailure(ctx context.Context, userID int64, maxFailures int, lockDuration time.Duration, now time.Time) error
	RotateSession(ctx context.Context, oldHash, newSessionID, newRefreshHash string, expiresAt, now time.Time) (store.RotateResult, error)
	RevokeFamilyByRefreshHash(ctx context.Context, hash string, now time.Time) error
	RevokeAllSessions(ctx context.Context, userID int64, now time.Time) error
	ChangePassword(ctx context.Context, userID int64, newHash string, now time.Time) error
	UpdatePasswordHash(ctx context.Context, userID int64, newHash string) error
	GetClient(ctx context.Context, clientID string) (store.Client, error)
	TouchClientLastUsed(ctx context.Context, clientID string, now time.Time) error
	SessionFamilyActive(ctx context.Context, userID int64, familyID string, now time.Time) (bool, error)
	Ping(ctx context.Context) error
}

// EmailSender 是发码通道的最小接口，生产环境由 Resend 客户端实现。
type EmailSender interface {
	SendVerificationCode(ctx context.Context, to, code string, ttl time.Duration) error
}

type Service struct {
	Store             Store
	Tokens            *token.Manager
	AccessTTL         time.Duration
	RefreshTTL        time.Duration
	ServiceTokenTTL   time.Duration
	LoginMaxFailures  int
	LoginLockDuration time.Duration
	Now               func() time.Time

	EmailSender          EmailSender
	EmailCodePepper      []byte
	EmailCodeTTL         time.Duration
	EmailCodeCooldown    time.Duration
	EmailCodeMaxAttempts int
	EmailCodeHourlyLimit int
	Random               io.Reader
}

func New(st Store, tokens *token.Manager, cfg config.Config) *Service {
	return &Service{
		Store:             st,
		Tokens:            tokens,
		AccessTTL:         cfg.AccessTTL,
		RefreshTTL:        cfg.RefreshTTL,
		ServiceTokenTTL:   cfg.ServiceTokenTTL,
		LoginMaxFailures:  cfg.LoginMaxFailures,
		LoginLockDuration: cfg.LoginLockDuration,
		Now:               time.Now,

		EmailCodePepper:      []byte(cfg.EmailCodePepper),
		EmailCodeTTL:         cfg.EmailCodeTTL,
		EmailCodeCooldown:    cfg.EmailCodeCooldown,
		EmailCodeMaxAttempts: cfg.EmailCodeMaxAttempts,
		EmailCodeHourlyLimit: cfg.EmailCodeHourlyLimit,
		Random:               rand.Reader,
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

type PublicUser struct {
	UserID    string  `json:"user_id"`
	Email     string  `json:"email"`
	Nickname  *string `json:"nickname"`
	CreatedAt string  `json:"created_at"`
}

type TokenPair struct {
	AccessToken      string      `json:"access_token"`
	RefreshToken     string      `json:"refresh_token"`
	TokenType        string      `json:"token_type"`
	ExpiresIn        int64       `json:"expires_in"`
	RefreshExpiresIn int64       `json:"refresh_expires_in"`
	User             *PublicUser `json:"user,omitempty"`
}

type ServiceToken struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
	Scope       string `json:"scope"`
}

type IntrospectResult struct {
	Active   bool   `json:"active"`
	TokenUse string `json:"token_use,omitempty"`
	Sub      string `json:"sub,omitempty"`
	UID      string `json:"uid,omitempty"`
	SID      string `json:"sid,omitempty"`
	CID      string `json:"cid,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Iss      string `json:"iss,omitempty"`
	Aud      string `json:"aud,omitempty"`
	Iat      int64  `json:"iat,omitempty"`
	Exp      int64  `json:"exp,omitempty"`
}

func iso(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func publicUser(a store.Account) PublicUser {
	return PublicUser{UserID: a.UserUID, Email: a.Email, Nickname: a.Nickname, CreatedAt: iso(a.CreatedAt)}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validateEmail(email string) bool {
	return len(email) >= 3 && len(email) <= 128 && emailRe.MatchString(email)
}

func validateNickname(nickname *string) bool {
	if nickname == nil {
		return true
	}
	return utf8.RuneCountInString(*nickname) <= 64
}

func validateTokenString(v string) bool {
	return strings.TrimSpace(v) != "" && len(v) <= 512
}

func hashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

type sessionSeed struct {
	sessionID   string
	familyID    string
	refresh     string
	refreshHash string
}

func newSessionSeed() (sessionSeed, error) {
	sessionID, err := id.Hex(16)
	if err != nil {
		return sessionSeed{}, err
	}
	familyID, err := id.Hex(16)
	if err != nil {
		return sessionSeed{}, err
	}
	refresh, err := id.RawURL(32)
	if err != nil {
		return sessionSeed{}, err
	}
	return sessionSeed{sessionID: sessionID, familyID: familyID, refresh: refresh, refreshHash: hashRefreshToken(refresh)}, nil
}

func (s *Service) issueUserToken(account store.Account, familyID string) (string, error) {
	return s.Tokens.SignUser(account.ID, account.UserUID, familyID, s.AccessTTL)
}

const (
	emailCodeDigits = 6
	emailCodeRange  = uint64(1_000_000)
)

func validateEmailCode(code string) bool {
	if len(code) != emailCodeDigits {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func (s *Service) hashEmailCode(email, code string) string {
	mac := hmac.New(sha256.New, s.EmailCodePepper)
	_, _ = mac.Write([]byte(email))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

// generateEmailCode 用拒绝采样把 uint64 映射到 000000–999999，避免取模偏差。
func (s *Service) generateEmailCode() (string, error) {
	reader := s.Random
	if reader == nil {
		reader = rand.Reader
	}
	limit := (^uint64(0) / emailCodeRange) * emailCodeRange
	var buf [8]byte
	for {
		if _, err := io.ReadFull(reader, buf[:]); err != nil {
			return "", err
		}
		n := binary.BigEndian.Uint64(buf[:])
		if n < limit {
			return fmt.Sprintf("%06d", n%emailCodeRange), nil
		}
	}
}

// SendEmailCode 始终按归一化邮箱走同一条真实发信路径，即使邮箱已注册或本次被
// 静默限流也返回相同的冷却秒数，不向调用方暴露账号是否存在。
func (s *Service) SendEmailCode(ctx context.Context, email string) (int, error) {
	email = normalizeEmail(email)
	if !validateEmail(email) {
		return 0, ErrInvalidInput
	}
	if s.EmailSender == nil {
		return 0, fmt.Errorf("email sender 未配置")
	}
	code, err := s.generateEmailCode()
	if err != nil {
		return 0, err
	}
	now := s.now()
	_, err = s.Store.IssueEmailCode(ctx, email, s.hashEmailCode(email, code), now, now.Add(s.EmailCodeTTL), s.EmailCodeCooldown, s.EmailCodeHourlyLimit, func(ctx context.Context) error {
		return s.EmailSender.SendVerificationCode(ctx, email, code, s.EmailCodeTTL)
	})
	if errors.Is(err, store.ErrEmailSendFailed) {
		return 0, ErrEmailCodeSend
	}
	if err != nil {
		return 0, err
	}
	return int(s.EmailCodeCooldown / time.Second), nil
}

func (s *Service) Register(ctx context.Context, email, pw, emailCode string, nickname *string) (TokenPair, error) {
	email = normalizeEmail(email)
	if !validateEmail(email) || !validateNickname(nickname) || !validateEmailCode(emailCode) {
		return TokenPair{}, ErrInvalidInput
	}
	if err := password.Validate(pw); err != nil {
		return TokenPair{}, ErrInvalidInput
	}
	hash, err := password.Hash(pw)
	if err != nil {
		return TokenPair{}, err
	}
	seed, err := newSessionSeed()
	if err != nil {
		return TokenPair{}, err
	}
	now := s.now()
	account, err := s.Store.CreateAccountWithEmailCode(ctx, email, s.hashEmailCode(email, emailCode), hash, nickname, seed.sessionID, seed.familyID, seed.refreshHash, now, now.Add(s.RefreshTTL), s.EmailCodeMaxAttempts)
	if errors.Is(err, store.ErrEmailCodeInvalid) {
		return TokenPair{}, ErrEmailCodeInvalid
	}
	if errors.Is(err, store.ErrEmailExists) {
		return TokenPair{}, ErrEmailExists
	}
	if err != nil {
		return TokenPair{}, err
	}
	access, err := s.issueUserToken(account, seed.familyID)
	if err != nil {
		return TokenPair{}, err
	}
	user := publicUser(account)
	return TokenPair{
		AccessToken:      access,
		RefreshToken:     seed.refresh,
		TokenType:        "Bearer",
		ExpiresIn:        int64(s.AccessTTL / time.Second),
		RefreshExpiresIn: int64(s.RefreshTTL / time.Second),
		User:             &user,
	}, nil
}

func (s *Service) Login(ctx context.Context, email, pw string) (TokenPair, error) {
	email = normalizeEmail(email)
	if !validateEmail(email) || pw == "" {
		return TokenPair{}, ErrInvalidCredentials
	}
	account, err := s.Store.GetAccountByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		password.DummyVerify(pw)
		return TokenPair{}, ErrInvalidCredentials
	}
	if err != nil {
		return TokenPair{}, err
	}
	now := s.now()
	if account.LockedUntil != nil && account.LockedUntil.After(now) {
		return TokenPair{}, ErrRateLimited
	}
	ok, needsRehash := password.Verify(account.PasswordHash, pw)
	if !ok {
		_ = s.Store.RecordLoginFailure(ctx, account.ID, s.LoginMaxFailures, s.LoginLockDuration, now)
		return TokenPair{}, ErrInvalidCredentials
	}
	if account.Status != "active" {
		return TokenPair{}, ErrInvalidCredentials
	}
	if needsRehash {
		if h, err := password.Hash(pw); err == nil {
			_ = s.Store.UpdatePasswordHash(ctx, account.ID, h)
		}
	}
	seed, err := newSessionSeed()
	if err != nil {
		return TokenPair{}, err
	}
	if err := s.Store.CreateSessionAndClearFailures(ctx, account.ID, seed.sessionID, seed.familyID, seed.refreshHash, now.Add(s.RefreshTTL)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return TokenPair{}, ErrInvalidCredentials
		}
		return TokenPair{}, err
	}
	access, err := s.issueUserToken(account, seed.familyID)
	if err != nil {
		return TokenPair{}, err
	}
	user := publicUser(account)
	return TokenPair{
		AccessToken:      access,
		RefreshToken:     seed.refresh,
		TokenType:        "Bearer",
		ExpiresIn:        int64(s.AccessTTL / time.Second),
		RefreshExpiresIn: int64(s.RefreshTTL / time.Second),
		User:             &user,
	}, nil
}

func (s *Service) Refresh(ctx context.Context, refresh string) (TokenPair, error) {
	if !validateTokenString(refresh) {
		return TokenPair{}, ErrInvalidInput
	}
	oldHash := hashRefreshToken(refresh)
	seed, err := newSessionSeed()
	if err != nil {
		return TokenPair{}, err
	}
	now := s.now()
	res, err := s.Store.RotateSession(ctx, oldHash, seed.sessionID, seed.refreshHash, now.Add(s.RefreshTTL), now)
	if errors.Is(err, store.ErrRefreshInvalid) || errors.Is(err, store.ErrRefreshReuse) {
		return TokenPair{}, ErrRefreshInvalid
	}
	if errors.Is(err, store.ErrAccountDisabled) {
		return TokenPair{}, ErrAccountDisabled
	}
	if err != nil {
		return TokenPair{}, err
	}
	access, err := s.issueUserToken(res.Account, res.FamilyID)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      access,
		RefreshToken:     seed.refresh,
		TokenType:        "Bearer",
		ExpiresIn:        int64(s.AccessTTL / time.Second),
		RefreshExpiresIn: int64(s.RefreshTTL / time.Second),
	}, nil
}

func (s *Service) Logout(ctx context.Context, refresh string) error {
	if !validateTokenString(refresh) {
		return ErrInvalidInput
	}
	return s.Store.RevokeFamilyByRefreshHash(ctx, hashRefreshToken(refresh), s.now())
}

func (s *Service) LogoutAll(ctx context.Context, userID int64) error {
	account, err := s.Store.GetAccountByID(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrAccountNotFound
	}
	if err != nil {
		return err
	}
	if account.Status != "active" {
		return ErrAccountDisabled
	}
	return s.Store.RevokeAllSessions(ctx, userID, s.now())
}

func (s *Service) ChangePassword(ctx context.Context, userID int64, oldPW, newPW string) error {
	if err := password.Validate(newPW); err != nil || oldPW == newPW {
		return ErrInvalidInput
	}
	account, err := s.Store.GetAccountByID(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrAccountNotFound
	}
	if err != nil {
		return err
	}
	if account.Status != "active" {
		return ErrAccountDisabled
	}
	ok, _ := password.Verify(account.PasswordHash, oldPW)
	if !ok {
		return ErrInvalidCredentials
	}
	hash, err := password.Hash(newPW)
	if err != nil {
		return err
	}
	err = s.Store.ChangePassword(ctx, userID, hash, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return ErrAccountNotFound
	}
	return err
}

func (s *Service) Me(ctx context.Context, userID int64) (PublicUser, error) {
	account, err := s.Store.GetAccountByID(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return PublicUser{}, ErrAccountNotFound
	}
	if err != nil {
		return PublicUser{}, err
	}
	if account.Status != "active" {
		return PublicUser{}, ErrAccountDisabled
	}
	return publicUser(account), nil
}

func (s *Service) IssueServiceToken(ctx context.Context, clientID, clientSecret string) (ServiceToken, error) {
	if strings.TrimSpace(clientID) == "" || clientSecret == "" {
		return ServiceToken{}, ErrInvalidCredentials
	}
	client, err := s.Store.GetClient(ctx, clientID)
	if errors.Is(err, store.ErrNotFound) {
		return ServiceToken{}, ErrInvalidCredentials
	}
	if err != nil {
		return ServiceToken{}, err
	}
	sum := sha256.Sum256([]byte(clientSecret))
	got := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(got), []byte(client.SecretHash)) != 1 || !client.Enabled {
		return ServiceToken{}, ErrInvalidCredentials
	}
	if len(client.Scopes) == 0 {
		return ServiceToken{}, ErrForbidden
	}
	scope := strings.Join(client.Scopes, " ")
	access, err := s.Tokens.SignService(client.ClientID, scope, s.ServiceTokenTTL)
	if err != nil {
		return ServiceToken{}, err
	}
	_ = s.Store.TouchClientLastUsed(ctx, client.ClientID, s.now())
	return ServiceToken{
		AccessToken: access,
		TokenType:   "Bearer",
		ExpiresIn:   int64(s.ServiceTokenTTL / time.Second),
		Scope:       scope,
	}, nil
}

func (s *Service) Introspect(ctx context.Context, raw string) (IntrospectResult, error) {
	claims, err := s.Tokens.Verify(raw)
	if err != nil {
		return IntrospectResult{Active: false}, nil
	}
	now := s.now()
	switch claims.TokenUse {
	case token.UserTokenUse:
		userID, err := claims.UserID()
		if err != nil {
			return IntrospectResult{Active: false}, nil
		}
		account, err := s.Store.GetAccountByID(ctx, userID)
		if err != nil || account.Status != "active" {
			return IntrospectResult{Active: false}, nil
		}
		active, err := s.Store.SessionFamilyActive(ctx, userID, claims.SID, now)
		if err != nil || !active {
			return IntrospectResult{Active: false}, nil
		}
		return IntrospectResult{
			Active: true, TokenUse: claims.TokenUse, Sub: claims.Sub, UID: claims.UID,
			SID: claims.SID, Iss: claims.Iss, Aud: claims.Aud, Iat: claims.Iat, Exp: claims.Exp,
		}, nil
	case token.ServiceTokenUse:
		client, err := s.Store.GetClient(ctx, claims.CID)
		if err != nil || !client.Enabled {
			return IntrospectResult{Active: false}, nil
		}
		return IntrospectResult{
			Active: true, TokenUse: claims.TokenUse, Sub: claims.Sub, CID: claims.CID,
			Scope: claims.Scope, Iss: claims.Iss, Aud: claims.Aud, Iat: claims.Iat, Exp: claims.Exp,
		}, nil
	default:
		return IntrospectResult{Active: false}, nil
	}
}

func (s *Service) Ping(ctx context.Context) error {
	if s.Store == nil {
		return errors.New("store 未初始化")
	}
	return s.Store.Ping(ctx)
}
