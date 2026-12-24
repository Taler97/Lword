package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/store"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
)

const testEmailCodePepper = "0123456789abcdef0123456789abcdef"

type emailCodeSpyStore struct {
	Store

	issueCalls     int
	issueEmail     string
	issueHash      string
	issueNow       time.Time
	issueExpiresAt time.Time
	issueCooldown  time.Duration
	issueLimit     int
	issueErr       error

	createCalls       int
	createEmail       string
	createCodeHash    string
	createPassword    string
	createNickname    *string
	createSessionID   string
	createFamilyID    string
	createRefreshHash string
	createNow         time.Time
	createExpiresAt   time.Time
	createMaxAttempts int
	createAccount     store.Account
	createErr         error
}

func (s *emailCodeSpyStore) IssueEmailCode(ctx context.Context, email, codeHash string, now, expiresAt time.Time, cooldown time.Duration, hourlyLimit int, deliver func(context.Context) error) (bool, error) {
	s.issueCalls++
	s.issueEmail, s.issueHash = email, codeHash
	s.issueNow, s.issueExpiresAt = now, expiresAt
	s.issueCooldown, s.issueLimit = cooldown, hourlyLimit
	if s.issueErr != nil {
		return false, s.issueErr
	}
	if deliver != nil {
		if err := deliver(ctx); err != nil {
			return false, fmt.Errorf("%w: %v", store.ErrEmailSendFailed, err)
		}
	}
	return true, nil
}

func (s *emailCodeSpyStore) CreateAccountWithEmailCode(_ context.Context, email, codeHash, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, now, expiresAt time.Time, maxAttempts int) (store.Account, error) {
	s.createCalls++
	s.createEmail, s.createCodeHash, s.createPassword = email, codeHash, passwordHash
	s.createNickname = nickname
	s.createSessionID, s.createFamilyID, s.createRefreshHash = sessionID, familyID, refreshHash
	s.createNow, s.createExpiresAt = now, expiresAt
	s.createMaxAttempts = maxAttempts
	if s.createErr != nil {
		return store.Account{}, s.createErr
	}
	return s.createAccount, nil
}

type emailSenderSpy struct {
	calls int
	to    string
	code  string
	ttl   time.Duration
	err   error
}

func (s *emailSenderSpy) SendVerificationCode(_ context.Context, to, code string, ttl time.Duration) error {
	s.calls++
	s.to, s.code, s.ttl = to, code, ttl
	return s.err
}

func newEmailCodeTestService(st *emailCodeSpyStore, sender EmailSender) *Service {
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, loc)
	return &Service{
		Store:                st,
		EmailSender:          sender,
		EmailCodePepper:      []byte(testEmailCodePepper),
		EmailCodeTTL:         10 * time.Minute,
		EmailCodeCooldown:    time.Minute,
		EmailCodeMaxAttempts: 5,
		EmailCodeHourlyLimit: 5,
		Now:                  func() time.Time { return now },
	}
}

func codeTestTokenManager(t *testing.T) *token.Manager {
	t.Helper()
	priv := ed25519.NewKeyFromSeed([]byte("0123456789abcdef0123456789abcdef"))
	tm, err := token.NewManager("auth-service", "retain-the-word", "k1", priv, nil, 0)
	if err != nil {
		t.Fatalf("token.NewManager: %v", err)
	}
	return tm
}

func codeUint64Bytes(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

type failingCodeReader struct{}

func (failingCodeReader) Read([]byte) (int, error) { return 0, errors.New("random boom") }

func TestValidateEmailCode(t *testing.T) {
	for _, code := range []string{"000000", "123456", "999999"} {
		if !validateEmailCode(code) {
			t.Errorf("validateEmailCode(%q) = false, want true", code)
		}
	}
	for _, code := range []string{"", "12345", "1234567", "12345a", "123 456", "-12345", "123456 ", "１２３４５６"} {
		if validateEmailCode(code) {
			t.Errorf("validateEmailCode(%q) = true, want false", code)
		}
	}
}

func TestHashEmailCodeKnownVectors(t *testing.T) {
	svc := &Service{EmailCodePepper: []byte(testEmailCodePepper)}
	cases := []struct {
		email, code, want string
	}{
		{"a@example.com", "123456", "767a472fa397eb28f6a0a9458e3c8e617ec719868d883dc3673a7dc5d7dbd6fd"},
		{"a@example.com", "000000", "e6aac0f2ee8d62b76e6b884828187d871bdf2a2dd34e99ea14de2df99ac28b73"},
		{"a@example.com", "123457", "e8bcfe44c55cb98d3747fa09a8f746c81a9ff35d86289970eefb8034a62c12a1"},
		{"b@example.com", "123456", "7266f3f16d82e4855bcad67a30231f9181749b100c103e2b70dda40f993500fb"},
	}
	for _, tc := range cases {
		got := svc.hashEmailCode(tc.email, tc.code)
		if got != tc.want {
			t.Errorf("hashEmailCode(%q, %q) = %s, want %s", tc.email, tc.code, got, tc.want)
		}
		if len(got) != 64 || strings.ToLower(got) != got || strings.Contains(got, tc.code) {
			t.Errorf("hashEmailCode(%q, %q) has unexpected form %q", tc.email, tc.code, got)
		}
	}
	if svc.hashEmailCode("a@example.com", "123456") == svc.hashEmailCode("a@example.com", "123457") {
		t.Fatal("different codes produced the same hash")
	}
	other := &Service{EmailCodePepper: []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")}
	if other.hashEmailCode("a@example.com", "123456") == svc.hashEmailCode("a@example.com", "123456") {
		t.Fatal("hash did not depend on the pepper")
	}
}

func TestGenerateEmailCodeRejectsHighValuesAndPreservesLeadingZeros(t *testing.T) {
	svc := &Service{}
	limit := (^uint64(0) / emailCodeRange) * emailCodeRange
	if limit%emailCodeRange != 0 || limit <= ^uint64(0)-emailCodeRange {
		t.Fatalf("bad rejection limit %d", limit)
	}
	random := append(codeUint64Bytes(^uint64(0)), codeUint64Bytes(42)...)
	svc.Random = bytes.NewReader(random)
	got, err := svc.generateEmailCode()
	if err != nil {
		t.Fatalf("generateEmailCode: %v", err)
	}
	if got != "000042" {
		t.Fatalf("generateEmailCode = %q, want 000042", got)
	}
	svc.Random = bytes.NewReader(codeUint64Bytes(limit - 1))
	got, err = svc.generateEmailCode()
	if err != nil || got != "999999" {
		t.Fatalf("generateEmailCode(limit-1) = %q, %v", got, err)
	}
	svc.Random = failingCodeReader{}
	if _, err := svc.generateEmailCode(); err == nil || !strings.Contains(err.Error(), "random boom") {
		t.Fatalf("generateEmailCode error = %v", err)
	}
}

func TestSendEmailCodeNormalizesHashesAndCallsSender(t *testing.T) {
	st := &emailCodeSpyStore{}
	sender := &emailSenderSpy{}
	svc := newEmailCodeTestService(st, sender)
	svc.Random = bytes.NewReader(codeUint64Bytes(42))
	cooldown, err := svc.SendEmailCode(context.Background(), "  Learner@Example.COM ")
	if err != nil {
		t.Fatalf("SendEmailCode: %v", err)
	}
	if cooldown != 60 {
		t.Fatalf("cooldown = %d, want 60", cooldown)
	}
	if st.issueCalls != 1 || st.issueEmail != "learner@example.com" {
		t.Fatalf("issue calls=%d email=%q", st.issueCalls, st.issueEmail)
	}
	if st.issueHash != svc.hashEmailCode("learner@example.com", "000042") || strings.Contains(st.issueHash, "000042") {
		t.Fatalf("issued hash = %q", st.issueHash)
	}
	nowUTC := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	if !st.issueNow.Equal(nowUTC) || st.issueNow.Location() != time.UTC {
		t.Fatalf("issue now = %v, want %v UTC", st.issueNow, nowUTC)
	}
	if !st.issueExpiresAt.Equal(nowUTC.Add(svc.EmailCodeTTL)) {
		t.Fatalf("expiry = %v, want %v", st.issueExpiresAt, nowUTC.Add(svc.EmailCodeTTL))
	}
	if st.issueCooldown != time.Minute || st.issueLimit != 5 {
		t.Fatalf("cooldown=%s limit=%d", st.issueCooldown, st.issueLimit)
	}
	if sender.calls != 1 || sender.to != "learner@example.com" || sender.code != "000042" || sender.ttl != 10*time.Minute {
		t.Fatalf("sender got calls=%d to=%q code=%q ttl=%s", sender.calls, sender.to, sender.code, sender.ttl)
	}
}

func TestSendEmailCodeValidationAndFailureMapping(t *testing.T) {
	for _, email := range []string{"", "no-at", "a@b", strings.Repeat("a", 120) + "@example.com"} {
		st := &emailCodeSpyStore{}
		sender := &emailSenderSpy{}
		svc := newEmailCodeTestService(st, sender)
		if _, err := svc.SendEmailCode(context.Background(), email); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("SendEmailCode(%q) error = %v, want ErrInvalidInput", email, err)
		}
		if st.issueCalls != 0 || sender.calls != 0 {
			t.Errorf("invalid email %q reached store/sender", email)
		}
	}

	t.Run("sender failure", func(t *testing.T) {
		st := &emailCodeSpyStore{}
		sender := &emailSenderSpy{err: errors.New("sender boom")}
		svc := newEmailCodeTestService(st, sender)
		svc.Random = bytes.NewReader(codeUint64Bytes(42))
		_, err := svc.SendEmailCode(context.Background(), "a@example.com")
		if !errors.Is(err, ErrEmailCodeSend) {
			t.Fatalf("SendEmailCode error = %v, want ErrEmailCodeSend", err)
		}
		if st.issueCalls != 1 || sender.calls != 1 {
			t.Fatalf("calls issue=%d sender=%d, want 1/1", st.issueCalls, sender.calls)
		}
	})
	t.Run("store error", func(t *testing.T) {
		dbErr := errors.New("database down")
		st := &emailCodeSpyStore{issueErr: dbErr}
		svc := newEmailCodeTestService(st, &emailSenderSpy{})
		svc.Random = bytes.NewReader(codeUint64Bytes(42))
		if _, err := svc.SendEmailCode(context.Background(), "a@example.com"); !errors.Is(err, dbErr) {
			t.Fatalf("SendEmailCode error = %v, want store error", err)
		}
	})
	t.Run("nil sender", func(t *testing.T) {
		st := &emailCodeSpyStore{}
		svc := newEmailCodeTestService(st, nil)
		if _, err := svc.SendEmailCode(context.Background(), "a@example.com"); err == nil {
			t.Fatal("expected an error when sender is not configured")
		}
		if st.issueCalls != 0 {
			t.Fatalf("store called %d times with nil sender", st.issueCalls)
		}
	})
}

func TestRegisterWithEmailCodePassesExpectedValues(t *testing.T) {
	st := &emailCodeSpyStore{createAccount: store.Account{
		ID: 7, UserUID: "u_000007", Email: "a@example.com", Status: "active",
		CreatedAt: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC),
	}}
	svc := newEmailCodeTestService(st, &emailSenderSpy{})
	svc.Tokens = codeTestTokenManager(t)
	svc.AccessTTL, svc.RefreshTTL = 15*time.Minute, 24*time.Hour
	nickname := "林溪"
	st.createAccount.Nickname = &nickname
	pair, err := svc.Register(context.Background(), " A@Example.com ", "correct-password", "000123", &nickname)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	nowUTC := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	if st.createCalls != 1 || st.createEmail != "a@example.com" {
		t.Fatalf("create calls=%d email=%q", st.createCalls, st.createEmail)
	}
	if st.createCodeHash != svc.hashEmailCode("a@example.com", "000123") {
		t.Fatalf("code hash = %q", st.createCodeHash)
	}
	if st.createNickname != &nickname || st.createPassword == "" || st.createPassword == "correct-password" {
		t.Fatalf("nickname/password not passed correctly")
	}
	if st.createSessionID == "" || st.createFamilyID == "" || st.createSessionID == st.createFamilyID {
		t.Fatalf("session seed ids = %q / %q", st.createSessionID, st.createFamilyID)
	}
	if st.createRefreshHash != hashRefreshToken(pair.RefreshToken) || pair.RefreshToken == "" {
		t.Fatal("refresh token does not match the stored hash")
	}
	if st.createNow.Location() != time.UTC || !st.createNow.Equal(nowUTC) || !st.createExpiresAt.Equal(nowUTC.Add(svc.RefreshTTL)) {
		t.Fatalf("times now=%v expires=%v", st.createNow, st.createExpiresAt)
	}
	if st.createMaxAttempts != svc.EmailCodeMaxAttempts {
		t.Fatalf("max attempts = %d", st.createMaxAttempts)
	}
	if pair.User == nil || pair.User.UserID != "u_000007" || pair.User.Email != "a@example.com" || pair.User.Nickname != &nickname {
		t.Fatalf("public user = %+v", pair.User)
	}
	if pair.TokenType != "Bearer" || pair.ExpiresIn != 900 || pair.RefreshExpiresIn != 86400 || pair.AccessToken == "" {
		t.Fatalf("token fields = type=%q access=%q expires=%d refresh=%d", pair.TokenType, pair.AccessToken, pair.ExpiresIn, pair.RefreshExpiresIn)
	}
}

func TestRegisterEmailCodeValidationAndErrorMapping(t *testing.T) {
	for _, code := range []string{"", "12345", "1234567", "12345a", "１２３４５６"} {
		st := &emailCodeSpyStore{}
		svc := newEmailCodeTestService(st, &emailSenderSpy{})
		_, err := svc.Register(context.Background(), "a@example.com", "correct-password", code, nil)
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("Register code %q error = %v, want ErrInvalidInput", code, err)
		}
		if st.createCalls != 0 {
			t.Errorf("code %q reached store", code)
		}
	}

	cases := []struct {
		name string
		in   error
		want error
	}{
		{"invalid code", store.ErrEmailCodeInvalid, ErrEmailCodeInvalid},
		{"email exists", store.ErrEmailExists, ErrEmailExists},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &emailCodeSpyStore{createErr: tc.in}
			svc := newEmailCodeTestService(st, &emailSenderSpy{})
			svc.Tokens = codeTestTokenManager(t)
			svc.AccessTTL, svc.RefreshTTL = 15*time.Minute, 24*time.Hour
			_, err := svc.Register(context.Background(), "a@example.com", "correct-password", "123456", nil)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Register error = %v, want %v", err, tc.want)
			}
			if st.createCalls != 1 {
				t.Fatalf("create calls = %d, want 1", st.createCalls)
			}
		})
	}
	t.Run("generic store error", func(t *testing.T) {
		dbErr := errors.New("database down")
		st := &emailCodeSpyStore{createErr: dbErr}
		svc := newEmailCodeTestService(st, &emailSenderSpy{})
		svc.Tokens = codeTestTokenManager(t)
		svc.AccessTTL, svc.RefreshTTL = 15*time.Minute, 24*time.Hour
		if _, err := svc.Register(context.Background(), "a@example.com", "correct-password", "123456", nil); !errors.Is(err, dbErr) {
			t.Fatalf("Register error = %v, want store error", err)
		}
	})
}
