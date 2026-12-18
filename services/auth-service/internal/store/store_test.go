package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("AUTH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("AUTH_TEST_DATABASE_URL 未配置，跳过真库用例")
	}
	ctx := context.Background()
	st, err := New(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	if err := st.Ping(ctx); err != nil {
		st.Close()
		t.Fatalf("ping: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

func cleanupPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), os.Getenv("AUTH_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("cleanup pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestStoreAccountSessionLifecycle(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	email := fmt.Sprintf("it_%d@example.com", time.Now().UnixNano())
	sessionID, _ := id.Hex(16)
	familyID, _ := id.Hex(16)
	oldHash := hashOf("refresh-1-" + email)
	nickname := "it"
	account, err := st.CreateAccountWithSession(ctx, email, "hash", &nickname, sessionID, familyID, oldHash, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateAccountWithSession: %v", err)
	}
	t.Cleanup(func() {
		pool := cleanupPool(t)
		_, _ = pool.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1`, account.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1`, account.ID)
	})
	if account.UserUID != fmt.Sprintf("u_%06d", account.ID) {
		t.Fatalf("unexpected user_uid: %s", account.UserUID)
	}
	if _, err := st.CreateAccountWithSession(ctx, email, "hash", nil, sessionID+"x", familyID+"x", hashOf("other"), now.Add(time.Hour)); !errors.Is(err, ErrEmailExists) {
		t.Fatalf("duplicate email: want ErrEmailExists, got %v", err)
	}
	got, err := st.GetAccountByEmail(ctx, email)
	if err != nil || got.ID != account.ID {
		t.Fatalf("GetAccountByEmail: %+v err=%v", got, err)
	}

	// 两次失败触发锁定，成功会话会清零
	if err := st.RecordLoginFailure(ctx, account.ID, 2, time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordLoginFailure(ctx, account.ID, 2, time.Minute, now); err != nil {
		t.Fatal(err)
	}
	a, _ := st.GetAccountByID(ctx, account.ID)
	if a.LockedUntil == nil || a.FailedAttempts != 2 {
		t.Fatalf("lock not applied: %+v", a)
	}
	newSID, _ := id.Hex(16)
	newHash := hashOf("login-2-" + email)
	if err := st.CreateSessionAndClearFailures(ctx, account.ID, newSID, familyID, newHash, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	a, _ = st.GetAccountByID(ctx, account.ID)
	if a.LockedUntil != nil || a.FailedAttempts != 0 {
		t.Fatalf("failure counter not cleared: %+v", a)
	}

	// 轮换 refresh：旧 hash 失效；复用触发 family 吊销
	rotSID, _ := id.Hex(16)
	rotHash := hashOf("rotate-" + email)
	res, err := st.RotateSession(ctx, newHash, rotSID, rotHash, now.Add(2*time.Hour), now)
	if err != nil || res.FamilyID != familyID || res.Account.ID != account.ID {
		t.Fatalf("RotateSession: %+v err=%v", res, err)
	}
	if _, err := st.RotateSession(ctx, newHash, "x"+rotSID[:31], hashOf("reuse"), now.Add(3*time.Hour), now.Add(time.Second)); !errors.Is(err, ErrRefreshReuse) {
		t.Fatalf("want ErrRefreshReuse, got %v", err)
	}
	active, err := st.SessionFamilyActive(ctx, account.ID, familyID, now.Add(time.Second))
	if err != nil || active {
		t.Fatalf("family should be revoked, active=%v err=%v", active, err)
	}

	// 改密吊销所有会话
	if err := st.ChangePassword(ctx, account.ID, "new-hash", now); err != nil {
		t.Fatal(err)
	}
	a, err = st.GetAccountByID(ctx, account.ID)
	if err != nil || a.PasswordHash != "new-hash" {
		t.Fatalf("password not updated: %+v err=%v", a, err)
	}
}

func TestStoreServiceClients(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	clientID := "it_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if len(clientID) > 32 {
		clientID = clientID[:32]
	}
	secretHash := hashOf("client-secret-" + clientID)
	if err := st.CreateClient(ctx, clientID, secretHash, []string{"auth:introspect", "users:settings:read"}); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	t.Cleanup(func() {
		pool := cleanupPool(t)
		_, _ = pool.Exec(ctx, `DELETE FROM service_clients WHERE client_id = $1`, clientID)
	})
	if err := st.CreateClient(ctx, clientID, secretHash, nil); !errors.Is(err, ErrClientExists) {
		t.Fatalf("duplicate client: want ErrClientExists, got %v", err)
	}
	c, err := st.GetClient(ctx, clientID)
	if err != nil || len(c.Scopes) != 2 || !c.Enabled {
		t.Fatalf("GetClient: %+v err=%v", c, err)
	}
	if err := st.RotateClientSecret(ctx, clientID, hashOf("new")); err != nil {
		t.Fatal(err)
	}
	if err := st.SetClientEnabled(ctx, clientID, false); err != nil {
		t.Fatal(err)
	}
	c, _ = st.GetClient(ctx, clientID)
	if c.Enabled || c.SecretHash != hashOf("new") {
		t.Fatalf("client update not applied: %+v", c)
	}
	list, err := st.ListClients(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range list {
		if item.ClientID == clientID {
			found = true
		}
	}
	if !found {
		t.Fatalf("client %s not in list", clientID)
	}
}

func dbTime(t *testing.T, st *Store, query string, args ...any) time.Time {
	t.Helper()
	var got time.Time
	if err := st.pool.QueryRow(context.Background(), query, args...).Scan(&got); err != nil {
		t.Fatalf("query timestamp: %v", err)
	}
	return got
}

func dbTimePtr(t *testing.T, st *Store, query string, args ...any) *time.Time {
	t.Helper()
	var got *time.Time
	if err := st.pool.QueryRow(context.Background(), query, args...).Scan(&got); err != nil {
		t.Fatalf("query nullable timestamp: %v", err)
	}
	return got
}

func newTestAccount(t *testing.T, st *Store, tag string) (Account, string, string) {
	t.Helper()
	ctx := context.Background()
	email := fmt.Sprintf("it_%s_%d@example.com", tag, time.Now().UnixNano())
	sessionID, _ := id.Hex(16)
	familyID, _ := id.Hex(16)
	refreshHash := hashOf("refresh-" + email)
	nickname := "it"
	account, err := st.CreateAccountWithSession(ctx, email, "hash", &nickname, sessionID, familyID, refreshHash, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("seed account: %v", err)
	}
	t.Cleanup(func() {
		pool := cleanupPool(t)
		_, _ = pool.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1`, account.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1`, account.ID)
	})
	return account, familyID, refreshHash
}

func countActiveSessions(t *testing.T, st *Store, userID int64) int {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM auth_sessions WHERE user_id = $1 AND revoked_at IS NULL`, userID,
	).Scan(&n); err != nil {
		t.Fatalf("count active sessions: %v", err)
	}
	return n
}

// TestStoreNormalizesTimesToUTC 用带 +08:00 的 time.Time 调用每个带时间入参的 store 方法，
// 再从 timestamp without time zone 列读回，断言写入的是 UTC 瞬间而不是本地墙上时间。
func TestStoreNormalizesTimesToUTC(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	loc := time.FixedZone("UTC+8", 8*60*60)
	nowLocal := time.Date(2026, 12, 18, 20, 59, 0, 0, loc)
	nowUTC := nowLocal.UTC()

	mustEqualTime := func(name string, got, want time.Time) {
		t.Helper()
		if got.Location() != time.UTC {
			t.Fatalf("%s location = %s, want UTC", name, got.Location())
		}
		if !got.Equal(want) {
			t.Fatalf("%s = %s, want %s", name, got.Format(time.RFC3339), want.Format(time.RFC3339))
		}
	}
	mustEqualTimePtr := func(name string, got *time.Time, want time.Time) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s is NULL, want %s", name, want.Format(time.RFC3339))
		}
		mustEqualTime(name, *got, want)
	}

	email := fmt.Sprintf("it_utc_%d@example.com", time.Now().UnixNano())
	sessionID, _ := id.Hex(16)
	familyID, _ := id.Hex(16)
	refreshHash := hashOf("utc-" + email)
	expiryLocal := nowLocal.Add(2 * time.Hour)
	account, err := st.CreateAccountWithSession(ctx, email, "hash", nil, sessionID, familyID, refreshHash, expiryLocal)
	if err != nil {
		t.Fatalf("CreateAccountWithSession: %v", err)
	}
	t.Cleanup(func() {
		pool := cleanupPool(t)
		_, _ = pool.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1`, account.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1`, account.ID)
	})

	mustEqualTime("CreateAccountWithSession.expires_at",
		dbTime(t, st, `SELECT expires_at FROM auth_sessions WHERE session_id = $1`, sessionID), expiryLocal.UTC())
	// 先吊销初始 session，后续断言「该用户没有未吊销 session」时只剩本轮用例产生的行。
	if err := st.RevokeFamilyByRefreshHash(ctx, refreshHash, nowLocal); err != nil {
		t.Fatalf("RevokeFamilyByRefreshHash(seed): %v", err)
	}

	// 5 次失败触发 15 分钟锁定：locked_until 必须距 now 15 分钟，而不是本地墙上时间的 15 分钟。
	for i := 0; i < 5; i++ {
		if err := st.RecordLoginFailure(ctx, account.ID, 5, 15*time.Minute, nowLocal); err != nil {
			t.Fatalf("RecordLoginFailure #%d: %v", i+1, err)
		}
	}
	mustEqualTimePtr("RecordLoginFailure.locked_until",
		dbTimePtr(t, st, `SELECT locked_until FROM accounts WHERE id = $1`, account.ID), nowUTC.Add(15*time.Minute))

	// 成功登录清零失败计数并写入新 session。
	loginSID, _ := id.Hex(16)
	loginFamily, _ := id.Hex(16)
	loginHash := hashOf("utc-login-" + email)
	if err := st.CreateSessionAndClearFailures(ctx, account.ID, loginSID, loginFamily, loginHash, expiryLocal); err != nil {
		t.Fatalf("CreateSessionAndClearFailures: %v", err)
	}
	mustEqualTime("CreateSessionAndClearFailures.expires_at",
		dbTime(t, st, `SELECT expires_at FROM auth_sessions WHERE session_id = $1`, loginSID), expiryLocal.UTC())
	a, err := st.GetAccountByID(ctx, account.ID)
	if err != nil {
		t.Fatalf("GetAccountByID: %v", err)
	}
	if a.FailedAttempts != 0 || a.LockedUntil != nil {
		t.Fatalf("CreateSessionAndClearFailures did not clear failures: %+v", a)
	}

	// 轮换：旧行 revoked_at/last_used_at 与新行 expires_at 都必须是 UTC 瞬间。
	rotSID, _ := id.Hex(16)
	rotHash := hashOf("utc-rotate-" + email)
	rotExpiryLocal := nowLocal.Add(3 * time.Hour)
	if _, err := st.RotateSession(ctx, loginHash, rotSID, rotHash, rotExpiryLocal, nowLocal); err != nil {
		t.Fatalf("RotateSession: %v", err)
	}
	mustEqualTime("RotateSession.new.expires_at",
		dbTime(t, st, `SELECT expires_at FROM auth_sessions WHERE session_id = $1`, rotSID), rotExpiryLocal.UTC())
	mustEqualTimePtr("RotateSession.old.revoked_at",
		dbTimePtr(t, st, `SELECT revoked_at FROM auth_sessions WHERE session_id = $1`, loginSID), nowUTC)
	mustEqualTimePtr("RotateSession.old.last_used_at",
		dbTimePtr(t, st, `SELECT last_used_at FROM auth_sessions WHERE session_id = $1`, loginSID), nowUTC)

	// 按 refresh hash 吊销 family。
	logoutLocal := nowLocal.Add(10 * time.Minute)
	if err := st.RevokeFamilyByRefreshHash(ctx, rotHash, logoutLocal); err != nil {
		t.Fatalf("RevokeFamilyByRefreshHash: %v", err)
	}
	mustEqualTimePtr("RevokeFamilyByRefreshHash.revoked_at",
		dbTimePtr(t, st, `SELECT revoked_at FROM auth_sessions WHERE session_id = $1`, rotSID), logoutLocal.UTC())

	// 吊销该用户全部 session。
	revokeSID, revokeFamily, revokeHash := loginSID, "", ""
	_ = revokeFamily
	_ = revokeHash
	if n := countActiveSessions(t, st, account.ID); n != 0 {
		t.Fatalf("expected no active sessions before seeding revoke-all case, got %d", n)
	}
	revokeSID, _ = id.Hex(16)
	revokeFamily, _ = id.Hex(16)
	revokeHash = hashOf("utc-revoke-all-" + email)
	if err := st.CreateSessionAndClearFailures(ctx, account.ID, revokeSID, revokeFamily, revokeHash, expiryLocal); err != nil {
		t.Fatalf("seed revoke-all session: %v", err)
	}
	revokeAllLocal := nowLocal.Add(20 * time.Minute)
	if err := st.RevokeAllSessions(ctx, account.ID, revokeAllLocal); err != nil {
		t.Fatalf("RevokeAllSessions: %v", err)
	}
	mustEqualTimePtr("RevokeAllSessions.revoked_at",
		dbTimePtr(t, st, `SELECT revoked_at FROM auth_sessions WHERE session_id = $1`, revokeSID), revokeAllLocal.UTC())

	// 改密：password_changed_at 是 UTC。
	changeLocal := nowLocal.Add(30 * time.Minute)
	if err := st.ChangePassword(ctx, account.ID, "new-hash", changeLocal); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	mustEqualTime("ChangePassword.password_changed_at",
		dbTime(t, st, `SELECT password_changed_at FROM accounts WHERE id = $1`, account.ID), changeLocal.UTC())
	a, err = st.GetAccountByID(ctx, account.ID)
	if err != nil || a.PasswordHash != "new-hash" {
		t.Fatalf("ChangePassword did not update hash: %+v err=%v", a, err)
	}

	// service client 的 last_used_at 同样归一为 UTC。
	clientID := "it_utc_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if len(clientID) > 32 {
		clientID = clientID[:32]
	}
	if err := st.CreateClient(ctx, clientID, hashOf("secret-"+clientID), []string{"auth:introspect"}); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	t.Cleanup(func() {
		pool := cleanupPool(t)
		_, _ = pool.Exec(ctx, `DELETE FROM service_clients WHERE client_id = $1`, clientID)
	})
	touchLocal := nowLocal.Add(40 * time.Minute)
	if err := st.TouchClientLastUsed(ctx, clientID, touchLocal); err != nil {
		t.Fatalf("TouchClientLastUsed: %v", err)
	}
	mustEqualTimePtr("TouchClientLastUsed.last_used_at",
		dbTimePtr(t, st, `SELECT last_used_at FROM service_clients WHERE client_id = $1`, clientID), touchLocal.UTC())

	// 读路径的时间入参（SessionFamilyActive）也按 UTC 瞬间比较。
	activeSID, _ := id.Hex(16)
	activeFamily, _ := id.Hex(16)
	if err := st.CreateSessionAndClearFailures(ctx, account.ID, activeSID, activeFamily, hashOf("utc-active-"+email), nowLocal.Add(time.Hour)); err != nil {
		t.Fatalf("seed SessionFamilyActive session: %v", err)
	}
	active, err := st.SessionFamilyActive(ctx, account.ID, activeFamily, nowLocal)
	if err != nil || !active {
		t.Fatalf("SessionFamilyActive(before expiry): active=%v err=%v", active, err)
	}
	active, err = st.SessionFamilyActive(ctx, account.ID, activeFamily, nowLocal.Add(time.Hour))
	if err != nil || active {
		t.Fatalf("SessionFamilyActive(at expiry): active=%v err=%v", active, err)
	}
}

// TestStoreSessionWritesLockAccountRow 持有一个 accounts 行锁，断言这些写路径会先等待该锁，
// 说明它们确实把 accounts 行锁放在 session 行锁之前。
func TestStoreSessionWritesLockAccountRow(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	paths := []struct {
		name string
		run  func(accountID int64, refreshHash string) error
	}{
		{
			name: "RotateSession",
			run: func(_ int64, refreshHash string) error {
				newSID, _ := id.Hex(16)
				_, err := st.RotateSession(ctx, refreshHash, newSID, hashOf("lock-rotate-"+refreshHash),
					time.Now().UTC().Add(2*time.Hour), time.Now().UTC())
				return err
			},
		},
		{
			name: "RevokeAllSessions",
			run: func(accountID int64, _ string) error {
				return st.RevokeAllSessions(ctx, accountID, time.Now().UTC())
			},
		},
		{
			name: "ChangePassword",
			run: func(accountID int64, _ string) error {
				return st.ChangePassword(ctx, accountID, "lock-new-hash", time.Now().UTC())
			},
		},
		{
			name: "RevokeFamilyByRefreshHash",
			run: func(_ int64, refreshHash string) error {
				return st.RevokeFamilyByRefreshHash(ctx, refreshHash, time.Now().UTC())
			},
		},
	}

	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			account, _, refreshHash := newTestAccount(t, st, p.name)

			tx, err := st.pool.Begin(ctx)
			if err != nil {
				t.Fatalf("begin: %v", err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			var lockedID int64
			if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, account.ID).Scan(&lockedID); err != nil {
				t.Fatalf("lock accounts row: %v", err)
			}

			done := make(chan error, 1)
			go func() { done <- p.run(account.ID, refreshHash) }()
			select {
			case err := <-done:
				t.Fatalf("%s returned while the accounts row was locked (err=%v); it must lock accounts before touching sessions", p.name, err)
			case <-time.After(400 * time.Millisecond):
			}

			if err := tx.Commit(ctx); err != nil {
				t.Fatalf("commit account lock: %v", err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("%s: %v", p.name, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s stayed blocked after the accounts row lock was released", p.name)
			}
		})
	}
}

// TestStoreConcurrentRotateAndRevocationLeavesNoActiveSessions 多轮并发 RotateSession 与
// RevokeAllSessions / ChangePassword / RevokeFamilyByRefreshHash，结束后该用户不得有未吊销 session。
func TestStoreConcurrentRotateAndRevocationLeavesNoActiveSessions(t *testing.T) {
	cases := []struct {
		name   string
		revoke func(ctx context.Context, st *Store, userID int64, refreshHash string, now time.Time) error
	}{
		{
			name: "RevokeAllSessions",
			revoke: func(ctx context.Context, st *Store, userID int64, _ string, now time.Time) error {
				return st.RevokeAllSessions(ctx, userID, now)
			},
		},
		{
			name: "ChangePassword",
			revoke: func(ctx context.Context, st *Store, userID int64, _ string, now time.Time) error {
				return st.ChangePassword(ctx, userID, "race-new-hash", now)
			},
		},
		{
			name: "RevokeFamilyByRefreshHash",
			revoke: func(ctx context.Context, st *Store, _ int64, refreshHash string, now time.Time) error {
				return st.RevokeFamilyByRefreshHash(ctx, refreshHash, now)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := testStore(t)
			ctx := context.Background()
			account, _, seedHash := newTestAccount(t, st, "race-"+tc.name)
			if err := st.RevokeFamilyByRefreshHash(ctx, seedHash, time.Now().UTC()); err != nil {
				t.Fatalf("revoke seed session: %v", err)
			}
			const rounds = 25
			for i := 0; i < rounds; i++ {
				now := time.Now().UTC()
				sessionID, _ := id.Hex(16)
				familyID, _ := id.Hex(16)
				refreshHash := hashOf(fmt.Sprintf("race-%s-%d-%d-%s", tc.name, i, time.Now().UnixNano(), account.Email))
				if err := st.CreateSessionAndClearFailures(ctx, account.ID, sessionID, familyID, refreshHash, now.Add(time.Hour)); err != nil {
					t.Fatalf("round %d: seed session: %v", i, err)
				}

				start := make(chan struct{})
				rotateErr := make(chan error, 1)
				revokeErr := make(chan error, 1)
				go func() {
					<-start
					gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
					defer cancel()
					newSID, _ := id.Hex(16)
					_, err := st.RotateSession(gctx, refreshHash, newSID, hashOf("rot-"+refreshHash), now.Add(2*time.Hour), now)
					rotateErr <- err
				}()
				go func() {
					<-start
					gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
					defer cancel()
					revokeErr <- tc.revoke(gctx, st, account.ID, refreshHash, now)
				}()
				close(start)

				if err := <-rotateErr; err != nil && !errors.Is(err, ErrRefreshReuse) {
					t.Fatalf("round %d: RotateSession: %v", i, err)
				}
				if err := <-revokeErr; err != nil {
					t.Fatalf("round %d: %s: %v", i, tc.name, err)
				}
				if n := countActiveSessions(t, st, account.ID); n != 0 {
					t.Fatalf("round %d: %d active session(s) remain after concurrent RotateSession and %s", i, n, tc.name)
				}
			}
		})
	}
}

// TestStoreConcurrentRotateSameRefresh 用同一 refresh 并发轮换：只能有一个成功，
// 另一个触发 reuse 并吊销整个 family，结束后没有未吊销 session。
func TestStoreConcurrentRotateSameRefresh(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	account, _, seedHash := newTestAccount(t, st, "same-refresh")
	if err := st.RevokeFamilyByRefreshHash(ctx, seedHash, time.Now().UTC()); err != nil {
		t.Fatalf("revoke seed session: %v", err)
	}
	const rounds = 10
	for i := 0; i < rounds; i++ {
		now := time.Now().UTC()
		sessionID, _ := id.Hex(16)
		familyID, _ := id.Hex(16)
		refreshHash := hashOf(fmt.Sprintf("same-refresh-%d-%d-%s", i, time.Now().UnixNano(), account.Email))
		if err := st.CreateSessionAndClearFailures(ctx, account.ID, sessionID, familyID, refreshHash, now.Add(time.Hour)); err != nil {
			t.Fatalf("round %d: seed session: %v", i, err)
		}

		start := make(chan struct{})
		results := make(chan error, 2)
		for j := 0; j < 2; j++ {
			newSID, _ := id.Hex(16)
			newHash := hashOf(fmt.Sprintf("same-refresh-new-%d-%d-%s", i, j, account.Email))
			go func() {
				<-start
				gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				_, err := st.RotateSession(gctx, refreshHash, newSID, newHash, now.Add(2*time.Hour), now)
				results <- err
			}()
		}
		close(start)

		var okCount, reuseCount int
		for j := 0; j < 2; j++ {
			switch err := <-results; {
			case err == nil:
				okCount++
			case errors.Is(err, ErrRefreshReuse):
				reuseCount++
			default:
				t.Fatalf("round %d: unexpected RotateSession error: %v", i, err)
			}
		}
		if okCount != 1 || reuseCount != 1 {
			t.Fatalf("round %d: ok=%d reuse=%d, want exactly 1 success and 1 reuse", i, okCount, reuseCount)
		}
		if n := countActiveSessions(t, st, account.ID); n != 0 {
			t.Fatalf("round %d: %d active session(s) remain after reuse revoked the family", i, n)
		}
	}
}
