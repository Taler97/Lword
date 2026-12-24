package repo

import (
	"context"
	"fmt"
	"time"
)

// NotebookEntry is one active or soft-deleted row owned by svc_srs.
// Timestamps are UTC-wall-clock values stored in timestamp without time zone.
type NotebookEntry struct {
	WordUID string
	Source  string
	AddedAt time.Time
}

// UpsertNotebook inserts or reactivates the single row for (user_id, word_uid).
// It always records the latest source and refreshes added_at in UTC regardless
// of the database session time zone.
func (r *Repo) UpsertNotebook(ctx context.Context, q DBTX, userID int64, wordUID, source string) (NotebookEntry, error) {
	var e NotebookEntry
	err := q.QueryRow(ctx, `INSERT INTO notebook_entries (user_id, word_uid, source)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, word_uid) DO UPDATE
		SET source = EXCLUDED.source,
		    added_at = (now() AT TIME ZONE 'UTC'),
		    removed_at = NULL
		RETURNING word_uid, source, added_at`, userID, wordUID, source).Scan(&e.WordUID, &e.Source, &e.AddedAt)
	return e, err
}

// RemoveNotebook soft-deletes only the active row. Missing or already removed
// rows are a successful no-op; an existing removed_at is never refreshed.
func (r *Repo) RemoveNotebook(ctx context.Context, q DBTX, userID int64, wordUID string) error {
	_, err := q.Exec(ctx, `UPDATE notebook_entries SET removed_at = (now() AT TIME ZONE 'UTC')
		WHERE user_id = $1 AND word_uid = $2 AND removed_at IS NULL`, userID, wordUID)
	return err
}

// ListNotebook returns active entries for one owner and optional source filter,
// ordered by added_at DESC, word_uid DESC. total applies the same filter and is
// unaffected by paging.
func (r *Repo) ListNotebook(ctx context.Context, q DBTX, userID int64, source string, limit int, offset int64) ([]NotebookEntry, int, error) {
	where := `user_id = $1 AND removed_at IS NULL`
	args := []any{userID}
	if source != "" {
		where += ` AND source = $2`
		args = append(args, source)
	}
	var total64 int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM notebook_entries WHERE `+where, args...).Scan(&total64); err != nil {
		return nil, 0, err
	}
	listArgs := append(append([]any{}, args...), limit, offset)
	limitPos, offsetPos := len(args)+1, len(args)+2
	query := fmt.Sprintf(`SELECT word_uid, source, added_at FROM notebook_entries WHERE %s ORDER BY added_at DESC, word_uid DESC LIMIT $%d OFFSET $%d`, where, limitPos, offsetPos)
	rows, err := q.Query(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]NotebookEntry, 0)
	for rows.Next() {
		var e NotebookEntry
		if err := rows.Scan(&e.WordUID, &e.Source, &e.AddedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, int(total64), nil
}

// NotebookCandidateWordUIDs returns this owner's active notebook words in
// new-plan candidate order: earliest add first, with word_uid as the tie
// breaker. Availability (learned/skipped/pending) is intentionally checked by
// the caller with StudyUnavailableWordUIDs so notebook and book candidates use
// exactly the same exclusion rule.
func (r *Repo) NotebookCandidateWordUIDs(ctx context.Context, q DBTX, userID int64) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT word_uid FROM notebook_entries
		WHERE user_id = $1 AND removed_at IS NULL
		ORDER BY added_at ASC, word_uid ASC`, userID)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
