package repo

import (
	"context"
	"time"
)

// SkippedWord is one permanent-exit row in the user 秒杀名单. It only carries
// stable ids and the skip time; word details are filled from word-service.
type SkippedWord struct {
	WordUID   string
	SkippedAt time.Time
}

// ListSkippedWords returns all currently skipped words for the user, newest
// first. Old quick-known rows share the same skipped_at column and are included.
func (r *Repo) ListSkippedWords(ctx context.Context, q DBTX, userID int64, limit int, offset int64) ([]SkippedWord, int, error) {
	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM user_words WHERE user_id=$1 AND skipped_at IS NOT NULL`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.Query(ctx, `SELECT word_uid, skipped_at FROM user_words WHERE user_id=$1 AND skipped_at IS NOT NULL ORDER BY skipped_at DESC, word_uid DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []SkippedWord{}
	for rows.Next() {
		var s SkippedWord
		if err := rows.Scan(&s.WordUID, &s.SkippedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, int(total), rows.Err()
}
