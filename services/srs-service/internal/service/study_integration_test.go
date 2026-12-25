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
	"sync/atomic"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/config"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

// These tests require a real PostgreSQL database with the unified-study
// migration applied. They are opt-in because SQL constraints, row locks and
// transaction boundaries are part of the accepted design.
type studyHarness struct {
	r *repo.Repo
	s *Service

	mu               sync.Mutex
	now              time.Time
	dailyLimit       int
	bookUID          string
	computeCalls     [][]clients.ComputeBatchItem
	bandCalls        [][]string
	failCompute      bool
	wordFail         bool
	failSetBook      bool
	nextIntervalDays int
	newStability     float64
	newDifficulty    float64

	settingsCalls  int
	setBookCalls   int
	wordBatchCalls int
	wordBandCalls  int
	wordDetails    map[string]map[string]any
	missingWord    map[string]bool
}

func writeStudyEnvelope(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
}

func newStudyHarness(t *testing.T, now time.Time) *studyHarness {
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
	h := &studyHarness{r: r, now: now, dailyLimit: 5, nextIntervalDays: 3, newStability: 5.5, newDifficulty: 4.2,
		wordDetails: map[string]map[string]any{}, missingWord: map[string]bool{}}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == "/auth/token":
			writeStudyEnvelope(w, map[string]any{"access_token": "test-token", "expires_in": 900, "scope": "test"})
		case req.URL.Path == "/users/me/settings" && req.Method == http.MethodPut:
			var body struct {
				CurrentBookUID string `json:"current_book_uid"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			h.mu.Lock()
			h.setBookCalls++
			fail := h.failSetBook
			if !fail {
				h.bookUID = body.CurrentBookUID
			}
			h.mu.Unlock()
			if fail {
				http.Error(w, "settings unavailable", 503)
				return
			}
			writeStudyEnvelope(w, nil)
		case strings.HasPrefix(req.URL.Path, "/users/internal/settings/"):
			h.mu.Lock()
			h.settingsCalls++
			limit, book := h.dailyLimit, h.bookUID
			h.mu.Unlock()
			data := map[string]any{"daily_remember_limit": limit, "hint_enabled": true, "fsrs_model_kind": "universal"}
			if book != "" {
				data["current_book_uid"] = book
			}
			writeStudyEnvelope(w, data)
		case req.URL.Path == "/words/internal/batch":
			var body struct {
				WordIDs []string `json:"word_ids"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			h.mu.Lock()
			h.wordBatchCalls++
			if h.wordFail {
				h.mu.Unlock()
				http.Error(w, "word unavailable", 503)
				return
			}
			items := make([]map[string]any, 0, len(body.WordIDs))
			for _, id := range body.WordIDs {
				if h.missingWord[id] {
					continue
				}
				item, ok := h.wordDetails[id]
				if !ok {
					item = map[string]any{"word_id": id, "lemma": "word " + id, "phonetic_uk": "/" + id + "/",
						"phonetic_us": "/" + id + "/", "pos": "n.", "gloss_zh": "释义", "freq_band": 1}
				}
				items = append(items, item)
			}
			h.mu.Unlock()
			writeStudyEnvelope(w, map[string]any{"items": items, "missing": []string{}})
		case req.URL.Path == "/words/internal/freq-bands":
			var body struct {
				WordIDs []string `json:"word_ids"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			h.mu.Lock()
			h.bandCalls = append(h.bandCalls, append([]string(nil), body.WordIDs...))
			h.wordBandCalls++
			if h.wordFail {
				h.mu.Unlock()
				http.Error(w, "word unavailable", 503)
				return
			}
			items := make([]map[string]any, 0, len(body.WordIDs))
			missing := make([]string, 0)
			for _, id := range body.WordIDs {
				if h.missingWord[id] {
					missing = append(missing, id)
					continue
				}
				band := any(1)
				if item, ok := h.wordDetails[id]; ok {
					band = item["freq_band"]
				}
				items = append(items, map[string]any{"word_id": id, "freq_band": band})
			}
			h.mu.Unlock()
			writeStudyEnvelope(w, map[string]any{"items": items, "missing": missing})
		case req.URL.Path == "/train/fsrs/compute-batch":
			var body clients.ComputeBatchRequest
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			h.mu.Lock()
			h.computeCalls = append(h.computeCalls, append([]clients.ComputeBatchItem(nil), body.Items...))
			fail, nextDays := h.failCompute, h.nextIntervalDays
			stability, difficulty := h.newStability, h.newDifficulty
			h.mu.Unlock()
			if fail {
				http.Error(w, "compute failed", 500)
				return
			}
			results := make([]map[string]any, 0, len(body.Items))
			for _, it := range body.Items {
				results = append(results, map[string]any{"item_id": it.ItemID, "next_interval_days": nextDays,
					"new_stability": stability, "new_difficulty": difficulty, "retrievability": nil})
			}
			writeStudyEnvelope(w, map[string]any{"model_kind": "universal", "params_version": "test-v1", "results": results})
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(ts.Close)
	tokenClient := auth.NewTokenClient(ts.URL+"/auth/token", "srs-test", "secret")
	h.s = New(r, clients.New(ts.URL, ts.URL, ts.URL, tokenClient), config.Config{DefaultTZ: "Asia/Shanghai", DefaultDailyRememberLimit: 20, ExportMaxPageSize: 1000}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.s.Now = func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.now
	}
	return h
}

func (h *studyHarness) setNow(v time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = v
}

func (h *studyHarness) setFailCompute(v bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failCompute = v
}

func (h *studyHarness) setWordFail(v bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wordFail = v
}

func (h *studyHarness) computeCallsSnapshot() [][]clients.ComputeBatchItem {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([][]clients.ComputeBatchItem, len(h.computeCalls))
	for i := range h.computeCalls {
		out[i] = append([]clients.ComputeBatchItem(nil), h.computeCalls[i]...)
	}
	return out
}

func (h *studyHarness) computeCallCount() int { return len(h.computeCallsSnapshot()) }

func (h *studyHarness) bandCallsSnapshot() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([][]string, len(h.bandCalls))
	for i := range h.bandCalls {
		out[i] = append([]string(nil), h.bandCalls[i]...)
	}
	return out
}

func (h *studyHarness) lastComputeBatch() []clients.ComputeBatchItem {
	calls := h.computeCallsSnapshot()
	if len(calls) == 0 {
		return nil
	}
	return calls[len(calls)-1]
}

var studyUserSeq atomic.Uint64

func uniqueStudyUser() int64 {
	return 800000000 + int64((uint64(time.Now().UnixNano())+studyUserSeq.Add(1)*1000003)%200000000)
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
		_, _ = r.Pool.Exec(ctx, `DELETE FROM notebook_entries WHERE user_id=$1`, userID)
		_, _ = r.Pool.Exec(ctx, `DELETE FROM user_words WHERE user_id=$1`, userID)
		if bookUID != "" {
			_, _ = r.Pool.Exec(ctx, `DELETE FROM books WHERE book_uid=$1`, bookUID)
		}
	})
}

func wordID(n int) string { return fmt.Sprintf("w_%08d", n) }

func studyOp(n int) string { return fmt.Sprintf("aaaaaaaa-aaaa-4aaa-8aaa-%012d", n) }

func waitingStudyItems(n int) []repo.StudyItem {
	items := make([]repo.StudyItem, 0, n)
	for i := 1; i <= n; i++ {
		items = append(items, repo.StudyItem{WordUID: wordID(i), State: domain.StateWaitingAnswer, QueueRank: i})
	}
	return items
}

func seedStudyPlan(t *testing.T, r *repo.Repo, userID int64, localDate, timezone string, plannedN int, items []repo.StudyItem) repo.StudyPlan {
	t.Helper()
	ctx := context.Background()
	planUID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	plan, inserted, err := r.InsertStudyPlan(ctx, r.Pool, repo.StudyPlan{PlanUID: planUID, UserID: userID, LocalDate: localDate,
		Timezone: timezone, BookUID: "b_testbook", PlannedN: plannedN})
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

func countStudyRows(t *testing.T, r *repo.Repo, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.Pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query failed: %v; query=%s", err, query)
	}
	return n
}

func TestStudyFullPlanSettlesOneBatchThenNextCloses(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, h.r, userID, "")
	plan := seedStudyPlan(t, h.r, userID, "2026-12-17", "Asia/Shanghai", 5, waitingStudyItems(8))

	today, err := h.s.StudyToday(ctx, userID)
	if err != nil || !today.HasPlan || today.TotalItems != 8 || today.AnsweredCount != 0 || today.Closed ||
		today.CurrentHead == nil || today.CurrentHead.WordID != wordID(1) || today.CurrentHead.Phase != domain.PhaseAnswer ||
		today.Timing.AnswerLimitMs != 10000 || today.Timing.KnownEasyBeforeMs != 2000 || today.Timing.KnownGoodBeforeMs != 5000 {
		t.Fatalf("initial today = %+v err=%v", today, err)
	}
	if h.computeCallCount() != 0 {
		t.Fatal("read should not compute")
	}

	answers := []struct {
		choice  string
		elapsed int
		rating  string
	}{
		{"known", 0, "easy"},
		{"known", 1999, "easy"},
		{"known", 2000, "good"},
		{"known", 4999, "good"},
		{"known", 5000, "hard"},
		{"known", 9999, "hard"},
		{"known", 10000, "easy"},
		{"unknown", 10000, "again"},
	}
	for i, answer := range answers {
		h.setNow(base.Add(time.Duration(i) * time.Minute))
		word := wordID(i + 1)
		view, err := h.s.StudyAnswer(ctx, userID, word, answer.choice, answer.elapsed, studyOp(i+1))
		if err != nil {
			t.Fatalf("answer[%d] word=%s choice=%s elapsed=%d: %v", i, word, answer.choice, answer.elapsed, err)
		}
		if view.AnsweredCount != i+1 || view.Closed || view.CurrentHead == nil || view.CurrentHead.WordID != word || view.CurrentHead.Phase != domain.PhaseDetail {
			t.Fatalf("answer view[%d] = %+v", i, view)
		}
		var gotRating string
		if err := h.r.Pool.QueryRow(ctx, `SELECT rating FROM study_attempts WHERE user_id=$1 AND operation_id=$2::uuid`, userID, studyOp(i+1)).Scan(&gotRating); err != nil {
			t.Fatal(err)
		}
		if gotRating != answer.rating {
			t.Fatalf("rating[%d] = %q, want %q", i, gotRating, answer.rating)
		}
		if i < len(answers)-1 {
			if got := h.computeCallCount(); got != 0 {
				t.Fatalf("compute called before final answer: %d", got)
			}
			next, err := h.s.StudyNext(ctx, userID, word)
			if err != nil {
				t.Fatalf("next after answer[%d]: %v", i, err)
			}
			if next.Closed || next.AnsweredCount != i+1 || next.CurrentHead == nil ||
				next.CurrentHead.WordID != wordID(i+2) || next.CurrentHead.Phase != domain.PhaseAnswer {
				t.Fatalf("next view after answer[%d] = %+v", i, next)
			}
			if got := h.computeCallCount(); got != 0 {
				t.Fatalf("next called compute before final answer: %d", got)
			}
		} else if got := h.computeCallCount(); got != 1 {
			t.Fatalf("final answer should trigger exactly one compute call, got %d", got)
		}
	}

	calls := h.computeCallsSnapshot()
	if len(calls) != 1 || len(calls[0]) != len(answers) {
		t.Fatalf("compute calls = %d, batch = %v", len(calls), calls)
	}
	for i, it := range calls[0] {
		if it.ItemID != studyOp(i+1) || it.WordID != wordID(i+1) || it.Rating != answers[i].rating || it.HintLevel != "none" {
			t.Fatalf("batch[%d] identity = %+v", i, it)
		}
		wantReviewedAt := base.Add(time.Duration(i) * time.Minute).UTC().Format(time.RFC3339Nano)
		if it.ReviewedAt != wantReviewedAt {
			t.Fatalf("batch[%d].reviewed_at = %q want %q", i, it.ReviewedAt, wantReviewedAt)
		}
		if it.ElapsedDays != nil || it.Stability != nil || it.Difficulty != nil {
			t.Fatalf("first_recall batch[%d] should omit FSRS prior state: %+v", i, it)
		}
	}

	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 8 {
		t.Fatalf("review_records = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NOT NULL AND stage='first_recall'`, userID); got != 8 {
		t.Fatalf("settled attempts = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records rr JOIN study_attempts a ON a.review_record_id=rr.id WHERE a.user_id=$1 AND rr.reviewed_at=a.created_at`, userID); got != 8 {
		t.Fatalf("reviewed_at must equal answer-time created_at, matches = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1 AND hint_level='none'`, userID); got != 8 {
		t.Fatalf("hint_level none rows = %d", got)
	}
	var nextReview time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT min(next_review_at) FROM user_words WHERE user_id=$1 AND fsrs_state IS NOT NULL AND skipped_at IS NULL`, userID).Scan(&nextReview); err != nil {
		t.Fatal(err)
	}
	wantNext := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	if !nextReview.UTC().Equal(wantNext) {
		t.Fatalf("next_review_at = %v want %v", nextReview, wantNext)
	}
	ratings := map[string]int{}
	rows, err := h.r.Pool.Query(ctx, `SELECT rating, count(*) FROM review_records WHERE user_id=$1 GROUP BY rating`, userID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			t.Fatal(err)
		}
		ratings[r] = n
	}
	rows.Close()
	wantRatings := map[string]int{"easy": 3, "good": 2, "hard": 2, "again": 1}
	if !reflect.DeepEqual(ratings, wantRatings) {
		t.Fatalf("ratings = %v want %v", ratings, wantRatings)
	}

	closedView, err := h.s.StudyNext(ctx, userID, wordID(8))
	if err != nil || !closedView.Closed || closedView.CurrentHead != nil || closedView.AnsweredCount != 8 {
		t.Fatalf("next on last item = %+v err=%v", closedView, err)
	}
	if h.computeCallCount() != 1 {
		t.Fatal("next must not compute")
	}
	replayed, err := h.s.StudyAnswer(ctx, userID, wordID(8), "unknown", 10000, studyOp(8))
	if err != nil || !reflect.DeepEqual(replayed, closedView) {
		t.Fatalf("replay after close = %+v err=%v want %+v", replayed, err, closedView)
	}
	_, err = h.s.StudyAnswer(ctx, userID, wordID(8), "unknown", 9999, studyOp(8))
	wantAPIError(t, err, 10002, 409)
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID); got != 8 {
		t.Fatalf("replay/conflict changed attempts: %d", got)
	}
	if h.computeCallCount() != 1 {
		t.Fatal("replay/conflict should not compute")
	}
	_ = plan
}

func TestStudyInstantPermanentlySkipsCountsAndQuickKnownList(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, h.r, userID, "")
	plan := seedStudyPlan(t, h.r, userID, "2026-12-17", "Asia/Shanghai", 5, waitingStudyItems(5))
	// w_00000002 was already a learned review word. instant must turn exactly
	// this row into its empty skipped shape but keep book_uid and created_at.
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,book_uid)
		VALUES($1,$2,'review',4.5,6.2,$3,$4,4,2,'good',3,1,'familiar','b_keep')`, userID, wordID(2),
		time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC), time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var preCreated time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT created_at FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, wordID(2)).Scan(&preCreated); err != nil {
		t.Fatal(err)
	}

	// A non-head request is rejected before writing and does not consume its
	// operation_id.
	_, err := h.s.StudyAnswer(ctx, userID, wordID(2), "instant", 0, studyOp(90))
	wantAPIError(t, err, 10002, 409)
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("rejected non-head wrote attempts: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM user_words WHERE user_id=$1 AND skipped_at IS NOT NULL`, userID); got != 0 {
		t.Fatalf("rejected non-head skipped rows: %d", got)
	}

	first, err := h.s.StudyAnswer(ctx, userID, wordID(1), "instant", 0, studyOp(90))
	if err != nil {
		t.Fatalf("same op should be usable for the head: %v", err)
	}
	if first.AnsweredCount != 1 || first.Closed || first.CurrentHead == nil || first.CurrentHead.WordID != wordID(1) || first.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("first instant view = %+v", first)
	}
	var stage string
	var rating, choice *string
	var elapsed *int
	var reviewRecordID *int64
	if err := h.r.Pool.QueryRow(ctx, `SELECT stage, rating, choice, elapsed_ms, review_record_id FROM study_attempts WHERE user_id=$1`, userID).Scan(&stage, &rating, &choice, &elapsed, &reviewRecordID); err != nil {
		t.Fatal(err)
	}
	if stage != domain.StageQuickKnown || rating != nil || choice == nil || *choice != "instant" || elapsed == nil || *elapsed != 0 || reviewRecordID != nil {
		t.Fatalf("instant attempt stage=%q rating=%v choice=%v elapsed=%v review_record=%v", stage, rating, choice, elapsed, reviewRecordID)
	}
	var skipped1 time.Time
	var empty bool
	if err := h.r.Pool.QueryRow(ctx, `SELECT skipped_at, skipped_at IS NOT NULL AND fsrs_state IS NULL AND stability IS NULL AND difficulty IS NULL
		AND next_review_at IS NULL AND last_review_at IS NULL AND review_count=0 AND lapse_count=0 AND last_rating IS NULL
		AND consecutive_correct_no_hint=0 AND total_hints=0 AND mastery IS NULL AND initial_self_eval IS NULL AND book_uid=$3
		FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, wordID(1), plan.BookUID).Scan(&skipped1, &empty); err != nil {
		t.Fatal(err)
	}
	if !empty || !skipped1.UTC().Equal(base) {
		t.Fatalf("skipped word 1 at=%v empty=%v", skipped1, empty)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("instant called compute: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("instant wrote review_records: %d", got)
	}

	next, err := h.s.StudyNext(ctx, userID, wordID(1))
	if err != nil || next.AnsweredCount != 1 || next.Closed || next.CurrentHead == nil || next.CurrentHead.WordID != wordID(2) || next.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("next after instant = %+v err=%v", next, err)
	}
	h.setNow(base.Add(time.Minute))
	second, err := h.s.StudyAnswer(ctx, userID, wordID(2), "instant", 10000, studyOp(2))
	if err != nil || second.AnsweredCount != 2 || second.CurrentHead == nil || second.CurrentHead.WordID != wordID(2) || second.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("second instant = %+v err=%v", second, err)
	}
	var afterCreated time.Time
	var afterBook string
	var skipped2 time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT created_at, book_uid, skipped_at, skipped_at IS NOT NULL AND fsrs_state IS NULL AND stability IS NULL AND difficulty IS NULL
		AND next_review_at IS NULL AND last_review_at IS NULL AND review_count=0 AND lapse_count=0 AND last_rating IS NULL
		AND consecutive_correct_no_hint=0 AND total_hints=0 AND mastery IS NULL AND initial_self_eval IS NULL
		FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, wordID(2)).Scan(&afterCreated, &afterBook, &skipped2, &empty); err != nil {
		t.Fatal(err)
	}
	if !empty || afterBook != "b_keep" || !afterCreated.Equal(preCreated) || !skipped2.UTC().Equal(base.Add(time.Minute)) {
		t.Fatalf("existing learnt word after instant: empty=%v book=%q created=%v (was %v) skipped=%v", empty, afterBook, afterCreated, preCreated, skipped2)
	}

	next, err = h.s.StudyNext(ctx, userID, wordID(2))
	if err != nil || next.CurrentHead == nil || next.CurrentHead.WordID != wordID(3) {
		t.Fatalf("next after second instant = %+v err=%v", next, err)
	}
	for i := 3; i <= 5; i++ {
		h.setNow(base.Add(time.Duration(i-1) * time.Minute))
		view, err := h.s.StudyAnswer(ctx, userID, wordID(i), "instant", 10000, studyOp(i))
		if err != nil {
			t.Fatalf("instant %d: %v", i, err)
		}
		if view.AnsweredCount != i || view.Closed || view.CurrentHead == nil || view.CurrentHead.WordID != wordID(i) || view.CurrentHead.Phase != domain.PhaseDetail {
			t.Fatalf("instant view %d = %+v", i, view)
		}
		if i < 5 {
			view, err = h.s.StudyNext(ctx, userID, wordID(i))
			if err != nil || view.CurrentHead == nil || view.CurrentHead.WordID != wordID(i+1) {
				t.Fatalf("next after instant %d = %+v err=%v", i, view, err)
			}
		}
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("all-instant plan called compute: %d", got)
	}
	closed, err := h.s.StudyNext(ctx, userID, wordID(5))
	if err != nil || !closed.Closed || closed.CurrentHead != nil || closed.AnsweredCount != 5 {
		t.Fatalf("all-instant closed = %+v err=%v", closed, err)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND stage='quick_known' AND rating IS NULL AND choice='instant' AND review_record_id IS NULL`, userID); got != 5 {
		t.Fatalf("quick_known attempts = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("all-instant review_records = %d", got)
	}
	ids, err := h.r.StudyReviewCandidates(ctx, h.r.Pool, userID, base.AddDate(0, 0, 7), 50)
	if err != nil || len(ids) != 0 {
		t.Fatalf("skipped words returned as review candidates: %v err=%v", ids, err)
	}

	// The read-only 秒杀名单 is newest-first, joins word refs, and tolerates a
	// missing word-service batch item as word:null.
	h.mu.Lock()
	h.wordDetails[wordID(5)] = map[string]any{"word_id": wordID(5), "lemma": "five", "phonetic_uk": "/faiv-uk/", "phonetic_us": "/faiv-us/", "pos": "num.", "gloss_zh": "五", "freq_band": 1}
	h.wordDetails[wordID(1)] = map[string]any{"word_id": wordID(1), "lemma": "one", "phonetic_uk": "/wʌn-uk/", "phonetic_us": "/wʌn-us/", "pos": "num.", "gloss_zh": "一", "freq_band": 1}
	h.missingWord[wordID(4)] = true
	h.mu.Unlock()
	list, err := h.s.QuickKnownList(ctx, userID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 5 || list.Page != 1 || list.PageSize != 2 || len(list.Items) != 2 || list.Items[0].WordID != wordID(5) || list.Items[1].WordID != wordID(4) {
		t.Fatalf("quick-known page1 = %+v", list)
	}
	if list.Items[0].SkippedAt != "2026-12-17T10:04:00.000Z" {
		t.Fatalf("skipped_at iso = %q", list.Items[0].SkippedAt)
	}
	w := list.Items[0].Word
	if w == nil || w.WordID != wordID(5) || w.Lemma != "five" || w.PhoneticUK == nil || *w.PhoneticUK != "/faiv-uk/" || w.PhoneticUS == nil || *w.PhoneticUS != "/faiv-us/" || w.Pos == nil || *w.Pos != "num." || w.GlossZh == nil || *w.GlossZh != "五" {
		t.Fatalf("quick-known word ref = %+v", w)
	}
	if list.Items[1].Word != nil {
		t.Fatalf("missing word should be null: %+v", list.Items[1].Word)
	}
	page3, err := h.s.QuickKnownList(ctx, userID, 3, 2)
	if err != nil || page3.Total != 5 || len(page3.Items) != 1 || page3.Items[0].WordID != wordID(1) || page3.Items[0].Word == nil || page3.Items[0].Word.Lemma != "one" {
		t.Fatalf("quick-known page3 = %+v err=%v", page3, err)
	}
	emptyPage, err := h.s.QuickKnownList(ctx, userID, 99, 20)
	if err != nil || emptyPage.Total != 5 || len(emptyPage.Items) != 0 {
		t.Fatalf("quick-known empty page = %+v err=%v", emptyPage, err)
	}
	_, err = h.s.QuickKnownList(ctx, userID, 0, 20)
	wantAPIError(t, err, 10001, 400)
	_, err = h.s.QuickKnownList(ctx, userID, 1, 101)
	wantAPIError(t, err, 10001, 400)

	h.setWordFail(true)
	_, err = h.s.QuickKnownList(ctx, userID, 1, 20)
	wantAPIError(t, err, 90002, 503)
	h.setWordFail(false)
}

func TestStudyFailedFinalSettlementRollsBackWholeAnswerThenRetrySucceeds(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, h.r, userID, "")
	seedStudyPlan(t, h.r, userID, "2026-12-17", "Asia/Shanghai", 5, waitingStudyItems(3))

	if _, err := h.s.StudyAnswer(ctx, userID, wordID(1), "known", 500, studyOp(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.StudyNext(ctx, userID, wordID(1)); err != nil {
		t.Fatal(err)
	}
	h.setNow(base.Add(time.Minute))
	if _, err := h.s.StudyAnswer(ctx, userID, wordID(2), "unknown", 100, studyOp(2)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.StudyNext(ctx, userID, wordID(2)); err != nil {
		t.Fatal(err)
	}
	if h.computeCallCount() != 0 {
		t.Fatal("partial plan should not compute")
	}

	h.setNow(base.Add(2 * time.Minute))
	h.setFailCompute(true)
	beforeCalls := h.computeCallCount()
	_, err := h.s.StudyAnswer(ctx, userID, wordID(3), "known", 1500, studyOp(3))
	wantAPIError(t, err, 90002, 503)
	if h.computeCallCount() <= beforeCalls {
		t.Fatal("failed last answer should have attempted compute")
	}
	// The whole last answer transaction rolled back: its attempt/state/count
	// and settlement are all absent. Earlier accepted answers stay pending.
	today, err := h.s.StudyToday(ctx, userID)
	if err != nil || today.AnsweredCount != 2 || today.Closed || today.CurrentHead == nil || today.CurrentHead.WordID != wordID(3) || today.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("view after failed settlement = %+v err=%v", today, err)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1`, userID); got != 2 {
		t.Fatalf("attempts after rollback = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND operation_id=$2::uuid`, userID, studyOp(3)); got != 0 {
		t.Fatalf("failed operation left attempt row: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE word_uid=$2 AND state='waiting_answer' AND plan_id=(SELECT id FROM study_plans WHERE user_id=$1)`, userID, wordID(3)); got != 1 {
		t.Fatal("failed answer did not restore item state")
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("failed settlement wrote review_records: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND choice IN ('unknown','known') AND review_record_id IS NULL`, userID); got != 2 {
		t.Fatalf("earlier pending count after rollback = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM user_words WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("failed settlement wrote user_words: %d", got)
	}

	// Failure did not reserve the operation_id; retry the exact payload once
	// compute is available and settle all three pending answers in one batch.
	h.setFailCompute(false)
	view, err := h.s.StudyAnswer(ctx, userID, wordID(3), "known", 1500, studyOp(3))
	if err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
	if view.AnsweredCount != 3 || view.Closed || view.CurrentHead == nil || view.CurrentHead.WordID != wordID(3) || view.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("retry view = %+v", view)
	}
	batch := h.lastComputeBatch()
	if len(batch) != 3 || batch[0].ItemID != studyOp(1) || batch[1].ItemID != studyOp(2) || batch[2].ItemID != studyOp(3) {
		t.Fatalf("retry batch = %+v", batch)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 3 {
		t.Fatalf("review_records after retry = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NOT NULL`, userID); got != 3 {
		t.Fatalf("settled attempts after retry = %d", got)
	}
	closed, err := h.s.StudyNext(ctx, userID, wordID(3))
	if err != nil || !closed.Closed || closed.AnsweredCount != 3 {
		t.Fatalf("closed after retry = %+v err=%v", closed, err)
	}
}

func TestStudyMidnightSweeperSettlesOnlyCompletedSubbatch(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, h.r, userID, "")
	plan := seedStudyPlan(t, h.r, userID, "2026-12-17", "Asia/Shanghai", 5, waitingStudyItems(3))

	if _, err := h.s.StudyAnswer(ctx, userID, wordID(1), "known", 500, studyOp(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.StudyNext(ctx, userID, wordID(1)); err != nil {
		t.Fatal(err)
	}
	h.setNow(base.Add(time.Minute))
	if _, err := h.s.StudyAnswer(ctx, userID, wordID(2), "unknown", 100, studyOp(2)); err != nil {
		t.Fatal(err)
	}
	// The second answer remains in showing_detail at midnight: it must be
	// settled and become done with the rest of the completed sub-batch.
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("partial plan before midnight computed: %d", got)
	}

	before := time.Date(2026, 12, 17, 15, 59, 59, 0, time.UTC)
	h.setNow(before)
	if err := h.s.SweepDueStudy(ctx, before); err != nil {
		t.Fatalf("sweep before due: %v", err)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("sweep before local midnight computed: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatal("before due wrote records")
	}

	due := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	h.setNow(due)
	h.setFailCompute(true)
	callsBeforeFail := h.computeCallCount()
	if err := h.s.SweepDueStudy(ctx, due); err == nil {
		t.Fatal("sweep with compute down should fail")
	}
	if h.computeCallCount() <= callsBeforeFail {
		t.Fatal("failed sweep did not attempt compute")
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("failed sweep wrote records: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND choice IN ('unknown','known') AND review_record_id IS NULL`, userID); got != 2 {
		t.Fatalf("failed sweep cleared pending: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=$1 AND state='showing_detail'`, plan.ID); got != 1 {
		t.Fatalf("failed sweep changed showing_detail count: %d", got)
	}

	h.setFailCompute(false)
	beforeSuccess := h.computeCallCount()
	if err := h.s.SweepDueStudy(ctx, due); err != nil {
		t.Fatalf("successful sweep: %v", err)
	}
	if h.computeCallCount() != beforeSuccess+1 {
		t.Fatal("successful sweep should make one compute call")
	}
	batch := h.lastComputeBatch()
	if len(batch) != 2 || batch[0].WordID != wordID(1) || batch[1].WordID != wordID(2) {
		t.Fatalf("sweeper batch = %+v", batch)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 2 {
		t.Fatalf("review_records after sweep = %d", got)
	}
	items, err := h.r.ListStudyItems(ctx, h.r.Pool, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	gotStates := []string{items[0].State, items[1].State, items[2].State}
	if !reflect.DeepEqual(gotStates, []string{domain.StateDone, domain.StateDone, domain.StateWaitingAnswer}) {
		t.Fatalf("item states after sweep = %v", gotStates)
	}
	view := presentStudyView(plan, items)
	if view.AnsweredCount != 2 || view.Closed || view.CurrentHead == nil || view.CurrentHead.WordID != wordID(3) || view.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("view after partial sweep = %+v", view)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, wordID(3)); got != 0 {
		t.Fatalf("unanswered item fabricated user_words: %d", got)
	}

	beforeRepeat := h.computeCallCount()
	h.setNow(due.Add(time.Hour))
	if err := h.s.SweepDueStudy(ctx, due.Add(time.Hour)); err != nil {
		t.Fatalf("repeat sweep: %v", err)
	}
	if h.computeCallCount() != beforeRepeat {
		t.Fatal("repeat sweep computed cleared pending batch again")
	}
}

func TestStudyMidnightSweeperSkipsZeroProgressAndUsesPlanTimezone(t *testing.T) {
	ctx := context.Background()
	userA := uniqueStudyUser()
	userB := uniqueStudyUser()
	h := newStudyHarness(t, time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC))
	cleanupStudyUser(t, h.r, userA, "")
	cleanupStudyUser(t, h.r, userB, "")

	// Zero answers: a due plan has no pending rows, so no empty compute call.
	zeroPlan := seedStudyPlan(t, h.r, userA, "2026-12-17", "Asia/Shanghai", 5, waitingStudyItems(2))
	// A Los Angeles plan is not due at Shanghai's midnight.
	h.setNow(time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC))
	laPlan := seedStudyPlan(t, h.r, userB, "2026-12-17", "America/Los_Angeles", 5, waitingStudyItems(2))
	if _, err := h.s.StudyAnswer(ctx, userB, wordID(1), "known", 100, studyOp(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.StudyNext(ctx, userB, wordID(1)); err != nil {
		t.Fatal(err)
	}
	shDue := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	h.setNow(shDue)
	if err := h.s.SweepDueStudy(ctx, shDue); err != nil {
		t.Fatalf("sweep at Shanghai midnight: %v", err)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("zero-progress or wrong-timezone plan computed: %d", got)
	}
	items, err := h.r.ListStudyItems(ctx, h.r.Pool, zeroPlan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].State != domain.StateWaitingAnswer || items[1].State != domain.StateWaitingAnswer {
		t.Fatalf("zero-progress states changed: %+v", items)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NOT NULL`, userB); got != 0 {
		t.Fatal("LA plan settled before its own midnight")
	}

	laBefore := time.Date(2026, 12, 18, 7, 59, 59, 0, time.UTC)
	if err := h.s.SweepDueStudy(ctx, laBefore); err != nil {
		t.Fatalf("LA sweep before due: %v", err)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("LA plan computed before local midnight: %d", got)
	}
	laDue := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	if err := h.s.SweepDueStudy(ctx, laDue); err != nil {
		t.Fatalf("LA sweep at local midnight: %v", err)
	}
	if got := h.computeCallCount(); got != 1 {
		t.Fatalf("LA plan did not settle once at its midnight: %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NOT NULL`, userB); got != 1 {
		t.Fatalf("LA plan settled attempts = %d", got)
	}
	_ = laPlan
}

func TestStudyEnterSettlesOverduePendingBeforeNewDayPlan(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	bookUID := fmt.Sprintf("b_study%d", userID%100000000)
	cleanupStudyUser(t, h.r, userID, bookUID)
	words := []string{wordID(1), wordID(2)}
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "study enter test", "test", 1, words, len(words)); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.bookUID = bookUID
	h.mu.Unlock()

	first, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("day-one enter: %v", err)
	}
	if !first.HasPlan || first.PlanUID == nil || first.PlannedN != 5 || first.TotalItems != 2 || first.AnsweredCount != 0 ||
		first.Closed || first.CurrentHead == nil || first.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("day-one enter view = %+v", first)
	}
	w1 := first.CurrentHead.WordID
	other := wordID(1)
	if w1 == wordID(1) {
		other = wordID(2)
	}
	if _, err := h.s.StudyAnswer(ctx, userID, w1, "known", 500, studyOp(1)); err != nil {
		t.Fatal(err)
	}
	view, err := h.s.StudyNext(ctx, userID, w1)
	if err != nil || view.Closed || view.AnsweredCount != 1 || view.CurrentHead == nil || view.CurrentHead.WordID != other || view.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("day-one next view = %+v err=%v", view, err)
	}
	if h.computeCallCount() != 0 {
		t.Fatal("day-one partial plan computed before midnight")
	}

	nextDay := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC) // Dec 18 00:00 Asia/Shanghai
	h.setNow(nextDay)
	second, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("day-two enter: %v", err)
	}
	if !second.HasPlan || second.PlanUID == nil || *second.PlanUID == *first.PlanUID || second.LocalDate != "2026-12-18" ||
		second.Timezone != "Asia/Shanghai" || second.AnsweredCount != 0 || second.Closed || second.CurrentHead == nil || second.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("day-two enter view = %+v", second)
	}
	calls := h.computeCallsSnapshot()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0].WordID != w1 || calls[0][0].Rating != "easy" {
		t.Fatalf("enter did not settle only overdue pending sub-batch: %+v", calls)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 1 {
		t.Fatalf("review_records after enter fallback = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NOT NULL`, userID); got != 1 {
		t.Fatalf("attempts after enter fallback = %d", got)
	}
	var oldStates []string
	rows, err := h.r.Pool.Query(ctx, `SELECT i.state FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id WHERE p.user_id=$1 AND p.local_date='2026-12-17' ORDER BY i.queue_rank`, userID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var state string
		if err := rows.Scan(&state); err != nil {
			t.Fatal(err)
		}
		oldStates = append(oldStates, state)
	}
	rows.Close()
	if len(oldStates) != 2 || oldStates[0] != domain.StateDone || oldStates[1] != domain.StateWaitingAnswer {
		t.Fatalf("old day states after enter = %v", oldStates)
	}
}

func TestStudyEnterWordBandsFailureLeavesNoPartialPlanAndRetrySucceeds(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	bookUID := fmt.Sprintf("b_study_band_fail%d", userID%100000000)
	cleanupStudyUser(t, h.r, userID, bookUID)
	words := []string{wordID(1), wordID(2), wordID(3)}
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "study enter band failure test", "test", 1, words, len(words)); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.bookUID = bookUID
	h.mu.Unlock()

	h.setWordFail(true)
	_, err := h.s.StudyEnter(ctx, userID)
	if err == nil || !strings.Contains(err.Error(), "word-service unavailable") {
		t.Fatalf("StudyEnter with word-service failing = %v, want a word-service dependency error", err)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plans WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("study_plans after failed bandsFor = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id WHERE p.user_id=$1`, userID); got != 0 {
		t.Fatalf("study_plan_items after failed bandsFor = %d, want 0", got)
	}
	h.setWordFail(false)

	view, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter retry: %v", err)
	}
	if !view.HasPlan || view.PlannedN != 5 || view.TotalItems != 3 || view.AnsweredCount != 0 || view.Closed || view.CurrentHead == nil || view.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("StudyEnter retry view = %+v", view)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id WHERE p.user_id=$1`, userID); got != 3 {
		t.Fatalf("study_plan_items after retry = %d, want 3", got)
	}
}

func TestStudyReviewBatchSendsStoredFSRSAndWritesReviewRecord(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := newStudyHarness(t, base)
	ctx := context.Background()
	userID := uniqueStudyUser()
	cleanupStudyUser(t, h.r, userID, "")
	plan := seedStudyPlan(t, h.r, userID, "2026-12-17", "Asia/Shanghai", 5, []repo.StudyItem{
		{WordUID: wordID(1), State: domain.StateWaitingAnswer, QueueRank: 1},
	})
	lastReview := time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)
	oldNextReview := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,book_uid)
		VALUES($1,$2,'review',4.5,6.2,$3,$4,4,1,'good',2,3,'familiar','b_old')`, userID, wordID(1), oldNextReview, lastReview); err != nil {
		t.Fatal(err)
	}
	view, err := h.s.StudyAnswer(ctx, userID, wordID(1), "known", 1500, studyOp(1))
	if err != nil {
		t.Fatalf("review answer: %v", err)
	}
	if view.AnsweredCount != 1 || view.Closed || view.CurrentHead == nil || view.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("review answer view = %+v", view)
	}
	calls := h.computeCallsSnapshot()
	if len(calls) != 1 || len(calls[0]) != 1 {
		t.Fatalf("review batch calls = %+v", calls)
	}
	it := calls[0][0]
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	wantElapsed := domain.ElapsedDays(lastReview, base, loc)
	if it.ItemID != studyOp(1) || it.WordID != wordID(1) || it.Rating != "easy" || it.HintLevel != "none" ||
		it.ElapsedDays == nil || *it.ElapsedDays != wantElapsed || it.Stability == nil || *it.Stability != 4.5 || it.Difficulty == nil || *it.Difficulty != 6.2 {
		t.Fatalf("review compute item = %+v want elapsed=%d", it, wantElapsed)
	}
	if it.ReviewedAt != base.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("review reviewed_at = %q", it.ReviewedAt)
	}

	var fsrsState, lastRating string
	var stability, difficulty float64
	var nextReview, lastAt time.Time
	var reviewCount, lapseCount, consecutive, totalHints int
	var mastery *string
	if err := h.r.Pool.QueryRow(ctx, `SELECT fsrs_state, stability, difficulty, next_review_at, last_review_at, review_count, lapse_count, last_rating, consecutive_correct_no_hint, total_hints, mastery FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, wordID(1)).Scan(&fsrsState, &stability, &difficulty, &nextReview, &lastAt, &reviewCount, &lapseCount, &lastRating, &consecutive, &totalHints, &mastery); err != nil {
		t.Fatal(err)
	}
	wantState := domain.NextState("review", "easy")
	wantConsecutive := domain.NextConsecutiveCorrect(2, "easy", "none")
	wantNextReview := domain.ApplyInterval(base, 3, loc)
	wantMastery := domain.DeriveMastery(true, &h.newStability, wantConsecutive)
	if fsrsState != wantState || stability != 5.5 || difficulty != 4.2 || !nextReview.UTC().Equal(wantNextReview) || !lastAt.UTC().Equal(base) ||
		reviewCount != 5 || lapseCount != 1 || lastRating != "easy" || consecutive != wantConsecutive || totalHints != 3 || mastery == nil || *mastery != wantMastery {
		t.Fatalf("review user_words state=%q stability=%v difficulty=%v next=%v last=%v count=%d lapse=%d rating=%q consecutive=%d hints=%d mastery=%v wantState=%q wantNext=%v wantConsec=%d wantMastery=%v",
			fsrsState, stability, difficulty, nextReview, lastAt, reviewCount, lapseCount, lastRating, consecutive, totalHints, mastery, wantState, wantNextReview, wantConsecutive, wantMastery)
	}
	var rating, hint, stateBefore, stateAfter string
	var stabilityBefore, difficultyBefore, stabilityAfter, difficultyAfter float64
	var intervalBefore, elapsed, scheduledDays int
	var reviewedAt time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT rating, hint_level, state_before, state_after, stability_before, difficulty_before, stability_after, difficulty_after, interval_before, elapsed_days, scheduled_days, reviewed_at FROM review_records WHERE user_id=$1`, userID).Scan(&rating, &hint, &stateBefore, &stateAfter, &stabilityBefore, &difficultyBefore, &stabilityAfter, &difficultyAfter, &intervalBefore, &elapsed, &scheduledDays, &reviewedAt); err != nil {
		t.Fatal(err)
	}
	wantIntervalBefore := domain.DaysBetween(lastReview, oldNextReview, loc)
	if rating != "easy" || hint != "none" || stateBefore != "review" || stateAfter != wantState || stabilityBefore != 4.5 || difficultyBefore != 6.2 ||
		stabilityAfter != 5.5 || difficultyAfter != 4.2 || intervalBefore != wantIntervalBefore || elapsed != wantElapsed || scheduledDays != 3 || !reviewedAt.UTC().Equal(base) {
		t.Fatalf("review_record = rating:%s hint:%s before:%s after:%s sb:%v db:%v sa:%v da:%v interval:%d elapsed:%d scheduled:%d reviewed:%v",
			rating, hint, stateBefore, stateAfter, stabilityBefore, difficultyBefore, stabilityAfter, difficultyAfter, intervalBefore, elapsed, scheduledDays, reviewedAt)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND stage='review' AND review_record_id IS NOT NULL`, userID); got != 1 {
		t.Fatalf("review attempt not backfilled: %d", got)
	}
	closed, err := h.s.StudyNext(ctx, userID, wordID(1))
	if err != nil || !closed.Closed || closed.AnsweredCount != 1 {
		t.Fatalf("review next = %+v err=%v", closed, err)
	}
	_ = plan
}

// A timezone switch can make the client's local date advance before the plan's
// own midnight is due (for example Los Angeles -> Shanghai). The new day's
// candidate pool must still exclude both review and first_recall pending words;
// otherwise the same word gets a second first_recall/review and settlement
// later fails with "待结算...状态不一致".
func TestStudyEnterAfterTimezoneShiftDoesNotRedrawPendingWords(t *testing.T) {
	base := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC) // Dec 17 18:00 LA; Dec 18 10:00 Shanghai
	h := newStudyHarness(t, base)
	ctx := context.Background()
	newDayCtx := WithTimezone(ctx, "Asia/Shanghai")
	userID := uniqueStudyUser()
	bookUID := fmt.Sprintf("b_studytz%d", userID%100000000)
	cleanupStudyUser(t, h.r, userID, bookUID)
	words := []string{wordID(1), wordID(2)}
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "study timezone test", "test", 1, words, len(words)); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.bookUID = bookUID
	h.mu.Unlock()

	// Both old-plan rows were accepted but not settled. w_1 is a pending review
	// with an existing due FSRS state; w_2 is a pending first_recall with no
	// user_words row at all (the path the old unavailable-word query missed).
	oldPlan := seedStudyPlan(t, h.r, userID, "2026-12-17", "America/Los_Angeles", 5, []repo.StudyItem{
		{WordUID: wordID(1), State: domain.StateShowingDetail, QueueRank: 1},
		{WordUID: wordID(2), State: domain.StateShowingDetail, QueueRank: 2},
	})
	lastReview := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	nextReview := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,book_uid)
		VALUES($1,$2,'review',4.5,6.2,$3,$4,4,1,'good',2,3,'familiar',$5)`, userID, wordID(1), nextReview, lastReview, bookUID); err != nil {
		t.Fatal(err)
	}
	good, known, knownElapsed := "good", "known", 2500
	if _, err := h.r.InsertStudyAttempt(ctx, h.r.Pool, repo.StudyAttemptInsert{UserID: userID, PlanID: oldPlan.ID,
		WordUID: wordID(1), Stage: domain.StageReview, Rating: &good, Choice: &known, ElapsedMs: &knownElapsed,
		OperationID: studyOp(1), CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	again, unknown, unknownElapsed := "again", "unknown", 100
	if _, err := h.r.InsertStudyAttempt(ctx, h.r.Pool, repo.StudyAttemptInsert{UserID: userID, PlanID: oldPlan.ID,
		WordUID: wordID(2), Stage: domain.StageFirstRecall, Rating: &again, Choice: &unknown, ElapsedMs: &unknownElapsed,
		OperationID: studyOp(2), CreatedAt: base}); err != nil {
		t.Fatal(err)
	}

	view, err := h.s.StudyEnter(newDayCtx, userID)
	if err != nil {
		t.Fatalf("new-day enter after timezone switch: %v", err)
	}
	if !view.HasPlan || view.LocalDate != "2026-12-18" || view.Timezone != "Asia/Shanghai" || !view.Closed ||
		view.TotalItems != 0 || view.AnsweredCount != 0 || view.CurrentHead != nil {
		t.Fatalf("new-day plan must not re-draw the two pending words: %+v", view)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=(SELECT id FROM study_plans WHERE user_id=$1 AND local_date='2026-12-18')`, userID); got != 0 {
		t.Fatalf("new-day re-drawn pending items = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NULL`, userID); got != 2 {
		t.Fatalf("pending attempts changed by timezone enter = %d", got)
	}

	due := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC) // Dec 18 00:00 America/Los_Angeles
	h.setNow(due)
	if err := h.s.SweepDueStudy(ctx, due); err != nil {
		t.Fatalf("old plan settlement after timezone switch: %v", err)
	}
	if got := h.computeCallCount(); got != 1 {
		t.Fatalf("old pending plan compute calls = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 2 {
		t.Fatalf("old pending plan review_records = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NULL`, userID); got != 0 {
		t.Fatalf("old pending attempts not settled = %d", got)
	}
}
