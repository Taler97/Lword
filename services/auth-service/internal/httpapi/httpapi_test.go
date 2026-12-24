package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/config"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/service"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/store"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
)

type fakeSession struct {
	sessionID   string
	userID      int64
	familyID    string
	refreshHash string
	expiresAt   time.Time
	revokedAt   *time.Time
}

type fakeEmailCode struct {
	hash          string
	expiresAt     time.Time
	failed        int
	invalidatedAt *time.Time
}

type fakeMailer struct {
	err      error
	lastTo   string
	lastCode string
	lastTTL  time.Duration
	calls    int
}

func (m *fakeMailer) SendVerificationCode(_ context.Context, to, code string, ttl time.Duration) error {
	m.calls++
	m.lastTo, m.lastCode, m.lastTTL = to, code, ttl
	return m.err
}

type fakeStore struct {
	nextID     int64
	accounts   map[int64]*store.Account
	byEmail    map[string]int64
	sessions   map[string]*fakeSession
	clients    map[string]*store.Client
	emailCodes map[string]*fakeEmailCode
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		accounts:   map[int64]*store.Account{},
		byEmail:    map[string]int64{},
		sessions:   map[string]*fakeSession{},
		clients:    map[string]*store.Client{},
		emailCodes: map[string]*fakeEmailCode{},
	}
}

func (f *fakeStore) addClient(id, secret string, scopes []string) {
	sum := sha256.Sum256([]byte(secret))
	f.clients[id] = &store.Client{
		ClientID: id, SecretHash: hex.EncodeToString(sum[:]), Scopes: scopes, Enabled: true,
	}
}

func (f *fakeStore) CreateAccountWithSession(ctx context.Context, email, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, expiresAt time.Time) (store.Account, error) {
	return f.createFakeAccount(email, passwordHash, nickname, sessionID, familyID, refreshHash, expiresAt)
}

func (f *fakeStore) createFakeAccount(email, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, expiresAt time.Time) (store.Account, error) {
	if _, ok := f.byEmail[email]; ok {
		return store.Account{}, store.ErrEmailExists
	}
	f.nextID++
	a := &store.Account{
		ID: f.nextID, UserUID: fmt.Sprintf("u_%06d", f.nextID), Email: email,
		PasswordHash: passwordHash, Nickname: nickname, Status: "active",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	f.accounts[a.ID] = a
	f.byEmail[email] = a.ID
	f.sessions[refreshHash] = &fakeSession{sessionID: sessionID, userID: a.ID, familyID: familyID, refreshHash: refreshHash, expiresAt: expiresAt}
	return *a, nil
}

func (f *fakeStore) IssueEmailCode(ctx context.Context, email, codeHash string, now, expiresAt time.Time, _ time.Duration, _ int, deliver func(context.Context) error) (bool, error) {
	rec := &fakeEmailCode{hash: codeHash, expiresAt: expiresAt}
	f.emailCodes[email] = rec
	if deliver != nil {
		if err := deliver(ctx); err != nil {
			invalidated := now
			rec.invalidatedAt = &invalidated
			return false, fmt.Errorf("%w: %v", store.ErrEmailSendFailed, err)
		}
	}
	return true, nil
}

func (f *fakeStore) CreateAccountWithEmailCode(ctx context.Context, email, codeHash, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, now, expiresAt time.Time, maxAttempts int) (store.Account, error) {
	rec, ok := f.emailCodes[email]
	if !ok || rec.invalidatedAt != nil || !rec.expiresAt.After(now) || rec.failed >= maxAttempts {
		return store.Account{}, store.ErrEmailCodeInvalid
	}
	if rec.hash != codeHash {
		rec.failed++
		if rec.failed >= maxAttempts {
			invalidated := now
			rec.invalidatedAt = &invalidated
		}
		return store.Account{}, store.ErrEmailCodeInvalid
	}
	invalidated := now
	rec.invalidatedAt = &invalidated
	if _, exists := f.byEmail[email]; exists {
		return store.Account{}, store.ErrEmailExists
	}
	return f.createFakeAccount(email, passwordHash, nickname, sessionID, familyID, refreshHash, expiresAt)
}

func (f *fakeStore) GetAccountByEmail(ctx context.Context, email string) (store.Account, error) {
	id, ok := f.byEmail[email]
	if !ok {
		return store.Account{}, store.ErrNotFound
	}
	return *f.accounts[id], nil
}

func (f *fakeStore) GetAccountByID(ctx context.Context, userID int64) (store.Account, error) {
	a, ok := f.accounts[userID]
	if !ok {
		return store.Account{}, store.ErrNotFound
	}
	return *a, nil
}

func (f *fakeStore) CreateSessionAndClearFailures(ctx context.Context, userID int64, sessionID, familyID, refreshHash string, expiresAt time.Time) error {
	a, ok := f.accounts[userID]
	if !ok {
		return store.ErrNotFound
	}
	a.FailedAttempts = 0
	a.LockedUntil = nil
	f.sessions[refreshHash] = &fakeSession{sessionID: sessionID, userID: userID, familyID: familyID, refreshHash: refreshHash, expiresAt: expiresAt}
	return nil
}

func (f *fakeStore) RecordLoginFailure(ctx context.Context, userID int64, maxFailures int, lockDuration time.Duration, now time.Time) error {
	a, ok := f.accounts[userID]
	if !ok {
		return store.ErrNotFound
	}
	if a.LockedUntil != nil && !a.LockedUntil.After(now) {
		a.FailedAttempts = 0
		a.LockedUntil = nil
	}
	a.FailedAttempts++
	if a.FailedAttempts >= maxFailures {
		until := now.Add(lockDuration)
		a.LockedUntil = &until
	}
	return nil
}

func (f *fakeStore) RotateSession(ctx context.Context, oldHash, newSessionID, newRefreshHash string, expiresAt, now time.Time) (store.RotateResult, error) {
	s, ok := f.sessions[oldHash]
	if !ok {
		return store.RotateResult{}, store.ErrRefreshInvalid
	}
	if s.revokedAt != nil {
		f.revokeFamily(s.familyID, now)
		return store.RotateResult{}, store.ErrRefreshReuse
	}
	if !s.expiresAt.After(now) {
		return store.RotateResult{}, store.ErrRefreshInvalid
	}
	a := f.accounts[s.userID]
	if a.Status != "active" {
		f.revokeFamily(s.familyID, now)
		return store.RotateResult{}, store.ErrAccountDisabled
	}
	rev := now
	s.revokedAt = &rev
	f.sessions[newRefreshHash] = &fakeSession{sessionID: newSessionID, userID: a.ID, familyID: s.familyID, refreshHash: newRefreshHash, expiresAt: expiresAt}
	return store.RotateResult{Account: *a, FamilyID: s.familyID}, nil
}

func (f *fakeStore) revokeFamily(familyID string, now time.Time) {
	for _, s := range f.sessions {
		if s.familyID == familyID && s.revokedAt == nil {
			r := now
			s.revokedAt = &r
		}
	}
}

func (f *fakeStore) RevokeFamilyByRefreshHash(ctx context.Context, hash string, now time.Time) error {
	if s, ok := f.sessions[hash]; ok {
		f.revokeFamily(s.familyID, now)
	}
	return nil
}

func (f *fakeStore) RevokeAllSessions(ctx context.Context, userID int64, now time.Time) error {
	for _, s := range f.sessions {
		if s.userID == userID && s.revokedAt == nil {
			r := now
			s.revokedAt = &r
		}
	}
	return nil
}

func (f *fakeStore) ChangePassword(ctx context.Context, userID int64, newHash string, now time.Time) error {
	a, ok := f.accounts[userID]
	if !ok {
		return store.ErrNotFound
	}
	a.PasswordHash = newHash
	a.FailedAttempts = 0
	a.LockedUntil = nil
	return f.RevokeAllSessions(ctx, userID, now)
}

func (f *fakeStore) UpdatePasswordHash(ctx context.Context, userID int64, newHash string) error {
	a, ok := f.accounts[userID]
	if !ok {
		return store.ErrNotFound
	}
	a.PasswordHash = newHash
	return nil
}

func (f *fakeStore) GetClient(ctx context.Context, clientID string) (store.Client, error) {
	c, ok := f.clients[clientID]
	if !ok {
		return store.Client{}, store.ErrNotFound
	}
	return *c, nil
}

func (f *fakeStore) TouchClientLastUsed(ctx context.Context, clientID string, now time.Time) error {
	if c, ok := f.clients[clientID]; ok {
		t := now
		c.LastUsedAt = &t
	}
	return nil
}

func (f *fakeStore) SessionFamilyActive(ctx context.Context, userID int64, familyID string, now time.Time) (bool, error) {
	for _, s := range f.sessions {
		if s.userID == userID && s.familyID == familyID && s.revokedAt == nil && s.expiresAt.After(now) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) Ping(ctx context.Context) error { return nil }

type testEnv struct {
	handler http.Handler
	store   *fakeStore
	tokens  *token.Manager
	mailer  *fakeMailer
	svc     *service.Service
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	tm, err := token.NewManager("auth-service", "retain-the-word", "k1", priv, nil, 30*time.Second)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	fs := newFakeStore()
	cfg := config.Config{
		AccessTTL: 15 * time.Minute, RefreshTTL: 24 * time.Hour, ServiceTokenTTL: 15 * time.Minute,
		LoginMaxFailures: 5, LoginLockDuration: 15 * time.Minute,
		EmailCodePepper: "0123456789abcdef0123456789abcdef", EmailCodeTTL: 10 * time.Minute,
		EmailCodeCooldown: time.Minute, EmailCodeMaxAttempts: 5, EmailCodeHourlyLimit: 5,
	}
	mailer := &fakeMailer{}
	svc := service.New(fs, tm, cfg)
	svc.EmailSender = mailer
	return &testEnv{handler: New(svc, tm), store: fs, tokens: tm, mailer: mailer, svc: svc}
}

type testEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *testEnv) serve(t *testing.T, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) request(t *testing.T, method, path, bearer string, body any) (int, testEnvelope) {
	t.Helper()
	rec := e.serve(t, method, path, bearer, body)
	var env testEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s %s: invalid envelope %q (status %d): %v", method, path, rec.Body.String(), rec.Code, err)
	}
	return rec.Code, env
}

func (e *testEnv) registerVerified(t *testing.T, email, password, nickname string) (int, testEnvelope) {
	t.Helper()
	status, env := e.request(t, "POST", "/auth/email/code", "", map[string]any{"email": email})
	if status != 200 || env.Code != 0 {
		t.Fatalf("request email code: status=%d code=%d msg=%s", status, env.Code, env.Message)
	}
	body := map[string]any{"email": email, "password": password, "email_code": e.mailer.lastCode}
	if nickname != "" {
		body["nickname"] = nickname
	}
	return e.request(t, "POST", "/auth/register", "", body)
}

func decodePair(t *testing.T, env testEnvelope) service.TokenPair {
	t.Helper()
	var p service.TokenPair
	if err := json.Unmarshal(env.Data, &p); err != nil {
		t.Fatalf("decode pair: %v (%s)", err, env.Data)
	}
	return p
}

func TestRegisterLoginMeFlow(t *testing.T) {
	e := newTestEnv(t)
	status, env := e.registerVerified(t, "A@Example.com ", "secret123", "learner")
	if status != 200 || env.Code != 0 {
		t.Fatalf("register status=%d code=%d msg=%s", status, env.Code, env.Message)
	}
	pair := decodePair(t, env)
	if pair.AccessToken == "" || pair.RefreshToken == "" || pair.User == nil || pair.User.UserID != "u_000001" {
		t.Fatalf("unexpected pair: %+v", pair)
	}
	if pair.User.Email != "a@example.com" {
		t.Fatalf("email not normalized: %s", pair.User.Email)
	}

	status, env = e.registerVerified(t, "a@example.com", "secret123", "")
	if status != 409 || env.Code != 50001 {
		t.Fatalf("duplicate register status=%d code=%d", status, env.Code)
	}

	status, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "wrongpass"})
	if status != 401 || env.Code != 20001 {
		t.Fatalf("wrong password status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "missing@example.com", "password": "wrongpass"})
	if status != 401 || env.Code != 20001 {
		t.Fatalf("unknown email status=%d code=%d", status, env.Code)
	}

	status, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "secret123"})
	if status != 200 || env.Code != 0 {
		t.Fatalf("login status=%d code=%d", status, env.Code)
	}
	pair = decodePair(t, env)

	status, env = e.request(t, "GET", "/auth/me", pair.AccessToken, nil)
	if status != 200 || env.Code != 0 {
		t.Fatalf("me status=%d code=%d", status, env.Code)
	}
	var me service.PublicUser
	if err := json.Unmarshal(env.Data, &me); err != nil || me.UserID != "u_000001" || me.Nickname == nil || *me.Nickname != "learner" {
		t.Fatalf("unexpected me: %s (%v)", env.Data, err)
	}

	status, env = e.request(t, "GET", "/auth/me", "", nil)
	if status != 401 || env.Code != 20001 {
		t.Fatalf("me without token status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "GET", "/auth/me", "not.a.jwt", nil)
	if status != 401 || env.Code != 20001 {
		t.Fatalf("me with garbage token status=%d code=%d", status, env.Code)
	}
}

func TestRegisterValidation(t *testing.T) {
	e := newTestEnv(t)
	cases := []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"email": "bad", "password": "secret123", "email_code": "123456"}, 10001},
		{map[string]any{"email": "a@example.com", "password": "short", "email_code": "123456"}, 10001},
		{map[string]any{"email": "a@example.com", "password": "secret123", "email_code": "123456", "extra": 1}, 10001},
		{map[string]any{"email": "a@example.com", "password": "secret123"}, 10001},
		{map[string]any{"email": "a@example.com", "password": "secret123", "email_code": "12345"}, 10001},
		{map[string]any{"email": "a@example.com", "password": "secret123", "email_code": "12345x"}, 10001},
		{map[string]any{"email": "a@example.com", "password": "secret123", "email_code": " 123456 "}, 10001},
		{map[string]any{"email": "a@example.com", "password": "secret123", "email_code": 123456}, 10001},
	}
	for _, tc := range cases {
		status, env := e.request(t, "POST", "/auth/register", "", tc.body)
		if status != 400 || env.Code != tc.code {
			t.Fatalf("body=%v status=%d code=%d", tc.body, status, env.Code)
		}
	}
	if e.mailer.calls != 0 {
		t.Fatalf("validation failures sent %d emails", e.mailer.calls)
	}
	status, env := e.request(t, "POST", "/auth/register", "", map[string]any{"email": "a@example.com", "password": "secret123", "email_code": "123456"})
	if status != 400 || env.Code != 20006 || env.Message != "邮箱验证码无效或已过期" {
		t.Fatalf("unknown code: status=%d code=%d msg=%s", status, env.Code, env.Message)
	}
	if e.mailer.calls != 0 {
		t.Fatalf("invalid code should not send mail, calls=%d", e.mailer.calls)
	}
}

func TestEmailCodeRequestIsUniformAndNoStore(t *testing.T) {
	e := newTestEnv(t)
	rec := e.serve(t, "POST", "/auth/email/code", "", map[string]any{"email": " New@Example.com "})
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("email code status=%d cache=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	var env testEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	var data map[string]int
	if err := json.Unmarshal(env.Data, &data); err != nil || len(data) != 1 || data["cooldown_seconds"] != 60 {
		t.Fatalf("unexpected code response: %s (%v)", env.Data, err)
	}
	if env.Code != 0 || env.Message != "ok" || e.mailer.calls != 1 {
		t.Fatalf("unexpected envelope code=%d msg=%s calls=%d", env.Code, env.Message, e.mailer.calls)
	}
	if e.mailer.lastTo != "new@example.com" || e.mailer.lastTTL != 10*time.Minute || !sixDigits(e.mailer.lastCode) {
		t.Fatalf("unexpected mail: to=%q ttl=%s code=%q", e.mailer.lastTo, e.mailer.lastTTL, e.mailer.lastCode)
	}
	validData := string(env.Data)

	for _, bad := range []any{"not-an-email", "", 42} {
		rec := e.serve(t, "POST", "/auth/email/code", "", map[string]any{"email": bad})
		var badEnv testEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &badEnv); err != nil {
			t.Fatalf("bad email %v: %v", bad, err)
		}
		if rec.Code != 400 || badEnv.Code != 10001 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("bad email %v: status=%d code=%d cache=%q", bad, rec.Code, badEnv.Code, rec.Header().Get("Cache-Control"))
		}
	}
	if e.mailer.calls != 1 {
		t.Fatal("invalid email should not send mail")
	}

	if status, regEnv := e.registerVerified(t, "known@example.com", "secret123", ""); status != 200 || regEnv.Code != 0 {
		t.Fatalf("register: %d/%d", status, regEnv.Code)
	}
	for _, email := range []string{"known@example.com", "unknown@example.com"} {
		rec = e.serve(t, "POST", "/auth/email/code", "", map[string]any{"email": email})
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: status=%d cache=%q", email, rec.Code, rec.Header().Get("Cache-Control"))
		}
		var got testEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Code != 0 || got.Message != "ok" {
			t.Fatalf("%s: envelope=%s (%v)", email, rec.Body.String(), err)
		}
		if string(got.Data) != validData {
			t.Fatalf("%s: data leaked account state %s != %s", email, got.Data, validData)
		}
	}
}

func TestEmailCodeDeliveryFailureIs503(t *testing.T) {
	e := newTestEnv(t)
	e.mailer.err = errors.New("provider unavailable for test")
	status, env := e.request(t, "POST", "/auth/email/code", "", map[string]any{"email": "a@example.com"})
	if status != 503 || env.Code != 90002 {
		t.Fatalf("delivery failure status=%d code=%d msg=%s", status, env.Code, env.Message)
	}
	if e.mailer.calls != 1 {
		t.Fatalf("mailer calls=%d", e.mailer.calls)
	}
	if string(env.Data) != "null" {
		t.Fatalf("error data should be null, got %s", env.Data)
	}
	e.mailer.err = nil
	if status, regEnv := e.registerVerified(t, "a@example.com", "secret123", ""); status != 200 || regEnv.Code != 0 {
		t.Fatalf("retry after delivery failure: %d/%d", status, regEnv.Code)
	}
}

func TestEmailCodeWrongThenSuccessConsumesCode(t *testing.T) {
	e := newTestEnv(t)
	if status, env := e.request(t, "POST", "/auth/email/code", "", map[string]any{"email": "a@example.com"}); status != 200 || env.Code != 0 {
		t.Fatalf("request code: %d/%d", status, env.Code)
	}
	code := e.mailer.lastCode
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	status, env := e.request(t, "POST", "/auth/register", "", map[string]any{"email": "a@example.com", "password": "secret123", "email_code": wrong})
	if status != 400 || env.Code != 20006 || env.Message != "邮箱验证码无效或已过期" {
		t.Fatalf("wrong code: %d/%d/%s", status, env.Code, env.Message)
	}
	if len(e.store.accounts) != 0 {
		t.Fatal("wrong code created an account")
	}
	status, env = e.request(t, "POST", "/auth/register", "", map[string]any{"email": "a@example.com", "password": "secret123", "email_code": code})
	if status != 200 || env.Code != 0 {
		t.Fatalf("correct code after one failure: %d/%d/%s", status, env.Code, env.Message)
	}
	status, env = e.request(t, "POST", "/auth/register", "", map[string]any{"email": "a@example.com", "password": "secret123", "email_code": code})
	if status != 400 || env.Code != 20006 {
		t.Fatalf("reused consumed code: %d/%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/email/code", "", map[string]any{"email": "a@example.com"})
	if status != 200 || env.Code != 0 {
		t.Fatalf("code for existing account: %d/%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/register", "", map[string]any{"email": "a@example.com", "password": "secret123", "email_code": e.mailer.lastCode})
	if status != 409 || env.Code != 50001 {
		t.Fatalf("correct code for existing email: %d/%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/register", "", map[string]any{"email": "a@example.com", "password": "secret123", "email_code": e.mailer.lastCode})
	if status != 400 || env.Code != 20006 {
		t.Fatalf("duplicate registration code should be consumed: %d/%d", status, env.Code)
	}
}

func TestEmailCodeExpiresAfterAttemptLimit(t *testing.T) {
	e := newTestEnv(t)
	if status, env := e.request(t, "POST", "/auth/email/code", "", map[string]any{"email": "expired@example.com"}); status != 200 || env.Code != 0 {
		t.Fatalf("request code: %d/%d", status, env.Code)
	}
	expiredCode := e.mailer.lastCode
	e.store.emailCodes["expired@example.com"].expiresAt = time.Now().Add(-time.Second)
	status, env := e.request(t, "POST", "/auth/register", "", map[string]any{"email": "expired@example.com", "password": "secret123", "email_code": expiredCode})
	if status != 400 || env.Code != 20006 {
		t.Fatalf("expired code: %d/%d", status, env.Code)
	}

	if status, env := e.request(t, "POST", "/auth/email/code", "", map[string]any{"email": "limit@example.com"}); status != 200 || env.Code != 0 {
		t.Fatalf("request code: %d/%d", status, env.Code)
	}
	limitCode := e.mailer.lastCode
	for i := 0; i < 5; i++ {
		status, env := e.request(t, "POST", "/auth/register", "", map[string]any{"email": "limit@example.com", "password": "secret123", "email_code": "999999"})
		if limitCode == "999999" {
			status, env = e.request(t, "POST", "/auth/register", "", map[string]any{"email": "limit@example.com", "password": "secret123", "email_code": "999998"})
		}
		if status != 400 || env.Code != 20006 {
			t.Fatalf("wrong attempt %d: %d/%d", i+1, status, env.Code)
		}
	}
	status, env = e.request(t, "POST", "/auth/register", "", map[string]any{"email": "limit@example.com", "password": "secret123", "email_code": limitCode})
	if status != 400 || env.Code != 20006 {
		t.Fatalf("correct code after five failures must be invalid: %d/%d", status, env.Code)
	}
}

func sixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func TestRefreshRotationAndReuse(t *testing.T) {
	e := newTestEnv(t)
	_, env := e.registerVerified(t, "a@example.com", "secret123", "")
	first := decodePair(t, env)

	status, env := e.request(t, "POST", "/auth/refresh", "", map[string]any{"refresh_token": first.RefreshToken})
	if status != 200 || env.Code != 0 {
		t.Fatalf("refresh status=%d code=%d", status, env.Code)
	}
	second := decodePair(t, env)
	if second.RefreshToken == first.RefreshToken || second.AccessToken == "" {
		t.Fatal("refresh token was not rotated")
	}

	// 旧 refresh 复用：401/20003 且吊销整个 family
	status, env = e.request(t, "POST", "/auth/refresh", "", map[string]any{"refresh_token": first.RefreshToken})
	if status != 401 || env.Code != 20003 {
		t.Fatalf("reuse status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/refresh", "", map[string]any{"refresh_token": second.RefreshToken})
	if status != 401 || env.Code != 20003 {
		t.Fatalf("family after reuse status=%d code=%d", status, env.Code)
	}
}

func TestLogoutLogoutAllAndChangePassword(t *testing.T) {
	e := newTestEnv(t)
	_, env := e.registerVerified(t, "a@example.com", "secret123", "")
	pair := decodePair(t, env)

	status, env := e.request(t, "POST", "/auth/logout", "", map[string]any{"refresh_token": pair.RefreshToken})
	if status != 200 || env.Code != 0 {
		t.Fatalf("logout status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/logout", "", map[string]any{"refresh_token": pair.RefreshToken})
	if status != 200 || env.Code != 0 {
		t.Fatalf("logout idempotent status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/refresh", "", map[string]any{"refresh_token": pair.RefreshToken})
	if status != 401 || env.Code != 20003 {
		t.Fatalf("refresh after logout status=%d code=%d", status, env.Code)
	}

	_, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "secret123"})
	pair = decodePair(t, env)
	status, env = e.request(t, "POST", "/auth/logout-all", pair.AccessToken, nil)
	if status != 200 || env.Code != 0 {
		t.Fatalf("logout-all status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/refresh", "", map[string]any{"refresh_token": pair.RefreshToken})
	if status != 401 || env.Code != 20003 {
		t.Fatalf("refresh after logout-all status=%d code=%d", status, env.Code)
	}

	_, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "secret123"})
	pair = decodePair(t, env)
	status, env = e.request(t, "POST", "/auth/change-password", pair.AccessToken, map[string]any{"old_password": "wrongpass", "new_password": "newsecret123"})
	if status != 401 || env.Code != 20001 {
		t.Fatalf("change password wrong old status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/change-password", pair.AccessToken, map[string]any{"old_password": "secret123", "new_password": "newsecret123"})
	if status != 200 || env.Code != 0 {
		t.Fatalf("change password status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/refresh", "", map[string]any{"refresh_token": pair.RefreshToken})
	if status != 401 || env.Code != 20003 {
		t.Fatalf("refresh after change password status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "secret123"})
	if status != 401 || env.Code != 20001 {
		t.Fatalf("old password login status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "newsecret123"})
	if status != 200 || env.Code != 0 {
		t.Fatalf("new password login status=%d code=%d", status, env.Code)
	}
}

func TestLoginLockout(t *testing.T) {
	e := newTestEnv(t)
	_, _ = e.registerVerified(t, "a@example.com", "secret123", "")
	for i := 0; i < 5; i++ {
		status, env := e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "wrongpass"})
		if status != 401 || env.Code != 20001 {
			t.Fatalf("attempt %d status=%d code=%d", i+1, status, env.Code)
		}
	}
	status, env := e.request(t, "POST", "/auth/login", "", map[string]any{"email": "a@example.com", "password": "secret123"})
	if status != 429 || env.Code != 20005 {
		t.Fatalf("locked login status=%d code=%d", status, env.Code)
	}
}

func TestServiceTokenAndIntrospect(t *testing.T) {
	e := newTestEnv(t)
	e.store.addClient("srs", "s3cret", []string{"auth:introspect", "users:settings:read"})

	status, env := e.request(t, "POST", "/auth/service-token", "", map[string]any{"client_id": "srs", "client_secret": "wrong"})
	if status != 401 || env.Code != 20001 {
		t.Fatalf("bad client secret status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "POST", "/auth/service-token", "", map[string]any{"client_id": "srs", "client_secret": "s3cret"})
	if status != 200 || env.Code != 0 {
		t.Fatalf("service token status=%d code=%d", status, env.Code)
	}
	var st service.ServiceToken
	if err := json.Unmarshal(env.Data, &st); err != nil || st.AccessToken == "" || st.Scope == "" {
		t.Fatalf("unexpected service token: %s (%v)", env.Data, err)
	}

	_, env = e.registerVerified(t, "a@example.com", "secret123", "")
	pair := decodePair(t, env)
	status, env = e.request(t, "POST", "/auth/introspect", st.AccessToken, map[string]any{"token": pair.AccessToken})
	if status != 200 || env.Code != 0 {
		t.Fatalf("introspect status=%d code=%d", status, env.Code)
	}
	var res service.IntrospectResult
	if err := json.Unmarshal(env.Data, &res); err != nil || !res.Active || res.TokenUse != "user" {
		t.Fatalf("unexpected introspect: %s (%v)", env.Data, err)
	}
	status, env = e.request(t, "POST", "/auth/introspect", pair.AccessToken, map[string]any{"token": pair.AccessToken})
	if status != 403 || env.Code != 30001 {
		t.Fatalf("user token introspect status=%d code=%d", status, env.Code)
	}
	status, env = e.request(t, "GET", "/auth/me", st.AccessToken, nil)
	if status != 403 || env.Code != 30001 {
		t.Fatalf("service token me status=%d code=%d", status, env.Code)
	}
	// 登出后同一 access token 的 introspect 应为 inactive
	_, _ = e.request(t, "POST", "/auth/logout", "", map[string]any{"refresh_token": pair.RefreshToken})
	_, env = e.request(t, "POST", "/auth/introspect", st.AccessToken, map[string]any{"token": pair.AccessToken})
	if err := json.Unmarshal(env.Data, &res); err != nil || res.Active {
		t.Fatalf("introspect after logout: %s (%v)", env.Data, err)
	}
}

func TestJWKSHealthAndExpiredToken(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("GET", "/auth/.well-known/jwks.json", nil)
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("jwks status=%d", rec.Code)
	}
	var jwks struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &jwks); err != nil || len(jwks.Keys) != 1 || jwks.Keys[0]["kid"] != "k1" {
		t.Fatalf("unexpected jwks: %s (%v)", rec.Body.String(), err)
	}

	status, env := e.request(t, "GET", "/auth/healthz", "", nil)
	if status != 200 || env.Code != 0 {
		t.Fatalf("health status=%d code=%d", status, env.Code)
	}

	status, env = e.registerVerified(t, "a@example.com", "secret123", "")
	if status != 200 || env.Code != 0 {
		t.Fatalf("register failed status=%d code=%d", status, env.Code)
	}

	// 用过去的时钟签发一个已过期 access token
	old := time.Now().Add(-2 * time.Hour)
	e.tokens.SetClock(func() time.Time { return old })
	expired, err := e.tokens.SignUser(1, "u_000001", "f", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	e.tokens.SetClock(nil)
	status, env = e.request(t, "GET", "/auth/me", expired, nil)
	if status != 401 || env.Code != 20002 {
		t.Fatalf("expired token status=%d code=%d", status, env.Code)
	}
	if !strings.Contains(env.Message, "过期") {
		t.Fatalf("unexpected expired message: %s", env.Message)
	}
}
