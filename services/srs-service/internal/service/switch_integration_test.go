package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

type switchTestCalls struct {
	settings  int
	setBook   int
	wordBatch int
	wordBand  int
}

func switchCalls(h *studyHarness) switchTestCalls {
	h.mu.Lock()
	defer h.mu.Unlock()
	return switchTestCalls{settings: h.settingsCalls, setBook: h.setBookCalls, wordBatch: h.wordBatchCalls, wordBand: h.wordBandCalls}
}

func switchCurrentSetting(h *studyHarness) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bookUID
}

func switchNumberedWords(start, n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, wordID(start+i))
	}
	return out
}

// newSwitchHarness returns a harness with the feature enabled and an empty
// current-book preference, so each test proves join/switch semantics itself.
func newSwitchHarness(t *testing.T, now time.Time, bookWords map[string][]string) (*studyHarness, int64) {
	t.Helper()
	h := newStudyHarness(t, now)
	h.s.Cfg.BookSwitchResetEnabled = true
	h.mu.Lock()
	h.bookUID = ""
	h.mu.Unlock()
	userID := uniqueStudyUser()
	books := make([]string, 0, len(bookWords))
	for bookUID, words := range bookWords {
		books = append(books, bookUID)
		if _, err := h.r.Pool.Exec(context.Background(), `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
			bookUID, "switch-109 "+bookUID, "switch-109", 1, words, len(words)); err != nil {
			t.Fatalf("seed switch book %s: %v", bookUID, err)
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM study_attempts WHERE user_id=$1`, userID)
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM study_plan_items WHERE plan_id IN (SELECT id FROM study_plans WHERE user_id=$1)`, userID)
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM study_plans WHERE user_id=$1`, userID)
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM review_records WHERE user_id=$1`, userID)
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM user_words WHERE user_id=$1`, userID)
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM books WHERE book_uid = ANY($1)`, books)
	})
	return h, userID
}

type switchPlanRow struct {
	ID           int64
	LocalDate    string
	Timezone     string
	BookUID      string
	PlannedN     int
	RoundNo      int
	SupersededAt *time.Time
}

func switchPlans(t *testing.T, h *studyHarness, userID int64) []switchPlanRow {
	t.Helper()
	rows, err := h.r.Pool.Query(context.Background(), `SELECT id, local_date::text, timezone, book_uid, planned_n, round_no, superseded_at FROM study_plans WHERE user_id=$1 ORDER BY id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []switchPlanRow{}
	for rows.Next() {
		var p switchPlanRow
		if err := rows.Scan(&p.ID, &p.LocalDate, &p.Timezone, &p.BookUID, &p.PlannedN, &p.RoundNo, &p.SupersededAt); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func switchPlansOnDate(plans []switchPlanRow, date string) []switchPlanRow {
	out := []switchPlanRow{}
	for _, p := range plans {
		if p.LocalDate == date {
			out = append(out, p)
		}
	}
	return out
}

func switchActivePlans(plans []switchPlanRow) int {
	n := 0
	for _, p := range plans {
		if p.SupersededAt == nil {
			n++
		}
	}
	return n
}

func switchAssertLabel(t *testing.T, view StudyView, bookUID string, roundNo int) {
	t.Helper()
	if !view.HasPlan {
		t.Fatalf("StudyView has no plan: %+v", view)
	}
	if view.BookUID == nil || *view.BookUID != bookUID {
		t.Fatalf("study.book_uid = %v, want %q", view.BookUID, bookUID)
	}
	if view.RoundNo == nil || *view.RoundNo != roundNo {
		t.Fatalf("study.round_no = %v, want %d", view.RoundNo, roundNo)
	}
}

func switchBookLabel(t *testing.T, view StudyView) string {
	t.Helper()
	if view.BookUID == nil {
		t.Fatalf("StudyView book_uid is nil: %+v", view)
	}
	return *view.BookUID
}

func switchTableSnapshot(t *testing.T, h *studyHarness, query string, args ...any) string {
	t.Helper()
	var out string
	if err := h.r.Pool.QueryRow(context.Background(),
		`SELECT COALESCE(jsonb_agg(to_jsonb(x) ORDER BY x.id),'[]'::jsonb)::text FROM (`+query+`) x`, args...).Scan(&out); err != nil {
		t.Fatalf("snapshot %q: %v", query, err)
	}
	return out
}

func TestSwitchBookResetPreservesRowsSettlesBothRoundsAndCreatesNextDay(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC) // Dec 24 10:00 Asia/Shanghai
	const b1, b2, b3 = "b_sw109a", "b_sw109b", "b_sw109c"
	// b2 deliberately contains every round-1 word, including whichever one is
	// the pending head. The reset must not draw that pending word again.
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 4),
		b2: append(switchNumberedWords(1, 4), wordID(201)),
		b3: switchNumberedWords(301, 4),
	})

	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatalf("JoinBook(b1): %v", err)
	}
	today, err := h.s.StudyToday(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if today.HasPlan || today.BookUID != nil || today.RoundNo != nil {
		t.Fatalf("join must not create a plan; today=%+v", today)
	}
	if hp := switchPlans(t, h, userID); len(hp) != 0 {
		t.Fatalf("join created plans: %+v", hp)
	}
	if h.computeCallCount() != 0 || switchCalls(h).wordBatch != 0 || switchCalls(h).wordBand != 0 {
		t.Fatalf("join must not call word/compute services: calls=%+v compute=%d", switchCalls(h), h.computeCallCount())
	}

	round1View, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter round1: %v", err)
	}
	switchAssertLabel(t, round1View, b1, 1)
	if round1View.PlannedN != 5 || round1View.TotalItems != 4 {
		t.Fatalf("round1 N/total = %d/%d, want 5/4", round1View.PlannedN, round1View.TotalItems)
	}
	if round1View.CurrentHead == nil {
		t.Fatal("round1 has no current head")
	}
	pendingWord := round1View.CurrentHead.WordID
	plans := switchPlans(t, h, userID)
	if len(plans) != 1 || plans[0].RoundNo != 1 || plans[0].SupersededAt != nil || plans[0].BookUID != b1 {
		t.Fatalf("round1 plan rows = %+v", plans)
	}
	round1 := plans[0]

	// Existing join/enter behavior: join merely changes the preference, and an
	// existing active round remains today's plan even when its book differs.
	if _, err := h.s.JoinBook(ctx, userID, b2, "test-token"); err != nil {
		t.Fatalf("JoinBook(b2) with active plan: %v", err)
	}
	if switchCurrentSetting(h) != b2 {
		t.Fatalf("current book after join = %q, want %q", switchCurrentSetting(h), b2)
	}
	stillRound1, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter after preference change: %v", err)
	}
	switchAssertLabel(t, stillRound1, b1, 1)
	if plansNow := switchPlans(t, h, userID); len(plansNow) != 1 || plansNow[0].ID != round1.ID || plansNow[0].SupersededAt != nil {
		t.Fatalf("join/enter changed the round1 row: %+v", plansNow)
	}

	// Leave a normal answer pending before switching. Switching must preserve it
	// verbatim and must not settle it synchronously.
	if _, err := h.s.StudyAnswer(ctx, userID, pendingWord, "known", 500, studyOp(1)); err != nil {
		t.Fatalf("answer pending word: %v", err)
	}
	afterAnswer, err := h.s.StudyNext(ctx, userID, pendingWord)
	if err != nil {
		t.Fatalf("next after pending answer: %v", err)
	}
	if afterAnswer.AnsweredCount != 1 || h.computeCallCount() != 0 {
		t.Fatalf("expected one unanswered pending item and no compute; view=%+v compute=%d", afterAnswer, h.computeCallCount())
	}
	oldItems := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round1.ID)
	oldAttempts := switchTableSnapshot(t, h, `SELECT * FROM study_attempts WHERE user_id=$1`, userID)
	oldWords := switchTableSnapshot(t, h, `SELECT * FROM user_words WHERE user_id=$1`, userID)
	oldReviews := switchTableSnapshot(t, h, `SELECT * FROM review_records WHERE user_id=$1`, userID)

	h.mu.Lock()
	h.dailyLimit = 7
	h.mu.Unlock()
	beforeReset := switchCalls(h)
	// Same local date in Tokyo, different timezone snapshot. The new round must
	// still copy the replaced plan's Shanghai snapshot, not this request zone.
	tokyoCtx := WithTimezone(ctx, "Asia/Tokyo")
	reset, err := h.s.SwitchBook(tokyoCtx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("SwitchBook reset: %v", err)
	}
	if reset.TodayPlanAction != TodayPlanActionResetCreated {
		t.Fatalf("reset action = %q, want %q", reset.TodayPlanAction, TodayPlanActionResetCreated)
	}
	switchAssertLabel(t, reset.Study, b2, 2)
	if reset.Study.PlannedN != 7 || reset.Study.TotalItems != 4 || reset.Study.AnsweredCount != 0 || reset.Study.Closed || reset.Study.CurrentHead == nil {
		t.Fatalf("round2 view must use current N=7, draw 4 available words, and not redraw pending word: %+v", reset.Study)
	}
	if reset.Study.LocalDate != "2026-12-24" || reset.Study.Timezone != "Asia/Shanghai" {
		t.Fatalf("round2 snapshot = %s/%s, want 2026-12-24/Asia/Shanghai", reset.Study.LocalDate, reset.Study.Timezone)
	}
	if switchCurrentSetting(h) != b2 {
		t.Fatalf("current book after reset = %q, want %q", switchCurrentSetting(h), b2)
	}
	plans = switchPlans(t, h, userID)
	dayPlans := switchPlansOnDate(plans, "2026-12-24")
	if len(dayPlans) != 2 || dayPlans[0].RoundNo != 1 || dayPlans[0].BookUID != b1 || dayPlans[0].SupersededAt == nil ||
		dayPlans[1].RoundNo != 2 || dayPlans[1].BookUID != b2 || dayPlans[1].SupersededAt != nil || dayPlans[1].PlannedN != 7 {
		t.Fatalf("after reset plans = %+v", dayPlans)
	}
	if dayPlans[0].LocalDate != "2026-12-24" || dayPlans[0].Timezone != "Asia/Shanghai" || dayPlans[1].LocalDate != dayPlans[0].LocalDate ||
		dayPlans[1].Timezone != dayPlans[0].Timezone || dayPlans[0].PlannedN != 5 {
		t.Fatalf("round2 did not copy the old local date/timezone or changed old N: %+v", dayPlans)
	}
	round2 := dayPlans[1]
	round2Items, err := h.r.ListStudyItems(ctx, h.r.Pool, round2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(round2Items) != 4 {
		t.Fatalf("round2 item count = %d, want 4", len(round2Items))
	}
	for _, it := range round2Items {
		if it.WordUID == pendingWord || it.State != "waiting_answer" {
			t.Fatalf("round2 redrew pending word or has unexpected state: %+v", it)
		}
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round1.ID); got != oldItems {
		t.Fatalf("old plan items changed during switch\nbefore=%s\nafter=%s", oldItems, got)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_attempts WHERE user_id=$1`, userID); got != oldAttempts {
		t.Fatalf("attempts changed during switch\nbefore=%s\nafter=%s", oldAttempts, got)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM user_words WHERE user_id=$1`, userID); got != oldWords {
		t.Fatalf("user_words changed during switch\nbefore=%s\nafter=%s", oldWords, got)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM review_records WHERE user_id=$1`, userID); got != oldReviews {
		t.Fatalf("review_records changed during switch\nbefore=%s\nafter=%s", oldReviews, got)
	}
	if h.computeCallCount() != 0 {
		t.Fatalf("switch must not call compute; calls=%d", h.computeCallCount())
	}
	afterReset := switchCalls(h)
	if afterReset.wordBatch != beforeReset.wordBatch || afterReset.wordBand != beforeReset.wordBand+1 {
		t.Fatalf("reset branch should fetch candidates' bands exactly once; calls before=%+v after=%+v", beforeReset, afterReset)
	}
	round2ItemsSnapshot := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round2.ID)

	// Same target on round 2 is a pure no-op: no settings read and no word call.
	same, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("same-book switch: %v", err)
	}
	if same.TodayPlanAction != TodayPlanActionSameBook {
		t.Fatalf("same action = %q", same.TodayPlanAction)
	}
	switchAssertLabel(t, same.Study, b2, 2)
	if same.Study.TotalItems != 4 {
		t.Fatalf("same-book response total = %d, want 4", same.Study.TotalItems)
	}
	afterSame := switchCalls(h)
	if afterSame.wordBatch != afterReset.wordBatch || afterSame.wordBand != afterReset.wordBand {
		t.Fatalf("same_book no-op called word service: before=%+v after=%+v", afterReset, afterSame)
	}
	if afterSame.setBook != afterReset.setBook+1 {
		t.Fatalf("same_book setting updates = %d, want one", afterSame.setBook-afterReset.setBook)
	}

	// A different target after a reset is already_reset: the setting changes,
	// the active round does not, and no third plan/word call is produced.
	already, err := h.s.SwitchBook(ctx, userID, b3, "test-token")
	if err != nil {
		t.Fatalf("already-reset switch: %v", err)
	}
	if already.TodayPlanAction != TodayPlanActionAlreadyReset {
		t.Fatalf("already-reset action = %q", already.TodayPlanAction)
	}
	switchAssertLabel(t, already.Study, b2, 2)
	if switchCurrentSetting(h) != b3 {
		t.Fatalf("already_reset current setting = %q, want %q", switchCurrentSetting(h), b3)
	}
	afterAlready := switchCalls(h)
	if afterAlready.wordBatch != afterSame.wordBatch || afterAlready.wordBand != afterSame.wordBand {
		t.Fatalf("already_reset no-op called word service: before=%+v after=%+v", afterSame, afterAlready)
	}
	if afterAlready.setBook != afterSame.setBook+1 {
		t.Fatalf("already_reset setting updates = %d, want one", afterAlready.setBook-afterSame.setBook)
	}
	dayPlans = switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")
	if len(dayPlans) != 2 || switchActivePlans(dayPlans) != 1 || dayPlans[1].ID != round2.ID {
		t.Fatalf("no-op branches changed day plans: %+v", dayPlans)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round2.ID); got != round2ItemsSnapshot {
		t.Fatalf("no-op branches changed round2 items\nbefore=%s\nafter=%s", round2ItemsSnapshot, got)
	}
	if h.computeCallCount() != 0 {
		t.Fatalf("no-op branches called compute; calls=%d", h.computeCallCount())
	}

	// Return the preference to b2, then cross local midnight. Enter settles the
	// old round1 pending attempt across rounds and creates a fresh round1 for
	// the new day instead of trying to reset round 3 on the old day.
	if _, err := h.s.SwitchBook(ctx, userID, b2, "test-token"); err != nil {
		t.Fatalf("same_book before next day: %v", err)
	}
	nextDay := now.Add(24 * time.Hour)
	h.setNow(nextDay)
	nextView, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("next-day StudyEnter: %v", err)
	}
	switchAssertLabel(t, nextView, b2, 1)
	if nextView.LocalDate != "2026-12-25" || nextView.Timezone != "Asia/Shanghai" {
		t.Fatalf("next-day view = %s/%s", nextView.LocalDate, nextView.Timezone)
	}
	allPlans := switchPlans(t, h, userID)
	if len(allPlans) != 3 {
		t.Fatalf("next-day enter created plans=%+v, want old round1+round2 plus one fresh round1", allPlans)
	}
	oldDay := switchPlansOnDate(allPlans, "2026-12-24")
	newDay := switchPlansOnDate(allPlans, "2026-12-25")
	if len(oldDay) != 2 || oldDay[0].SupersededAt == nil || oldDay[1].SupersededAt != nil || len(newDay) != 1 ||
		newDay[0].RoundNo != 1 || newDay[0].SupersededAt != nil {
		t.Fatalf("next-day plan rows = %+v", allPlans)
	}
	if h.computeCallCount() != 1 {
		t.Fatalf("next-day enter should settle the one pending old attempt once; compute=%d", h.computeCallCount())
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND review_record_id IS NULL`, userID); got != 0 {
		t.Fatalf("pending old attempts after next-day settlement = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 1 {
		t.Fatalf("review records after next-day settlement = %d, want 1", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=$1 AND word_uid=$2 AND state='done'`, oldDay[0].ID, pendingWord); got != 1 {
		t.Fatalf("old round1 pending item was not settled across rounds: done=%d", got)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round2.ID); got != round2ItemsSnapshot {
		t.Fatalf("settling old round1 touched round2 items\nbefore=%s\nafter=%s", round2ItemsSnapshot, got)
	}
}

func TestSwitchBookNoPlanAndSameBook(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	const b1, b2 = "b_sw109n1", "b_sw109n2"
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 4),
	})
	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatal(err)
	}
	before := switchCalls(h)

	first, err := h.s.SwitchBook(ctx, userID, b1, "test-token")
	if err != nil {
		t.Fatalf("no-plan switch to same book: %v", err)
	}
	if first.TodayPlanAction != TodayPlanActionNoPlan || first.Study.HasPlan || first.Study.BookUID != nil || first.Study.RoundNo != nil {
		t.Fatalf("no-plan same-book response = %+v", first)
	}
	afterFirst := switchCalls(h)
	if afterFirst.wordBatch != before.wordBatch || afterFirst.wordBand != before.wordBand {
		t.Fatalf("no_plan branch called word service: before=%+v after=%+v", before, afterFirst)
	}
	if afterFirst.setBook != before.setBook+1 || len(switchPlans(t, h, userID)) != 0 || h.computeCallCount() != 0 {
		t.Fatalf("no-plan branch side effects wrong: calls=%+v plans=%+v compute=%d", afterFirst, switchPlans(t, h, userID), h.computeCallCount())
	}

	second, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("second no-plan switch: %v", err)
	}
	if second.TodayPlanAction != TodayPlanActionNoPlan || second.Study.HasPlan || switchCurrentSetting(h) != b2 {
		t.Fatalf("second no-plan switch = %+v setting=%q", second, switchCurrentSetting(h))
	}
	afterSecond := switchCalls(h)
	if afterSecond.wordBatch != before.wordBatch || afterSecond.wordBand != before.wordBand ||
		afterSecond.setBook != before.setBook+2 || len(switchPlans(t, h, userID)) != 0 {
		t.Fatalf("no_plan switches consumed plan/word resources: before=%+v after=%+v plans=%+v", before, afterSecond, switchPlans(t, h, userID))
	}

	entered, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("enter after no_plan switches: %v", err)
	}
	switchAssertLabel(t, entered, b2, 1)
	baseline := switchCalls(h)
	same, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("same_book on round1: %v", err)
	}
	if same.TodayPlanAction != TodayPlanActionSameBook {
		t.Fatalf("round1 same-book action = %q", same.TodayPlanAction)
	}
	switchAssertLabel(t, same.Study, b2, 1)
	afterSame := switchCalls(h)
	if afterSame.wordBatch != baseline.wordBatch || afterSame.wordBand != baseline.wordBand ||
		afterSame.setBook != baseline.setBook+1 || len(switchPlans(t, h, userID)) != 1 || h.computeCallCount() != 0 {
		t.Fatalf("same_book did not remain a pure no-op: baseline=%+v after=%+v", baseline, afterSame)
	}

	// Neither no_plan nor same_book consumes the reset: a different book still
	// creates today's one and only round 2.
	reset, err := h.s.SwitchBook(ctx, userID, b1, "test-token")
	if err != nil {
		t.Fatalf("different-book switch after no_plan/same_book: %v", err)
	}
	if reset.TodayPlanAction != TodayPlanActionResetCreated {
		t.Fatalf("different-book action after no_plan/same_book = %q", reset.TodayPlanAction)
	}
	switchAssertLabel(t, reset.Study, b1, 2)
	if len(switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")) != 2 {
		t.Fatalf("no_plan/same_book consumed the reset opportunity: %+v", switchPlans(t, h, userID))
	}
}

func TestSwitchBookAfterFullRoundOneStartsFreshRoundTwo(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	const b1, b2 = "b_sw109f1", "b_sw109f2"
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 3), b2: switchNumberedWords(201, 4),
	})
	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatal(err)
	}
	view, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	for steps := 0; !view.Closed && steps < 12; steps++ {
		if view.CurrentHead == nil {
			t.Fatalf("open round1 has no head: %+v", view)
		}
		head := view.CurrentHead.WordID
		if view.CurrentHead.Phase == "answer" {
			op, err := newUUID()
			if err != nil {
				t.Fatal(err)
			}
			view, err = h.s.StudyAnswer(ctx, userID, head, "known", 500, op)
			if err != nil {
				t.Fatalf("answer round1 head %s: %v", head, err)
			}
		}
		if view.CurrentHead != nil && view.CurrentHead.Phase == "detail" {
			view, err = h.s.StudyNext(ctx, userID, head)
			if err != nil {
				t.Fatalf("next round1 head %s: %v", head, err)
			}
		}
	}
	if !view.Closed || view.AnsweredCount != 3 {
		t.Fatalf("round1 was not fully completed: %+v", view)
	}
	switchAssertLabel(t, view, b1, 1)
	round1 := switchPlans(t, h, userID)[0]
	oldItems := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round1.ID)
	computeBefore := h.computeCallCount()
	if computeBefore == 0 {
		t.Fatal("full round1 did not settle through compute")
	}

	reset, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("switch after full round1: %v", err)
	}
	if reset.TodayPlanAction != TodayPlanActionResetCreated {
		t.Fatalf("action after full round1 = %q, want reset_created", reset.TodayPlanAction)
	}
	switchAssertLabel(t, reset.Study, b2, 2)
	if reset.Study.AnsweredCount != 0 || reset.Study.TotalItems != 4 || reset.Study.Closed || reset.Study.CurrentHead == nil {
		t.Fatalf("round2 after full round1 must start fresh: %+v", reset.Study)
	}
	plans := switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")
	if len(plans) != 2 || plans[0].SupersededAt == nil || plans[1].RoundNo != 2 || switchActivePlans(plans) != 1 {
		t.Fatalf("plans after switching a full round1 = %+v", plans)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round1.ID); got != oldItems {
		t.Fatalf("switch rewrote completed round1 items\nbefore=%s\nafter=%s", oldItems, got)
	}
	if h.computeCallCount() != computeBefore {
		t.Fatalf("switch after full round1 called compute: before=%d after=%d", computeBefore, h.computeCallCount())
	}
}

func assertSwitchBadState(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("old-round action unexpectedly succeeded after switch")
	}
	var apiErr *errs.E
	if !errors.As(err, &apiErr) || apiErr.Code != errs.BadState || apiErr.HTTP != 409 {
		t.Fatalf("old-round action error = %#v, want 409 BadState", err)
	}
}

func TestSwitchBookSerializesWithConcurrentAnswerAndNext(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	const b1, b2 = "b_sw109q1", "b_sw109q2"

	t.Run("answer", func(t *testing.T) {
		h, userID := newSwitchHarness(t, now, map[string][]string{
			b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 4),
		})
		h.s.Cfg.BookSwitchResetEnabled = true
		if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
			t.Fatal(err)
		}
		first, err := h.s.StudyEnter(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		head := first.CurrentHead.WordID
		oldPlan := switchPlans(t, h, userID)[0]
		op, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		type result struct {
			study StudyView
			err   error
		}
		answerCh := make(chan result, 1)
		switchCh := make(chan result, 1)
		go func() {
			<-start
			v, err := h.s.StudyAnswer(ctx, userID, head, "known", 500, op)
			answerCh <- result{study: v, err: err}
		}()
		go func() {
			<-start
			v, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
			if err != nil {
				switchCh <- result{err: err}
				return
			}
			switchCh <- result{study: v.Study}
		}()
		close(start)
		answered, switched := <-answerCh, <-switchCh
		if switched.err != nil {
			t.Fatalf("switch racing answer failed: %v", switched.err)
		}
		switchAssertLabel(t, switched.study, b2, 2)
		plans := switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")
		if len(plans) != 2 || switchActivePlans(plans) != 1 || plans[0].ID != oldPlan.ID || plans[1].RoundNo != 2 {
			t.Fatalf("plans after answer/switch race = %+v", plans)
		}
		attemptKind := switchTableSnapshot(t, h, `SELECT id, plan_id, word_uid, operation_id FROM study_attempts WHERE operation_id=$1::uuid`, op)
		if answered.err != nil {
			assertSwitchBadState(t, answered.err)
			if attemptKind != "[]" {
				t.Fatalf("rejected answer still wrote attempts: %s", attemptKind)
			}
		} else if attemptKind == "[]" {
			t.Fatal("successful answer wrote no attempt")
		} else if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE operation_id=$1::uuid AND plan_id=$2`, op, oldPlan.ID); got != 1 {
			t.Fatalf("successful raced answer was not recorded on round1: attempts=%s", attemptKind)
		}
		if h.computeCallCount() != 0 {
			t.Fatalf("answer/switch race called compute: %d", h.computeCallCount())
		}
	})

	t.Run("next", func(t *testing.T) {
		h, userID := newSwitchHarness(t, now, map[string][]string{
			b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 4),
		})
		h.s.Cfg.BookSwitchResetEnabled = true
		if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
			t.Fatal(err)
		}
		first, err := h.s.StudyEnter(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		head := first.CurrentHead.WordID
		op, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		detail, err := h.s.StudyAnswer(ctx, userID, head, "known", 500, op)
		if err != nil {
			t.Fatal(err)
		}
		if detail.CurrentHead == nil || detail.CurrentHead.WordID != head || detail.CurrentHead.Phase != "detail" {
			t.Fatalf("round1 head is not on detail: %+v", detail)
		}
		oldPlan := switchPlans(t, h, userID)[0]
		var oldItemID int64
		if err := h.r.Pool.QueryRow(ctx, `SELECT id FROM study_plan_items WHERE plan_id=$1 AND word_uid=$2`, oldPlan.ID, head).Scan(&oldItemID); err != nil {
			t.Fatal(err)
		}

		start := make(chan struct{})
		type result struct {
			study StudyView
			err   error
		}
		nextCh := make(chan result, 1)
		switchCh := make(chan result, 1)
		go func() {
			<-start
			v, err := h.s.StudyNext(ctx, userID, head)
			nextCh <- result{study: v, err: err}
		}()
		go func() {
			<-start
			v, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
			if err != nil {
				switchCh <- result{err: err}
				return
			}
			switchCh <- result{study: v.Study}
		}()
		close(start)
		next, switched := <-nextCh, <-switchCh
		if switched.err != nil {
			t.Fatalf("switch racing next failed: %v", switched.err)
		}
		switchAssertLabel(t, switched.study, b2, 2)
		plans := switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")
		if len(plans) != 2 || switchActivePlans(plans) != 1 || plans[0].ID != oldPlan.ID || plans[1].RoundNo != 2 {
			t.Fatalf("plans after next/switch race = %+v", plans)
		}
		state := ""
		if err := h.r.Pool.QueryRow(ctx, `SELECT state FROM study_plan_items WHERE id=$1`, oldItemID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if next.err != nil {
			assertSwitchBadState(t, next.err)
			if state != "showing_detail" {
				t.Fatalf("rejected next changed old round1 item state to %q", state)
			}
		} else {
			if state != "done" {
				t.Fatalf("successful next left old round1 item state=%q, want done", state)
			}
		}
		if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=$1 AND state='done'`, oldPlan.ID); got != 1 && next.err == nil {
			t.Fatalf("successful raced next left %d done items on round1, want 1", got)
		}
	})
}

func TestSwitchBookSchemaRejectsThirdRoundAndSecondActive(t *testing.T) {
	ctx := context.Background()
	h, userID := newSwitchHarness(t, time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC), map[string][]string{
		"b_sw109a1": switchNumberedWords(1, 2),
	})
	insertPlan := func(roundNo int) (int64, error) {
		uid, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		err = h.r.Pool.QueryRow(ctx, `INSERT INTO study_plans(plan_uid,user_id,local_date,timezone,book_uid,planned_n,round_no) VALUES($1::uuid,$2,'2026-12-24','Asia/Shanghai','b_sw109a1',5,$3) RETURNING id`, uid, userID, roundNo).Scan(&id)
		return id, err
	}
	requirePgError := func(err error, code string) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code {
			t.Fatalf("schema rejection = %#v, want PostgreSQL SQLSTATE %s", err, code)
		}
	}

	round1, err := insertPlan(1)
	if err != nil {
		t.Fatalf("insert active round1: %v", err)
	}
	if _, err := insertPlan(2); err == nil {
		t.Fatal("schema accepted round2 while round1 was still active")
	} else {
		requirePgError(err, "23505")
	}
	if _, err := h.r.Pool.Exec(ctx, `UPDATE study_plans SET superseded_at=now() WHERE id=$1`, round1); err != nil {
		t.Fatalf("archive round1: %v", err)
	}
	round2, err := insertPlan(2)
	if err != nil {
		t.Fatalf("insert active round2 after archiving round1: %v", err)
	}
	if _, err := insertPlan(3); err == nil {
		t.Fatal("schema accepted a third round")
	} else {
		requirePgError(err, "23514")
	}
	if _, err := insertPlan(2); err == nil {
		t.Fatal("schema accepted a duplicate round2 for the same user/date")
	} else {
		requirePgError(err, "23505")
	}
	if _, err := h.r.Pool.Exec(ctx, `UPDATE study_plans SET superseded_at=now() WHERE id=$1`, round2); err == nil {
		t.Fatal("schema allowed round2 to be archived into a reusable opportunity")
	} else {
		requirePgError(err, "23514")
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plans WHERE user_id=$1 AND local_date='2026-12-24'`, userID); got != 2 {
		t.Fatalf("schema scenario left %d plans, want 2", got)
	}
}

func TestSwitchBookErrorsRollbackAndSafeRetry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	const b1, b2, b3 = "b_sw109e1", "b_sw109e2", "b_sw109e3"
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 4), b3: switchNumberedWords(301, 4),
	})
	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.StudyEnter(ctx, userID); err != nil {
		t.Fatal(err)
	}
	round1 := switchPlans(t, h, userID)[0]
	itemsBefore := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round1.ID)
	baseline := switchCalls(h)

	// Failure before any plan work: preference write fails, no word/settings
	// call happens, and the current round is untouched.
	h.mu.Lock()
	h.failSetBook = true
	h.mu.Unlock()
	if _, err := h.s.SwitchBook(ctx, userID, b2, "test-token"); err == nil {
		t.Fatal("switch with failing settings write returned nil error")
	}
	afterSettingsFailure := switchCalls(h)
	if switchCurrentSetting(h) != b1 || switchPlans(t, h, userID)[0].ID != round1.ID || switchPlans(t, h, userID)[0].SupersededAt != nil ||
		afterSettingsFailure.wordBatch != baseline.wordBatch ||
		afterSettingsFailure.wordBand != baseline.wordBand || h.computeCallCount() != 0 {
		t.Fatalf("settings failure changed plan/word state: setting=%q plans=%+v calls=%+v compute=%d", switchCurrentSetting(h), switchPlans(t, h, userID), afterSettingsFailure, h.computeCallCount())
	}
	h.mu.Lock()
	h.failSetBook = false
	h.mu.Unlock()

	// The same target is still eligible because the previous call failed after
	// writing the preference but before creating round2, and the plan's book is
	// still b1. A word-service band failure must roll back the new plan/items.
	h.setWordFail(true)
	if _, err := h.s.SwitchBook(ctx, userID, b2, "test-token"); err == nil {
		t.Fatal("switch with failing word bands returned nil error")
	}
	plansAfterWordFailure := switchPlans(t, h, userID)
	if len(plansAfterWordFailure) != 1 || plansAfterWordFailure[0].ID != round1.ID || plansAfterWordFailure[0].SupersededAt != nil {
		t.Fatalf("word failure did not roll back: plans=%+v", plansAfterWordFailure)
	}
	if switchCurrentSetting(h) != b2 {
		t.Fatalf("current setting after failed band fetch = %q, want %q (preference was already committed)", switchCurrentSetting(h), b2)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, round1.ID); got != itemsBefore {
		t.Fatalf("failed switch changed old items\nbefore=%s\nafter=%s", itemsBefore, got)
	}
	if h.computeCallCount() != 0 {
		t.Fatalf("failed switches called compute: %d", h.computeCallCount())
	}
	h.setWordFail(false)

	retry, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("retry after failed bands: %v", err)
	}
	if retry.TodayPlanAction != TodayPlanActionResetCreated {
		t.Fatalf("retry action = %q, want reset_created", retry.TodayPlanAction)
	}
	switchAssertLabel(t, retry.Study, b2, 2)
	plans := switchPlans(t, h, userID)
	dayPlans := switchPlansOnDate(plans, "2026-12-24")
	if len(dayPlans) != 2 || dayPlans[0].SupersededAt == nil || dayPlans[1].RoundNo != 2 || dayPlans[1].SupersededAt != nil {
		t.Fatalf("plans after successful retry = %+v", dayPlans)
	}

	// A second switch after the retry has committed is terminal. It must not
	// call word-service and must not create a third round.
	beforeAlready := switchCalls(h)
	already, err := h.s.SwitchBook(ctx, userID, b3, "test-token")
	if err != nil {
		t.Fatalf("switch after committed retry: %v", err)
	}
	if already.TodayPlanAction != TodayPlanActionAlreadyReset {
		t.Fatalf("post-commit retry action = %q, want already_reset", already.TodayPlanAction)
	}
	switchAssertLabel(t, already.Study, b2, 2)
	afterAlready := switchCalls(h)
	if afterAlready.wordBatch != beforeAlready.wordBatch || afterAlready.wordBand != beforeAlready.wordBand {
		t.Fatalf("already_reset after retry called word service: before=%+v after=%+v", beforeAlready, afterAlready)
	}
	if len(switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")) != 2 || h.computeCallCount() != 0 {
		t.Fatalf("retry/terminal switch created extra plan or compute: plans=%+v compute=%d", switchPlans(t, h, userID), h.computeCallCount())
	}
}

func TestSwitchBookUsesCurrentClampedNAndOldNUnchanged(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	const b1, b2 = "b_sw109c1", "b_sw109c2"
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 60),
	})
	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatal(err)
	}
	first, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if first.PlannedN != 5 || first.TotalItems != 4 {
		t.Fatalf("round1 before limit change = %+v", first)
	}
	h.mu.Lock()
	h.dailyLimit = 100
	h.mu.Unlock()
	reset, err := h.s.SwitchBook(ctx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("switch with limit 100: %v", err)
	}
	if reset.TodayPlanAction != TodayPlanActionResetCreated {
		t.Fatalf("action = %q", reset.TodayPlanAction)
	}
	switchAssertLabel(t, reset.Study, b2, 2)
	if reset.Study.PlannedN != 50 || reset.Study.TotalItems != 50 {
		t.Fatalf("round2 N/total = %d/%d, want clamped 50/50", reset.Study.PlannedN, reset.Study.TotalItems)
	}
	plans := switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")
	if len(plans) != 2 || plans[0].PlannedN != 5 || plans[1].PlannedN != 50 {
		t.Fatalf("old/new planned_n = %+v", plans)
	}
}

func TestSwitchBookConcurrentRequestsCreateOneRound2WithoutError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	const b1, b2 = "b_sw109r1", "b_sw109r2"
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 4),
	})
	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.StudyEnter(ctx, userID); err != nil {
		t.Fatal(err)
	}
	type switchResult struct {
		target string
		resp   SwitchResponse
		err    error
	}
	start := make(chan struct{})
	results := make(chan switchResult, 2)
	// Both requests target the same book. Different targets can legitimately
	// race on user-service's write+read-back setting confirmation (the same
	// accepted last-writer behavior as join), which would test that dependency
	// instead of the plan lock and round uniqueness below.
	for _, target := range []string{b2, b2} {
		target := target
		go func() {
			<-start
			reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			resp, err := h.s.SwitchBook(reqCtx, userID, target, "test-token")
			results <- switchResult{target: target, resp: resp, err: err}
		}()
	}
	close(start)
	got := []switchResult{}
	for i := 0; i < 2; i++ {
		got = append(got, <-results)
	}
	resetCount, sameCount, winner := 0, 0, ""
	for _, r := range got {
		if r.err != nil {
			t.Fatalf("concurrent switch to %s failed: %v", r.target, r.err)
		}
		switch r.resp.TodayPlanAction {
		case TodayPlanActionResetCreated:
			resetCount++
			winner = r.target
		case TodayPlanActionSameBook:
			// The loser re-reads the committed round 2 for the same target and
			// must report same_book, not claim it created another round.
			sameCount++
		default:
			t.Fatalf("unexpected concurrent action for %s: %q", r.target, r.resp.TodayPlanAction)
		}
		book := switchBookLabel(t, r.resp.Study)
		switchAssertLabel(t, r.resp.Study, book, 2)
		if book != r.target && r.resp.TodayPlanAction == TodayPlanActionResetCreated {
			t.Fatalf("reset winner target=%s but study book=%s", r.target, book)
		}
	}
	if resetCount != 1 || sameCount != 1 {
		t.Fatalf("concurrent actions reset=%d same=%d, want 1 and 1; results=%+v", resetCount, sameCount, got)
	}
	for _, r := range got {
		if switchBookLabel(t, r.resp.Study) != winner {
			t.Fatalf("both responses must read the winning round2 book %q; target=%s got=%+v", winner, r.target, r.resp.Study)
		}
	}
	plans := switchPlansOnDate(switchPlans(t, h, userID), "2026-12-24")
	if len(plans) != 2 || plans[0].RoundNo != 1 || plans[0].SupersededAt == nil || plans[1].RoundNo != 2 ||
		plans[1].SupersededAt != nil || plans[1].BookUID != winner || switchActivePlans(plans) != 1 {
		t.Fatalf("concurrent switch plans = %+v, winner=%q", plans, winner)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=$1`, plans[1].ID); got != 4 {
		t.Fatalf("winning round2 items = %d, want 4", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=$1`, plans[0].ID); got != 4 {
		t.Fatalf("old round1 items after race = %d, want 4", got)
	}
	if h.computeCallCount() != 0 {
		t.Fatalf("concurrent switch called compute: %d", h.computeCallCount())
	}
}

func TestSwitchBookCrossedDayPlanIsNotRevivedByAnotherTimezone(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC) // Dec 24 10:00 Shanghai, Dec 23 18:00 LA
	const b1, b2 = "b_sw109t1", "b_sw109t2"
	h, userID := newSwitchHarness(t, now, map[string][]string{
		b1: switchNumberedWords(1, 4), b2: switchNumberedWords(201, 4),
	})
	if _, err := h.s.JoinBook(ctx, userID, b1, "test-token"); err != nil {
		t.Fatal(err)
	}
	first, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	switchAssertLabel(t, first, b1, 1)
	old := switchPlans(t, h, userID)[0]
	oldItems := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, old.ID)
	before := switchCalls(h)

	// Shanghai has crossed midnight (Dec 25 00:30), but Los Angeles still reads
	// Dec 24, so GetStudyPlan would find the old round1 by local_date. The
	// plan's timezone snapshot proves it is not today's plan and forbids reset.
	h.setNow(time.Date(2026, 12, 24, 16, 30, 0, 0, time.UTC))
	laCtx := WithTimezone(ctx, "America/Los_Angeles")
	resp, err := h.s.SwitchBook(laCtx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("crossed-day switch in LA timezone: %v", err)
	}
	if resp.TodayPlanAction != TodayPlanActionNoPlan || resp.Study.HasPlan || resp.Study.BookUID != nil || resp.Study.RoundNo != nil {
		t.Fatalf("crossed-day plan was revived: %+v", resp)
	}
	plans := switchPlans(t, h, userID)
	if len(plans) != 1 || plans[0].ID != old.ID || plans[0].SupersededAt != nil || plans[0].RoundNo != 1 || plans[0].BookUID != b1 {
		t.Fatalf("crossed-day no_plan switch changed plans: %+v", plans)
	}
	if got := switchTableSnapshot(t, h, `SELECT * FROM study_plan_items WHERE plan_id=$1`, old.ID); got != oldItems {
		t.Fatalf("crossed-day switch changed items\nbefore=%s\nafter=%s", oldItems, got)
	}
	after := switchCalls(h)
	if after.wordBatch != before.wordBatch || after.wordBand != before.wordBand || h.computeCallCount() != 0 {
		t.Fatalf("crossed-day no_plan called word/compute: before=%+v after=%+v compute=%d", before, after, h.computeCallCount())
	}
	if switchCurrentSetting(h) != b2 {
		t.Fatalf("crossed-day no_plan setting = %q, want %q", switchCurrentSetting(h), b2)
	}

	// Under Shanghai's date there is no plan at all; this call must also stay
	// no_plan rather than creating round2 or a new plan implicitly.
	shanghaiCtx := WithTimezone(ctx, "Asia/Shanghai")
	next, err := h.s.SwitchBook(shanghaiCtx, userID, b2, "test-token")
	if err != nil {
		t.Fatalf("crossed-day switch in Shanghai timezone: %v", err)
	}
	if next.TodayPlanAction != TodayPlanActionNoPlan || next.Study.HasPlan || len(switchPlans(t, h, userID)) != 1 {
		t.Fatalf("new local day switch should be no_plan without implicit plan: %+v plans=%+v", next, switchPlans(t, h, userID))
	}
}
