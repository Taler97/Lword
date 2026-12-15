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
