package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/config"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

// These tests require a real PostgreSQL database with the v2 study schema. They
// are opt-in because the SQL transaction, locks, and constraints are the
// boundary that matters for this flow.
func openStudyIntegration(t *testing.T) (*repo.Repo, *Service, time.Time) {
	t.Helper()
	dsn := os.Getenv("SRS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SRS_TEST_DATABASE_URL 未设置；跳过真实 PostgreSQL 学习流程验证")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := repo.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	s := New(r, nil, config.Config{DefaultTZ: "Asia/Shanghai", DefaultDailyRememberLimit: 20, ExportMaxPageSize: 1000}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Now = func() time.Time { return now }
	return r, s, now
}

func uniqueStudyUser() int64 {
	return 800000000 + time.Now().UnixNano()%100000000
}

func cleanupStudyUser(t *testing.T, r *repo.Repo, userID int64, bookUID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = r.Pool.Exec(ctx, `DELETE FROM study_attempts WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(ctx, `DELETE FROM study_plan_items WHERE plan_id IN (SELECT id FROM study_plans WHERE user_id=$1)`, userID)
		_, _ = r.Pool.Exec(ctx, `DELETE FROM study_plans WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(ctx, `DELETE FROM review_records WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(ctx, `DELETE FROM user_words WHERE user_id=$1`, userID)
		if bookUID != "" {
			_, _ = r.Pool.Exec(ctx, `DELETE FROM books WHERE book_uid=$1`, bookUID)
		}
	})
}

func seedStudyPlan(t *testing.T, r *repo.Repo, userID int64, date string, plannedN, reviewCount, newCount int, items []repo.StudyItem) repo.StudyPlan {
	t.Helper()
	ctx := context.Background()
	planUID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	plan, inserted, err := r.InsertStudyPlan(ctx, r.Pool, repo.StudyPlan{PlanUID: planUID, UserID: userID, LocalDate: date, Timezone: "Asia/Shanghai",
		BookUID: "b_testbook", PlannedN: plannedN, InitialReviewCount: reviewCount, InitialNewCount: newCount})
	if err != nil || !inserted {
		t.Fatalf("InsertStudyPlan inserted=%v err=%v", inserted, err)
	}
	for i := range items {
		items[i].PlanID = plan.ID
	}
	if err := r.InsertStudyItems(ctx, r.Pool, items); err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestStudyGradeIdempotentAfterHeadAdvances(t *testing.T) {
	r, s, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	date := domain.LocalDate(now, time.FixedZone("Asia/Shanghai", 8*3600))
	seedStudyPlan(t, r, userID, date, 5, 1, 4, []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindReview, State: domain.StateWaitingReview, QueueRank: 1},
		{WordUID: "w_00000002", Kind: domain.ItemKindNew, State: domain.StateWaitingRecall, QueueRank: 2},
		{WordUID: "w_00000003", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 3},
	})
	op := "11111111-1111-4111-8111-111111111111"
	first, err := s.SubmitStudyGrade(ctx, userID, "w_00000001", "again", "none", op)
	if err != nil {
		t.Fatal(err)
	}
	if first.CurrentHead == nil || first.CurrentHead.WordID != "w_00000002" || first.CurrentHead.Stage != domain.StageFirstRecall || first.RememberedCount != 0 || first.Closed {
		t.Fatalf("first view = %+v", first)
	}
	// The retry's word is no longer the head (the head is now first_recall). It
	// must still be recognized by operation_id and return the current view.
	retry, err := s.SubmitStudyGrade(ctx, userID, "w_00000001", "again", "none", op)
	if err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
	if !reflect.DeepEqual(retry, first) {
		t.Fatalf("retry view = %+v want %+v", retry, first)
	}
	var attempts int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND operation_id=$2::uuid`, userID, op).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	var rank int
	if err := r.Pool.QueryRow(ctx, `SELECT queue_rank FROM study_plan_items WHERE plan_id=(SELECT id FROM study_plans WHERE user_id=$1) AND word_uid='w_00000001'`, userID).Scan(&rank); err != nil || rank != 4 {
		t.Fatalf("requeued rank=%d err=%v", rank, err)
	}
	// Same idempotency key with another word or rating is a conflict, not a replay.
	_, err = s.SubmitStudyGrade(ctx, userID, "w_00000002", "good", "none", op)
	wantAPIError(t, err, 10002, 409)
	_, err = s.SubmitStudyGrade(ctx, userID, "w_00000001", "good", "none", op)
	wantAPIError(t, err, 10002, 409)

	export, err := s.InternalStudyAttemptsExport(ctx, userID, now.Add(-time.Hour), nil, 1, 100)
	if err != nil || export.Total != 1 || len(export.Attempts) != 1 || export.Attempts[0].WordID != "w_00000001" ||
		export.Attempts[0].Stage != domain.StageReview || export.Attempts[0].Rating == nil || *export.Attempts[0].Rating != "again" || export.Attempts[0].OperationID != op {
		t.Fatalf("export=%+v err=%v", export, err)
	}
}

func TestStudyLearnIdempotentAndValidation(t *testing.T) {
	r, s, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	date := domain.LocalDate(now, time.FixedZone("Asia/Shanghai", 8*3600))
	plan := seedStudyPlan(t, r, userID, date, 5, 0, 5, []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 1},
		{WordUID: "w_00000002", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 2},
	})
	op := "22222222-2222-4222-8222-222222222222"
	_, err := s.SubmitStudyLearn(ctx, userID, "w_00000002", op)
	wantAPIError(t, err, 10002, 409)
	first, err := s.SubmitStudyLearn(ctx, userID, "w_00000001", op)
	if err != nil {
		t.Fatal(err)
	}
	if first.CurrentHead == nil || first.CurrentHead.WordID != "w_00000002" || first.CurrentHead.Stage != domain.StageLearn || first.RememberedCount != 0 {
		t.Fatalf("after learn view = %+v", first)
	}
	retry, err := s.SubmitStudyLearn(ctx, userID, "w_00000001", op)
	if err != nil {
		t.Fatalf("idempotent learn retry failed: %v", err)
	}
	if !reflect.DeepEqual(retry, first) {
		t.Fatalf("retry view = %+v want %+v", retry, first)
	}
	var attempts int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	// A learn operation_id cannot be reused for a grade or another word.
	_, err = s.SubmitStudyLearn(ctx, userID, "w_00000002", op)
	wantAPIError(t, err, 10002, 409)
	_, err = s.SubmitStudyGrade(ctx, userID, "w_00000002", "good", "none", op)
	wantAPIError(t, err, 10002, 409)

	// Make the remaining queue drain without calling compute, then verify a
	// drained plan is read as closed and rejects further actions.
	if _, err := r.Pool.Exec(ctx, `UPDATE study_plan_items SET state='done_not_remembered' WHERE plan_id=$1`, plan.ID); err != nil {
		t.Fatal(err)
	}
	today, err := s.StudyToday(ctx, userID)
	if err != nil || !today.Closed || today.CurrentHead != nil {
		t.Fatalf("drained today=%+v err=%v", today, err)
	}
	_, err = s.SubmitStudyLearn(ctx, userID, "w_00000002", "33333333-3333-4333-8333-333333333333")
	wantAPIError(t, err, 10002, 409)
}

func TestStudyEnterEarlyEmptyPoolKeepsPlannedCounts(t *testing.T) {
	r, _, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	bookUID := fmt.Sprintf("b_enter%d", userID%100000000)
	cleanupStudyUser(t, r, userID, bookUID)
	words := []string{"w_00000001", "w_00000002"}
	if _, err := r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "study enter test", "test", 1, words, len(words)); err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/auth/token":
			_, _ = io.WriteString(w, `{"code":0,"data":{"access_token":"test-token","expires_in":900,"scope":"test"}}`)
		case strings.HasPrefix(r.URL.Path, "/users/internal/settings/"):
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"daily_remember_limit":5,"current_book_uid":%q,"hint_enabled":true,"fsrs_model_kind":"universal"}}`, bookUID)
		case r.URL.Path == "/words/internal/batch":
			var req struct {
				WordIDs []string `json:"word_ids"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			type word struct {
				WordID   string `json:"word_id"`
				FreqBand int    `json:"freq_band"`
			}
			items := make([]word, 0, len(req.WordIDs))
			for _, id := range req.WordIDs {
				items = append(items, word{WordID: id, FreqBand: 1})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"items": items, "missing": []string{}}})
		default:
			http.NotFound(w, r)
		}
	})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	tokenClient := auth.NewTokenClient(ts.URL+"/auth/token", "srs-test", "secret")
	s := New(r, clients.New(ts.URL, ts.URL, ts.URL, tokenClient), config.Config{DefaultTZ: "Asia/Shanghai", DefaultDailyRememberLimit: 20, ExportMaxPageSize: 1000}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Now = func() time.Time { return now }

	first, err := s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter with a 2-word pool and N=5 must succeed: %v", err)
	}
	if !first.HasPlan || first.PlanUID == nil || first.PlannedN != 5 || first.InitialReviewCount != 0 || first.InitialNewCount != 5 || first.Closed || first.CurrentHead == nil || first.CurrentHead.Stage != domain.StageLearn {
		t.Fatalf("view=%+v", first)
	}
	var planRows, itemRows, initialNew int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*), min(initial_new_count) FROM study_plans WHERE user_id=$1`, userID).Scan(&planRows, &initialNew); err != nil {
		t.Fatal(err)
	}
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id WHERE p.user_id=$1`, userID).Scan(&itemRows); err != nil {
		t.Fatal(err)
	}
	if planRows != 1 || initialNew != 5 || itemRows != 2 {
		t.Fatalf("plans=%d initial_new=%d items=%d", planRows, initialNew, itemRows)
	}
	// Re-entering the same local date returns the exact same plan and items.
	second, err := s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("re-enter view=%+v want %+v", second, first)
	}
	// The plan is still open until both learned words are waiting/closed, so the
	// head remains stable. It has no third candidate to fill the last 3 slots.
	today, err := s.StudyToday(ctx, userID)
	if err != nil || !reflect.DeepEqual(today, first) {
		t.Fatalf("today=%+v err=%v", today, err)
	}
}

// TestStudyPlanUsesRequestTimezoneLocalDate locks in #4: the plan is keyed by
// the local date derived from the request timezone. At 2026-12-17 18:00 UTC,
// Asia/Shanghai is already 12-18 while America/Los_Angeles is still 12-17, so a
// 12-17 plan created under Asia/Shanghai must stay usable under the LA header
// (today/enter/learn-complete/grade) while the same instant under the Shanghai
// header must still see no plan for 12-18 and reject writes to the old plan.
func TestStudyPlanUsesRequestTimezoneLocalDate(t *testing.T) {
	r, s, _ := openStudyIntegration(t)
	now := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	plan := seedStudyPlan(t, r, userID, "2026-12-17", 5, 1, 4, []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 1},
		{WordUID: "w_00000002", Kind: domain.ItemKindReview, State: domain.StateWaitingReview, QueueRank: 2},
	})

	la := WithTimezone(ctx, "America/Los_Angeles")
	sh := WithTimezone(ctx, "Asia/Shanghai")

	today, err := s.StudyToday(la, userID)
	if err != nil {
		t.Fatalf("today with same local date but changed X-User-TZ: %v", err)
	}
	if !today.HasPlan || today.PlanUID == nil || *today.PlanUID != plan.PlanUID || today.LocalDate != "2026-12-17" || today.Timezone != "Asia/Shanghai" {
		t.Fatalf("today view = %+v", today)
	}

	entered, err := s.StudyEnter(la, userID)
	if err != nil {
		t.Fatalf("enter with same local date but changed X-User-TZ: %v", err)
	}
	if !reflect.DeepEqual(entered, today) {
		t.Fatalf("enter view = %+v want %+v", entered, today)
	}

	learned, err := s.SubmitStudyLearn(la, userID, "w_00000001", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	if err != nil {
		t.Fatalf("learn-complete with same local date but changed X-User-TZ: %v", err)
	}
	if learned.CurrentHead == nil || learned.CurrentHead.WordID != "w_00000002" || learned.CurrentHead.Stage != domain.StageReview {
		t.Fatalf("learn-complete view = %+v", learned.CurrentHead)
	}

	graded, err := s.SubmitStudyGrade(la, userID, "w_00000002", "again", "none", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	if err != nil {
		t.Fatalf("grade with same local date but changed X-User-TZ: %v", err)
	}
	if graded.CurrentHead == nil || graded.CurrentHead.WordID != "w_00000001" || graded.CurrentHead.Stage != domain.StageFirstRecall {
		t.Fatalf("grade view = %+v", graded.CurrentHead)
	}

	// The plan's timezone is a creation-time snapshot; it is not rewritten by
	// the request header.
	var storedTZ string
	if err := r.Pool.QueryRow(ctx, `SELECT timezone FROM study_plans WHERE id=$1`, plan.ID).Scan(&storedTZ); err != nil || storedTZ != "Asia/Shanghai" {
		t.Fatalf("stored timezone = %q err=%v", storedTZ, err)
	}
	var planCount int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_plans WHERE user_id=$1`, userID).Scan(&planCount); err != nil || planCount != 1 {
		t.Fatalf("plan count = %d err=%v", planCount, err)
	}

	// The same instant under the Shanghai header is the next local day: no plan
	// for today, and writes against the still-stored 12-17 plan are A12 rejects.
	later, err := s.StudyToday(sh, userID)
	if err != nil || later.HasPlan || later.LocalDate != "2026-12-18" || later.Timezone != "Asia/Shanghai" {
		t.Fatalf("next local date today=%+v err=%v", later, err)
	}
	_, err = s.SubmitStudyLearn(sh, userID, "w_00000001", "cccccccc-cccc-4ccc-8ccc-cccccccccccc")
	wantAPIError(t, err, 10002, 409)
	_, err = s.SubmitStudyGrade(sh, userID, "w_00000002", "again", "none", "dddddddd-dddd-4ddd-8ddd-dddddddddddd")
	wantAPIError(t, err, 10002, 409)
}

func TestStudyQuickKnownUsesRequestTimezoneLocalDate(t *testing.T) {
	r, s, _ := openStudyIntegration(t)
	now := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	plan := seedStudyPlan(t, r, userID, "2026-12-17", 5, 0, 5, []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 1},
	})

	la := WithTimezone(ctx, "America/Los_Angeles")
	sh := WithTimezone(ctx, "Asia/Shanghai")
	_, err := s.SubmitStudyQuickKnown(sh, userID, "w_00000001", "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee")
	wantAPIError(t, err, 10002, 409)

	view, err := s.SubmitStudyQuickKnown(la, userID, "w_00000001", "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee")
	if err != nil {
		t.Fatalf("quick-known with same local date but changed X-User-TZ: %v", err)
	}
	if !view.HasPlan || view.PlanUID == nil || *view.PlanUID != plan.PlanUID || view.RememberedCount != 1 {
		t.Fatalf("quick-known view = %+v", view)
	}
}

func TestStudyQuickKnownPermanentExitAndQuota(t *testing.T) {
	r, s, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	date := domain.LocalDate(now, loc)
	items := make([]repo.StudyItem, 0, 5)
	for i := 1; i <= 5; i++ {
		items = append(items, repo.StudyItem{WordUID: fmt.Sprintf("w_%08d", i), Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: i})
	}
	plan := seedStudyPlan(t, r, userID, date, 5, 0, 5, items)
	ops := make([]string, 6)
	for i := range ops {
		ops[i] = fmt.Sprintf("aaaaaaaa-aaaa-4aaa-8aaa-%012d", i+1)
	}
	attemptCount := func() int {
		t.Helper()
		var n int
		if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A non-head request is rejected before any writes and does not consume
	// its operation_id: the same operation succeeds once it targets the head.
	_, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000002", ops[0])
	wantAPIError(t, err, 10002, 409)
	if got := attemptCount(); got != 0 {
		t.Fatalf("rejected request left %d attempts", got)
	}

	first, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", ops[0])
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasPlan || first.RememberedCount != 1 || first.Closed || first.PlannedN != 5 ||
		first.InitialReviewCount != 0 || first.InitialNewCount != 5 ||
		first.CurrentHead == nil || first.CurrentHead.WordID != "w_00000002" || first.CurrentHead.Stage != domain.StageLearn {
		t.Fatalf("first view = %+v", first)
	}
	if got := attemptCount(); got != 1 {
		t.Fatalf("attempts after first quick-known = %d", got)
	}
	var stage, state string
	var rank int
	var rating, reviewRecord, skippedAtNull, fsrsEmpty bool
	var skippedAt time.Time
	if err := r.Pool.QueryRow(ctx, `SELECT stage, rating IS NULL, review_record_id IS NULL FROM study_attempts WHERE user_id=$1`, userID).Scan(&stage, &rating, &reviewRecord); err != nil {
		t.Fatal(err)
	}
	if stage != domain.StageQuickKnown || !rating || !reviewRecord {
		t.Fatalf("attempt stage=%q rating-null=%v review-record-null=%v", stage, rating, reviewRecord)
	}
	// A skipped user_words row has no FSRS columns and is not a review record.
	if err := r.Pool.QueryRow(ctx, `SELECT skipped_at, skipped_at IS NULL, (fsrs_state IS NULL AND stability IS NULL AND difficulty IS NULL AND next_review_at IS NULL AND last_review_at IS NULL AND review_count=0 AND lapse_count=0 AND last_rating IS NULL AND mastery IS NULL) FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, "w_00000001").Scan(&skippedAt, &skippedAtNull, &fsrsEmpty); err != nil {
		t.Fatal(err)
	}
	if skippedAtNull || !skippedAt.Equal(now) || !fsrsEmpty {
		t.Fatalf("skipped_at=%v is-null=%v fsrs-empty=%v", skippedAt, skippedAtNull, fsrsEmpty)
	}
	var reviewRows int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID).Scan(&reviewRows); err != nil || reviewRows != 0 {
		t.Fatalf("review_records=%d err=%v", reviewRows, err)
	}
	if err := r.Pool.QueryRow(ctx, `SELECT state, queue_rank FROM study_plan_items WHERE plan_id=$1 AND word_uid=$2`, plan.ID, "w_00000001").Scan(&state, &rank); err != nil {
		t.Fatal(err)
	}
	if state != domain.StateDoneRemembered {
		t.Fatalf("first item state=%q", state)
	}

	// An accepted operation_id belongs to quick-known and cannot be reused by
	// another word or by the learn action.
	_, err = s.SubmitStudyQuickKnown(ctx, userID, "w_00000002", ops[0])
	wantAPIError(t, err, 10002, 409)
	_, err = s.SubmitStudyLearn(ctx, userID, "w_00000003", ops[0])
	wantAPIError(t, err, 10002, 409)
	if got := attemptCount(); got != 1 {
		t.Fatalf("operation conflicts left %d attempts", got)
	}

	// The next new-word head is consumed normally and counts toward N.
	second, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000002", ops[1])
	if err != nil {
		t.Fatal(err)
	}
	if second.RememberedCount != 2 || second.CurrentHead == nil || second.CurrentHead.WordID != "w_00000003" || second.CurrentHead.Stage != domain.StageLearn {
		t.Fatalf("second view = %+v", second)
	}
	// Replay is checked before the head guards and returns the latest view.
	replayed, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", ops[0])
	if err != nil || !reflect.DeepEqual(replayed, second) {
		t.Fatalf("replayed=%+v err=%v want latest second=%+v", replayed, err, second)
	}
	if got := attemptCount(); got != 2 {
		t.Fatalf("replay created an attempt: %d", got)
	}

	var latest StudyView
	for i := 2; i < 5; i++ {
		word := fmt.Sprintf("w_%08d", i+1)
		view, err := s.SubmitStudyQuickKnown(ctx, userID, word, ops[i])
		if err != nil {
			t.Fatal(err)
		}
		if view.RememberedCount != i+1 || view.PlannedN != 5 || view.Closed != (i == 4) {
			t.Fatalf("step %d view=%+v", i, view)
		}
		if i < 4 {
			if view.CurrentHead == nil || view.CurrentHead.WordID != fmt.Sprintf("w_%08d", i+2) || view.CurrentHead.Stage != domain.StageLearn {
				t.Fatalf("step %d head=%+v", i, view.CurrentHead)
			}
		} else {
			if view.CurrentHead != nil {
				t.Fatalf("closed view has head %+v", view.CurrentHead)
			}
			latest = view
		}
	}
	// Replaying the accepted operation remains allowed after the plan closes.
	closedReplay, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000005", ops[4])
	if err != nil || !reflect.DeepEqual(closedReplay, latest) {
		t.Fatalf("closed replay=%+v err=%v want=%+v", closedReplay, err, latest)
	}
	_, err = s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", ops[5])
	wantAPIError(t, err, 10002, 409)
	if got := attemptCount(); got != 5 {
		t.Fatalf("attempts after five words and replay = %d", got)
	}

	var total, done, waitingLearn, waitingRecall int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE state='done_remembered'), count(*) FILTER (WHERE state='waiting_learn'), count(*) FILTER (WHERE state='waiting_recall') FROM study_plan_items WHERE plan_id=$1`, plan.ID).Scan(&total, &done, &waitingLearn, &waitingRecall); err != nil {
		t.Fatal(err)
	}
	if total != 5 || done != 5 || waitingLearn != 0 || waitingRecall != 0 {
		t.Fatalf("plan items total=%d done=%d waiting_learn=%d waiting_recall=%d", total, done, waitingLearn, waitingRecall)
	}
	for i := 1; i <= 5; i++ {
		var got int
		if err := r.Pool.QueryRow(ctx, `SELECT queue_rank FROM study_plan_items WHERE plan_id=$1 AND word_uid=$2`, plan.ID, fmt.Sprintf("w_%08d", i)).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != i {
			t.Fatalf("word %d queue_rank=%d, want %d (no append/refill)", i, got, i)
		}
	}
	var userWords, skippedWords, fsrsWords int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE skipped_at IS NOT NULL), count(*) FILTER (WHERE fsrs_state IS NOT NULL OR next_review_at IS NOT NULL) FROM user_words WHERE user_id=$1`, userID).Scan(&userWords, &skippedWords, &fsrsWords); err != nil {
		t.Fatal(err)
	}
	if userWords != 5 || skippedWords != 5 || fsrsWords != 0 {
		t.Fatalf("user_words total=%d skipped=%d with-fsrs=%d", userWords, skippedWords, fsrsWords)
	}
	// Permanently skipped words never appear as review candidates and remain
	// unavailable to the next day's new-word draw.
	for _, cutoff := range []time.Time{domain.TomorrowStartUTC(now, loc), now.AddDate(0, 0, 7)} {
		ids, err := r.StudyReviewCandidates(ctx, r.Pool, userID, cutoff, 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) != 0 {
			t.Fatalf("review candidates at %v = %v, want none", cutoff, ids)
		}
	}
	unavailable, err := r.StudyUnavailableWordUIDs(ctx, r.Pool, userID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if !unavailable[fmt.Sprintf("w_%08d", i)] {
			t.Fatalf("w_%08d missing from unavailable set %v", i, unavailable)
		}
	}
}

func TestStudyQuickKnownRejectsGuardsWithoutWrites(t *testing.T) {
	r, s, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	date := domain.LocalDate(now, loc)
	op := "bbbbbbbb-bbbb-4bbb-8bbb-000000000001"

	_, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", op)
	wantAPIError(t, err, 10002, 409)

	plan := seedStudyPlan(t, r, userID, date, 5, 0, 5, []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindNew, State: domain.StateWaitingRecall, QueueRank: 1},
	})
	_, err = s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", op)
	wantAPIError(t, err, 10002, 409)

	var attempts, userWords int
	if err := r.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM study_attempts WHERE user_id=$1), (SELECT count(*) FROM user_words WHERE user_id=$1)`, userID).Scan(&attempts, &userWords); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 || userWords != 0 {
		t.Fatalf("wrong-state request wrote attempts=%d user_words=%d", attempts, userWords)
	}

	if _, err := r.Pool.Exec(ctx, `UPDATE study_plan_items SET state='waiting_learn' WHERE plan_id=$1 AND word_uid=$2`, plan.ID, "w_00000001"); err != nil {
		t.Fatal(err)
	}
	// Simulate a word that was already skipped by an older entry point: even a
	// waiting new-word item must not overwrite the one user_words record.
	if _, err := r.Pool.Exec(ctx, `INSERT INTO user_words(user_id, word_uid, skipped_at) VALUES($1,$2,$3)`, userID, "w_00000001", now); err != nil {
		t.Fatal(err)
	}
	_, err = s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", op)
	wantAPIError(t, err, 10002, 409)
	var state string
	if err := r.Pool.QueryRow(ctx, `SELECT state FROM study_plan_items WHERE plan_id=$1 AND word_uid=$2`, plan.ID, "w_00000001").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != domain.StateWaitingLearn {
		t.Fatalf("existing user_words request changed item state to %q", state)
	}
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatalf("existing user_words request wrote attempts=%d err=%v", attempts, err)
	}
}

func TestStudyQuickKnownConcurrentSingleAcceptance(t *testing.T) {
	r, s, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, r, userID, "")
	date := domain.LocalDate(now, time.FixedZone("Asia/Shanghai", 8*3600))
	plan := seedStudyPlan(t, r, userID, date, 5, 0, 5, []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 1},
		{WordUID: "w_00000002", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 2},
	})
	ops := []string{"cccccccc-cccc-4ccc-8ccc-000000000001", "cccccccc-cccc-4ccc-8ccc-000000000002"}
	type outcome struct {
		view StudyView
		err  error
	}
	start := make(chan struct{})
	results := make(chan outcome, len(ops))
	var wg sync.WaitGroup
	for _, op := range ops {
		wg.Add(1)
		go func(op string) {
			defer wg.Done()
			<-start
			view, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", op)
			results <- outcome{view: view, err: err}
		}(op)
	}
	close(start)
	wg.Wait()
	close(results)
	var views []StudyView
	var failures []error
	for out := range results {
		if out.err != nil {
			failures = append(failures, out.err)
		} else {
			views = append(views, out.view)
		}
	}
	if len(views) != 1 || len(failures) != 1 {
		t.Fatalf("concurrent outcomes: views=%d errors=%v", len(views), failures)
	}
	wantAPIError(t, failures[0], 10002, 409)
	if views[0].RememberedCount != 1 || views[0].CurrentHead == nil || views[0].CurrentHead.WordID != "w_00000002" || views[0].CurrentHead.Stage != domain.StageLearn {
		t.Fatalf("winning view=%+v", views[0])
	}
	var attempts, skipped, rank int
	var state string
	if err := r.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM study_attempts WHERE user_id=$1), (SELECT count(*) FROM user_words WHERE user_id=$1 AND skipped_at IS NOT NULL), (SELECT queue_rank FROM study_plan_items WHERE plan_id=$2 AND word_uid='w_00000001')`, userID, plan.ID).Scan(&attempts, &skipped, &rank); err != nil {
		t.Fatal(err)
	}
	if err := r.Pool.QueryRow(ctx, `SELECT state FROM study_plan_items WHERE plan_id=$1 AND word_uid='w_00000001'`, plan.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || skipped != 1 || state != domain.StateDoneRemembered || rank != 1 {
		t.Fatalf("after concurrent requests attempts=%d skipped=%d state=%q rank=%d", attempts, skipped, state, rank)
	}
	winner, loser := "", ""
	for _, op := range ops {
		var exists bool
		if err := r.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM study_attempts WHERE user_id=$1 AND operation_id=$2::uuid)`, userID, op).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			winner = op
		} else {
			loser = op
		}
	}
	if winner == "" || loser == "" {
		t.Fatalf("winner=%q loser=%q", winner, loser)
	}
	replay, err := s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", winner)
	if err != nil || !reflect.DeepEqual(replay, views[0]) {
		t.Fatalf("winner replay=%+v err=%v want=%+v", replay, err, views[0])
	}
	_, err = s.SubmitStudyQuickKnown(ctx, userID, "w_00000001", loser)
	wantAPIError(t, err, 10002, 409)
	if err := r.Pool.QueryRow(ctx, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts after replay=%d err=%v", attempts, err)
	}
}

func TestStudyQuickKnownSkippedWordNotRedrawnNextDay(t *testing.T) {
	r, _, now := openStudyIntegration(t)
	ctx := context.Background()
	userID := uniqueStudyUser()
	bookUID := fmt.Sprintf("b_qknext%d", userID%100000000)
	cleanupStudyUser(t, r, userID, bookUID)
	words := []string{"w_00000001", "w_00000002", "w_00000003", "w_00000004", "w_00000005", "w_00000006"}
	if _, err := r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "quick known next day", "test", 1, words, len(words)); err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/auth/token":
			_, _ = io.WriteString(w, `{"code":0,"data":{"access_token":"test-token","expires_in":900,"scope":"test"}}`)
		case strings.HasPrefix(r.URL.Path, "/users/internal/settings/"):
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"daily_remember_limit":5,"current_book_uid":%q,"hint_enabled":true,"fsrs_model_kind":"universal"}}`, bookUID)
		case r.URL.Path == "/words/internal/batch":
			var req struct {
				WordIDs []string `json:"word_ids"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			type word struct {
				WordID   string `json:"word_id"`
				FreqBand int    `json:"freq_band"`
			}
			items := make([]word, 0, len(req.WordIDs))
			for _, id := range req.WordIDs {
				items = append(items, word{WordID: id, FreqBand: 1})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"items": items, "missing": []string{}}})
		default:
			http.NotFound(w, r)
		}
	})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	tokenClient := auth.NewTokenClient(ts.URL+"/auth/token", "srs-test", "secret")
	s := New(r, clients.New(ts.URL, ts.URL, ts.URL, tokenClient), config.Config{DefaultTZ: "Asia/Shanghai", DefaultDailyRememberLimit: 20, ExportMaxPageSize: 1000}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	current := now
	s.Now = func() time.Time { return current }

	first, err := s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if first.CurrentHead == nil || first.CurrentHead.Stage != domain.StageLearn || first.InitialNewCount != 5 {
		t.Fatalf("day-one view=%+v", first)
	}
	skipped := first.CurrentHead.WordID
	view, err := s.SubmitStudyQuickKnown(ctx, userID, skipped, "dddddddd-dddd-4ddd-8ddd-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if view.RememberedCount != 1 {
		t.Fatalf("after quick-known view=%+v", view)
	}

	current = now.Add(24 * time.Hour)
	next, err := s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if next.PlanUID == nil || first.PlanUID == nil || *next.PlanUID == *first.PlanUID {
		t.Fatalf("day two reused the day one plan: first=%+v next=%+v", first, next)
	}
	nextDate := domain.LocalDate(current, time.FixedZone("Asia/Shanghai", 8*3600))
	if next.LocalDate != nextDate || next.InitialNewCount != 5 || next.InitialReviewCount != 0 {
		t.Fatalf("day two view=%+v want date=%s", next, nextDate)
	}
	var total, skippedInPlan int
	if err := r.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE i.word_uid=$3) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id WHERE p.user_id=$1 AND p.local_date=$2::date`,
		userID, next.LocalDate, skipped).Scan(&total, &skippedInPlan); err != nil {
		t.Fatal(err)
	}
	if total != 5 || skippedInPlan != 0 {
		t.Fatalf("day-two items=%d skipped-word-count=%d skipped=%s", total, skippedInPlan, skipped)
	}
}
