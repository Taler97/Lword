package repo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ChecklistState is the single row of vocab_checklist_states owned by a user.
type ChecklistState struct {
	UserID           int64
	ChecklistVersion string
	State            string
	BookUID          string
	CheckedWordIDs   []string
	CompletedAt      *time.Time
	SkippedAt        *time.Time
	UpdatedAt        time.Time
}

const checklistCols = `user_id, checklist_version, state, book_uid, checked_word_ids, completed_at, skipped_at, updated_at`

func scanChecklistState(row pgx.Row) (ChecklistState, error) {
	var s ChecklistState
	err := row.Scan(&s.UserID, &s.ChecklistVersion, &s.State, &s.BookUID, &s.CheckedWordIDs, &s.CompletedAt, &s.SkippedAt, &s.UpdatedAt)
	if s.CheckedWordIDs == nil {
		s.CheckedWordIDs = []string{}
	}
	return s, err
}

// GetChecklistState returns the user's snapshot, if any. A missing row is not an error.
func (r *Repo) GetChecklistState(ctx context.Context, q DBTX, userID int64) (ChecklistState, bool, error) {
	s, err := scanChecklistState(q.QueryRow(ctx, `SELECT `+checklistCols+` FROM vocab_checklist_states WHERE user_id=$1`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ChecklistState{}, false, nil
	}
	if err != nil {
		return ChecklistState{}, false, err
	}
	return s, true, nil
}

// InsertCompletedChecklist writes the first (and only) completed snapshot for a user.
func (r *Repo) InsertCompletedChecklist(ctx context.Context, q DBTX, userID int64, version, bookUID string, checkedWordIDs []string, now time.Time) error {
	if checkedWordIDs == nil {
		checkedWordIDs = []string{}
	}
	_, err := q.Exec(ctx, `INSERT INTO vocab_checklist_states
		(user_id, checklist_version, state, book_uid, checked_word_ids, completed_at, skipped_at, updated_at)
		VALUES ($1,$2,'completed',$3,$4,$5,NULL,$5)`, userID, version, bookUID, checkedWordIDs, now)
	return err
}

// InsertSkippedChecklist writes the first (and only) skipped snapshot for a user.
func (r *Repo) InsertSkippedChecklist(ctx context.Context, q DBTX, userID int64, version, bookUID string, now time.Time) error {
	_, err := q.Exec(ctx, `INSERT INTO vocab_checklist_states
		(user_id, checklist_version, state, book_uid, checked_word_ids, completed_at, skipped_at, updated_at)
		VALUES ($1,$2,'skipped',$3,'{}',NULL,$4,$4)`, userID, version, bookUID, now)
	return err
}

// HasLearningData reports whether the user already has any learning history.
// Only user_words, study_plans and study_attempts count for checklist eligibility.
func (r *Repo) HasLearningData(ctx context.Context, q DBTX, userID int64) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_words WHERE user_id=$1)
		OR EXISTS (SELECT 1 FROM study_plans WHERE user_id=$1)
		OR EXISTS (SELECT 1 FROM study_attempts WHERE user_id=$1)`, userID).Scan(&exists)
	return exists, err
}

// LockUser serializes per-user study/checklist state transitions for the rest
// of the caller's transaction. The namespace prefix keeps the advisory lock
// disjoint from unrelated locks in this database.
func (r *Repo) LockUser(ctx context.Context, q DBTX, userID int64) error {
	const namespace = int64(0x535253) // "SRS"
	_, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, namespace<<40|userID)
	return err
}

// DeleteSkippedWord deletes the current user's skipped row only. It returns
// false when the word is not currently skipped (missing row, another user's
// row, or a row that was restored concurrently). Callers normally lock the row
// with LockUserWord first; the skipped_at predicate keeps the delete safe.
func (r *Repo) DeleteSkippedWord(ctx context.Context, q DBTX, userID int64, wordUID string) (bool, error) {
	tag, err := q.Exec(ctx, `DELETE FROM user_words
		WHERE user_id=$1 AND word_uid=$2 AND skipped_at IS NOT NULL`, userID, wordUID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
