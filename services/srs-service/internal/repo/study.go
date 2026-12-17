package repo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// StudyPlan is the fixed daily study snapshot created by POST /srs/study/enter.
type StudyPlan struct {
	ID                 int64
	PlanUID            string
	UserID             int64
	LocalDate          string
	Timezone           string
	BookUID            string
	PlannedN           int
	InitialReviewCount int
	InitialNewCount    int
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

const studyPlanCols = `id, plan_uid::text, user_id, local_date::text, timezone, book_uid, planned_n, initial_review_count, initial_new_count, created_at, updated_at`

func scanStudyPlan(scan func(...any) error) (StudyPlan, error) {
	var p StudyPlan
	err := scan(&p.ID, &p.PlanUID, &p.UserID, &p.LocalDate, &p.Timezone, &p.BookUID, &p.PlannedN, &p.InitialReviewCount, &p.InitialNewCount, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func (r *Repo) GetStudyPlan(ctx context.Context, q DBTX, userID int64, localDate string) (StudyPlan, bool, error) {
	p, err := scanStudyPlan(q.QueryRow(ctx, `SELECT `+studyPlanCols+` FROM study_plans WHERE user_id=$1 AND local_date=$2::date`, userID, localDate).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return p, true, nil
}

func (r *Repo) LockStudyPlan(ctx context.Context, tx pgx.Tx, userID int64, localDate string) (StudyPlan, bool, error) {
	p, err := scanStudyPlan(tx.QueryRow(ctx, `SELECT `+studyPlanCols+` FROM study_plans WHERE user_id=$1 AND local_date=$2::date FOR UPDATE`, userID, localDate).Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return StudyPlan{}, false, nil
	}
	if err != nil {
		return StudyPlan{}, false, err
	}
	return p, true, nil
}

func (r *Repo) InsertStudyPlan(ctx context.Context, q DBTX, p StudyPlan) (StudyPlan, bool, error) {
	got, err := scanStudyPlan(q.QueryRow(ctx, `INSERT INTO study_plans(plan_uid,user_id,local_date,timezone,book_uid,planned_n,initial_review_count,initial_new_count) VALUES($1::uuid,$2,$3::date,$4,$5,$6,$7,$8) ON CONFLICT(user_id,local_date) DO NOTHING RETURNING `+studyPlanCols,
		p.PlanUID, p.UserID, p.LocalDate, p.Timezone, p.BookUID, p.PlannedN, p.InitialReviewCount, p.InitialNewCount).Scan)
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
	Kind      string
	State     string
	QueueRank int
	CreatedAt time.Time
	UpdatedAt time.Time
}

const studyItemCols = `id, plan_id, word_uid, kind, state, queue_rank, created_at, updated_at`

func scanStudyItem(scan func(...any) error) (StudyItem, error) {
	var it StudyItem
	err := scan(&it.ID, &it.PlanID, &it.WordUID, &it.Kind, &it.State, &it.QueueRank, &it.CreatedAt, &it.UpdatedAt)
	return it, err
}

func (r *Repo) InsertStudyItems(ctx context.Context, q DBTX, items []StudyItem) error {
	for _, it := range items {
		if _, err := q.Exec(ctx, `INSERT INTO study_plan_items(plan_id,word_uid,kind,state,queue_rank) VALUES($1,$2,$3,$4,$5)`, it.PlanID, it.WordUID, it.Kind, it.State, it.QueueRank); err != nil {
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
// before the next local midnight cutoff, in due order.
func (r *Repo) StudyReviewCandidates(ctx context.Context, q DBTX, userID int64, cutoff time.Time, limit int) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL AND next_review_at < $2 ORDER BY next_review_at ASC, word_uid ASC LIMIT $3`, userID, cutoff.UTC(), limit)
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

// StudyUnavailableWordUIDs returns words that already have a learned or skipped row.
func (r *Repo) StudyUnavailableWordUIDs(ctx context.Context, q DBTX, userID int64) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM user_words WHERE user_id=$1 AND (fsrs_state IS NOT NULL OR skipped_at IS NOT NULL)`, userID)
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
	OperationID    string
	ReviewRecordID *int64
	CreatedAt      time.Time
}

func (r *Repo) InsertStudyAttempt(ctx context.Context, q DBTX, a StudyAttemptInsert) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `INSERT INTO study_attempts(user_id,plan_id,word_uid,stage,rating,operation_id,created_at,review_record_id) VALUES($1,$2,$3,$4,$5,$6::uuid,$7,$8) RETURNING id`,
		a.UserID, a.PlanID, a.WordUID, a.Stage, a.Rating, a.OperationID, a.CreatedAt.UTC(), a.ReviewRecordID).Scan(&id)
	return id, err
}

const studyAttemptCols = `id, user_id, plan_id, word_uid, stage, rating, operation_id::text, created_at, review_record_id`

func scanStudyAttempt(scan func(...any) error) (StudyAttempt, error) {
	var a StudyAttempt
	var rating *string
	err := scan(&a.ID, &a.UserID, &a.PlanID, &a.WordUID, &a.Stage, &rating, &a.OperationID, &a.CreatedAt, &a.ReviewRecordID)
	a.Rating = rating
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

// StudyAttemptDates returns the timestamps of every accepted v2 study action.
// SRS streak and stats-service both use this set: learn-complete and a review
// scored again count as activity even though they write no review_records row.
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

// InsertReviewReturningID is the v2 entry point: it returns the review_records
// row id so a study attempt can reference the FSRS transition it caused.
func (r *Repo) InsertReviewReturningID(ctx context.Context, q DBTX, v ReviewInsert) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `INSERT INTO review_records(user_id,word_uid,rating,hint_level,state_before,stability_before,difficulty_before,interval_before,elapsed_days,state_after,stability_after,difficulty_after,scheduled_days,model_kind,fsrs_version,reviewed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`,
		v.UserID, v.WordUID, v.Rating, v.HintLevel, v.StateBefore, v.StabilityBefore, v.DifficultyBefore, v.IntervalBefore, v.ElapsedDays, v.StateAfter, v.StabilityAfter, v.DifficultyAfter, v.ScheduledDays, v.ModelKind, v.FSRSVersion, v.ReviewedAt.UTC()).Scan(&id)
	return id, err
}

// InsertFirstRecallWord creates the user_words row for a v2 first recall.
// initial_self_eval is deliberately not written: the v2 flow has no self-eval.
func (r *Repo) InsertFirstRecallWord(ctx context.Context, q DBTX, userID int64, wordUID, bookUID, stateAfter string, stability, difficulty float64, nextReview, lastReview time.Time, rating string, consecutive, totalHints int, mastery string) error {
	_, err := q.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,book_uid) VALUES($1,$2,$3,$4,$5,$6,$7,1,0,$8,$9,$10,$11,$12)`,
		userID, wordUID, stateAfter, stability, difficulty, nextReview.UTC(), lastReview.UTC(), rating, consecutive, totalHints, mastery, bookUID)
	return err
}
