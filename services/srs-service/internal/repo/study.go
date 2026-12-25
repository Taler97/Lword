package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// StudyPlan is the fixed daily study snapshot created by POST /srs/study/enter.
type StudyPlan struct {
	ID           int64
	PlanUID      string
	UserID       int64
	LocalDate    string
	Timezone     string
	BookUID      string
	PlannedN     int
	RoundNo      int
	SupersededAt *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const studyPlanCols = `id, plan_uid::text, user_id, local_date::text, timezone, book_uid, planned_n, created_at, updated_at, round_no, superseded_at`

// studyUserLockKey is the shared per-user advisory lock key reserved for study
// word-data transitions. Book-switch resets take it before the plan row lock;
// other user-scoped study mutations must use this key and lock order too.
const studyUserLockKey int64 = 0x535253 << 40

// LockStudyUserData holds the shared per-user advisory lock until the
// transaction ends, preventing interleaved read-then-write study transitions.
func (r *Repo) LockStudyUserData(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, studyUserLockKey|userID)
	return err
}

func scanStudyPlan(scan func(...any) error) (StudyPlan, error) {
	var p StudyPlan
	var superseded sql.NullTime
	err := scan(&p.ID, &p.PlanUID, &p.UserID, &p.LocalDate, &p.Timezone, &p.BookUID, &p.PlannedN, &p.CreatedAt, &p.UpdatedAt, &p.RoundNo, &superseded)
	p.SupersededAt = nullTime(superseded)
	return p, err
}

// GetStudyPlan returns the current (not superseded) plan for a user's local
// date. Older rounds remain queryable by id for due settlement and history.
func (r *Repo) GetStudyPlan(ctx context.Context, q DBTX, userID int64, localDate string) (StudyPlan, bool, error) {
	p, err := scanStudyPlan(q.QueryRow(ctx, `SELECT `+studyPlanCols+` FROM study_plans WHERE user_id=$1 AND local_date=$2::date AND superseded_at IS NULL`, userID, localDate).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return p, true, nil
}

func (r *Repo) LockStudyPlan(ctx context.Context, tx pgx.Tx, userID int64, localDate string) (StudyPlan, bool, error) {
	p, err := scanStudyPlan(tx.QueryRow(ctx, `SELECT `+studyPlanCols+` FROM study_plans WHERE user_id=$1 AND local_date=$2::date AND superseded_at IS NULL FOR UPDATE`, userID, localDate).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return p, true, nil
}

// AcquireStudyUserLock serializes study-plan creation with notebook add/remove
// (and #111 checklist restore, which shares the user-lock namespace) for one
// user. It is transaction-scoped: commit or rollback releases it, and other
// users are unaffected. Every writer that participates in the notebook →
// new-plan ordering must take this lock inside its own transaction.
func (r *Repo) AcquireStudyUserLock(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock((0x535253::bigint << 40) | $1)`, userID)
	return err
}

func (r *Repo) LockStudyPlanByID(ctx context.Context, tx pgx.Tx, planID int64) (StudyPlan, bool, error) {
	p, err := scanStudyPlan(tx.QueryRow(ctx, `SELECT `+studyPlanCols+` FROM study_plans WHERE id=$1 FOR UPDATE`, planID).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return p, true, nil
}

// ListDueStudyPlans returns plans whose local date has ended and that still
// have normal pending attempts. userID <= 0 selects all users (sweeper).
func (r *Repo) ListDueStudyPlans(ctx context.Context, q DBTX, userID int64, now time.Time) ([]StudyPlan, error) {
	rows, err := q.Query(ctx, `SELECT `+studyPlanCols+` FROM study_plans p WHERE ($1::bigint = 0 OR p.user_id=$1) AND ((p.local_date + 1)::timestamp AT TIME ZONE p.timezone) <= $2::timestamptz AND EXISTS (SELECT 1 FROM study_attempts a WHERE a.plan_id=p.id AND a.choice IN ('unknown','known') AND a.review_record_id IS NULL) ORDER BY p.id`, userID, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StudyPlan{}
	for rows.Next() {
		p, err := scanStudyPlan(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repo) InsertStudyPlan(ctx context.Context, q DBTX, p StudyPlan) (StudyPlan, bool, error) {
	roundNo := p.RoundNo
	if roundNo == 0 {
		roundNo = 1
	}
	// A targetless conflict clause works for both the current unique keys and
	// the expand-phase schema, where the old (user_id, local_date) key still
	// exists. Every no-row result is resolved by the caller reading the winner.
	got, err := scanStudyPlan(q.QueryRow(ctx, `INSERT INTO study_plans(plan_uid,user_id,local_date,timezone,book_uid,planned_n,round_no) VALUES($1::uuid,$2,$3::date,$4,$5,$6,$7) ON CONFLICT DO NOTHING RETURNING `+studyPlanCols,
		p.PlanUID, p.UserID, p.LocalDate, p.Timezone, p.BookUID, p.PlannedN, roundNo).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return got, true, nil
}

// SupersedeStudyPlan archives a round-1 plan without touching its items, the
// attempts under it, or any FSRS state. Round 2 is terminal for the local day
// and therefore cannot be superseded into a hypothetical round 3.
func (r *Repo) SupersedeStudyPlan(ctx context.Context, tx pgx.Tx, planID int64, now time.Time) (StudyPlan, bool, error) {
	got, err := scanStudyPlan(tx.QueryRow(ctx, `UPDATE study_plans SET superseded_at=$2 WHERE id=$1 AND round_no=1 AND superseded_at IS NULL RETURNING `+studyPlanCols, planID, now.UTC()).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return got, true, nil
}

type StudyItem struct {
	ID        int64
	PlanID    int64
	WordUID   string
	State     string
	QueueRank int
	CreatedAt time.Time
	UpdatedAt time.Time
}

const studyItemCols = `id, plan_id, word_uid, state, queue_rank, created_at, updated_at`

func scanStudyItem(scan func(...any) error) (StudyItem, error) {
	var it StudyItem
	err := scan(&it.ID, &it.PlanID, &it.WordUID, &it.State, &it.QueueRank, &it.CreatedAt, &it.UpdatedAt)
	return it, err
}

func (r *Repo) InsertStudyItems(ctx context.Context, q DBTX, items []StudyItem) error {
	for _, it := range items {
		if _, err := q.Exec(ctx, `INSERT INTO study_plan_items(plan_id,word_uid,state,queue_rank) VALUES($1,$2,$3,$4)`, it.PlanID, it.WordUID, it.State, it.QueueRank); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repo) ListStudyItems(ctx context.Context, q DBTX, planID int64) ([]StudyItem, error) {
	rows, err := q.Query(ctx, `SELECT `+studyItemCols+` FROM study_plan_items WHERE plan_id=$1 ORDER BY queue_rank ASC`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StudyItem{}
	for rows.Next() {
		it, err := scanStudyItem(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *Repo) UpdateStudyItem(ctx context.Context, q DBTX, itemID int64, state string, queueRank int) error {
	_, err := q.Exec(ctx, `UPDATE study_plan_items SET state=$2, queue_rank=$3 WHERE id=$1`, itemID, state, queueRank)
	return err
}

// StudyReviewCandidates returns learned, non-skipped words whose next review is
// before the next local midnight cutoff, in due order. A word with any
// unsettled normal answer is excluded even when a timezone switch puts the
// pending plan in a different local day: it must never be answered twice.
func (r *Repo) StudyReviewCandidates(ctx context.Context, q DBTX, userID int64, cutoff time.Time, limit int) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL AND next_review_at < $2 AND NOT EXISTS (SELECT 1 FROM study_attempts a WHERE a.user_id=user_words.user_id AND a.word_uid=user_words.word_uid AND a.choice IN ('unknown','known') AND a.review_record_id IS NULL) ORDER BY next_review_at ASC, word_uid ASC LIMIT $3`, userID, cutoff.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// StudyUnavailableWordUIDs returns words that already have a learned or skipped
// row, plus every word with an unsettled normal answer. Pending first_recall
// has no user_words row, and a timezone switch can start another local day
// before the old plan is due; the pending word must stay out of that new plan.
func (r *Repo) StudyUnavailableWordUIDs(ctx context.Context, q DBTX, userID int64) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM user_words WHERE user_id=$1 AND (fsrs_state IS NOT NULL OR skipped_at IS NOT NULL) UNION SELECT word_uid FROM study_attempts WHERE user_id=$1 AND choice IN ('unknown','known') AND review_record_id IS NULL`, userID)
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

type StudyAttempt struct {
	ID             int64
	UserID         int64
	PlanID         int64
	WordUID        string
	Stage          string
	Rating         *string
	Choice         *string
	ElapsedMs      *int
	OperationID    string
	CreatedAt      time.Time
	ReviewRecordID *int64
}

type StudyAttemptInsert struct {
	UserID         int64
	PlanID         int64
	WordUID        string
	Stage          string
	Rating         *string
	Choice         *string
	ElapsedMs      *int
	OperationID    string
	ReviewRecordID *int64
	CreatedAt      time.Time
}

func (r *Repo) InsertStudyAttempt(ctx context.Context, q DBTX, a StudyAttemptInsert) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `INSERT INTO study_attempts(user_id,plan_id,word_uid,stage,rating,choice,elapsed_ms,operation_id,created_at,review_record_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8::uuid,$9,$10) RETURNING id`,
		a.UserID, a.PlanID, a.WordUID, a.Stage, a.Rating, a.Choice, a.ElapsedMs, a.OperationID, a.CreatedAt.UTC(), a.ReviewRecordID).Scan(&id)
	return id, err
}

const studyAttemptCols = `id, user_id, plan_id, word_uid, stage, rating, choice, elapsed_ms, operation_id::text, created_at, review_record_id`

func scanStudyAttempt(scan func(...any) error) (StudyAttempt, error) {
	var a StudyAttempt
	var rating, choice *string
	var elapsed *int
	err := scan(&a.ID, &a.UserID, &a.PlanID, &a.WordUID, &a.Stage, &rating, &choice, &elapsed, &a.OperationID, &a.CreatedAt, &a.ReviewRecordID)
	a.Rating = rating
	a.Choice = choice
	a.ElapsedMs = elapsed
	return a, err
}

func (r *Repo) GetStudyAttemptByOperation(ctx context.Context, q DBTX, userID int64, operationID string) (StudyAttempt, bool, error) {
	a, err := scanStudyAttempt(q.QueryRow(ctx, `SELECT `+studyAttemptCols+` FROM study_attempts WHERE user_id=$1 AND operation_id=$2::uuid`, userID, operationID).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyAttempt{}, false, nil
	}
	if err != nil {
		return StudyAttempt{}, false, err
	}
	return a, true, nil
}

// ListPendingStudyAttempts returns only normal scored answers still awaiting
// their one compute-batch settlement. quick_known and legacy rows are excluded.
func (r *Repo) ListPendingStudyAttempts(ctx context.Context, q DBTX, planID int64) ([]StudyAttempt, error) {
	rows, err := q.Query(ctx, `SELECT `+studyAttemptCols+` FROM study_attempts WHERE plan_id=$1 AND choice IN ('unknown','known') AND review_record_id IS NULL ORDER BY created_at ASC, id ASC`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StudyAttempt{}
	for rows.Next() {
		a, err := scanStudyAttempt(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *Repo) SetStudyAttemptReviewRecord(ctx context.Context, q DBTX, attemptID, recordID int64) error {
	tag, err := q.Exec(ctx, `UPDATE study_attempts SET review_record_id=$2 WHERE id=$1 AND review_record_id IS NULL`, attemptID, recordID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("study attempt review_record_id was already set")
	}
	return nil
}

// ExportStudyAttempts reads the accepted-action ledger, ordered by created_at and id.
func (r *Repo) ExportStudyAttempts(ctx context.Context, userID int64, since time.Time, until *time.Time, limit, offset int) ([]StudyAttempt, int, error) {
	var untilArg any
	if until != nil {
		untilArg = until.UTC()
	}
	var total int64
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND created_at >= $2 AND ($3::timestamp IS NULL OR created_at <= $3)`, userID, since.UTC(), untilArg).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.Pool.Query(ctx, `SELECT `+studyAttemptCols+` FROM study_attempts WHERE user_id=$1 AND created_at >= $2 AND ($3::timestamp IS NULL OR created_at <= $3) ORDER BY created_at ASC, id ASC LIMIT $4 OFFSET $5`, userID, since.UTC(), untilArg, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []StudyAttempt{}
	for rows.Next() {
		a, err := scanStudyAttempt(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, int(total), rows.Err()
}

// StudyAttemptDates returns the timestamps of every accepted study answer.
// SRS streak and stats-service both use this set; an accepted pending or
// quick_known answer already counts as activity.
func (r *Repo) StudyAttemptDates(ctx context.Context, userID int64) ([]time.Time, error) {
	rows, err := r.Pool.Query(ctx, `SELECT created_at FROM study_attempts WHERE user_id=$1 ORDER BY created_at`, userID)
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

// InsertReviewReturningID inserts one review record and returns its id so the
// settled study attempt can reference the FSRS transition it caused.
func (r *Repo) InsertReviewReturningID(ctx context.Context, q DBTX, v ReviewInsert) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `INSERT INTO review_records(user_id,word_uid,rating,hint_level,state_before,stability_before,difficulty_before,interval_before,elapsed_days,state_after,stability_after,difficulty_after,scheduled_days,model_kind,fsrs_version,reviewed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`,
		v.UserID, v.WordUID, v.Rating, v.HintLevel, v.StateBefore, v.StabilityBefore, v.DifficultyBefore, v.IntervalBefore, v.ElapsedDays, v.StateAfter, v.StabilityAfter, v.DifficultyAfter, v.ScheduledDays, v.ModelKind, v.FSRSVersion, v.ReviewedAt.UTC()).Scan(&id)
	return id, err
}

// UpsertFirstRecallWord writes the first FSRS state after a settled first
// recall. It also handles a pre-existing row without learning state (the
// unified flow has no new-word learn step). A previously skipped word cannot
// be a candidate in the same plan; clearing skipped_at only protects the row
// invariant if a caller reaches this function with one.
func (r *Repo) UpsertFirstRecallWord(ctx context.Context, q DBTX, userID int64, wordUID, bookUID, stateAfter string, stability, difficulty float64, nextReview, lastReview time.Time, rating string, consecutive, totalHints int, mastery string) error {
	_, err := q.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,book_uid) VALUES($1,$2,$3,$4,$5,$6,$7,1,0,$8,$9,$10,$11,$12) ON CONFLICT(user_id,word_uid) DO UPDATE SET fsrs_state=EXCLUDED.fsrs_state,stability=EXCLUDED.stability,difficulty=EXCLUDED.difficulty,next_review_at=EXCLUDED.next_review_at,last_review_at=EXCLUDED.last_review_at,review_count=1,lapse_count=0,last_rating=EXCLUDED.last_rating,consecutive_correct_no_hint=EXCLUDED.consecutive_correct_no_hint,total_hints=EXCLUDED.total_hints,mastery=EXCLUDED.mastery,skipped_at=NULL`,
		userID, wordUID, stateAfter, stability, difficulty, nextReview.UTC(), lastReview.UTC(), rating, consecutive, totalHints, mastery, bookUID)
	return err
}

// InstantSkipStudyWord implements the 秒了 permanent exit. An existing row
// keeps its book_uid and created_at; current FSRS values and counters are reset
// to the skipped empty shape. Historical review_records/study_attempts remain.
func (r *Repo) InstantSkipStudyWord(ctx context.Context, q DBTX, userID int64, wordUID, bookUID string, skippedAt time.Time) error {
	_, err := q.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,book_uid,skipped_at,updated_at) VALUES($1,$2,$3,$4,$4) ON CONFLICT(user_id,word_uid) DO UPDATE SET skipped_at=EXCLUDED.skipped_at,fsrs_state=NULL,stability=NULL,difficulty=NULL,next_review_at=NULL,last_review_at=NULL,last_rating=NULL,mastery=NULL,initial_self_eval=NULL,review_count=0,lapse_count=0,consecutive_correct_no_hint=0,total_hints=0,updated_at=EXCLUDED.updated_at`,
		userID, wordUID, bookUID, skippedAt.UTC())
	return err
}
