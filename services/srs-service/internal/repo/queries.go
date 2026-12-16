package repo

import (
	"context"
	"database/sql"
	"time"
)

func nullInt(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}
func nullInt16(v sql.NullInt64) *int16 {
	if !v.Valid {
		return nil
	}
	x := int16(v.Int64)
	return &x
}

// StatesByUIDs returns only learned states (skipped rows are not a mastery state).
func (r *Repo) StatesByUIDs(ctx context.Context, q DBTX, userID int64, wordUIDs []string) ([]UserWord, error) {
	rows, err := q.Query(ctx, `SELECT `+userWordCols+` FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND word_uid=ANY($2)`, userID, wordUIDs)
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

func (r *Repo) StatesPage(ctx context.Context, userID int64, limit, offset int) ([]UserWord, int, error) {
	var total int64
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.Pool.Query(ctx, `SELECT `+userWordCols+` FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL ORDER BY word_uid ASC LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []UserWord
	for rows.Next() {
		w, err := scanUserWord(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, w)
	}
	return out, int(total), rows.Err()
}

func (r *Repo) ExportReviews(ctx context.Context, userID int64, since time.Time, until *time.Time, limit, offset int) ([]ReviewRecord, int, error) {
	var untilArg any
	if until != nil {
		untilArg = until.UTC()
	}
	var total int64
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM review_records WHERE user_id=$1 AND reviewed_at >= $2 AND ($3::timestamp IS NULL OR reviewed_at <= $3)`, userID, since.UTC(), untilArg).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.Pool.Query(ctx, `SELECT `+reviewCols+` FROM review_records WHERE user_id=$1 AND reviewed_at >= $2 AND ($3::timestamp IS NULL OR reviewed_at <= $3) ORDER BY reviewed_at ASC, id ASC LIMIT $4 OFFSET $5`, userID, since.UTC(), untilArg, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []ReviewRecord
	for rows.Next() {
		v, err := scanReview(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, int(total), rows.Err()
}
