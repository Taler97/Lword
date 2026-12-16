// Package repo owns every SQL statement used by srs-service.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DBTX interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type Repo struct{ Pool *pgxpool.Pool }

func Open(ctx context.Context, dsn string) (*Repo, error) {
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
	return &Repo{Pool: pool}, nil
}

func (r *Repo) Close()                                    { r.Pool.Close() }
func (r *Repo) Ping(ctx context.Context) error            { return r.Pool.Ping(ctx) }
func (r *Repo) Begin(ctx context.Context) (pgx.Tx, error) { return r.Pool.Begin(ctx) }

type Book struct {
	ID                            int64
	BookUID, Name, Category, Kind string
	Difficulty                    int
	WordUIDs                      []string
	TotalCount                    int
	LearnedCount                  int
	CreatedAt, UpdatedAt          time.Time
}

const bookCols = `b.id, b.book_uid, b.name, COALESCE(b.category,''), b.kind, COALESCE(b.difficulty,0), b.word_uids, COALESCE(cardinality(b.word_uids),0), b.created_at, b.updated_at, COALESCE((SELECT count(*) FROM user_words uw WHERE uw.user_id=$1 AND uw.fsrs_state IS NOT NULL AND uw.skipped_at IS NULL AND uw.word_uid=ANY(b.word_uids)),0)`

func scanBook(row pgx.Row) (Book, error) {
	var b Book
	var learned int64
	err := row.Scan(&b.ID, &b.BookUID, &b.Name, &b.Category, &b.Kind, &b.Difficulty, &b.WordUIDs, &b.TotalCount, &b.CreatedAt, &b.UpdatedAt, &learned)
	b.LearnedCount = int(learned)
	return b, err
}

func (r *Repo) ListBooks(ctx context.Context, userID int64, category string) ([]Book, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+bookCols+` FROM books b WHERE ($2 = '' OR b.category = $2) ORDER BY b.id`, userID, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Book
	for rows.Next() {
		b, err := scanBook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *Repo) GetBook(ctx context.Context, userID int64, bookUID string) (Book, bool, error) {
	b, err := scanBook(r.Pool.QueryRow(ctx, `SELECT `+bookCols+` FROM books b WHERE b.book_uid=$2`, userID, bookUID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Book{}, false, nil
	}
	if err != nil {
		return Book{}, false, err
	}
	return b, true, nil
}

func (r *Repo) LearnedIn(ctx context.Context, q DBTX, userID int64, wordUIDs []string) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL AND word_uid=ANY($2)`, userID, wordUIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *Repo) ExistingWordUIDs(ctx context.Context, q DBTX, userID int64, wordUIDs []string) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM user_words WHERE user_id=$1 AND word_uid=ANY($2)`, userID, wordUIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *Repo) CountBookLearned(ctx context.Context, q DBTX, userID int64, wordUIDs []string) (int, error) {
	var n int64
	err := q.QueryRow(ctx, `SELECT count(*) FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL AND word_uid=ANY($2)`, userID, wordUIDs).Scan(&n)
	return int(n), err
}

type UserWord struct {
	UserID                   int64
	WordUID                  string
	FSRSState                *string
	Stability                *float64
	Difficulty               *float64
	NextReviewAt             *time.Time
	LastReviewAt             *time.Time
	ReviewCount              int
	LapseCount               int
	LastRating               *string
	ConsecutiveCorrectNoHint int
	TotalHints               int
	Mastery                  *string
	InitialSelfEval          *string
	BookUID                  *string
	SkippedAt                *time.Time
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

const userWordCols = `user_id, word_uid, fsrs_state, stability, difficulty, next_review_at, last_review_at, review_count, lapse_count, last_rating, consecutive_correct_no_hint, total_hints, mastery, initial_self_eval, book_uid, skipped_at, created_at, updated_at`

func nullString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}
func nullFloat(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}
func nullTime(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func scanUserWord(scan func(...any) error) (UserWord, error) {
	var w UserWord
	var state, rating, mastery, initial, bookUID sql.NullString
	var stability, difficulty sql.NullFloat64
	var next, last, skipped sql.NullTime
	err := scan(&w.UserID, &w.WordUID, &state, &stability, &difficulty, &next, &last, &w.ReviewCount, &w.LapseCount, &rating, &w.ConsecutiveCorrectNoHint, &w.TotalHints, &mastery, &initial, &bookUID, &skipped, &w.CreatedAt, &w.UpdatedAt)
	w.FSRSState, w.Stability, w.Difficulty, w.NextReviewAt, w.LastReviewAt, w.LastRating = nullString(state), nullFloat(stability), nullFloat(difficulty), nullTime(next), nullTime(last), nullString(rating)
	w.Mastery, w.InitialSelfEval, w.BookUID, w.SkippedAt = nullString(mastery), nullString(initial), nullString(bookUID), nullTime(skipped)
	return w, err
}

func (r *Repo) GetUserWord(ctx context.Context, q DBTX, userID int64, wordUID string) (UserWord, bool, error) {
	w, err := scanUserWord(q.QueryRow(ctx, `SELECT `+userWordCols+` FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, wordUID).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserWord{}, false, nil
	}
	if err != nil {
		return UserWord{}, false, err
	}
	return w, true, nil
}

func (r *Repo) LockUserWord(ctx context.Context, tx pgx.Tx, userID int64, wordUID string) (UserWord, bool, error) {
	w, err := scanUserWord(tx.QueryRow(ctx, `SELECT `+userWordCols+` FROM user_words WHERE user_id=$1 AND word_uid=$2 FOR UPDATE`, userID, wordUID).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserWord{}, false, nil
	}
	if err != nil {
		return UserWord{}, false, err
	}
	return w, true, nil
}

func (r *Repo) DueStates(ctx context.Context, q DBTX, userID int64, now time.Time) ([]UserWord, error) {
	rows, err := q.Query(ctx, `SELECT `+userWordCols+` FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL AND next_review_at <= $2 ORDER BY next_review_at ASC, word_uid ASC`, userID, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserWord
	for rows.Next() {
		w, err := scanUserWord(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *Repo) CountDue(ctx context.Context, q DBTX, userID int64, now time.Time) (int, error) {
	var n int64
	err := q.QueryRow(ctx, `SELECT count(*) FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL AND next_review_at <= $2`, userID, now.UTC()).Scan(&n)
	return int(n), err
}

func (r *Repo) ReviewDates(ctx context.Context, userID int64) ([]time.Time, error) {
	rows, err := r.Pool.Query(ctx, `SELECT reviewed_at FROM review_records WHERE user_id=$1 ORDER BY reviewed_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var t time.Time
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type Draw struct {
	ID, UserID int64
	DrawDate   time.Time
	BookUID    string
	WordUIDs   []string
	Cursor     int
}

const drawCols = `id, user_id, draw_date, book_uid, word_uids, cursor`

func scanDraw(row pgx.Row) (Draw, error) {
	var d Draw
	err := row.Scan(&d.ID, &d.UserID, &d.DrawDate, &d.BookUID, &d.WordUIDs, &d.Cursor)
	return d, err
}

func (r *Repo) GetDraw(ctx context.Context, q DBTX, userID int64, date, bookUID string) (Draw, bool, error) {
	d, err := scanDraw(q.QueryRow(ctx, `SELECT `+drawCols+` FROM daily_draws WHERE user_id=$1 AND draw_date=$2::date AND book_uid=$3`, userID, date, bookUID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Draw{}, false, nil
	}
	if err != nil {
		return Draw{}, false, err
	}
	return d, true, nil
}

func (r *Repo) InsertDrawIfAbsent(ctx context.Context, q DBTX, userID int64, date, bookUID string, wordUIDs []string) (bool, error) {
	if wordUIDs == nil {
		wordUIDs = []string{}
	}
	tag, err := q.Exec(ctx, `INSERT INTO daily_draws(user_id, draw_date, book_uid, word_uids) VALUES($1,$2::date,$3,$4) ON CONFLICT(user_id, draw_date, book_uid) DO NOTHING`, userID, date, bookUID, wordUIDs)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (r *Repo) LockDraw(ctx context.Context, tx pgx.Tx, userID int64, date, bookUID string) (Draw, bool, error) {
	d, err := scanDraw(tx.QueryRow(ctx, `SELECT `+drawCols+` FROM daily_draws WHERE user_id=$1 AND draw_date=$2::date AND book_uid=$3 FOR UPDATE`, userID, date, bookUID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Draw{}, false, nil
	}
	if err != nil {
		return Draw{}, false, err
	}
	return d, true, nil
}

func (r *Repo) AdvanceCursor(ctx context.Context, tx pgx.Tx, drawID int64, oldCursor int) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE daily_draws SET cursor=cursor+1 WHERE id=$1 AND cursor=$2`, drawID, oldCursor)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

type WordUpdate struct {
	FSRSState                            string
	Stability, Difficulty                *float64
	NextReviewAt, LastReviewAt           time.Time
	ReviewCount, LapseCount              int
	LastRating                           string
	ConsecutiveCorrectNoHint, TotalHints int
	Mastery                              string
}

func (r *Repo) InsertLearnedWord(ctx context.Context, q DBTX, userID int64, wordUID, initialState string, stability, difficulty *float64, nextReview, lastReview time.Time, lastRating string, consecutive int, mastery, selfEval, bookUID string) error {
	_, err := q.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,initial_self_eval,book_uid) VALUES($1,$2,$3,$4,$5,$6,$7,1,0,$8,$9,0,$10,$11,$12)`, userID, wordUID, initialState, stability, difficulty, nextReview.UTC(), lastReview.UTC(), lastRating, consecutive, mastery, selfEval, bookUID)
	return err
}

func (r *Repo) UpdateWord(ctx context.Context, q DBTX, userID int64, wordUID string, u WordUpdate) error {
	_, err := q.Exec(ctx, `UPDATE user_words SET fsrs_state=$3, stability=$4, difficulty=$5, next_review_at=$6, last_review_at=$7, review_count=$8, lapse_count=$9, last_rating=$10, consecutive_correct_no_hint=$11, total_hints=$12, mastery=$13 WHERE user_id=$1 AND word_uid=$2`, userID, wordUID, u.FSRSState, u.Stability, u.Difficulty, u.NextReviewAt.UTC(), u.LastReviewAt.UTC(), u.ReviewCount, u.LapseCount, u.LastRating, u.ConsecutiveCorrectNoHint, u.TotalHints, u.Mastery)
	return err
}

func (r *Repo) InsertSkippedWord(ctx context.Context, q DBTX, userID int64, wordUID, bookUID string, skippedAt time.Time) error {
	_, err := q.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,book_uid,skipped_at) VALUES($1,$2,$3,$4)`, userID, wordUID, bookUID, skippedAt.UTC())
	return err
}

type ReviewInsert struct {
	UserID                            int64
	WordUID, Rating, HintLevel        string
	StateBefore                       *string
	StabilityBefore, DifficultyBefore *float64
	IntervalBefore, ElapsedDays       *int
	StateAfter                        string
	StabilityAfter, DifficultyAfter   *float64
	ScheduledDays                     *int
	ModelKind                         string
	FSRSVersion                       *int16
	ReviewedAt                        time.Time
}

func (r *Repo) InsertReview(ctx context.Context, q DBTX, v ReviewInsert) error {
	_, err := q.Exec(ctx, `INSERT INTO review_records(user_id,word_uid,rating,hint_level,state_before,stability_before,difficulty_before,interval_before,elapsed_days,state_after,stability_after,difficulty_after,scheduled_days,model_kind,fsrs_version,reviewed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, v.UserID, v.WordUID, v.Rating, v.HintLevel, v.StateBefore, v.StabilityBefore, v.DifficultyBefore, v.IntervalBefore, v.ElapsedDays, v.StateAfter, v.StabilityAfter, v.DifficultyAfter, v.ScheduledDays, v.ModelKind, v.FSRSVersion, v.ReviewedAt.UTC())
	return err
}

type ReviewRecord struct {
	ID, UserID                        int64
	WordUID, Rating, HintLevel        string
	StateBefore                       *string
	StabilityBefore, DifficultyBefore *float64
	IntervalBefore, ElapsedDays       *int
	StateAfter                        string
	StabilityAfter, DifficultyAfter   *float64
	ScheduledDays                     *int
	ModelKind                         string
	FSRSVersion                       *int16
	ReviewedAt                        time.Time
}

const reviewCols = `id,user_id,word_uid,rating,hint_level,state_before,stability_before,difficulty_before,interval_before,elapsed_days,state_after,stability_after,difficulty_after,scheduled_days,model_kind,fsrs_version,reviewed_at`

func scanReview(scan func(...any) error) (ReviewRecord, error) {
	var r ReviewRecord
	var sb, sa, db, da sql.NullFloat64
	var sbefore, safter sql.NullString
	var ib, ed, sd sql.NullInt64
	var fv sql.NullInt64
	err := scan(&r.ID, &r.UserID, &r.WordUID, &r.Rating, &r.HintLevel, &sbefore, &sb, &db, &ib, &ed, &safter, &sa, &da, &sd, &r.ModelKind, &fv, &r.ReviewedAt)
	r.StateBefore = nullString(sbefore)
	r.StabilityBefore = nullFloat(sb)
	r.DifficultyBefore = nullFloat(db)
	r.IntervalBefore = nullInt(ib)
	r.ElapsedDays = nullInt(ed)
	r.StateAfter = safter.String
	r.StabilityAfter = nullFloat(sa)
	r.DifficultyAfter = nullFloat(da)
	r.ScheduledDays = nullInt(sd)
	r.FSRSVersion = nullInt16(fv)
	return r, err
}
