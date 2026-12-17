// Package repo owns every SQL statement used by user-service. It only touches
// public.user_settings; users and other databases are never read.
package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 10
	cfg.MinConns = 2
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

type Settings struct {
	DailyRememberLimit int
	CurrentBookUID     *string
	AutoPopupDiscern   bool
	HintEnabled        bool
	FSRSModelKind      string
	UpdatedAt          time.Time
}

// Patch carries only fields present in a PUT request. CurrentBookUIDSet
// distinguishes an absent key from an explicit null, which clears the book.
type Patch struct {
	DailyRememberLimit *int
	CurrentBookUIDSet  bool
	CurrentBookUID     *string
	AutoPopupDiscern   *bool
	HintEnabled        *bool
	FSRSModelKind      *string
}

const settingsCols = `daily_remember_limit, current_book_uid, auto_popup_discern, hint_enabled, fsrs_model_kind, updated_at`

func scanSettings(row pgx.Row) (Settings, error) {
	var out Settings
	err := row.Scan(&out.DailyRememberLimit, &out.CurrentBookUID, &out.AutoPopupDiscern, &out.HintEnabled, &out.FSRSModelKind, &out.UpdatedAt)
	return out, err
}

// Get lazily creates the settings row with DB defaults, then reads it. INSERT
// ... ON CONFLICT is the only concurrency arbitration and never overwrites an
// existing row.
func (s *Store) Get(ctx context.Context, userID int64) (Settings, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Settings{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO user_settings (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING`, userID); err != nil {
		return Settings{}, err
	}
	out, err := scanSettings(tx.QueryRow(ctx, `SELECT `+settingsCols+` FROM user_settings WHERE user_id = $1`, userID))
	if err != nil {
		return Settings{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Settings{}, err
	}
	return out, nil
}

// Update lazily creates the row, applies only supplied columns in one
// transaction, and returns the complete row. The existing updated_at trigger
// owns the timestamp; no column is string-concatenated into SQL except the
// fixed whitelist below.
func (s *Store) Update(ctx context.Context, userID int64, p Patch) (Settings, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Settings{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO user_settings (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING`, userID); err != nil {
		return Settings{}, err
	}
	sets := make([]string, 0, 5)
	args := []any{userID}
	add := func(col string, val any) {
		args = append(args, val)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if p.DailyRememberLimit != nil {
		add("daily_remember_limit", *p.DailyRememberLimit)
	}
	if p.CurrentBookUIDSet {
		add("current_book_uid", p.CurrentBookUID)
	}
	if p.AutoPopupDiscern != nil {
		add("auto_popup_discern", *p.AutoPopupDiscern)
	}
	if p.HintEnabled != nil {
		add("hint_enabled", *p.HintEnabled)
	}
	if p.FSRSModelKind != nil {
		add("fsrs_model_kind", *p.FSRSModelKind)
	}
	var out Settings
	if len(sets) == 0 {
		out, err = scanSettings(tx.QueryRow(ctx, `SELECT `+settingsCols+` FROM user_settings WHERE user_id = $1`, userID))
	} else {
		q := `UPDATE user_settings SET ` + strings.Join(sets, ", ") + ` WHERE user_id = $1 RETURNING ` + settingsCols
		out, err = scanSettings(tx.QueryRow(ctx, q, args...))
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Settings{}, errors.New("settings row missing after locked update")
		}
		return Settings{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Settings{}, err
	}
	return out, nil
}
