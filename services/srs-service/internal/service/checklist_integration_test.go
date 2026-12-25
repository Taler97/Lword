package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

// These tests exercise the word checklist against a real PostgreSQL database.
// They are opt-in through SRS_TEST_DATABASE_URL just like the unified study
// integration tests because row locks, transactions and constraints are part
// of the accepted design.

func newChecklistHarness(t *testing.T, now time.Time) *studyHarness {
	t.Helper()
	h := newStudyHarness(t, now)
	h.s.Cfg.WordChecklistEnabled = true
	return h
}

func cleanupChecklistUser(t *testing.T, h *studyHarness, userID int64, bookUID string) {
	t.Helper()
	cleanupStudyUser(t, h.r, userID, bookUID)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = h.r.Pool.Exec(ctx, `DELETE FROM vocab_checklist_states WHERE user_id=$1`, userID)
	})
}

func checklistBookUID(userID int64) string {
	return fmt.Sprintf("b_cl%d", userID)
}

func setChecklistWords(h *studyHarness, wordIDs []string, band func(i int) any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, id := range wordIDs {
		h.wordDetails[id] = map[string]any{
			"word_id": id, "lemma": "lemma " + id, "phonetic_uk": "/" + id + "/",
			"phonetic_us": "/" + id + "/", "pos": "n.", "gloss_zh": "释义",
			"freq_band": band(i),
		}
	}
}

func seedChecklistBookWithUID(t *testing.T, h *studyHarness, userID int64, bookUID string, wordIDs []string) {
	t.Helper()
	ctx := context.Background()
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "checklist test book", "test", 1, wordIDs, len(wordIDs)); err != nil {
		t.Fatalf("insert book %s: %v", bookUID, err)
	}
	h.mu.Lock()
	h.bookUID = bookUID
	h.mu.Unlock()
}

// seedChecklistBook inserts a book and makes it the current book through the
// fake user-settings endpoint used by the study harness.
func seedChecklistBook(t *testing.T, h *studyHarness, userID int64, wordIDs []string) string {
	t.Helper()
	bookUID := checklistBookUID(userID)
	seedChecklistBookWithUID(t, h, userID, bookUID, wordIDs)
	return bookUID
}

func firstChecklistWordIDs(n int, offset int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, wordID(offset+i+1))
	}
	return out
}

func requireServiceErr(t *testing.T, err error, httpStatus, code int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected HTTP %d / code %d error, got nil", httpStatus, code)
	}
	var e *errs.E
	if !errors.As(err, &e) {
		t.Fatalf("expected *errs.E, got %T: %v", err, err)
	}
	if e.HTTP != httpStatus || e.Code != code {
		t.Fatalf("error = HTTP %d / code %d (%s), want HTTP %d / code %d", e.HTTP, e.Code, e.Msg, httpStatus, code)
	}
}

func countChecklistRows(t *testing.T, h *studyHarness, userID int64) int {
	t.Helper()
	return countStudyRows(t, h.r, `SELECT count(*) FROM vocab_checklist_states WHERE user_id=$1`, userID)
}

func countUserWords(t *testing.T, h *studyHarness, userID int64) int {
	t.Helper()
	return countStudyRows(t, h.r, `SELECT count(*) FROM user_words WHERE user_id=$1`, userID)
}

func testChecklistHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

func sortedByChecklistHash(ids []string, seedParts []string) []string {
	out := append([]string(nil), ids...)
	sort.Slice(out, func(i, j int) bool {
		hi := testChecklistHash(append(append([]string{}, seedParts...), out[i])...)
		hj := testChecklistHash(append(append([]string{}, seedParts...), out[j])...)
		if hi != hj {
			return hi < hj
		}
		return out[i] < out[j]
	})
	return out
}

func TestWordChecklistAvailableSampleBandsAndDeterminism(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	// 12 words in every band: the first 10 per band are sampled, no more.
	wordIDs := firstChecklistWordIDs(36, 0)
	bandOf := map[string]int{}
	for i, id := range wordIDs {
		bandOf[id] = i/12 + 1
	}
	setChecklistWords(h, wordIDs, func(i int) any { return i/12 + 1 })

	// One word without a frequency band and one word missing from word-service
	// must be excluded without shrinking the other pools.
	noBandID := wordID(37)
	setChecklistWords(h, []string{noBandID}, func(int) any { return nil })
	missingID := wordID(38)
	h.mu.Lock()
	h.missingWord[missingID] = true
	h.mu.Unlock()
	allBookWords := append(append([]string{}, wordIDs...), noBandID, missingID)

	bookUID := seedChecklistBook(t, h, uid, allBookWords)

	view, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatalf("WordChecklist: %v", err)
	}
	if view.State != WordChecklistAvailable || view.ChecklistVersion != WordChecklistVersion || view.Result != nil {
		t.Fatalf("view = %+v", view)
	}
	if view.BookID == nil || *view.BookID != bookUID {
		t.Fatalf("book_id = %v, want %s", view.BookID, bookUID)
	}
	if len(view.Items) != 30 {
		t.Fatalf("items = %d, want 30", len(view.Items))
	}

	// Independently compute the design's per-band sha256 ordering and the
	// band-free display ordering.
	uidText := strconv.FormatInt(uid, 10)
	var expectedSelected []string
	for band := 1; band <= 3; band++ {
		var pool []string
		for _, id := range wordIDs {
			if bandOf[id] == band {
				pool = append(pool, id)
			}
		}
		pool = sortedByChecklistHash(pool, []string{WordChecklistVersion, uidText, bookUID, strconv.Itoa(band)})
		if len(pool) > 10 {
			pool = pool[:10]
		}
		expectedSelected = append(expectedSelected, pool...)
	}
	expectedOrder := sortedByChecklistHash(expectedSelected, []string{WordChecklistVersion, uidText, bookUID})

	gotOrder := make([]string, 0, len(view.Items))
	seen := map[string]bool{}
	for _, it := range view.Items {
		if seen[it.WordID] {
			t.Fatalf("duplicate word %s in sample", it.WordID)
		}
		seen[it.WordID] = true
		gotOrder = append(gotOrder, it.WordID)
		if it.Lemma != "lemma "+it.WordID {
			t.Fatalf("lemma for %s = %q", it.WordID, it.Lemma)
		}
		if it.WordID == noBandID || it.WordID == missingID {
			t.Fatalf("word without frequency metadata must not be sampled: %s", it.WordID)
		}
	}
	if !reflect.DeepEqual(gotOrder, expectedOrder) {
		t.Fatalf("sample/display order mismatch:\n got=%v\nwant=%v", gotOrder, expectedOrder)
	}

	// The public item shape must not grow frequency, phonetic, gloss or score
	// fields, and never group the response by band.
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		State            string           `json:"state"`
		ChecklistVersion string           `json:"checklist_version"`
		BookID           string           `json:"book_id"`
		Items            []map[string]any `json:"items"`
		Result           any              `json:"result"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Result != nil || len(decoded.Items) != 30 {
		t.Fatalf("decoded response = %s", raw)
	}
	for _, item := range decoded.Items {
		if len(item) != 2 {
			t.Fatalf("item exposes extra fields: %v", item)
		}
		if _, ok := item["word_id"]; !ok {
			t.Fatalf("item missing word_id: %v", item)
		}
		if _, ok := item["lemma"]; !ok {
			t.Fatalf("item missing lemma: %v", item)
		}
	}
	for _, leak := range []string{"freq_band", "phonetic", "gloss", "difficulty", "score"} {
		if strings.Contains(strings.ToLower(string(raw)), leak) {
			t.Fatalf("response leaks %q: %s", leak, raw)
		}
	}

	again, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(view, again) {
		t.Fatalf("read-only GET changed its sample:\nfirst=%+v\nsecond=%+v", view, again)
	}
	if n := countChecklistRows(t, h, uid); n != 0 {
		t.Fatalf("read-only GET persisted %d checklist rows", n)
	}
	if n := countUserWords(t, h, uid); n != 0 {
		t.Fatalf("read-only GET wrote %d user_words rows", n)
	}

	// Upstream failure while available is a retryable 503 and writes nothing.
	h.setWordFail(true)
	_, err = h.s.WordChecklist(ctx, uid)
	requireServiceErr(t, err, 503, 90002)
	h.setWordFail(false)
	if n := countChecklistRows(t, h, uid); n != 0 {
		t.Fatalf("failed GET persisted %d checklist rows", n)
	}
}

func TestWordChecklistOutOfRangeFrequencyBandsAreNotSampled(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()

	valid := firstChecklistWordIDs(3, 0)
	invalid := firstChecklistWordIDs(3, 20)
	invalidBands := []int{0, 4, -1}
	setChecklistWords(h, valid, func(i int) any { return i + 1 })
	setChecklistWords(h, invalid, func(i int) any { return invalidBands[i] })

	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))
	bookUID := seedChecklistBook(t, h, uid, append(append([]string{}, valid...), invalid...))

	view, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatalf("WordChecklist: %v", err)
	}
	if view.State != WordChecklistAvailable || len(view.Items) != len(valid) {
		t.Fatalf("invalid-band words must not enter any pool: state=%s items=%+v", view.State, view.Items)
	}
	got := make(map[string]bool, len(view.Items))
	invalidSet := make(map[string]bool, len(invalid))
	for _, id := range invalid {
		invalidSet[id] = true
	}
	for _, it := range view.Items {
		if invalidSet[it.WordID] {
			t.Fatalf("out-of-range freq_band word %s was sampled; only bands 1..3 may participate", it.WordID)
		}
		got[it.WordID] = true
	}
	for _, id := range valid {
		if !got[id] {
			t.Fatalf("valid band word %s missing from sample: %+v", id, view.Items)
		}
	}

	// Out-of-range band words are not valid checklist members either.
	_, err = h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, []string{invalid[0]})
	requireServiceErr(t, err, 400, 10001)
	if n := countChecklistRows(t, h, uid); n != 0 {
		t.Fatalf("rejected complete persisted checklist rows: %d", n)
	}
	if n := countUserWords(t, h, uid); n != 0 {
		t.Fatalf("rejected complete persisted user_words rows: %d", n)
	}

	// A book whose words are all out-of-range has no usable sample.
	uid2 := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid2, checklistBookUID(uid2))
	seedChecklistBook(t, h, uid2, invalid)
	view2, err := h.s.WordChecklist(ctx, uid2)
	if err != nil {
		t.Fatalf("WordChecklist all-invalid: %v", err)
	}
	if view2.State != WordChecklistUnavailable || len(view2.Items) != 0 {
		t.Fatalf("all-out-of-range book = %+v, want unavailable", view2)
	}
}

func TestWordChecklistShortPoolDoesNotBackfill(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	wordIDs := firstChecklistWordIDs(17, 0)
	for i, id := range wordIDs {
		if i < 12 {
			setChecklistWords(h, []string{id}, func(int) any { return 1 })
		} else if i < 15 {
			setChecklistWords(h, []string{id}, func(int) any { return 2 })
		} else {
			// Band 3 has two words but both lack lemma, so they must not be
			// sampled and band 2 must not be backfilled past its own pool.
			h.mu.Lock()
			h.wordDetails[id] = map[string]any{"word_id": id, "lemma": "", "freq_band": 3}
			h.mu.Unlock()
		}
	}
	seedChecklistBook(t, h, uid, wordIDs)

	view, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if view.State != WordChecklistAvailable || len(view.Items) != 13 {
		t.Fatalf("state=%s items=%d, want available with 10 + 3 items: %+v", view.State, len(view.Items), view)
	}
	counts := map[int]int{}
	bandOf := map[string]int{}
	for i, id := range wordIDs {
		if i < 12 {
			bandOf[id] = 1
		} else if i < 15 {
			bandOf[id] = 2
		}
	}
	for _, it := range view.Items {
		counts[bandOf[it.WordID]]++
	}
	if counts[1] != 10 || counts[2] != 3 || counts[3] != 0 {
		t.Fatalf("per-band counts = %v, want 10/3/0", counts)
	}
}

func TestWordChecklistUnavailableMatrixAndOldLearners(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()

	t.Run("flag off", func(t *testing.T) {
		h := newChecklistHarness(t, base)
		uid := uniqueStudyUser()
		cleanupChecklistUser(t, h, uid, "")
		wordIDs := firstChecklistWordIDs(12, 0)
		setChecklistWords(h, wordIDs, func(int) any { return 1 })
		seedChecklistBook(t, h, uid, wordIDs)
		h.s.Cfg.WordChecklistEnabled = false

		view, err := h.s.WordChecklist(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		if view.State != WordChecklistUnavailable || view.BookID != nil || len(view.Items) != 0 || view.Result != nil {
			t.Fatalf("flag-off view = %+v", view)
		}
		if n := countChecklistRows(t, h, uid); n != 0 {
			t.Fatalf("flag-off GET wrote %d rows", n)
		}
	})

	t.Run("no current book", func(t *testing.T) {
		h := newChecklistHarness(t, base)
		uid := uniqueStudyUser()
		cleanupChecklistUser(t, h, uid, "")
		view, err := h.s.WordChecklist(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		if view.State != WordChecklistUnavailable || view.BookID != nil || len(view.Items) != 0 || view.Result != nil {
			t.Fatalf("no-book view = %+v", view)
		}
	})

	t.Run("old learner with skipped row", func(t *testing.T) {
		h := newChecklistHarness(t, base)
		uid := uniqueStudyUser()
		cleanupChecklistUser(t, h, uid, checklistBookUID(uid))
		wordIDs := firstChecklistWordIDs(12, 0)
		setChecklistWords(h, wordIDs, func(int) any { return 1 })
		bookUID := seedChecklistBook(t, h, uid, wordIDs)
		if err := h.r.InstantSkipStudyWord(ctx, h.r.Pool, uid, wordIDs[0], bookUID, base); err != nil {
			t.Fatal(err)
		}
		h.setWordFail(true)
		view, err := h.s.WordChecklist(ctx, uid)
		h.setWordFail(false)
		if err != nil {
			t.Fatalf("unavailable must not depend on word-service: %v", err)
		}
		if view.State != WordChecklistUnavailable || view.BookID == nil || *view.BookID != bookUID ||
			len(view.Items) != 0 || view.Result != nil {
			t.Fatalf("old-learner view = %+v", view)
		}
		if n := countChecklistRows(t, h, uid); n != 0 {
			t.Fatalf("unavailable read wrote %d rows", n)
		}
	})
}

func TestWordChecklistCompleteWritesSkippedAndIsIdempotent(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	wordIDs := firstChecklistWordIDs(15, 0)
	setChecklistWords(h, wordIDs, func(int) any { return 1 })
	bookUID := seedChecklistBook(t, h, uid, wordIDs)

	before, err := h.s.WordChecklist(ctx, uid)
	if err != nil || before.State != WordChecklistAvailable {
		t.Fatalf("initial checklist = %+v, err=%v", before, err)
	}
	checked := []string{before.Items[1].WordID, before.Items[4].WordID}

	view, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, checked)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if view.State != WordChecklistCompleted || view.ChecklistVersion != WordChecklistVersion ||
		view.BookID == nil || *view.BookID != bookUID || len(view.Items) != 0 || view.Result == nil {
		t.Fatalf("completed view = %+v", view)
	}
	if view.Result.CheckedCount != len(checked) || !sameStringSet(view.Result.CheckedWordIDs, checked) ||
		view.Result.CompletedAt != iso(base) {
		t.Fatalf("completed result = %+v", view.Result)
	}

	// Every checked word is written in the existing skipped shape; unchecked
	// words create no rows, and no learning side effects appear.
	if n := countChecklistRows(t, h, uid); n != 1 {
		t.Fatalf("checklist rows = %d, want 1", n)
	}
	if n := countUserWords(t, h, uid); n != len(checked) {
		t.Fatalf("user_words rows = %d, want %d", n, len(checked))
	}
	for _, id := range checked {
		var skippedAt *time.Time
		var gotBook string
		var fsrs, mastery, lastRating *string
		var stability, difficulty, nextReview, lastReview *time.Time
		var reviewCount, lapseCount, consecutive, hints int
		if err := h.r.Pool.QueryRow(ctx, `SELECT skipped_at, book_uid, fsrs_state, mastery, last_rating, stability, difficulty,
			next_review_at, last_review_at, review_count, lapse_count, consecutive_correct_no_hint, total_hints
			FROM user_words WHERE user_id=$1 AND word_uid=$2`, uid, id).
			Scan(&skippedAt, &gotBook, &fsrs, &mastery, &lastRating, &stability, &difficulty, &nextReview, &lastReview, &reviewCount, &lapseCount, &consecutive, &hints); err != nil {
			t.Fatalf("skipped row %s: %v", id, err)
		}
		if skippedAt == nil || !skippedAt.UTC().Equal(base) || gotBook != bookUID {
			t.Fatalf("row %s skipped_at=%v book=%q", id, skippedAt, gotBook)
		}
		if fsrs != nil || mastery != nil || lastRating != nil || stability != nil || difficulty != nil ||
			nextReview != nil || lastReview != nil || reviewCount != 0 || lapseCount != 0 || consecutive != 0 || hints != 0 {
			t.Fatalf("row %s retains FSRS/counter values after skip", id)
		}
	}
	for _, q := range []string{
		`SELECT count(*) FROM study_plans WHERE user_id=$1`,
		`SELECT count(*) FROM study_attempts WHERE user_id=$1`,
		`SELECT count(*) FROM review_records WHERE user_id=$1`,
	} {
		if n := countStudyRows(t, h.r, q, uid); n != 0 {
			t.Fatalf("complete caused unexpected learning side effect (%s): %d", q, n)
		}
	}

	// Terminal state reads never call word-service.
	h.setWordFail(true)
	terminal, err := h.s.WordChecklist(ctx, uid)
	h.setWordFail(false)
	if err != nil {
		t.Fatalf("completed GET with word-service down: %v", err)
	}
	if terminal.State != WordChecklistCompleted || terminal.Result == nil ||
		terminal.Result.CompletedAt != view.Result.CompletedAt || !sameStringSet(terminal.Result.CheckedWordIDs, checked) {
		t.Fatalf("terminal read = %+v", terminal)
	}

	// Idempotent replay: same version + book + set in another order returns the
	// original snapshot and completed_at, even after time/book changed.
	h.setNow(base.Add(7 * time.Minute))
	h.mu.Lock()
	h.bookUID = "b_other111"
	h.mu.Unlock()
	replay, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, []string{checked[1], checked[0]})
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replay.Result == nil || replay.Result.CompletedAt != view.Result.CompletedAt ||
		!sameStringSet(replay.Result.CheckedWordIDs, checked) || countUserWords(t, h, uid) != len(checked) {
		t.Fatalf("idempotent replay changed snapshot: %+v", replay)
	}

	// Conflicting replays are 409 and never overwrite the snapshot or words.
	for name, call := range map[string]func() error{
		"changed set": func() error {
			_, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, []string{checked[0]})
			return err
		},
		"changed version": func() error {
			_, err := h.s.WordChecklistComplete(ctx, uid, "word-checklist-v2", bookUID, checked)
			return err
		},
		"changed book": func() error {
			_, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, "b_other999", checked)
			return err
		},
		"skip after complete": func() error {
			_, err := h.s.WordChecklistSkip(ctx, uid, WordChecklistVersion, bookUID)
			return err
		},
	} {
		requireServiceErr(t, call(), 409, 10002)
		_ = name
	}
	if n := countChecklistRows(t, h, uid); n != 1 {
		t.Fatalf("conflicting replay created extra rows: %d", n)
	}
	if n := countUserWords(t, h, uid); n != len(checked) {
		t.Fatalf("conflicting replay changed word rows: %d", n)
	}
	var storedCompletedAt time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT completed_at FROM vocab_checklist_states WHERE user_id=$1`, uid).Scan(&storedCompletedAt); err != nil {
		t.Fatal(err)
	}
	if !storedCompletedAt.UTC().Equal(base) {
		t.Fatalf("stored completed_at changed to %v", storedCompletedAt)
	}

	// The next normal study/enter plan excludes checked words. Complete itself
	// did not create a plan, as asserted above.
	h.mu.Lock()
	h.bookUID = bookUID
	h.mu.Unlock()
	entered, err := h.s.StudyEnter(ctx, uid)
	if err != nil {
		t.Fatalf("StudyEnter after complete: %v", err)
	}
	if !entered.HasPlan || entered.TotalItems == 0 {
		t.Fatalf("StudyEnter after complete = %+v", entered)
	}
	n := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id
		WHERE p.user_id=$1 AND i.word_uid = ANY($2)`, uid, checked)
	if n != 0 {
		t.Fatalf("new plan contains %d skipped checklist words", n)
	}

	// A zero-checked submission is a valid completed snapshot and is distinct
	// from a changed-set replay.
	uid2 := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid2, checklistBookUID(uid2))
	wordIDs2 := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs2, func(int) any { return 1 })
	book2 := seedChecklistBook(t, h, uid2, wordIDs2)
	zero, err := h.s.WordChecklistComplete(ctx, uid2, WordChecklistVersion, book2, []string{})
	if err != nil {
		t.Fatalf("zero-checked complete: %v", err)
	}
	if zero.State != WordChecklistCompleted || zero.Result == nil || zero.Result.CheckedCount != 0 ||
		zero.Result.CheckedWordIDs == nil || len(zero.Result.CheckedWordIDs) != 0 {
		t.Fatalf("zero-checked view = %+v", zero)
	}
	if countUserWords(t, h, uid2) != 0 {
		t.Fatalf("zero-checked complete wrote user_words rows")
	}
	b, _ := json.Marshal(zero)
	if !strings.Contains(string(b), `"checked_word_ids":[]`) {
		t.Fatalf("zero-checked JSON must serialize as []: %s", b)
	}
}

func TestWordChecklistCompleteRollsBackOnWriteFailure(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	wordIDs := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs, func(int) any { return 1 })
	bookUID := seedChecklistBook(t, h, uid, wordIDs)
	view, err := h.s.WordChecklist(ctx, uid)
	if err != nil || len(view.Items) < 2 {
		t.Fatalf("checklist = %+v err=%v", view, err)
	}
	first, failing := view.Items[0].WordID, view.Items[1].WordID

	fn := fmt.Sprintf("checklist_fail_fn_%d", uid)
	trg := fmt.Sprintf("checklist_fail_trg_%d", uid)
	if _, err := h.r.Pool.Exec(ctx, fmt.Sprintf(`CREATE OR REPLACE FUNCTION %s() RETURNS trigger AS $$ BEGIN
		IF NEW.word_uid = '%s' THEN RAISE EXCEPTION 'simulated checklist write failure'; END IF;
		RETURN NEW; END; $$ LANGUAGE plpgsql`, fn, failing)); err != nil {
		t.Fatalf("create trigger function: %v", err)
	}
	if _, err := h.r.Pool.Exec(ctx, fmt.Sprintf(`CREATE TRIGGER %s BEFORE INSERT OR UPDATE ON user_words
		FOR EACH ROW EXECUTE FUNCTION %s()`, trg, fn)); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	dropTrigger := func() {
		_, _ = h.r.Pool.Exec(ctx, fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON user_words`, trg))
		_, _ = h.r.Pool.Exec(ctx, fmt.Sprintf(`DROP FUNCTION IF EXISTS %s()`, fn))
	}
	t.Cleanup(dropTrigger)

	if _, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, []string{first, failing}); err == nil {
		t.Fatal("complete succeeded despite injected failure on second word")
	}
	if n := countChecklistRows(t, h, uid); n != 0 {
		t.Fatalf("failed complete left %d checklist rows", n)
	}
	if n := countUserWords(t, h, uid); n != 0 {
		t.Fatalf("failed complete left %d partially skipped word rows", n)
	}
	still, err := h.s.WordChecklist(ctx, uid)
	if err != nil || still.State != WordChecklistAvailable {
		t.Fatalf("after rollback state = %s err=%v, want available", still.State, err)
	}

	// Dropping the injected failure lets the exact same request succeed, which
	// also proves the failed attempt wrote no state that blocks a retry.
	dropTrigger()
	ok, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, []string{first, failing})
	if err != nil || ok.State != WordChecklistCompleted {
		t.Fatalf("retry after rollback = %+v err=%v", ok, err)
	}
	if n := countUserWords(t, h, uid); n != 2 {
		t.Fatalf("retry wrote %d rows, want 2", n)
	}
}

func TestWordChecklistSkipFlow(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	wordIDs := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs, func(int) any { return 1 })
	bookUID := seedChecklistBook(t, h, uid, wordIDs)

	// skip never needs word-service.
	h.setWordFail(true)
	view, err := h.s.WordChecklistSkip(ctx, uid, WordChecklistVersion, bookUID)
	if err != nil {
		t.Fatalf("skip with word-service down: %v", err)
	}
	if view.State != WordChecklistSkipped || view.ChecklistVersion != WordChecklistVersion ||
		view.BookID == nil || *view.BookID != bookUID || len(view.Items) != 0 || view.Result != nil {
		t.Fatalf("skipped view = %+v", view)
	}
	if n := countUserWords(t, h, uid); n != 0 {
		t.Fatalf("skip wrote %d user_words rows", n)
	}
	if n := countStudyRows(t, h.r, `SELECT count(*) FROM study_plans WHERE user_id=$1`, uid); n != 0 {
		t.Fatalf("skip wrote %d plans", n)
	}

	var state string
	var checkedCount int
	var completedAt, skippedAt *time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT state, cardinality(checked_word_ids), completed_at, skipped_at
		FROM vocab_checklist_states WHERE user_id=$1`, uid).Scan(&state, &checkedCount, &completedAt, &skippedAt); err != nil {
		t.Fatal(err)
	}
	if state != WordChecklistSkipped || checkedCount != 0 || completedAt != nil || skippedAt == nil || !skippedAt.UTC().Equal(base) {
		t.Fatalf("stored skipped row = state:%s checked:%d completed:%v skipped:%v", state, checkedCount, completedAt, skippedAt)
	}

	h.setNow(base.Add(5 * time.Minute))
	retry, err := h.s.WordChecklistSkip(ctx, uid, WordChecklistVersion, bookUID)
	if err != nil {
		t.Fatalf("idempotent skip: %v", err)
	}
	if retry.State != WordChecklistSkipped || retry.BookID == nil || *retry.BookID != bookUID {
		t.Fatalf("skip retry = %+v", retry)
	}
	var skippedAtAgain time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT skipped_at FROM vocab_checklist_states WHERE user_id=$1`, uid).Scan(&skippedAtAgain); err != nil {
		t.Fatal(err)
	}
	if !skippedAtAgain.UTC().Equal(base) {
		t.Fatalf("idempotent skip rewrote skipped_at to %v", skippedAtAgain)
	}

	terminal, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatalf("skipped GET with word-service down: %v", err)
	}
	if terminal.State != WordChecklistSkipped || terminal.Result != nil || len(terminal.Items) != 0 {
		t.Fatalf("skipped terminal = %+v", terminal)
	}

	// Different version/book and any complete call conflict with skipped.
	for _, err := range []error{
		func() error { _, e := h.s.WordChecklistSkip(ctx, uid, "word-checklist-v2", bookUID); return e }(),
		func() error { _, e := h.s.WordChecklistSkip(ctx, uid, WordChecklistVersion, "b_other999"); return e }(),
		func() error {
			_, e := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, nil)
			return e
		}(),
	} {
		requireServiceErr(t, err, 409, 10002)
	}
	if n := countChecklistRows(t, h, uid); n != 1 {
		t.Fatalf("conflicting skip calls created rows: %d", n)
	}
	if n := countUserWords(t, h, uid); n != 0 {
		t.Fatalf("skipped user gained word rows: %d", n)
	}
	h.setWordFail(false)
	still, err := h.s.WordChecklist(ctx, uid)
	if err != nil || still.State != WordChecklistSkipped {
		t.Fatalf("final skipped read = %+v err=%v", still, err)
	}
}

func TestQuickKnownRestoreAndCompletedReplay(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	wordIDs := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs, func(int) any { return 1 })
	bookUID := seedChecklistBook(t, h, uid, wordIDs)
	sample, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	checked := []string{sample.Items[0].WordID, sample.Items[1].WordID, sample.Items[2].WordID}
	completed, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, checked)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}

	// History that must survive restore: a plan/item with a historical attempt
	// for one of the skipped words.
	plan := seedStudyPlan(t, h.r, uid, "2026-12-18", "Asia/Shanghai", 5, []repo.StudyItem{
		{WordUID: checked[0], State: domain.StateWaitingAnswer, QueueRank: 1},
	})
	opID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.r.Pool.Exec(ctx, `INSERT INTO study_attempts(user_id, plan_id, word_uid, stage, choice, elapsed_ms, operation_id)
		VALUES($1,$2,$3,'quick_known','instant',500,$4::uuid)`, uid, plan.ID, checked[0], opID); err != nil {
		t.Fatalf("seed historical attempt: %v", err)
	}

	listBefore, err := h.s.QuickKnownList(ctx, uid, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if listBefore.Total != len(checked) || listBefore.Page != 1 || listBefore.PageSize != 20 || len(listBefore.Items) != len(checked) {
		t.Fatalf("quick-known before restore = %+v", listBefore)
	}
	stateBefore, err := h.s.State(ctx, uid, checked[0])
	if err != nil {
		t.Fatal(err)
	}
	if stateBefore.Mastery != "new" || stateBefore.SkippedAt == nil || stateBefore.FSRSState != nil {
		t.Fatalf("state before restore = %+v", stateBefore)
	}

	// Restore never calls word-service and deletes only the current user's
	// skipped row.
	h.setWordFail(true)
	restored, err := h.s.QuickKnownRestore(ctx, uid, checked[0])
	if err != nil || restored != (QuickKnownRestoreResponse{WordID: checked[0], Restored: true}) {
		t.Fatalf("restore = %+v err=%v", restored, err)
	}
	if n := countStudyRows(t, h.r, `SELECT count(*) FROM user_words WHERE user_id=$1 AND word_uid=$2`, uid, checked[0]); n != 0 {
		t.Fatalf("restored word still has %d rows", n)
	}
	if got := countUserWords(t, h, uid); got != len(checked)-1 {
		t.Fatalf("user_words after restore = %d, want %d", got, len(checked)-1)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND word_uid=$2`, uid, checked[0]); got != 1 {
		t.Fatalf("historical attempt changed: count=%d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items WHERE plan_id=$1 AND state='waiting_answer'`, plan.ID); got != 1 {
		t.Fatalf("existing plan item was modified: %d", got)
	}
	var stateNow string
	var storedChecked []string
	if err := h.r.Pool.QueryRow(ctx, `SELECT state, checked_word_ids FROM vocab_checklist_states WHERE user_id=$1`, uid).Scan(&stateNow, &storedChecked); err != nil {
		t.Fatal(err)
	}
	if stateNow != WordChecklistCompleted || !sameStringSet(storedChecked, checked) {
		t.Fatalf("checklist snapshot changed after restore: state=%s checked=%v", stateNow, storedChecked)
	}
	afterState, err := h.s.State(ctx, uid, checked[0])
	if err != nil {
		t.Fatal(err)
	}
	if afterState.Mastery != "new" || afterState.SkippedAt != nil || afterState.FSRSState != nil || afterState.BookUID != nil {
		t.Fatalf("state after restore = %+v", afterState)
	}

	// Repeating or targeting a word that was never skipped is a no-op false.
	if again, err := h.s.QuickKnownRestore(ctx, uid, checked[0]); err != nil || again.Restored || again.WordID != checked[0] {
		t.Fatalf("second restore = %+v err=%v", again, err)
	}
	if never, err := h.s.QuickKnownRestore(ctx, uid, wordID(999)); err != nil || never.Restored || never.WordID != wordID(999) {
		t.Fatalf("unknown-word restore = %+v err=%v", never, err)
	}
	_, err = h.s.QuickKnownRestore(ctx, uid, "w_1")
	requireServiceErr(t, err, 400, 10001)

	// Replaying the original complete request returns the original snapshot and
	// must NOT rewrite the restored word back to skipped.
	replay, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, checked)
	if err != nil {
		t.Fatalf("replay after restore with word-service down: %v", err)
	}
	if replay.State != WordChecklistCompleted || replay.Result == nil ||
		replay.Result.CompletedAt != completed.Result.CompletedAt || !sameStringSet(replay.Result.CheckedWordIDs, checked) {
		t.Fatalf("replay after restore = %+v", replay)
	}
	if n := countStudyRows(t, h.r, `SELECT count(*) FROM user_words WHERE user_id=$1 AND word_uid=$2`, uid, checked[0]); n != 0 {
		t.Fatalf("completed replay re-created the restored skipped row (%d rows)", n)
	}
	if got := countUserWords(t, h, uid); got != len(checked)-1 {
		t.Fatalf("completed replay changed user_words: %d", got)
	}

	// The remaining skipped words are still restorable while word-service is
	// down; the list shape and pagination are unchanged afterwards.
	second, err := h.s.QuickKnownRestore(ctx, uid, checked[1])
	if err != nil || !second.Restored {
		t.Fatalf("second distinct restore = %+v err=%v", second, err)
	}
	h.setWordFail(false)
	listAfter, err := h.s.QuickKnownList(ctx, uid, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if listAfter.Total != len(checked)-2 || len(listAfter.Items) != len(checked)-2 ||
		listAfter.Page != 1 || listAfter.PageSize != 20 {
		t.Fatalf("quick-known after restores = %+v", listAfter)
	}
	for _, it := range listAfter.Items {
		if it.WordID == checked[0] || it.WordID == checked[1] {
			t.Fatalf("restored word still listed: %s", it.WordID)
		}
	}
	// GET state of a restored word after word-service is back also says new.
	finalState, err := h.s.State(ctx, uid, checked[1])
	if err != nil || finalState.Mastery != "new" || finalState.SkippedAt != nil {
		t.Fatalf("final state = %+v err=%v", finalState, err)
	}
}

func TestQuickKnownRestoreIsolationAndFlagIndependent(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()

	// Two users, each with their own book, both skip the same word id.
	uidA, uidB := uniqueStudyUser(), uniqueStudyUser()
	cleanupChecklistUser(t, h, uidA, checklistBookUID(uidA))
	cleanupChecklistUser(t, h, uidB, checklistBookUID(uidB))
	sharedWord := wordID(1)
	for _, uid := range []int64{uidA, uidB} {
		setChecklistWords(h, []string{sharedWord}, func(int) any { return 1 })
		book := seedChecklistBook(t, h, uid, []string{sharedWord})
		if _, err := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, book, []string{sharedWord}); err != nil {
			t.Fatalf("complete for %d: %v", uid, err)
		}
	}
	if got := countUserWords(t, h, uidA); got != 1 {
		t.Fatalf("user A rows = %d", got)
	}
	if got := countUserWords(t, h, uidB); got != 1 {
		t.Fatalf("user B rows = %d", got)
	}

	// A third user who never skipped this word cannot restore anyone else's row.
	uidC := uniqueStudyUser()
	cleanupChecklistUser(t, h, uidC, "")
	if res, err := h.s.QuickKnownRestore(ctx, uidC, sharedWord); err != nil || res.Restored {
		t.Fatalf("stranger restore = %+v err=%v", res, err)
	}
	if got := countUserWords(t, h, uidA); got != 1 {
		t.Fatalf("stranger affected user A rows: %d", got)
	}
	if got := countUserWords(t, h, uidB); got != 1 {
		t.Fatalf("stranger affected user B rows: %d", got)
	}

	// Restoring A's word leaves B's skipped row untouched.
	if res, err := h.s.QuickKnownRestore(ctx, uidA, sharedWord); err != nil || !res.Restored {
		t.Fatalf("A restore = %+v err=%v", res, err)
	}
	if got := countUserWords(t, h, uidA); got != 0 {
		t.Fatalf("A rows after restore = %d", got)
	}
	var bSkipped *time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT skipped_at FROM user_words WHERE user_id=$1 AND word_uid=$2`, uidB, sharedWord).Scan(&bSkipped); err != nil {
		t.Fatalf("B skipped row was deleted by A restore: %v", err)
	}
	if bSkipped == nil {
		t.Fatal("B skipped_at became NULL")
	}
	if res, err := h.s.QuickKnownRestore(ctx, uidA, sharedWord); err != nil || res.Restored {
		t.Fatalf("A repeat restore = %+v err=%v", res, err)
	}

	// Restore is not behind the checklist feature flag.
	h.s.Cfg.WordChecklistEnabled = false
	if res, err := h.s.QuickKnownRestore(ctx, uidB, sharedWord); err != nil || !res.Restored {
		t.Fatalf("B restore with checklist flag off = %+v err=%v", res, err)
	}
	if got := countUserWords(t, h, uidB); got != 0 {
		t.Fatalf("B rows after restore = %d", got)
	}
	if view, err := h.s.WordChecklist(ctx, uidA); err != nil || view.State != WordChecklistUnavailable {
		t.Fatalf("flag-off GET = %+v err=%v", view, err)
	}
}

func TestWordChecklistValidationAndEligibility(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()
	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))

	wordIDs := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs, func(int) any { return 1 })
	bookUID := seedChecklistBook(t, h, uid, wordIDs)
	available, err := h.s.WordChecklist(ctx, uid)
	if err != nil || available.State != WordChecklistAvailable || len(available.Items) < 2 {
		t.Fatalf("available = %+v err=%v", available, err)
	}
	item0 := available.Items[0].WordID
	outOfSample := wordID(9999)

	// 400-level validation never writes anything.
	tooMany := make([]string, 31)
	for i := range tooMany {
		tooMany[i] = wordID(1000 + i)
	}
	badComplete := []struct {
		name    string
		version string
		book    string
		checked []string
	}{
		{"empty version", "", bookUID, nil},
		{"too-long version", strings.Repeat("v", 33), bookUID, nil},
		{"invalid book", WordChecklistVersion, "B_BAD", nil},
		{"too many ids", WordChecklistVersion, bookUID, tooMany},
		{"invalid word id", WordChecklistVersion, bookUID, []string{"w_1"}},
		{"duplicate ids", WordChecklistVersion, bookUID, []string{item0, item0}},
		{"out of sample", WordChecklistVersion, bookUID, []string{outOfSample}},
		{"one out of sample", WordChecklistVersion, bookUID, []string{item0, outOfSample}},
	}
	for _, tc := range badComplete {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.s.WordChecklistComplete(ctx, uid, tc.version, tc.book, tc.checked)
			requireServiceErr(t, err, 400, 10001)
		})
	}
	if countChecklistRows(t, h, uid) != 0 || countUserWords(t, h, uid) != 0 {
		t.Fatal("400-level validation wrote state or words")
	}

	// Stale version/current-book mismatch are 409 and write nothing.
	for _, tc := range []struct {
		name    string
		version string
		book    string
		checked []string
	}{
		{"stale version", "word-checklist-v2", bookUID, []string{item0}},
		{"not current book", WordChecklistVersion, "b_other777", []string{item0}},
	} {
		_, err := h.s.WordChecklistComplete(ctx, uid, tc.version, tc.book, tc.checked)
		requireServiceErr(t, err, 409, 10002)
	}
	for _, tc := range []struct {
		name    string
		version string
		book    string
	}{
		{"stale skip version", "word-checklist-v2", bookUID},
		{"skip not current book", WordChecklistVersion, "b_other777"},
	} {
		_, err := h.s.WordChecklistSkip(ctx, uid, tc.version, tc.book)
		requireServiceErr(t, err, 409, 10002)
	}
	if countChecklistRows(t, h, uid) != 0 || countUserWords(t, h, uid) != 0 {
		t.Fatal("409-level validation wrote state or words")
	}

	// Existing plan/learning history: GET unavailable, direct complete/skip 409,
	// no word rows or checklist row written.
	uid2 := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid2, checklistBookUID(uid2))
	seedStudyPlan(t, h.r, uid2, "2026-12-18", "Asia/Shanghai", 5, waitingStudyItems(1))
	wordIDs2 := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs2, func(int) any { return 1 })
	book2 := seedChecklistBook(t, h, uid2, wordIDs2)
	h.setWordFail(true)
	unavailable, err := h.s.WordChecklist(ctx, uid2)
	h.setWordFail(false)
	if err != nil || unavailable.State != WordChecklistUnavailable || len(unavailable.Items) != 0 {
		t.Fatalf("ineligible view = %+v err=%v", unavailable, err)
	}
	_, err = h.s.WordChecklistComplete(ctx, uid2, WordChecklistVersion, book2, []string{})
	requireServiceErr(t, err, 409, 10002)
	_, err = h.s.WordChecklistSkip(ctx, uid2, WordChecklistVersion, book2)
	requireServiceErr(t, err, 409, 10002)
	if countChecklistRows(t, h, uid2) != 0 || countUserWords(t, h, uid2) != 0 {
		t.Fatal("ineligible user gained checklist or word rows")
	}

	// Flag off blocks complete/skip with 409 and GET returns unavailable.
	h.s.Cfg.WordChecklistEnabled = false
	_, err = h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, []string{item0})
	requireServiceErr(t, err, 409, 10002)
	_, err = h.s.WordChecklistSkip(ctx, uid, WordChecklistVersion, bookUID)
	requireServiceErr(t, err, 409, 10002)
	if view, err := h.s.WordChecklist(ctx, uid); err != nil || view.State != WordChecklistUnavailable {
		t.Fatalf("flag-off GET = %+v err=%v", view, err)
	}
}

// TestWordChecklistAndRestoreUseThePerUserTransactionLock holds the same
// advisory lock the study flow uses and proves the checklist/restore calls
// block until it is released.
func TestWordChecklistAndRestoreUseThePerUserTransactionLock(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()

	uid := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid, checklistBookUID(uid))
	wordIDs := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs, func(int) any { return 1 })
	bookUID := seedChecklistBook(t, h, uid, wordIDs)
	view, err := h.s.WordChecklist(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	checked := []string{view.Items[0].WordID}

	// Complete must wait for the held user lock.
	tx, err := h.r.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.r.LockUser(ctx, tx, uid); err != nil {
		t.Fatal(err)
	}
	type completeResult struct {
		view WordChecklistView
		err  error
	}
	started := make(chan struct{})
	completeCh := make(chan completeResult, 1)
	go func() {
		close(started)
		v, e := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, checked)
		completeCh <- completeResult{v, e}
	}()
	<-started
	select {
	case res := <-completeCh:
		_ = tx.Rollback(ctx)
		t.Fatalf("WordChecklistComplete returned while user lock was held: %+v err=%v", res.view, res.err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-completeCh:
		if res.err != nil || res.view.State != WordChecklistCompleted {
			t.Fatalf("complete after lock release = %+v err=%v", res.view, res.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("complete did not finish after lock release")
	}

	// Restore must wait for the same held user lock.
	tx2, err := h.r.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.r.LockUser(ctx, tx2, uid); err != nil {
		t.Fatal(err)
	}
	started = make(chan struct{})
	restoreCh := make(chan struct {
		res QuickKnownRestoreResponse
		err error
	}, 1)
	go func() {
		close(started)
		r, e := h.s.QuickKnownRestore(ctx, uid, checked[0])
		restoreCh <- struct {
			res QuickKnownRestoreResponse
			err error
		}{r, e}
	}()
	<-started
	select {
	case res := <-restoreCh:
		_ = tx2.Rollback(ctx)
		t.Fatalf("QuickKnownRestore returned while user lock was held: %+v err=%v", res.res, res.err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx2.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-restoreCh:
		if res.err != nil || !res.res.Restored {
			t.Fatalf("restore after lock release = %+v err=%v", res.res, res.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("restore did not finish after lock release")
	}

	// StudyEnter must also wait for the same held user lock.
	uid2 := uniqueStudyUser()
	cleanupChecklistUser(t, h, uid2, checklistBookUID(uid2))
	wordIDs2 := firstChecklistWordIDs(12, 0)
	setChecklistWords(h, wordIDs2, func(int) any { return 1 })
	seedChecklistBook(t, h, uid2, wordIDs2)

	tx3, err := h.r.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.r.LockUser(ctx, tx3, uid2); err != nil {
		t.Fatal(err)
	}
	started = make(chan struct{})
	enterCh := make(chan error, 1)
	go func() {
		close(started)
		_, e := h.s.StudyEnter(ctx, uid2)
		enterCh <- e
	}()
	<-started
	select {
	case e := <-enterCh:
		_ = tx3.Rollback(ctx)
		t.Fatalf("StudyEnter returned while user lock was held: %v", e)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx3.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-enterCh:
		if e != nil {
			t.Fatalf("enter after lock release: %v", e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StudyEnter did not finish after lock release")
	}
}

// TestWordChecklistCompleteAndStudyEnterRace verifies every interleaving ends
// in one of the two accepted states: complete wins and the new plan excludes
// checked words, or enter wins and complete returns 409 without writing.
func TestWordChecklistCompleteAndStudyEnterRace(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	h := newChecklistHarness(t, base)
	ctx := context.Background()

	completeWins, enterWins := 0, 0
	for i := 0; i < 6; i++ {
		uid := uniqueStudyUser()
		cleanupChecklistUser(t, h, uid, checklistBookUID(uid))
		wordIDs := firstChecklistWordIDs(12, 0)
		setChecklistWords(h, wordIDs, func(int) any { return 1 })
		bookUID := seedChecklistBook(t, h, uid, wordIDs)
		view, err := h.s.WordChecklist(ctx, uid)
		if err != nil || len(view.Items) < 2 {
			t.Fatalf("iter %d: initial checklist = %+v err=%v", i, view, err)
		}
		checked := []string{view.Items[0].WordID, view.Items[1].WordID}

		type completeResult struct {
			view WordChecklistView
			err  error
		}
		type enterResult struct {
			view StudyView
			err  error
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		completeCh := make(chan completeResult, 1)
		enterCh := make(chan enterResult, 1)
		completeDelay, enterDelay := time.Duration(0), time.Duration(0)
		if i%2 == 1 {
			// Give enter a head start on odd iterations so both orderings get
			// a chance to be observed without requiring a specific outcome.
			completeDelay = 2 * time.Millisecond
		} else {
			enterDelay = 2 * time.Millisecond
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			time.Sleep(completeDelay)
			v, e := h.s.WordChecklistComplete(ctx, uid, WordChecklistVersion, bookUID, checked)
			completeCh <- completeResult{v, e}
		}()
		go func() {
			defer wg.Done()
			<-start
			time.Sleep(enterDelay)
			v, e := h.s.StudyEnter(ctx, uid)
			enterCh <- enterResult{v, e}
		}()
		close(start)
		wg.Wait()
		cRes := <-completeCh
		eRes := <-enterCh
		if eRes.err != nil {
			t.Fatalf("iter %d: StudyEnter err=%v (complete err=%v)", i, eRes.err, cRes.err)
		}
		if cRes.err == nil {
			completeWins++
			if cRes.view.State != WordChecklistCompleted {
				t.Fatalf("iter %d: successful complete view = %+v", i, cRes.view)
			}
			if !eRes.view.HasPlan {
				t.Fatalf("iter %d: concurrent StudyEnter produced no plan", i)
			}
			if n := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id
				WHERE p.user_id=$1 AND i.word_uid = ANY($2)`, uid, checked); n != 0 {
				t.Fatalf("iter %d: complete won but plan contains %d checked words", i, n)
			}
			if n := countUserWords(t, h, uid); n != len(checked) {
				t.Fatalf("iter %d: complete won but user_words=%d want %d", i, n, len(checked))
			}
		} else {
			enterWins++
			requireServiceErr(t, cRes.err, 409, 10002)
			if n := countStudyRows(t, h.r, `SELECT count(*) FROM vocab_checklist_states WHERE user_id=$1`, uid); n != 0 {
				t.Fatalf("iter %d: enter won but checklist rows=%d", i, n)
			}
			if n := countUserWords(t, h, uid); n != 0 {
				t.Fatalf("iter %d: enter won but user_words=%d", i, n)
			}
			if n := countStudyRows(t, h.r, `SELECT count(*) FROM study_plans WHERE user_id=$1`, uid); n != 1 {
				t.Fatalf("iter %d: enter winner plans=%d want 1", i, n)
			}
		}
	}
	t.Logf("race outcomes: completeWins=%d enterWins=%d", completeWins, enterWins)
}
