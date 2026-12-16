package repo

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// TestRepoAgainstRealPostgres exercises the SQL boundary used by the service
// against a real PostgreSQL database. It is opt-in because it needs the v2
// baseline already replayed; mocks would not catch SQL/type/constraint bugs.
// Fixtures have a unique book_uid/user_id and are deleted by their own keys.
func TestRepoAgainstRealPostgres(t *testing.T) {
	dsn := os.Getenv("SRS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SRS_TEST_DATABASE_URL 未设置；跳过真实 PostgreSQL 仓储验证")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	suffix := time.Now().UnixNano()
	userID := int64(900000000) + suffix%800000000
	bookUID := fmt.Sprintf("repo-test-%d", suffix)
	word1, word2, word3 := "w_test_1", "w_test_2", "w_test_3"
	if _, err := r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`, bookUID, "repo integration book", "repo-test", 1, []string{word1, word2, word3}, 3); err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_, _ = r.Pool.Exec(cctx, `DELETE FROM notebook_entries WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(cctx, `DELETE FROM review_records WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(cctx, `DELETE FROM user_words WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(cctx, `DELETE FROM daily_draws WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(cctx, `DELETE FROM books WHERE book_uid=$1`, bookUID)
	}
	defer cleanup()
	// Notebook is independent of learning rows: add/re-add/delete/list must only
	// touch notebook_entries, never user_words/review_records/daily_draws.
	notebookStart := time.Now().UTC()
	nb1, err := r.UpsertNotebook(ctx, r.Pool, userID, word1, "manual")
	if err != nil || nb1.WordUID != word1 || nb1.Source != "manual" || nb1.AddedAt.UTC().Before(notebookStart.Add(-5*time.Second)) || nb1.AddedAt.UTC().After(time.Now().UTC().Add(time.Second)) {
		t.Fatalf("UpsertNotebook first=%+v err=%v", nb1, err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := r.UpsertNotebook(ctx, r.Pool, userID, word2, "reading"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := r.UpsertNotebook(ctx, r.Pool, userID, word3, "manual"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	nb1Again, err := r.UpsertNotebook(ctx, r.Pool, userID, word1, "reading")
	if err != nil || nb1Again.WordUID != word1 || nb1Again.Source != "reading" || nb1Again.AddedAt.Before(nb1.AddedAt) {
		t.Fatalf("UpsertNotebook reactivate=%+v err=%v", nb1Again, err)
	}
	var notebookRows int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM notebook_entries WHERE user_id=$1`, userID).Scan(&notebookRows); err != nil || notebookRows != 3 {
		t.Fatalf("notebook row count=%d err=%v", notebookRows, err)
	}
	var activeID int64
	if err := r.Pool.QueryRow(ctx, `SELECT id FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, word2).Scan(&activeID); err != nil {
		t.Fatal(err)
	}
	notebook, total, err := r.ListNotebook(ctx, r.Pool, userID, "", 10, 0)
	if err != nil || total != 3 || len(notebook) != 3 || notebook[0].WordUID != word1 || notebook[1].WordUID != word3 || notebook[2].WordUID != word2 {
		t.Fatalf("ListNotebook default=%+v total=%d err=%v", notebook, total, err)
	}
	if notebook[0].Source != "reading" || notebook[1].Source != "manual" || notebook[2].Source != "reading" {
		t.Fatalf("ListNotebook sources=%+v", notebook)
	}
	reading, total, err := r.ListNotebook(ctx, r.Pool, userID, "reading", 10, 0)
	if err != nil || total != 2 || len(reading) != 2 || reading[0].WordUID != word1 || reading[1].WordUID != word2 {
		t.Fatalf("ListNotebook reading=%+v total=%d err=%v", reading, total, err)
	}
	pageItems, total, err := r.ListNotebook(ctx, r.Pool, userID, "", 2, 1)
	if err != nil || total != 3 || len(pageItems) != 2 || pageItems[0].WordUID != word3 || pageItems[1].WordUID != word2 {
		t.Fatalf("ListNotebook page=%+v total=%d err=%v", pageItems, total, err)
	}
	empty, total, err := r.ListNotebook(ctx, r.Pool, userID, "", 10, 500)
	if err != nil || total != 3 || len(empty) != 0 {
		t.Fatalf("ListNotebook out of range=%+v total=%d err=%v", empty, total, err)
	}
	for _, table := range []string{"user_words", "review_records", "daily_draws"} {
		var count int
		if err := r.Pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE user_id=$1", userID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("notebook changed %s count=%d err=%v", table, count, err)
		}
	}
	if err := r.RemoveNotebook(ctx, r.Pool, userID, word2); err != nil {
		t.Fatal(err)
	}
	var removedAt time.Time
	if err := r.Pool.QueryRow(ctx, `SELECT removed_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, word2).Scan(&removedAt); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := r.RemoveNotebook(ctx, r.Pool, userID, word2); err != nil {
		t.Fatal(err)
	}
	var removedAtAgain time.Time
	if err := r.Pool.QueryRow(ctx, `SELECT removed_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, word2).Scan(&removedAtAgain); err != nil || !removedAtAgain.Equal(removedAt) {
		t.Fatalf("repeat RemoveNotebook changed removed_at=%v->%v err=%v", removedAt, removedAtAgain, err)
	}
	if err := r.RemoveNotebook(ctx, r.Pool, userID, "w_test_never"); err != nil {
		t.Fatalf("RemoveNotebook absent err=%v", err)
	}
	notebook, total, err = r.ListNotebook(ctx, r.Pool, userID, "", 10, 0)
	if err != nil || total != 2 || len(notebook) != 2 || notebook[0].WordUID != word1 || notebook[1].WordUID != word3 {
		t.Fatalf("ListNotebook after remove=%+v total=%d err=%v", notebook, total, err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := r.UpsertNotebook(ctx, r.Pool, userID, word2, "manual"); err != nil {
		t.Fatal(err)
	}
	var reactivatedID int64
	if err := r.Pool.QueryRow(ctx, `SELECT id FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL AND source='manual'`, userID, word2).Scan(&reactivatedID); err != nil || reactivatedID != activeID {
		t.Fatalf("reactivated id=%d want %d err=%v", reactivatedID, activeID, err)
	}
	notebook, total, err = r.ListNotebook(ctx, r.Pool, userID, "manual", 10, 0)
	if err != nil || total != 2 || len(notebook) != 2 || notebook[0].WordUID != word2 || notebook[1].WordUID != word3 {
		t.Fatalf("ListNotebook manual after reactivate=%+v total=%d err=%v", notebook, total, err)
	}
	book, ok, err := r.GetBook(ctx, userID, bookUID)
	if err != nil || !ok || len(book.WordUIDs) != 3 || book.LearnedCount != 0 {
		t.Fatalf("GetBook=%+v ok=%v err=%v", book, ok, err)
	}
	books, err := r.ListBooks(ctx, userID, "repo-test")
	if err != nil || len(books) != 1 {
		t.Fatalf("ListBooks=%v err=%v", books, err)
	}
	tx, err := r.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	date := now.Format("2006-01-02")
	inserted, err := r.InsertDrawIfAbsent(ctx, tx, userID, date, bookUID, []string{word1, word2, word3})
	if err != nil || !inserted {
		t.Fatalf("InsertDrawIfAbsent=%v err=%v", inserted, err)
	}
	inserted, err = r.InsertDrawIfAbsent(ctx, tx, userID, date, bookUID, []string{word1})
	if err != nil || inserted {
		t.Fatalf("duplicate InsertDrawIfAbsent=%v err=%v", inserted, err)
	}
	draw, ok, err := r.LockDraw(ctx, tx, userID, date, bookUID)
	if err != nil || !ok || draw.Cursor != 0 {
		t.Fatalf("LockDraw=%+v ok=%v err=%v", draw, ok, err)
	}
	advanced, err := r.AdvanceCursor(ctx, tx, draw.ID, 0)
	if err != nil || !advanced {
		t.Fatalf("AdvanceCursor=%v err=%v", advanced, err)
	}
	advanced, err = r.AdvanceCursor(ctx, tx, draw.ID, 0)
	if err != nil || advanced {
		t.Fatalf("stale AdvanceCursor=%v err=%v", advanced, err)
	}
	stability, difficulty := 3.5, 5.0
	next := now.Add(24 * time.Hour)
	if err := r.InsertLearnedWord(ctx, tx, userID, word1, "learning", &stability, &difficulty, next, now, "good", 1, "learning", "known", bookUID); err != nil {
		t.Fatal(err)
	}
	word, ok, err := r.GetUserWord(ctx, tx, userID, word1)
	if err != nil || !ok || word.ReviewCount != 1 || word.Stability == nil || *word.Stability != stability {
		t.Fatalf("GetUserWord=%+v ok=%v err=%v", word, ok, err)
	}
	learned, err := r.LearnedIn(ctx, tx, userID, []string{word1, word2})
	if err != nil || !learned[word1] || learned[word2] {
		t.Fatalf("LearnedIn=%v err=%v", learned, err)
	}
	existing, err := r.ExistingWordUIDs(ctx, tx, userID, []string{word1, word2})
	if err != nil || !existing[word1] || existing[word2] {
		t.Fatalf("ExistingWordUIDs=%v err=%v", existing, err)
	}
	count, err := r.CountBookLearned(ctx, tx, userID, []string{word1, word2})
	if err != nil || count != 1 {
		t.Fatalf("CountBookLearned=%d err=%v", count, err)
	}
	if err := r.InsertSkippedWord(ctx, tx, userID, word2, bookUID, now); err != nil {
		t.Fatal(err)
	}
	skipped, ok, err := r.GetUserWord(ctx, tx, userID, word2)
	if err != nil || !ok || skipped.SkippedAt == nil || skipped.FSRSState != nil {
		t.Fatalf("skipped=%+v ok=%v err=%v", skipped, ok, err)
	}
	if _, _, err := r.LockUserWord(ctx, tx, userID, word1); err != nil {
		t.Fatal(err)
	}
	due, err := r.DueStates(ctx, tx, userID, next.Add(time.Minute))
	if err != nil || len(due) != 1 || due[0].WordUID != word1 {
		t.Fatalf("DueStates=%v err=%v", due, err)
	}
	count, err = r.CountDue(ctx, tx, userID, next.Add(time.Minute))
	if err != nil || count != 1 {
		t.Fatalf("CountDue=%d err=%v", count, err)
	}
	if err := r.InsertReview(ctx, tx, ReviewInsert{UserID: userID, WordUID: word1, Rating: "good", HintLevel: "none", StateAfter: "learning", StabilityAfter: &stability, DifficultyAfter: &difficulty, ModelKind: "universal", ReviewedAt: now}); err != nil {
		t.Fatal(err)
	}
	newStability := 5.0
	updated := WordUpdate{FSRSState: "review", Stability: &newStability, Difficulty: &difficulty, NextReviewAt: next.Add(48 * time.Hour), LastReviewAt: now.Add(time.Minute), ReviewCount: 2, LapseCount: 0, LastRating: "good", ConsecutiveCorrectNoHint: 2, TotalHints: 0, Mastery: "reviewing"}
	if err := r.UpdateWord(ctx, tx, userID, word1, updated); err != nil {
		t.Fatal(err)
	}
	before := "learning"
	intervalBefore, elapsed := 1, 1
	if err := r.InsertReview(ctx, tx, ReviewInsert{UserID: userID, WordUID: word1, Rating: "good", HintLevel: "none", StateBefore: &before, StabilityBefore: &stability, DifficultyBefore: &difficulty, IntervalBefore: &intervalBefore, ElapsedDays: &elapsed, StateAfter: "review", StabilityAfter: &newStability, DifficultyAfter: &difficulty, ScheduledDays: &intervalBefore, ModelKind: "universal", ReviewedAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	states, err := r.StatesByUIDs(ctx, tx, userID, []string{word3, word1, word2})
	if err != nil || len(states) != 1 || states[0].WordUID != word1 {
		t.Fatalf("StatesByUIDs=%v err=%v", states, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// The remaining queries read via the pool, so run them after commit.
	learnedBooks, err := r.ListBooks(ctx, userID, "repo-test")
	if err != nil || len(learnedBooks) != 1 || learnedBooks[0].LearnedCount != 1 {
		t.Fatalf("ListBooks after learning=%v err=%v", learnedBooks, err)
	}
	_, total, err = r.StatesPage(ctx, userID, 10, 0)
	if err != nil || total != 1 {
		t.Fatalf("StatesPage total=%d err=%v", total, err)
	}
	records, total, err := r.ExportReviews(ctx, userID, now.Add(-time.Hour), nil, 10, 0)
	if err != nil || total != 2 || len(records) != 2 || records[0].StateBefore != nil || records[0].StabilityAfter == nil || records[1].StateBefore == nil {
		t.Fatalf("ExportReviews records=%+v total=%d err=%v", records, total, err)
	}
	until := now
	_, untilTotal, err := r.ExportReviews(ctx, userID, now.Add(-time.Hour), &until, 10, 0)
	if err != nil || untilTotal != 1 {
		t.Fatalf("until total=%d err=%v", untilTotal, err)
	}
	dates, err := r.ReviewDates(ctx, userID)
	if err != nil || len(dates) != 2 {
		t.Fatalf("ReviewDates=%v err=%v", dates, err)
	}
}
