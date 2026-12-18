// Package store 负责 svc_auth 的全部 SQL 与事务边界。
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound        = errors.New("store: not found")
	ErrEmailExists     = errors.New("store: email exists")
	ErrRefreshInvalid  = errors.New("store: refresh invalid")
	ErrRefreshReuse    = errors.New("store: refresh reuse")
	ErrAccountDisabled = errors.New("store: account disabled")
	ErrClientExists    = errors.New("store: client exists")
)

type Account struct {
	ID             int64
	UserUID        string
	Email          string
	PasswordHash   string
	Nickname       *string
	Status         string
	FailedAttempts int
	LockedUntil    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Client struct {
	ClientID   string
	SecretHash string
	Scopes     []string
	Enabled    bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
	LastUsedAt *time.Time
}

type RotateResult struct {
	Account  Account
	FamilyID string
}

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string, maxConns int32) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("database url 为空")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func mapPgErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "uk_accounts_email":
			return ErrEmailExists
		case "uk_accounts_user_uid":
			return fmt.Errorf("user_uid 冲突: %w", err)
		case "service_clients_pkey":
			return ErrClientExists
		}
	}
	return err
}

const accountCols = `id, user_uid, email, password_hash, nickname, status, failed_attempts, locked_until, created_at, updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(row rowScanner) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.UserUID, &a.Email, &a.PasswordHash, &a.Nickname, &a.Status, &a.FailedAttempts, &a.LockedUntil, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

func (s *Store) CreateAccountWithSession(ctx context.Context, email, passwordHash string, nickname *string, sessionID, familyID, refreshHash string, expiresAt time.Time) (Account, error) {
	expiresAt = expiresAt.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// user_uid 列是 varchar(32)：临时哨兵保持 1+30 字符，避免超长。
	randPart, err := id.Hex(15)
	if err != nil {
		return Account{}, err
	}
	var accountID int64
	err = tx.QueryRow(ctx,
		`INSERT INTO accounts (user_uid, email, password_hash, nickname) VALUES ($1, $2, $3, $4) RETURNING id`,
		"t"+randPart, email, passwordHash, nickname,
	).Scan(&accountID)
	if err != nil {
		return Account{}, mapPgErr(err)
	}
	userUID := fmt.Sprintf("u_%06d", accountID)
	if _, err := tx.Exec(ctx, `UPDATE accounts SET user_uid = $2 WHERE id = $1`, accountID, userUID); err != nil {
		return Account{}, mapPgErr(err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO auth_sessions (session_id, user_id, family_id, refresh_token_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		sessionID, accountID, familyID, refreshHash, expiresAt,
	); err != nil {
		return Account{}, mapPgErr(err)
	}
	account, err := scanAccount(tx.QueryRow(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = $1`, accountID))
	if err != nil {
		return Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return account, nil
}

func (s *Store) GetAccountByEmail(ctx context.Context, email string) (Account, error) {
	a, err := scanAccount(s.pool.QueryRow(ctx, `SELECT `+accountCols+` FROM accounts WHERE email = $1`, email))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

func (s *Store) GetAccountByID(ctx context.Context, userID int64) (Account, error) {
	a, err := scanAccount(s.pool.QueryRow(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = $1`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

func (s *Store) CreateSessionAndClearFailures(ctx context.Context, userID int64, sessionID, familyID, refreshHash string, expiresAt time.Time) error {
	expiresAt = expiresAt.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE accounts SET failed_attempts = 0, locked_until = NULL WHERE id = $1`, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO auth_sessions (session_id, user_id, family_id, refresh_token_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		sessionID, userID, familyID, refreshHash, expiresAt,
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RecordLoginFailure(ctx context.Context, userID int64, maxFailures int, lockDuration time.Duration, now time.Time) error {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var attempts int
	var locked *time.Time
	if err := tx.QueryRow(ctx, `SELECT failed_attempts, locked_until FROM accounts WHERE id = $1 FOR UPDATE`, userID).Scan(&attempts, &locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if locked != nil && !locked.After(now) {
		attempts = 0
		locked = nil
	}
	attempts++
	if attempts >= maxFailures {
		until := now.Add(lockDuration)
		locked = &until
	}
	if _, err := tx.Exec(ctx, `UPDATE accounts SET failed_attempts = $2, locked_until = $3 WHERE id = $1`, userID, attempts, locked); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RotateSession(ctx context.Context, oldHash, newSessionID, newRefreshHash string, expiresAt, now time.Time) (RotateResult, error) {
	expiresAt = expiresAt.UTC()
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RotateResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 固定锁顺序：先锁 accounts 行，再操作 session 行（与 CreateSessionAndClearFailures 一致）。
	// 先用旧 hash 非锁定地查出 user_id，才能先去锁账户行。
	var userID int64
	err = tx.QueryRow(ctx, `SELECT user_id FROM auth_sessions WHERE refresh_token_hash = $1`, oldHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateResult{}, ErrRefreshInvalid
	}
	if err != nil {
		return RotateResult{}, err
	}
	account, err := scanAccount(tx.QueryRow(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = $1 FOR UPDATE`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateResult{}, ErrRefreshInvalid
	}
	if err != nil {
		return RotateResult{}, err
	}

	var (
		sessionID string
		familyID  string
		oldExpiry time.Time
		revokedAt *time.Time
	)
	err = tx.QueryRow(ctx,
		`SELECT session_id, family_id, expires_at, revoked_at FROM auth_sessions WHERE refresh_token_hash = $1 FOR UPDATE`,
		oldHash,
	).Scan(&sessionID, &familyID, &oldExpiry, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateResult{}, ErrRefreshInvalid
	}
	if err != nil {
		return RotateResult{}, err
	}
	if revokedAt != nil {
		if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at = $2 WHERE family_id = $1 AND revoked_at IS NULL`, familyID, now); err != nil {
			return RotateResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return RotateResult{}, err
		}
		return RotateResult{}, ErrRefreshReuse
	}
	if !oldExpiry.After(now) {
		return RotateResult{}, ErrRefreshInvalid
	}
	if account.Status != "active" {
		if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at = $2 WHERE family_id = $1 AND revoked_at IS NULL`, familyID, now); err != nil {
			return RotateResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return RotateResult{}, err
		}
		return RotateResult{}, ErrAccountDisabled
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at = $2, last_used_at = $2 WHERE session_id = $1`, sessionID, now); err != nil {
		return RotateResult{}, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO auth_sessions (session_id, user_id, family_id, refresh_token_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		newSessionID, userID, familyID, newRefreshHash, expiresAt,
	); err != nil {
		return RotateResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return RotateResult{}, err
	}
	return RotateResult{Account: account, FamilyID: familyID}, nil
}

func (s *Store) RevokeFamilyByRefreshHash(ctx context.Context, hash string, now time.Time) error {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID int64
	var familyID string
	err = tx.QueryRow(ctx, `SELECT user_id, family_id FROM auth_sessions WHERE refresh_token_hash = $1`, hash).Scan(&userID, &familyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var lockedID int64
	err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, userID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at = $2 WHERE family_id = $1 AND revoked_at IS NULL`, familyID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RevokeAllSessions(ctx context.Context, userID int64, now time.Time) error {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID int64
	err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, userID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at = $2 WHERE user_id = $1 AND revoked_at IS NULL`, userID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ChangePassword(ctx context.Context, userID int64, newHash string, now time.Time) error {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID int64
	err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, userID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx,
		`UPDATE accounts SET password_hash = $2, password_changed_at = $3, failed_attempts = 0, locked_until = NULL WHERE id = $1`,
		userID, newHash, now,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at = $2 WHERE user_id = $1 AND revoked_at IS NULL`, userID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) UpdatePasswordHash(ctx context.Context, userID int64, newHash string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE accounts SET password_hash = $2 WHERE id = $1`, userID, newHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetClient(ctx context.Context, clientID string) (Client, error) {
	var c Client
	var scopesRaw []byte
	err := s.pool.QueryRow(ctx,
		`SELECT client_id, secret_hash, scopes, enabled, created_at, updated_at, last_used_at FROM service_clients WHERE client_id = $1`,
		clientID,
	).Scan(&c.ClientID, &c.SecretHash, &scopesRaw, &c.Enabled, &c.CreatedAt, &c.UpdatedAt, &c.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Client{}, ErrNotFound
	}
	if err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(scopesRaw, &c.Scopes); err != nil {
		return Client{}, fmt.Errorf("service_clients.scopes 非法: %w", err)
	}
	return c, nil
}

func (s *Store) TouchClientLastUsed(ctx context.Context, clientID string, now time.Time) error {
	now = now.UTC()
	_, err := s.pool.Exec(ctx, `UPDATE service_clients SET last_used_at = $2 WHERE client_id = $1`, clientID, now)
	return err
}

func (s *Store) SessionFamilyActive(ctx context.Context, userID int64, familyID string, now time.Time) (bool, error) {
	now = now.UTC()
	var ok bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM auth_sessions WHERE user_id = $1 AND family_id = $2 AND revoked_at IS NULL AND expires_at > $3)`,
		userID, familyID, now,
	).Scan(&ok)
	return ok, err
}

func (s *Store) CreateClient(ctx context.Context, clientID, secretHash string, scopes []string) error {
	raw, err := json.Marshal(scopes)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO service_clients (client_id, secret_hash, scopes) VALUES ($1, $2, $3)`,
		clientID, secretHash, string(raw),
	)
	return mapPgErr(err)
}

func (s *Store) RotateClientSecret(ctx context.Context, clientID, secretHash string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE service_clients SET secret_hash = $2 WHERE client_id = $1`, clientID, secretHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetClientEnabled(ctx context.Context, clientID string, enabled bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE service_clients SET enabled = $2 WHERE client_id = $1`, clientID, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListClients(ctx context.Context) ([]Client, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT client_id, secret_hash, scopes, enabled, created_at, updated_at, last_used_at FROM service_clients ORDER BY client_id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Client
	for rows.Next() {
		var c Client
		var raw []byte
		if err := rows.Scan(&c.ClientID, &c.SecretHash, &raw, &c.Enabled, &c.CreatedAt, &c.UpdatedAt, &c.LastUsedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &c.Scopes); err != nil {
			return nil, fmt.Errorf("service_clients.scopes 非法: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
