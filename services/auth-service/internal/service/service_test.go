package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/config"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/password"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/store"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
)

// spyStore 记录 store 收到的 time.Time 参数。嵌入 Store 接口，只实现用例用到的方法。
type spyStore struct {
	Store
	account store.Account
	client  store.Client
	times   []time.Time
}

func (s *spyStore) record(times ...time.Time) { s.times = append(s.times, times...) }

func (s *spyStore) CreateAccountWithSession(_ context.Context, _, _ string, _ *string, _, _, _ string, expiresAt time.Time) (store.Account, error) {
	s.record(expiresAt)
	return s.account, nil
}

func (s *spyStore) IssueEmailCode(_ context.Context, _, _ string, now, expiresAt time.Time, _ time.Duration, _ int, deliver func(context.Context) error) (bool, error) {
	s.record(now, expiresAt)
	if deliver != nil {
		if err := deliver(context.Background()); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *spyStore) CreateAccountWithEmailCode(_ context.Context, _, _, _ string, _ *string, _, _, _ string, now, expiresAt time.Time, _ int) (store.Account, error) {
	s.record(now, expiresAt)
	return s.account, nil
}

func (s *spyStore) GetAccountByEmail(_ context.Context, _ string) (store.Account, error) {
	return s.account, nil
}

func (s *spyStore) GetAccountByID(_ context.Context, _ int64) (store.Account, error) {
	return s.account, nil
}

func (s *spyStore) CreateSessionAndClearFailures(_ context.Context, _ int64, _, _, _ string, expiresAt time.Time) error {
	s.record(expiresAt)
	return nil
}

func (s *spyStore) RecordLoginFailure(_ context.Context, _ int64, _ int, _ time.Duration, now time.Time) error {
	s.record(now)
	return nil
}

func (s *spyStore) RotateSession(_ context.Context, _, _, _ string, expiresAt, now time.Time) (store.RotateResult, error) {
	s.record(expiresAt, now)
	return store.RotateResult{Account: s.account, FamilyID: "fam-1"}, nil
}

func (s *spyStore) RevokeFamilyByRefreshHash(_ context.Context, _ string, now time.Time) error {
	s.record(now)
	return nil
}

func (s *spyStore) RevokeAllSessions(_ context.Context, _ int64, now time.Time) error {
	s.record(now)
	return nil
}

func (s *spyStore) ChangePassword(_ context.Context, _ int64, _ string, now time.Time) error {
	s.record(now)
	return nil
}

func (s *spyStore) GetClient(_ context.Context, _ string) (store.Client, error) {
	return s.client, nil
}

func (s *spyStore) TouchClientLastUsed(_ context.Context, _ string, now time.Time) error {
	s.record(now)
	return nil
}

func (s *spyStore) SessionFamilyActive(_ context.Context, _ int64, _ string, now time.Time) (bool, error) {
	s.record(now)
	return true, nil
}

func TestServiceNowReturnsUTC(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*60*60)
	fixedLocal := time.Date(2026, 12, 18, 20, 59, 0, 0, loc)

	svc := &Service{Now: func() time.Time { return fixedLocal }}
	got := svc.now()
	if got.Location() != time.UTC {
		t.Fatalf("injected-clock now() location = %s, want UTC", got.Location())
	}
	if want := time.Date(2026, 12, 18, 12, 59, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("injected-clock now() = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}

	// 默认 time.Now 在非 UTC 的本地时区下，也必须经 now() 归一为 UTC。
	oldLocal := time.Local
	time.Local = loc
	defer func() { time.Local = oldLocal }()
	defaultSvc := New(&spyStore{}, nil, config.Config{})
	got = defaultSvc.now()
	if got.Location() != time.UTC {
		t.Fatalf("default now() location = %s, want UTC", got.Location())
	}
	if offset := time.Since(got); offset < -time.Minute || offset > time.Minute {
		t.Fatalf("default now() is not close to the current instant: %s", got.Format(time.RFC3339Nano))
	}
}

// TestServicePassesUTCTimesToStore 证明每个调用点的 now() 都是 UTC 瞬间：
// 注入的时钟带 +08:00 location，store 拿到的所有时间参数仍必须是 UTC location。
func TestServicePassesUTCTimesToStore(t *testing.T) {
	ctx := context.Background()
	loc := time.FixedZone("UTC+8", 8*60*60)
	nowLocal := time.Date(2026, 12, 18, 20, 59, 0, 0, loc)
	nowUTC := nowLocal.UTC()

	pwHash, err := password.Hash("correct-password")
	if err != nil {
		t.Fatalf("password.Hash: %v", err)
	}
	priv := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	tm, err := token.NewManager("auth-service", "retain-the-word", "k1", priv, nil, 0)
	if err != nil {
		t.Fatalf("token.NewManager: %v", err)
	}
	sum := sha256.Sum256([]byte("s3cret"))
	newSvc := func() (*spyStore, *Service) {
		spy := &spyStore{
			account: store.Account{ID: 7, UserUID: "u_000007", Email: "a@example.com", PasswordHash: pwHash, Status: "active"},
			client:  store.Client{ClientID: "srs", SecretHash: hex.EncodeToString(sum[:]), Scopes: []string{"auth:introspect"}, Enabled: true},
		}
		return spy, &Service{
			Store:                spy,
			Tokens:               tm,
			AccessTTL:            15 * time.Minute,
			RefreshTTL:           24 * time.Hour,
			ServiceTokenTTL:      15 * time.Minute,
			LoginMaxFailures:     5,
			LoginLockDuration:    15 * time.Minute,
			EmailCodePepper:      []byte("0123456789abcdef0123456789abcdef"),
			EmailCodeTTL:         10 * time.Minute,
			EmailCodeCooldown:    time.Minute,
			EmailCodeMaxAttempts: 5,
			EmailCodeHourlyLimit: 5,
			Now:                  func() time.Time { return nowLocal },
		}
	}
	assertTimes := func(t *testing.T, spy *spyStore, want ...time.Time) {
		t.Helper()
		if len(spy.times) != len(want) {
			t.Fatalf("store got %d time args (%v), want %d", len(spy.times), spy.times, len(want))
		}
		for i, got := range spy.times {
			if got.Location() != time.UTC {
				t.Fatalf("store time arg %d location = %s, want UTC (%s)", i, got.Location(), got.Format(time.RFC3339Nano))
			}
			if !got.Equal(want[i]) {
				t.Fatalf("store time arg %d = %s, want %s", i, got.Format(time.RFC3339Nano), want[i].Format(time.RFC3339Nano))
			}
		}
	}

	t.Run("Register", func(t *testing.T) {
		spy, svc := newSvc()
		if _, err := svc.Register(ctx, "a@example.com", "secret123", "123456", nil); err != nil {
			t.Fatalf("Register: %v", err)
		}
		assertTimes(t, spy, nowUTC, nowUTC.Add(svc.RefreshTTL))
	})

	t.Run("LoginFailure", func(t *testing.T) {
		spy, svc := newSvc()
		if _, err := svc.Login(ctx, "a@example.com", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("Login: err=%v, want ErrInvalidCredentials", err)
		}
		assertTimes(t, spy, nowUTC)
	})

	t.Run("LoginSuccess", func(t *testing.T) {
		spy, svc := newSvc()
		if _, err := svc.Login(ctx, "a@example.com", "correct-password"); err != nil {
			t.Fatalf("Login: %v", err)
		}
		assertTimes(t, spy, nowUTC.Add(svc.RefreshTTL))
	})

	t.Run("Refresh", func(t *testing.T) {
		spy, svc := newSvc()
		if _, err := svc.Refresh(ctx, "refresh-token-1"); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		assertTimes(t, spy, nowUTC.Add(svc.RefreshTTL), nowUTC)
	})

	t.Run("Logout", func(t *testing.T) {
		spy, svc := newSvc()
		if err := svc.Logout(ctx, "refresh-token-1"); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		assertTimes(t, spy, nowUTC)
	})

	t.Run("LogoutAll", func(t *testing.T) {
		spy, svc := newSvc()
		if err := svc.LogoutAll(ctx, 7); err != nil {
			t.Fatalf("LogoutAll: %v", err)
		}
		assertTimes(t, spy, nowUTC)
	})

	t.Run("ChangePassword", func(t *testing.T) {
		spy, svc := newSvc()
		if err := svc.ChangePassword(ctx, 7, "correct-password", "new-password-123"); err != nil {
			t.Fatalf("ChangePassword: %v", err)
		}
		assertTimes(t, spy, nowUTC)
	})

	t.Run("IssueServiceToken", func(t *testing.T) {
		spy, svc := newSvc()
		if _, err := svc.IssueServiceToken(ctx, "srs", "s3cret"); err != nil {
			t.Fatalf("IssueServiceToken: %v", err)
		}
		assertTimes(t, spy, nowUTC)
	})

	t.Run("Introspect", func(t *testing.T) {
		spy, svc := newSvc()
		raw, err := tm.SignUser(7, "u_000007", "fam-1", 15*time.Minute)
		if err != nil {
			t.Fatalf("SignUser: %v", err)
		}
		res, err := svc.Introspect(ctx, raw)
		if err != nil || !res.Active {
			t.Fatalf("Introspect: active=%v err=%v", res.Active, err)
		}
		assertTimes(t, spy, nowUTC)
	})
}
