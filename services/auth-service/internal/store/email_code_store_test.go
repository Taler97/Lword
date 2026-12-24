package store

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
)

type emailCodeTestRow struct {
	CodeHash        *string
	ExpiresAt       *time.Time
	FailedAttempts  int
	SentAt          *time.Time
	WindowStartedAt *time.Time
	SendCount       int
	InvalidatedAt   *time.Time
}

func readEmailCodeTestRow(t *testing.T, st *Store, email string) emailCodeTestRow {
	t.Helper()
	var row emailCodeTestRow
	err := st.pool.QueryRow(context.Background(), `
		SELECT code_hash, expires_at, failed_attempts, sent_at, window_started_at, send_count, invalidated_at
		FROM auth_email_codes WHERE email = $1
	`, email).Scan(&row.CodeHash, &row.ExpiresAt, &row.FailedAttempts, &row.SentAt, &row.WindowStartedAt, &row.SendCount, &row.InvalidatedAt)
	if err != nil {
		t.Fatalf("read auth_email_codes %q: %v", email, err)
	}
	return row
}

func newEmailCodeTestEmail(t *testing.T, st *Store, tag string) string {
	t.Helper()
	email := fmt.Sprintf("it_ec_%s_%d@example.com", tag, time.Now().UnixNano())
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = st.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id IN (SELECT id FROM accounts WHERE email = $1)`, email)
		_, _ = st.pool.Exec(ctx, `DELETE FROM accounts WHERE email = $1`, email)
		_, _ = st.pool.Exec(ctx, `DELETE FROM auth_email_codes WHERE email = $1`, email)
	})
	return email
}

func countEmailCodeTestAccounts(t *testing.T, st *Store, email string) int {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(), `SELECT count(*) FROM accounts WHERE email = $1`, email).Scan(&n); err != nil {
		t.Fatalf("count accounts %q: %v", email, err)
	}
	return n
}

func testCodeHash(label string) string {
	return hashOf("email-code-test:" + label)
}

func createEmailCodeAccount(ctx context.Context, st *Store, email, codeHash string, now time.Time, maxAttempts int) (Account, error) {
	sessionID, err := id.Hex(16)
	if err != nil {
		return Account{}, err
	}
	familyID, err := id.Hex(16)
	if err != nil {
		return Account{}, err
	}
	return st.CreateAccountWithEmailCode(ctx, email, codeHash, "test-password-hash", nil, sessionID, familyID, hashOf("refresh-"+sessionID), now, now.Add(24*time.Hour), maxAttempts)
}

func TestStoreEmailCodeCooldownAndReplacement(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "cooldown")
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	deliveries := 0
	deliver := func(context.Context) error {
		deliveries++
		return nil
	}

	allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("A"), t0, t0.Add(10*time.Minute), time.Minute, 5, deliver)
	if err != nil || !allowed {
		t.Fatalf("first IssueEmailCode allowed=%v err=%v", allowed, err)
	}
	row := readEmailCodeTestRow(t, st, email)
	if row.CodeHash == nil || *row.CodeHash != testCodeHash("A") || row.ExpiresAt == nil || !row.ExpiresAt.Equal(t0.Add(10*time.Minute)) {
		t.Fatalf("first row code/expiry = %+v", row)
	}
	if row.FailedAttempts != 0 || row.SentAt == nil || !row.SentAt.Equal(t0) || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(t0) || row.SendCount != 1 || row.InvalidatedAt != nil {
		t.Fatalf("first row state = %+v", row)
	}
	if deliveries != 1 {
		t.Fatalf("deliveries = %d, want 1", deliveries)
	}

	// 错一次：failed_attempts 增加，旧码仍未失效。
	now := t0.Add(30 * time.Second)
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("wrong-code"), now, 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("wrong code error = %v, want ErrEmailCodeInvalid", err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if row.FailedAttempts != 1 || row.InvalidatedAt != nil {
		t.Fatalf("after wrong attempt = %+v", row)
	}

	// 仍在 60 秒冷却内：静默拦截，既不发信也不动旧码或尝试计数。
	allowed, err = st.IssueEmailCode(ctx, email, testCodeHash("B"), now, now.Add(10*time.Minute), time.Minute, 5, deliver)
	if err != nil || allowed {
		t.Fatalf("cooldown IssueEmailCode allowed=%v err=%v, want false,nil", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if deliveries != 1 || row.CodeHash == nil || *row.CodeHash != testCodeHash("A") || row.ExpiresAt == nil || !row.ExpiresAt.Equal(t0.Add(10*time.Minute)) || row.FailedAttempts != 1 || row.SendCount != 1 || row.SentAt == nil || !row.SentAt.Equal(t0) {
		t.Fatalf("suppressed send mutated state or delivered: deliveries=%d row=%+v", deliveries, row)
	}

	// 恰好到冷却边界即可重发；新码替换旧码并重置尝试计数。
	atBoundary := t0.Add(time.Minute)
	allowed, err = st.IssueEmailCode(ctx, email, testCodeHash("B"), atBoundary, atBoundary.Add(10*time.Minute), time.Minute, 5, deliver)
	if err != nil || !allowed {
		t.Fatalf("boundary IssueEmailCode allowed=%v err=%v", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if deliveries != 2 || row.CodeHash == nil || *row.CodeHash != testCodeHash("B") || row.ExpiresAt == nil || !row.ExpiresAt.Equal(atBoundary.Add(10*time.Minute)) || row.FailedAttempts != 0 || row.SendCount != 2 || row.SentAt == nil || !row.SentAt.Equal(atBoundary) || row.InvalidatedAt != nil {
		t.Fatalf("boundary replacement row=%+v deliveries=%d", row, deliveries)
	}
}

func TestStoreEmailCodeHourlyQuotaAndWindowReset(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "quota")
	t0 := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	deliveries := 0
	deliver := func(context.Context) error {
		deliveries++
		return nil
	}

	for i := 0; i < 3; i++ {
		now := t0.Add(time.Duration(i) * time.Minute)
		allowed, err := st.IssueEmailCode(ctx, email, testCodeHash(fmt.Sprintf("hash-%d", i)), now, now.Add(10*time.Minute), time.Minute, 3, deliver)
		if err != nil || !allowed {
			t.Fatalf("send %d allowed=%v err=%v", i, allowed, err)
		}
	}
	row := readEmailCodeTestRow(t, st, email)
	if row.SendCount != 3 || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(t0) || deliveries != 3 {
		t.Fatalf("after three sends row=%+v deliveries=%d", row, deliveries)
	}

	// 第四次过冷却但在同一固定小时窗口中：静默拦截，不改当前码，也不加计数。
	now := t0.Add(3 * time.Minute)
	allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("blocked"), now, now.Add(10*time.Minute), time.Minute, 3, deliver)
	if err != nil || allowed {
		t.Fatalf("blocked send allowed=%v err=%v", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if deliveries != 3 || row.SendCount != 3 || row.CodeHash == nil || *row.CodeHash != testCodeHash(fmt.Sprintf("hash-%d", 2)) || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(t0) {
		t.Fatalf("blocked send changed row=%+v deliveries=%d", row, deliveries)
	}

	// 到固定小时边界后开启新窗口，额度重新从 1 计。
	nextWindow := t0.Add(time.Hour)
	allowed, err = st.IssueEmailCode(ctx, email, testCodeHash("after-window"), nextWindow, nextWindow.Add(10*time.Minute), time.Minute, 3, deliver)
	if err != nil || !allowed {
		t.Fatalf("new window allowed=%v err=%v", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if deliveries != 4 || row.SendCount != 1 || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(nextWindow) || row.SentAt == nil || !row.SentAt.Equal(nextWindow) || row.CodeHash == nil || *row.CodeHash != testCodeHash("after-window") {
		t.Fatalf("new window row=%+v deliveries=%d", row, deliveries)
	}
}

func TestStoreEmailCodeDeliveryFailureCountsButDoesNotStartCooldown(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "fail")
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	calls := 0
	deliverFail := func(context.Context) error {
		calls++
		return errors.New("resend unavailable")
	}

	allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("failed"), t0, t0.Add(10*time.Minute), time.Minute, 2, deliverFail)
	if allowed || !errors.Is(err, ErrEmailSendFailed) {
		t.Fatalf("failed send allowed=%v err=%v, want false+ErrEmailSendFailed", allowed, err)
	}
	row := readEmailCodeTestRow(t, st, email)
	if calls != 1 || row.SendCount != 1 || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(t0) || row.SentAt != nil || row.InvalidatedAt == nil {
		t.Fatalf("after delivery failure row=%+v calls=%d", row, calls)
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("failed"), t0.Add(time.Second), 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("failed-send code error = %v, want ErrEmailCodeInvalid", err)
	}
	if countEmailCodeTestAccounts(t, st, email) != 0 {
		t.Fatal("failed-send code created an account")
	}

	// 失败不计成功冷却，所以 1 秒后可以重试；这次成功，计数达到 2，窗口仍从首次尝试起算。
	deliverSuccess := func(context.Context) error {
		calls++
		return nil
	}
	now := t0.Add(time.Second)
	allowed, err = st.IssueEmailCode(ctx, email, testCodeHash("ok"), now, now.Add(10*time.Minute), time.Minute, 2, deliverSuccess)
	if err != nil || !allowed {
		t.Fatalf("retry after failure allowed=%v err=%v", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if calls != 2 || row.SendCount != 2 || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(t0) || row.SentAt == nil || !row.SentAt.Equal(now) || row.InvalidatedAt != nil {
		t.Fatalf("after retry success row=%+v calls=%d", row, calls)
	}
	// 冷却结束后额度已用尽。
	allowed, err = st.IssueEmailCode(ctx, email, testCodeHash("third"), now.Add(time.Minute), now.Add(11*time.Minute), time.Minute, 2, deliverSuccess)
	if err != nil || allowed {
		t.Fatalf("quota after failure allowed=%v err=%v, want false,nil", allowed, err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (third is blocked)", calls)
	}
}

func TestStoreEmailCodeRegistrationFailuresAndSuccess(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "register")
	t0 := time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
	deliveries := 0
	deliver := func(context.Context) error {
		deliveries++
		return nil
	}
	if allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("correct"), t0, t0.Add(10*time.Minute), time.Minute, 5, deliver); err != nil || !allowed {
		t.Fatalf("issue: allowed=%v err=%v", allowed, err)
	}

	now := t0.Add(30 * time.Second)
	for i := 0; i < 5; i++ {
		if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash(fmt.Sprintf("wrong-hash-%d", i)), now, 5); !errors.Is(err, ErrEmailCodeInvalid) {
			t.Fatalf("wrong attempt %d error = %v", i, err)
		}
	}
	row := readEmailCodeTestRow(t, st, email)
	if row.FailedAttempts != 5 || row.InvalidatedAt == nil {
		t.Fatalf("after max wrong attempts row=%+v", row)
	}
	if countEmailCodeTestAccounts(t, st, email) != 0 {
		t.Fatal("wrong code created an account")
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("correct"), now, 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("correct code after exhaust error = %v, want ErrEmailCodeInvalid", err)
	}

	// 冷却到点后重发：允许并重置错误次数、生成新码。
	newNow := t0.Add(time.Minute)
	if allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("correct-2"), newNow, newNow.Add(10*time.Minute), time.Minute, 5, deliver); err != nil || !allowed {
		t.Fatalf("reissue: allowed=%v err=%v", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if row.FailedAttempts != 0 || row.InvalidatedAt != nil || row.CodeHash == nil || *row.CodeHash != testCodeHash("correct-2") {
		t.Fatalf("after reissue row=%+v", row)
	}

	createdAt := newNow.Add(30 * time.Second)
	account, err := createEmailCodeAccount(ctx, st, email, testCodeHash("correct-2"), createdAt, 5)
	if err != nil {
		t.Fatalf("CreateAccountWithEmailCode: %v", err)
	}
	if account.Email != email || account.Status != "active" || account.UserUID != fmt.Sprintf("u_%06d", account.ID) {
		t.Fatalf("created account = %+v", account)
	}
	var verifiedAt *time.Time
	if err := st.pool.QueryRow(ctx, `SELECT email_verified_at FROM accounts WHERE id = $1`, account.ID).Scan(&verifiedAt); err != nil {
		t.Fatal(err)
	}
	if verifiedAt == nil || !verifiedAt.Equal(createdAt) {
		t.Fatalf("email_verified_at = %v, want %v", verifiedAt, createdAt)
	}
	if n := countActiveSessions(t, st, account.ID); n != 1 {
		t.Fatalf("active sessions = %d, want 1", n)
	}
	row = readEmailCodeTestRow(t, st, email)
	if row.InvalidatedAt == nil {
		t.Fatalf("success did not consume code: %+v", row)
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("correct-2"), createdAt.Add(time.Second), 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("reused code error = %v, want ErrEmailCodeInvalid", err)
	}
	if n := countEmailCodeTestAccounts(t, st, email); n != 1 {
		t.Fatalf("accounts after reuse = %d, want 1", n)
	}
	if n := countActiveSessions(t, st, account.ID); n != 1 {
		t.Fatalf("sessions after reuse = %d, want 1", n)
	}
}

func TestStoreEmailCodeExpiryBoundaryAndMissingRow(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "expiry")
	t0 := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	deliver := func(context.Context) error { return nil }
	if allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("expiry"), t0, t0.Add(10*time.Minute), time.Minute, 5, deliver); err != nil || !allowed {
		t.Fatalf("issue: allowed=%v err=%v", allowed, err)
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("expiry"), t0.Add(10*time.Minute), 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("code at exact expiry error = %v, want ErrEmailCodeInvalid", err)
	}
	if countEmailCodeTestAccounts(t, st, email) != 0 {
		t.Fatal("expired code created an account")
	}
	account, err := createEmailCodeAccount(ctx, st, email, testCodeHash("expiry"), t0.Add(10*time.Minute-time.Second), 5)
	if err != nil {
		t.Fatalf("code before expiry: %v", err)
	}
	var verifiedAt *time.Time
	if err := st.pool.QueryRow(ctx, `SELECT email_verified_at FROM accounts WHERE id = $1`, account.ID).Scan(&verifiedAt); err != nil {
		t.Fatal(err)
	}
	if verifiedAt == nil || !verifiedAt.Equal(t0.Add(10*time.Minute-time.Second)) {
		t.Fatalf("email_verified_at = %v", verifiedAt)
	}

	missing := newEmailCodeTestEmail(t, st, "missing")
	if _, err := createEmailCodeAccount(ctx, st, missing, testCodeHash("any"), t0, 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("missing challenge error = %v, want ErrEmailCodeInvalid", err)
	}
	if countEmailCodeTestAccounts(t, st, missing) != 0 {
		t.Fatal("missing challenge created an account")
	}
}

func TestStoreEmailCodeCorrectCodeOnExistingEmailConsumesIt(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	existing, _, _ := newTestAccount(t, st, "ec_existing")
	email := existing.Email
	t.Cleanup(func() {
		_, _ = st.pool.Exec(context.Background(), `DELETE FROM auth_email_codes WHERE email = $1`, email)
	})
	t0 := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	deliver := func(context.Context) error { return nil }
	if allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("existing"), t0, t0.Add(10*time.Minute), time.Minute, 5, deliver); err != nil || !allowed {
		t.Fatalf("issue for existing email: allowed=%v err=%v", allowed, err)
	}
	before := readEmailCodeTestRow(t, st, email)
	if before.InvalidatedAt != nil {
		t.Fatal("fresh code is already invalid")
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("existing"), t0.Add(30*time.Second), 5); !errors.Is(err, ErrEmailExists) {
		t.Fatalf("existing email error = %v, want ErrEmailExists", err)
	}
	row := readEmailCodeTestRow(t, st, email)
	if row.InvalidatedAt == nil {
		t.Fatalf("correct code was not consumed on existing email: %+v", row)
	}
	if n := countEmailCodeTestAccounts(t, st, email); n != 1 {
		t.Fatalf("accounts = %d, want 1", n)
	}
	var verifiedAt *time.Time
	if err := st.pool.QueryRow(ctx, `SELECT email_verified_at FROM accounts WHERE id = $1`, existing.ID).Scan(&verifiedAt); err != nil {
		t.Fatal(err)
	}
	if verifiedAt != nil {
		t.Fatalf("existing account's email_verified_at was backfilled: %v", verifiedAt)
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("existing"), t0.Add(31*time.Second), 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("reused code after email-exists error = %v, want ErrEmailCodeInvalid", err)
	}
}

func TestStoreEmailCodeConcurrentSameCodeCreatesOneAccount(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "race")
	t0 := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	deliver := func(context.Context) error { return nil }
	if allowed, err := st.IssueEmailCode(ctx, email, testCodeHash("race"), t0, t0.Add(10*time.Minute), time.Minute, 5, deliver); err != nil || !allowed {
		t.Fatalf("issue: allowed=%v err=%v", allowed, err)
	}
	const workers = 4
	start := make(chan struct{})
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			_, err := createEmailCodeAccount(gctx, st, email, testCodeHash("race"), t0.Add(30*time.Second), 5)
			results <- err
		}()
	}
	close(start)
	okCount, invalidCount := 0, 0
	for i := 0; i < workers; i++ {
		switch err := <-results; {
		case err == nil:
			okCount++
		case errors.Is(err, ErrEmailCodeInvalid):
			invalidCount++
		default:
			t.Fatalf("unexpected concurrent registration error: %v", err)
		}
	}
	if okCount != 1 || invalidCount != workers-1 {
		t.Fatalf("concurrent same-code results ok=%d invalid=%d, want 1/%d", okCount, invalidCount, workers-1)
	}
	if n := countEmailCodeTestAccounts(t, st, email); n != 1 {
		t.Fatalf("accounts after race = %d, want 1", n)
	}
	var userID int64
	if err := st.pool.QueryRow(ctx, `SELECT id FROM accounts WHERE email = $1`, email).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if n := countActiveSessions(t, st, userID); n != 1 {
		t.Fatalf("active sessions after race = %d, want 1", n)
	}
}

func TestStoreEmailCodeConcurrentIssuesRespectHourlyQuota(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "sendrace")
	t0 := time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC)
	const workers = 5
	const limit = 2
	var deliveries atomic.Int32
	// cooldown 设为 0 隔离出小时额度，验证行锁串行化不会超发。
	deliver := func(context.Context) error {
		deliveries.Add(1)
		time.Sleep(20 * time.Millisecond)
		return nil
	}
	start := make(chan struct{})
	type result struct {
		allowed bool
		err     error
	}
	results := make(chan result, workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			<-start
			gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			allowed, err := st.IssueEmailCode(gctx, email, testCodeHash(fmt.Sprintf("race-hash-%d", i)), t0, t0.Add(10*time.Minute), 0, limit, deliver)
			results <- result{allowed: allowed, err: err}
		}(i)
	}
	close(start)
	allowedCount := 0
	for i := 0; i < workers; i++ {
		r := <-results
		if r.err != nil {
			t.Fatalf("concurrent IssueEmailCode: %v", r.err)
		}
		if r.allowed {
			allowedCount++
		}
	}
	if allowedCount != limit || deliveries.Load() != limit {
		t.Fatalf("allowed=%d deliveries=%d, want %d", allowedCount, deliveries.Load(), limit)
	}
	row := readEmailCodeTestRow(t, st, email)
	if row.SendCount != limit || row.SentAt == nil || !row.SentAt.Equal(t0) {
		t.Fatalf("row after concurrent issues = %+v", row)
	}
}

func TestStoreEmailCodeSurvivesCallerCancellationAfterDeliveryStarts(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	email := newEmailCodeTestEmail(t, st, "cancel")
	t0 := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)

	// provider 已经受理发送后，调用方断开连接：成功发信与计数仍必须落盘。
	sendCtx, cancel := context.WithCancel(context.Background())
	allowed, err := st.IssueEmailCode(sendCtx, email, testCodeHash("cancel-ok"), t0, t0.Add(10*time.Minute), time.Minute, 3, func(dctx context.Context) error {
		if dctx.Err() != nil {
			t.Errorf("deliver context canceled before provider returned: %v", dctx.Err())
		}
		cancel()
		return nil
	})
	if err != nil || !allowed {
		t.Fatalf("canceled-after-delivery send allowed=%v err=%v", allowed, err)
	}
	row := readEmailCodeTestRow(t, st, email)
	if row.SendCount != 1 || row.SentAt == nil || !row.SentAt.Equal(t0) || row.InvalidatedAt != nil {
		t.Fatalf("canceled-after-delivery row=%+v", row)
	}

	// 冷却到点；provider 失败同时调用方也断开：失败尝试、作废状态仍要计数。
	now := t0.Add(time.Minute)
	failCtx, cancelFail := context.WithCancel(context.Background())
	allowed, err = st.IssueEmailCode(failCtx, email, testCodeHash("cancel-fail"), now, now.Add(10*time.Minute), time.Minute, 3, func(dctx context.Context) error {
		if dctx.Err() != nil {
			t.Errorf("failed delivery context canceled before provider returned: %v", dctx.Err())
		}
		cancelFail()
		return errors.New("resend unavailable")
	})
	if allowed || !errors.Is(err, ErrEmailSendFailed) {
		t.Fatalf("canceled-after-failure send allowed=%v err=%v, want false+ErrEmailSendFailed", allowed, err)
	}
	row = readEmailCodeTestRow(t, st, email)
	if row.SendCount != 2 || row.WindowStartedAt == nil || !row.WindowStartedAt.Equal(t0) || row.SentAt == nil || !row.SentAt.Equal(t0) || row.InvalidatedAt == nil || !row.InvalidatedAt.Equal(now) {
		t.Fatalf("canceled-after-failure row=%+v", row)
	}
	if _, err := createEmailCodeAccount(ctx, st, email, testCodeHash("cancel-fail"), now.Add(time.Second), 5); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("failed-canceled code error=%v, want ErrEmailCodeInvalid", err)
	}
}
