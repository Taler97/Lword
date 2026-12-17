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
