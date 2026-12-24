package service

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

var notebookStudyNow = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

type notebookStudyEnv struct {
	h         *studyHarness
	userID    int64
	bookUID   string
	bookWords []string
}

func studyWordDetail(wordUID string, band int) map[string]any {
	return map[string]any{"word_id": wordUID, "lemma": "word " + wordUID, "phonetic_uk": "/" + wordUID + "/",
		"phonetic_us": "/" + wordUID + "/", "pos": "n.", "gloss_zh": "释义", "freq_band": band}
}

// newNotebookStudyEnv gives every test its own user and a static 80-word book
// with 50/20/10 band-1/2/3 words (wordID 1001..1080). The notebook words used
// by these tests live outside this book unless a test explicitly adds one.
func newNotebookStudyEnv(t *testing.T, dailyLimit int) *notebookStudyEnv {
	t.Helper()
	h := newStudyHarness(t, notebookStudyNow)
	userID := uniqueStudyUser()
	bookWords := make([]string, 0, 80)
	for i := 1; i <= 80; i++ {
		bookWords = append(bookWords, wordID(1000+i))
	}
	bookUID := fmt.Sprintf("b_nbstudy%d", userID%100000000)
	cleanupStudyUser(t, h.r, userID, bookUID)

	if _, err := h.r.Pool.Exec(context.Background(),
		`INSERT INTO books(book_uid,name,category,difficulty,kind,word_uids,total_count) VALUES($1,$2,$3,$4,'static',$5,$6)`,
		bookUID, "notebook study test", "test", 1, bookWords, len(bookWords)); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	h.mu.Lock()
	h.bookUID = bookUID
	h.dailyLimit = dailyLimit
	for i, id := range bookWords {
		band := 1
		if i >= 50 {
			band = 2
		}
		if i >= 70 {
			band = 3
		}
		h.wordDetails[id] = studyWordDetail(id, band)
	}
	h.mu.Unlock()
	return &notebookStudyEnv{h: h, userID: userID, bookUID: bookUID, bookWords: bookWords}
}

func (e *notebookStudyEnv) setBookWords(t *testing.T, words []string) {
	t.Helper()
	if _, err := e.h.r.Pool.Exec(context.Background(),
		`UPDATE books SET word_uids=$2, total_count=$3 WHERE book_uid=$1`, e.bookUID, words, len(words)); err != nil {
		t.Fatalf("update book words: %v", err)
	}
	e.bookWords = append([]string(nil), words...)
}

func (e *notebookStudyEnv) setBand(t *testing.T, wordUID string, band int) {
	t.Helper()
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	e.h.wordDetails[wordUID] = studyWordDetail(wordUID, band)
}

func seedNotebookEntryAt(t *testing.T, r *repo.Repo, userID int64, wordUID, source string, addedAt time.Time) {
	t.Helper()
	if _, err := r.Pool.Exec(context.Background(), `INSERT INTO notebook_entries(user_id,word_uid,source,added_at)
		VALUES($1,$2,$3,$4)
		ON CONFLICT (user_id,word_uid) DO UPDATE SET source=EXCLUDED.source, added_at=EXCLUDED.added_at, removed_at=NULL`,
		userID, wordUID, source, addedAt.UTC()); err != nil {
		t.Fatalf("seed notebook entry %s: %v", wordUID, err)
	}
}

func seedLearnedStudyWord(t *testing.T, r *repo.Repo, userID int64, wordUID string, nextReview time.Time, bookUID string) {
	t.Helper()
	lastReview := notebookStudyNow.Add(-24 * time.Hour)
	if _, err := r.Pool.Exec(context.Background(), `INSERT INTO user_words(user_id,word_uid,fsrs_state,stability,difficulty,next_review_at,last_review_at,review_count,lapse_count,last_rating,consecutive_correct_no_hint,total_hints,mastery,book_uid)
		VALUES($1,$2,'review',4.5,6.2,$3,$4,4,1,'good',2,3,'familiar',$5)`,
		userID, wordUID, nextReview.UTC(), lastReview.UTC(), bookUID); err != nil {
		t.Fatalf("seed learned word %s: %v", wordUID, err)
	}
}

func seedSkippedStudyWord(t *testing.T, r *repo.Repo, userID int64, wordUID string, skippedAt time.Time, bookUID string) {
	t.Helper()
	if _, err := r.Pool.Exec(context.Background(),
		`INSERT INTO user_words(user_id,word_uid,skipped_at,book_uid) VALUES($1,$2,$3,$4)`,
		userID, wordUID, skippedAt.UTC(), bookUID); err != nil {
		t.Fatalf("seed skipped word %s: %v", wordUID, err)
	}
}

// seedPendingStudyWord leaves an unsettled normal answer in a plan whose own
// local midnight has not passed yet, so StudyEnter neither settles it nor
// forgets that the word is still pending.
func seedPendingStudyWord(t *testing.T, r *repo.Repo, userID int64, wordUID, operationID string) repo.StudyPlan {
	t.Helper()
	plan := seedStudyPlan(t, r, userID, "2026-12-16", "Pacific/Pago_Pago", 5, []repo.StudyItem{
		{WordUID: wordUID, State: domain.StateShowingDetail, QueueRank: 1},
	})
	choice, rating, elapsed := "unknown", "again", 100
	if _, err := r.InsertStudyAttempt(context.Background(), r.Pool, repo.StudyAttemptInsert{
		UserID: userID, PlanID: plan.ID, WordUID: wordUID, Stage: domain.StageFirstRecall,
		Rating: &rating, Choice: &choice, ElapsedMs: &elapsed, OperationID: operationID,
		CreatedAt: notebookStudyNow.Add(-time.Minute),
	}); err != nil {
		t.Fatalf("seed pending attempt %s: %v", wordUID, err)
	}
	return plan
}

func studyPlanItemsFor(t *testing.T, r *repo.Repo, userID int64, localDate string) []repo.StudyItem {
	t.Helper()
	rows, err := r.Pool.Query(context.Background(), `SELECT i.word_uid, i.state, i.queue_rank
		FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id
		WHERE p.user_id=$1 AND p.local_date=$2 ORDER BY i.queue_rank ASC, i.word_uid ASC`, userID, localDate)
	if err != nil {
		t.Fatalf("query study plan items: %v", err)
	}
	defer rows.Close()
	out := make([]repo.StudyItem, 0)
	for rows.Next() {
		var it repo.StudyItem
		if err := rows.Scan(&it.WordUID, &it.State, &it.QueueRank); err != nil {
			t.Fatalf("scan study plan item: %v", err)
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate study plan items: %v", err)
	}
	return out
}

func studyPlanWordUIDsFor(t *testing.T, r *repo.Repo, userID int64, localDate string) []string {
	t.Helper()
	items := studyPlanItemsFor(t, r, userID, localDate)
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].WordUID
	}
	return out
}

func requireUniqueWordUIDs(t *testing.T, words []string) {
	t.Helper()
	seen := make(map[string]bool, len(words))
	for _, id := range words {
		if seen[id] {
			t.Fatalf("duplicate word_uid %s in plan %v", id, words)
		}
		seen[id] = true
	}
}

func expectedBookDraw(t *testing.T, h *studyHarness, userID int64, localDate, bookUID string, candidates []string, n int) []string {
	t.Helper()
	pools := map[int][]string{1: {}, 2: {}, 3: {}}
	h.mu.Lock()
	for _, id := range candidates {
		detail, ok := h.wordDetails[id]
		if !ok {
			h.mu.Unlock()
			t.Fatalf("missing mock band for %s", id)
		}
		band, ok := detail["freq_band"].(int)
		if !ok {
			h.mu.Unlock()
			t.Fatalf("invalid mock band for %s: %v", id, detail["freq_band"])
		}
		p := domain.PickBand(band)
		pools[p] = append(pools[p], id)
	}
	h.mu.Unlock()
	seed := fmt.Sprintf("%d|%s|%s|study-v2", userID, localDate, bookUID)
	return domain.Draw(pools, n, seed).WordIDs
}

func TestNotebookStudyCandidateHelpers(t *testing.T) {
	active := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		active = append(active, fmt.Sprintf("n%02d", i))
	}
	cases := []struct {
		name        string
		active      []string
		unavailable map[string]bool
		needNew     int
		n           int
		want        []string
	}{
		{name: "N20 caps at floor half", active: active, needNew: 20, n: 20, want: active[:10]},
		{name: "needNew below cap wins", active: active, needNew: 4, n: 20, want: active[:4]},
		{name: "N5 caps at two", active: active, needNew: 5, n: 5, want: active[:2]},
		{name: "odd N7 caps at three", active: active, needNew: 7, n: 7, want: active[:3]},
		{name: "one new slot left", active: active, needNew: 1, n: 20, want: active[:1]},
		{name: "review fills plan", active: active, needNew: 0, n: 20, want: nil},
		{name: "N1 floor is zero", active: active, needNew: 1, n: 1, want: nil},
		{name: "unavailable skipped without backfilling past cap", active: []string{"a", "b", "c", "d", "e"},
			unavailable: map[string]bool{"b": true, "d": true}, needNew: 5, n: 10, want: []string{"a", "c", "e"}},
		{name: "fewer eligible than cap", active: []string{"z", "y"}, needNew: 10, n: 20, want: []string{"z", "y"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := filterNotebookStudyCandidates(tc.active, tc.unavailable, tc.needNew, tc.n)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("filterNotebookStudyCandidates() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNotebookStudyBookCandidatesDropUnavailableAndSelected(t *testing.T) {
	got := bookStudyCandidates([]string{"a", "b", "c", "d", "e"}, map[string]bool{"b": true}, map[string]bool{"d": true, "z": true})
	if want := []string{"a", "c", "e"}; !slices.Equal(got, want) {
		t.Fatalf("bookStudyCandidates() = %v, want %v", got, want)
	}
	got = bookStudyCandidates([]string{"a", "b"}, map[string]bool{"a": true}, map[string]bool{"b": true})
	if len(got) != 0 {
		t.Fatalf("fully excluded book candidates = %v, want empty", got)
	}
}

func TestStudyEnterNotebookPriorityAndBookBackfill(t *testing.T) {
	t.Run("N20 reviews12 saved7", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 20)
		h, userID := env.h, env.userID
		reviews := make([]string, 0, 12)
		for i := 0; i < 12; i++ {
			id := wordID(8001 + i)
			reviews = append(reviews, id)
			seedLearnedStudyWord(t, h.r, userID, id, notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute), "b_other")
		}
		saved := []string{wordID(5003), wordID(5001), wordID(5007), wordID(5002), wordID(5006), wordID(5004), wordID(5005)}
		for i, id := range saved {
			seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
		}

		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 20 || view.TotalItems != 20 || view.AnsweredCount != 0 || view.Closed ||
			view.CurrentHead == nil || view.CurrentHead.WordID != reviews[0] || view.CurrentHead.Phase != domain.PhaseAnswer {
			t.Fatalf("StudyEnter view = %+v", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if len(words) != 20 {
			t.Fatalf("plan words = %d, want 20", len(words))
		}
		if !slices.Equal(words[:12], reviews) {
			t.Fatalf("reviews first = %v, want %v", words[:12], reviews)
		}
		if !slices.Equal(words[12:19], saved) {
			t.Fatalf("notebook slots = %v, want FIFO %v", words[12:19], saved)
		}
		if !slices.Contains(env.bookWords, words[19]) {
			t.Fatalf("last slot %s is not from current book", words[19])
		}
		requireUniqueWordUIDs(t, words)
		if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, userID); got != 7 {
			t.Fatalf("active notebook entries after plan = %d, want 7", got)
		}
		if got := h.computeCallCount(); got != 0 {
			t.Fatalf("StudyEnter compute calls = %d, want 0", got)
		}
		bandCalls := h.bandCallsSnapshot()
		if len(bandCalls) != 1 || !slices.Equal(bandCalls[0], env.bookWords) {
			t.Fatalf("band calls = %v, want exactly one call for the 80 current-book candidates", bandCalls)
		}
	})

	t.Run("N20 no reviews saved33 cap10", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 20)
		h, userID := env.h, env.userID
		saved := make([]string, 0, 33)
		for i := 0; i < 33; i++ {
			id := wordID(5001 + i)
			saved = append(saved, id)
			seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-2*time.Hour+time.Duration(i)*time.Minute))
		}

		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 20 || view.TotalItems != 20 {
			t.Fatalf("StudyEnter view = %+v", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if len(words) != 20 || !slices.Equal(words[:10], saved[:10]) {
			t.Fatalf("notebook slots = %v, want first 10 of %v", words, saved)
		}
		wantBook := expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, env.bookWords, 10)
		if !slices.Equal(words[10:], wantBook) {
			t.Fatalf("book backfill = %v, want existing draw %v", words[10:], wantBook)
		}
		b1, b2, b3 := 0, 0, 0
		for _, id := range words[10:] {
			switch {
			case slices.Contains(env.bookWords[:50], id):
				b1++
			case slices.Contains(env.bookWords[50:70], id):
				b2++
			default:
				b3++
			}
		}
		if b1 != 5 || b2 != 3 || b3 != 2 {
			t.Fatalf("remaining book draw bands = %d/%d/%d, want 5/3/2", b1, b2, b3)
		}
		requireUniqueWordUIDs(t, words)
		if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, userID); got != 33 {
			t.Fatalf("active notebook entries after plan = %d, want 33", got)
		}
		bandCalls := h.bandCallsSnapshot()
		if len(bandCalls) != 1 || !slices.Equal(bandCalls[0], env.bookWords) {
			t.Fatalf("band calls = %v, want one call for current-book candidates only", bandCalls)
		}
	})

	t.Run("N5 saved8 cap2", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 5)
		h, userID := env.h, env.userID
		saved := make([]string, 0, 8)
		for i := 0; i < 8; i++ {
			id := wordID(5001 + i)
			saved = append(saved, id)
			seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
		}
		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 5 || view.TotalItems != 5 {
			t.Fatalf("StudyEnter view = %+v", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if len(words) != 5 || !slices.Equal(words[:2], saved[:2]) {
			t.Fatalf("plan = %v, want first two saved %v then three book words", words, saved[:2])
		}
		wantBook := expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, env.bookWords, 3)
		if !slices.Equal(words[2:], wantBook) {
			t.Fatalf("book backfill = %v, want %v", words[2:], wantBook)
		}
		requireUniqueWordUIDs(t, words)
		if got := len(h.bandCallsSnapshot()); got != 1 {
			t.Fatalf("band calls = %d, want 1", got)
		}
	})

	t.Run("N5 reviews3 saved8 fill new slots", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 5)
		h, userID := env.h, env.userID
		reviews := make([]string, 0, 3)
		for i := 0; i < 3; i++ {
			id := wordID(8001 + i)
			reviews = append(reviews, id)
			seedLearnedStudyWord(t, h.r, userID, id, notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute), "b_other")
		}
		saved := make([]string, 0, 8)
		for i := 0; i < 8; i++ {
			id := wordID(5001 + i)
			saved = append(saved, id)
			seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
		}
		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 5 || view.TotalItems != 5 {
			t.Fatalf("StudyEnter view = %+v", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if len(words) != 5 || !slices.Equal(words[:3], reviews) || !slices.Equal(words[3:], saved[:2]) {
			t.Fatalf("plan = %v, want reviews %v then saved %v", words, reviews, saved[:2])
		}
		requireUniqueWordUIDs(t, words)
		if got := len(h.bandCallsSnapshot()); got != 0 {
			t.Fatalf("band calls = %d, want 0 when notebook fills every new slot", got)
		}
		if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, userID); got != 8 {
			t.Fatalf("active notebook entries after plan = %d, want 8", got)
		}
	})

	t.Run("N5 reviews5 saved8 no new slots", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 5)
		h, userID := env.h, env.userID
		reviews := make([]string, 0, 5)
		for i := 0; i < 5; i++ {
			id := wordID(8001 + i)
			reviews = append(reviews, id)
			seedLearnedStudyWord(t, h.r, userID, id, notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute), "b_other")
		}
		saved := make([]string, 0, 8)
		for i := 0; i < 8; i++ {
			id := wordID(5001 + i)
			saved = append(saved, id)
			seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
		}
		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 5 || view.TotalItems != 5 {
			t.Fatalf("StudyEnter view = %+v", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if !slices.Equal(words, reviews) {
			t.Fatalf("plan = %v, want reviews only %v", words, reviews)
		}
		for _, id := range saved {
			if slices.Contains(words, id) {
				t.Fatalf("saved word %s entered a review-filled plan: %v", id, words)
			}
		}
		if got := len(h.bandCallsSnapshot()); got != 0 {
			t.Fatalf("band calls = %d, want 0", got)
		}
	})

	t.Run("N20 saved10 book shortage keeps planned N", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 20)
		h, userID := env.h, env.userID
		saved := make([]string, 0, 15)
		for i := 0; i < 15; i++ {
			id := wordID(5001 + i)
			saved = append(saved, id)
			seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
		}
		shortBook := append([]string(nil), env.bookWords[:3]...)
		env.setBookWords(t, shortBook)

		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 20 || view.TotalItems != 13 {
			t.Fatalf("StudyEnter view = %+v, want planned_n=20 total_items=13", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if len(words) != 13 || !slices.Equal(words[:10], saved[:10]) {
			t.Fatalf("plan = %v, want 10 saved + 3 short book", words)
		}
		wantBook := expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, shortBook, 10)
		if !slices.Equal(words[10:], wantBook) {
			t.Fatalf("short book draw = %v, want %v", words[10:], wantBook)
		}
		requireUniqueWordUIDs(t, words)
		bandCalls := h.bandCallsSnapshot()
		if len(bandCalls) != 1 || !slices.Equal(bandCalls[0], shortBook) {
			t.Fatalf("band calls = %v, want only the three book words", bandCalls)
		}
	})

	t.Run("notebook word also in book is not duplicated", func(t *testing.T) {
		env := newNotebookStudyEnv(t, 5)
		h, userID := env.h, env.userID
		inBook := wordID(5001)
		outOfBook := wordID(5002)
		seedNotebookEntryAt(t, h.r, userID, inBook, "manual", notebookStudyNow.Add(-2*time.Hour))
		seedNotebookEntryAt(t, h.r, userID, outOfBook, "manual", notebookStudyNow.Add(-time.Hour))
		withSaved := append([]string{inBook}, env.bookWords...)
		env.setBand(t, inBook, 1)
		env.setBookWords(t, withSaved)

		view, err := h.s.StudyEnter(context.Background(), userID)
		if err != nil {
			t.Fatalf("StudyEnter: %v", err)
		}
		if !view.HasPlan || view.PlannedN != 5 || view.TotalItems != 5 {
			t.Fatalf("StudyEnter view = %+v", view)
		}
		words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
		if len(words) != 5 || words[0] != inBook || words[1] != outOfBook {
			t.Fatalf("plan = %v, want saved %s,%s first", words, inBook, outOfBook)
		}
		candidates := make([]string, 0, len(withSaved)-1)
		for _, id := range withSaved {
			if id != inBook {
				candidates = append(candidates, id)
			}
		}
		wantBook := expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, candidates, 3)
		if !slices.Equal(words[2:], wantBook) {
			t.Fatalf("book backfill = %v, want %v", words[2:], wantBook)
		}
		requireUniqueWordUIDs(t, words)
		bandCalls := h.bandCallsSnapshot()
		if len(bandCalls) != 1 || !slices.Equal(bandCalls[0], candidates) || slices.Contains(bandCalls[0], inBook) {
			t.Fatalf("band calls = %v, want book candidates without selected saved word %s", bandCalls, inBook)
		}
	})
}

func TestStudyEnterNotebookEligibilityExclusions(t *testing.T) {
	env := newNotebookStudyEnv(t, 20)
	h, userID := env.h, env.userID
	savedAt := notebookStudyNow.Add(-2 * time.Hour)
	dueSaved := wordID(5005)
	seedNotebookEntryAt(t, h.r, userID, dueSaved, "manual", savedAt)
	seedLearnedStudyWord(t, h.r, userID, dueSaved, notebookStudyNow.Add(-time.Hour), "b_other")
	for i, id := range []string{wordID(5001), wordID(5002), wordID(5003)} {
		source := []string{"manual", "reading", "srs"}[i]
		seedNotebookEntryAt(t, h.r, userID, id, source, savedAt.Add(time.Duration(i+1)*time.Minute))
	}
	futureLearned := wordID(5004)
	seedNotebookEntryAt(t, h.r, userID, futureLearned, "manual", savedAt.Add(4*time.Minute))
	seedLearnedStudyWord(t, h.r, userID, futureLearned, notebookStudyNow.Add(12*time.Hour), "b_other")
	pending := wordID(5006)
	seedNotebookEntryAt(t, h.r, userID, pending, "reading", savedAt.Add(5*time.Minute))
	seedPendingStudyWord(t, h.r, userID, pending, studyOp(8001))
	removed := wordID(5007)
	seedNotebookEntryAt(t, h.r, userID, removed, "manual", savedAt.Add(6*time.Minute))
	if _, err := h.s.NotebookRemove(context.Background(), userID, removed); err != nil {
		t.Fatalf("NotebookRemove(%s): %v", removed, err)
	}
	eligibleLast := wordID(5008)
	seedNotebookEntryAt(t, h.r, userID, eligibleLast, "reading", savedAt.Add(7*time.Minute))
	skipped := wordID(5050)
	seedNotebookEntryAt(t, h.r, userID, skipped, "manual", savedAt.Add(-30*time.Second))
	seedSkippedStudyWord(t, h.r, userID, skipped, notebookStudyNow.Add(-time.Hour), "b_other")
	otherUser := uniqueStudyUser()
	cleanupStudyUser(t, h.r, otherUser, "")
	seedNotebookEntryAt(t, h.r, otherUser, wordID(6001), "manual", savedAt.Add(-time.Minute))

	view, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("StudyEnter: %v", err)
	}
	if !view.HasPlan || view.PlannedN != 20 || view.TotalItems != 20 {
		t.Fatalf("StudyEnter view = %+v", view)
	}
	want := append([]string{dueSaved}, wordID(5001), wordID(5002), wordID(5003), eligibleLast)
	want = append(want, expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, env.bookWords, 15)...)
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if !slices.Equal(words, want) {
		t.Fatalf("plan = %v\nwant = %v", words, want)
	}
	requireUniqueWordUIDs(t, words)
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id
		WHERE p.user_id=$1 AND p.local_date='2026-12-17' AND i.word_uid=$2`, userID, dueSaved); got != 1 {
		t.Fatalf("due saved word occurrences = %d, want 1", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, dueSaved); got != 1 {
		t.Fatalf("learned saved word's active notebook entry rows = %d, want 1", got)
	}
	for _, id := range []string{futureLearned, pending, removed, skipped, wordID(6001)} {
		if slices.Contains(words, id) {
			t.Fatalf("ineligible/other-user word %s entered plan %v", id, words)
		}
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND word_uid=$2 AND review_record_id IS NULL`, userID, pending); got != 1 {
		t.Fatalf("pending attempt changed by plan creation, unsettled rows = %d", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, pending); got != 1 {
		t.Fatalf("pending word's notebook entry removed, active rows = %d", got)
	}
	var removedAt *time.Time
	if err := h.r.Pool.QueryRow(context.Background(), `SELECT removed_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, removed).Scan(&removedAt); err != nil {
		t.Fatal(err)
	}
	if removedAt == nil {
		t.Fatal("removed notebook entry was resurrected by StudyEnter")
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, otherUser); got != 1 {
		t.Fatalf("other user's active notebook entries = %d, want 1", got)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("compute calls = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("review_records = %d, want 0", got)
	}
	bandCalls := h.bandCallsSnapshot()
	if len(bandCalls) != 1 || !slices.Equal(bandCalls[0], env.bookWords) {
		t.Fatalf("band calls = %v, want exactly current-book candidates only", bandCalls)
	}
}

func TestStudyEnterNotebookSameDayUntouchedAndNextDayReevaluates(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	saved, later := wordID(5001), wordID(5002)
	seedNotebookEntryAt(t, h.r, userID, saved, "manual", notebookStudyNow.Add(-2*time.Hour))

	first, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("day-one StudyEnter: %v", err)
	}
	if !first.HasPlan || first.PlannedN != 5 || first.TotalItems != 5 || first.CurrentHead == nil || first.CurrentHead.WordID != saved {
		t.Fatalf("day-one view = %+v", first)
	}
	dayOneItems := studyPlanItemsFor(t, h.r, userID, "2026-12-17")
	if len(dayOneItems) != 5 || dayOneItems[0].WordUID != saved {
		t.Fatalf("day-one items = %+v", dayOneItems)
	}
	if slices.Contains(studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17"), later) {
		t.Fatal("notebook word added after today's plan was created entered the existing plan")
	}

	// Changes made after the plan exists must not redraw it or change answers.
	if _, err := h.s.NotebookAdd(context.Background(), userID, later, "manual"); err != nil {
		t.Fatalf("NotebookAdd(later): %v", err)
	}
	if _, err := h.s.NotebookRemove(context.Background(), userID, saved); err != nil {
		t.Fatalf("NotebookRemove(saved): %v", err)
	}
	sameDay, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("same-day StudyEnter after notebook changes: %v", err)
	}
	if !reflect.DeepEqual(sameDay, first) {
		t.Fatalf("same-day view changed by notebook add/remove:\n got=%+v\nwant=%+v", sameDay, first)
	}
	if got := studyPlanItemsFor(t, h.r, userID, "2026-12-17"); !reflect.DeepEqual(got, dayOneItems) {
		t.Fatalf("same-day items changed by notebook add/remove:\n got=%+v\nwant=%+v", got, dayOneItems)
	}

	// A word removed after today's plan was built remains answerable and is
	// settled normally on the next day, without deleting its notebook row.
	answer, err := h.s.StudyAnswer(context.Background(), userID, saved, "known", 500, studyOp(1))
	if err != nil {
		t.Fatalf("answer removed-but-scheduled word: %v", err)
	}
	if answer.AnsweredCount != 1 || answer.CurrentHead == nil || answer.CurrentHead.WordID != saved || answer.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("answer view = %+v", answer)
	}
	next, err := h.s.StudyNext(context.Background(), userID, saved)
	if err != nil {
		t.Fatalf("next after removed-but-scheduled word: %v", err)
	}
	if next.AnsweredCount != 1 || next.CurrentHead == nil || next.CurrentHead.WordID == saved {
		t.Fatalf("next view after saved word = %+v", next)
	}
	again, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("same-day StudyEnter after answer: %v", err)
	}
	if !reflect.DeepEqual(again, next) {
		t.Fatalf("same-day view changed after answer:\n got=%+v\nwant=%+v", again, next)
	}
	dayOneItemsAnswered := studyPlanItemsFor(t, h.r, userID, "2026-12-17")
	if len(dayOneItemsAnswered) != 5 || dayOneItemsAnswered[0].State != domain.StateDone {
		t.Fatalf("day-one items after answering = %+v, want first item done", dayOneItemsAnswered)
	}
	var removedAt *time.Time
	if err := h.r.Pool.QueryRow(context.Background(), `SELECT removed_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, saved).Scan(&removedAt); err != nil {
		t.Fatal(err)
	}
	if removedAt == nil {
		t.Fatal("notebook removal was undone by StudyAnswer/StudyNext")
	}

	h.setNow(notebookStudyNow.Add(24 * time.Hour)) // Dec 18 10:00 UTC = 18:00 Asia/Shanghai
	dayTwo, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("day-two StudyEnter: %v", err)
	}
	if !dayTwo.HasPlan || dayTwo.LocalDate != "2026-12-18" || dayTwo.PlannedN != 5 || dayTwo.TotalItems != 5 {
		t.Fatalf("day-two view = %+v", dayTwo)
	}
	calls := h.computeCallsSnapshot()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0].WordID != saved || calls[0][0].Rating != "easy" {
		t.Fatalf("day-two enter settlement compute calls = %+v", calls)
	}
	wantDayTwo := append([]string{saved, later}, expectedBookDraw(t, h, userID, "2026-12-18", env.bookUID, env.bookWords, 3)...)
	dayTwoWords := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-18")
	if !slices.Equal(dayTwoWords, wantDayTwo) {
		t.Fatalf("day-two plan = %v, want %v", dayTwoWords, wantDayTwo)
	}
	requireUniqueWordUIDs(t, dayTwoWords)
	var fsrsState string
	var nextReview time.Time
	if err := h.r.Pool.QueryRow(context.Background(), `SELECT fsrs_state, next_review_at FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, saved).Scan(&fsrsState, &nextReview); err != nil {
		t.Fatalf("settled saved word missing: %v", err)
	}
	wantNextReview := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC) // midnight after the day-one plan date
	if fsrsState == "" || !nextReview.UTC().Equal(wantNextReview) {
		t.Fatalf("settled saved word state=%q next_review=%v want non-empty state and %v", fsrsState, nextReview, wantNextReview)
	}
	if err := h.r.Pool.QueryRow(context.Background(), `SELECT removed_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, saved).Scan(&removedAt); err != nil {
		t.Fatal(err)
	}
	if removedAt == nil {
		t.Fatal("learning deleted or reactivated the removed notebook entry")
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, saved); got != 0 {
		t.Fatalf("removed saved word active rows after learning = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, later); got != 1 {
		t.Fatalf("later saved word active rows after learning = %d, want 1", got)
	}
	if got := studyPlanItemsFor(t, h.r, userID, "2026-12-17"); !reflect.DeepEqual(got, dayOneItemsAnswered) {
		t.Fatalf("day-one plan changed while creating day-two plan:\n got=%+v\nwant=%+v", got, dayOneItemsAnswered)
	}
}

func TestStudyEnterNotebookUnansweredWordsCarryToNextDay(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	saved := []string{wordID(5001), wordID(5002)}
	for i, id := range saved {
		seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Duration(2-i)*time.Hour))
	}
	if _, err := h.s.StudyEnter(context.Background(), userID); err != nil {
		t.Fatalf("day-one StudyEnter: %v", err)
	}
	dayOneItems := studyPlanItemsFor(t, h.r, userID, "2026-12-17")
	if len(dayOneItems) != 5 || dayOneItems[0].WordUID != saved[0] || dayOneItems[1].WordUID != saved[1] {
		t.Fatalf("day-one items = %+v", dayOneItems)
	}
	dayOneWords := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")

	h.setNow(notebookStudyNow.Add(24 * time.Hour))
	dayTwo, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("day-two StudyEnter: %v", err)
	}
	if !dayTwo.HasPlan || dayTwo.LocalDate != "2026-12-18" || dayTwo.PlannedN != 5 || dayTwo.TotalItems != 5 {
		t.Fatalf("day-two view = %+v", dayTwo)
	}
	dayTwoWords := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-18")
	if !slices.Equal(dayTwoWords[:2], saved) {
		t.Fatalf("day-two plan starts %v, want still-unanswered saved words %v", dayTwoWords, saved)
	}
	requireUniqueWordUIDs(t, dayTwoWords)
	if h.computeCallCount() != 0 {
		t.Fatalf("unanswered plan caused compute calls = %d, want 0", h.computeCallCount())
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, userID); got != 2 {
		t.Fatalf("active saved entries after unanswered days = %d, want 2", got)
	}
	if got := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17"); !slices.Equal(got, dayOneWords) {
		t.Fatalf("day-one words changed: got %v want %v", got, dayOneWords)
	}
	dayOneAfter := studyPlanItemsFor(t, h.r, userID, "2026-12-17")
	if !reflect.DeepEqual(dayOneAfter, dayOneItems) {
		t.Fatalf("day-one items changed: got %+v want %+v", dayOneAfter, dayOneItems)
	}
}

func TestStudyEnterNotebookPendingAttemptExcluded(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	pending := wordID(5001)
	seedNotebookEntryAt(t, h.r, userID, pending, "manual", notebookStudyNow.Add(-time.Hour))
	seedPendingStudyWord(t, h.r, userID, pending, studyOp(8001))

	view, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("StudyEnter: %v", err)
	}
	if !view.HasPlan || view.PlannedN != 5 || view.TotalItems != 5 {
		t.Fatalf("StudyEnter view = %+v", view)
	}
	want := expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, env.bookWords, 5)
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if !slices.Equal(words, want) {
		t.Fatalf("plan = %v, want book-only draw %v (pending saved word must be excluded)", words, want)
	}
	if slices.Contains(words, pending) {
		t.Fatalf("pending saved word %s appeared in new plan %v", pending, words)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND word_uid=$2 AND review_record_id IS NULL`, userID, pending); got != 1 {
		t.Fatalf("pending attempt no longer unsettled: %d rows", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, pending); got != 1 {
		t.Fatalf("pending saved word left notebook: active rows = %d", got)
	}
	oldItems := studyPlanItemsFor(t, h.r, userID, "2026-12-16")
	if len(oldItems) != 1 || oldItems[0].WordUID != pending || oldItems[0].State != domain.StateShowingDetail {
		t.Fatalf("old pending plan changed: %+v", oldItems)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("compute calls = %d, want 0", got)
	}
	bandCalls := h.bandCallsSnapshot()
	if len(bandCalls) != 1 || !slices.Equal(bandCalls[0], env.bookWords) {
		t.Fatalf("band calls = %v, want current-book candidates only", bandCalls)
	}
}

func TestStudyEnterNotebookOrderingTieAndReAdd(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	tieAt := notebookStudyNow.Add(-2 * time.Hour)
	for _, id := range []string{wordID(5003), wordID(5001), wordID(5002)} {
		seedNotebookEntryAt(t, h.r, userID, id, "manual", tieAt)
	}
	if _, err := h.s.StudyEnter(context.Background(), userID); err != nil {
		t.Fatalf("day-one StudyEnter: %v", err)
	}
	dayOne := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	wantTie := []string{wordID(5001), wordID(5002), wordID(5003)}
	if len(dayOne) < 2 || !slices.Equal(dayOne[:2], wantTie[:2]) {
		t.Fatalf("tie-broken saved order = %v, want %v first", dayOne, wantTie)
	}

	if _, err := h.s.NotebookAdd(context.Background(), userID, wordID(5001), "manual"); err != nil {
		t.Fatalf("re-add existing saved word: %v", err)
	}
	gotOrder, err := h.r.NotebookCandidateWordUIDs(context.Background(), h.r.Pool, userID)
	if err != nil {
		t.Fatalf("NotebookCandidateWordUIDs: %v", err)
	}
	wantOrder := []string{wordID(5002), wordID(5003), wordID(5001)}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("order after re-add = %v, want %v", gotOrder, wantOrder)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1`, userID); got != 3 {
		t.Fatalf("notebook rows after re-add = %d, want 3", got)
	}
	var refreshed time.Time
	if err := h.r.Pool.QueryRow(context.Background(), `SELECT added_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, wordID(5001)).Scan(&refreshed); err != nil {
		t.Fatal(err)
	}
	if !refreshed.After(tieAt) {
		t.Fatalf("re-add did not refresh added_at: %v not after %v", refreshed, tieAt)
	}

	h.setNow(notebookStudyNow.Add(24 * time.Hour))
	if _, err := h.s.StudyEnter(context.Background(), userID); err != nil {
		t.Fatalf("day-two StudyEnter: %v", err)
	}
	dayTwo := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-18")
	if len(dayTwo) < 2 || !slices.Equal(dayTwo[:2], wantOrder[:2]) {
		t.Fatalf("day-two saved order = %v, want re-added word at tail so %v first", dayTwo, wantOrder[:2])
	}
	requireUniqueWordUIDs(t, dayTwo)
}

func TestStudyEnterNotebookBandFailureRollsBackWholePlan(t *testing.T) {
	env := newNotebookStudyEnv(t, 20)
	h, userID := env.h, env.userID
	saved := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		id := wordID(5001 + i)
		saved = append(saved, id)
		seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
	}
	h.setWordFail(true)
	_, err := h.s.StudyEnter(context.Background(), userID)
	if err == nil || !strings.Contains(err.Error(), "word-service unavailable") {
		t.Fatalf("StudyEnter with band failure = %v, want word-service unavailable", err)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plans WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("study_plans after failed band lookup = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plan_items i JOIN study_plans p ON p.id=i.plan_id WHERE p.user_id=$1`, userID); got != 0 {
		t.Fatalf("study_plan_items after failed band lookup = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, userID); got != 10 {
		t.Fatalf("active notebook entries after rollback = %d, want 10", got)
	}

	h.setWordFail(false)
	view, err := h.s.StudyEnter(context.Background(), userID)
	if err != nil {
		t.Fatalf("StudyEnter retry: %v", err)
	}
	if !view.HasPlan || view.PlannedN != 20 || view.TotalItems != 20 {
		t.Fatalf("retry view = %+v", view)
	}
	want := append(append([]string(nil), saved...), expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, env.bookWords, 10)...)
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if !slices.Equal(words, want) {
		t.Fatalf("retry plan = %v, want %v", words, want)
	}
	requireUniqueWordUIDs(t, words)
}

func TestStudyEnterNotebookSerializesWithNotebookAddLock(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	saved := wordID(5001)
	ctx := context.Background()
	tx, err := h.r.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lock-holder tx: %v", err)
	}
	defer tx.Rollback(ctx)
	if err := h.r.AcquireStudyUserLock(ctx, tx, userID); err != nil {
		t.Fatalf("AcquireStudyUserLock: %v", err)
	}
	if _, err := h.r.UpsertNotebook(ctx, tx, userID, saved, "manual"); err != nil {
		t.Fatalf("notebook insert on lock-holder tx: %v", err)
	}

	type enterResult struct {
		view StudyView
		err  error
	}
	results := make(chan enterResult, 1)
	go func() {
		v, e := h.s.StudyEnter(ctx, userID)
		results <- enterResult{view: v, err: e}
	}()

	deadline := time.Now().Add(5 * time.Second)
	blocked := false
	for time.Now().Before(deadline) {
		var waiting int
		if err := h.r.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks
			WHERE locktype='advisory' AND NOT granted AND objsubid=1
				AND ((classid::bigint << 32) | objid::bigint) = ((0x535253::bigint << 40) | $1::bigint)`, userID).Scan(&waiting); err != nil {
			t.Fatalf("query pg_locks: %v", err)
		}
		if waiting > 0 {
			blocked = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case res := <-results:
		t.Fatalf("StudyEnter finished before notebook add committed: view=%+v err=%v", res.view, res.err)
	default:
	}
	if !blocked {
		t.Fatal("StudyEnter never blocked on the per-user notebook/plan advisory lock")
	}
	if _, ok, err := h.r.GetStudyPlan(ctx, h.r.Pool, userID, "2026-12-17"); err != nil {
		t.Fatalf("GetStudyPlan while lock held: %v", err)
	} else if ok {
		t.Fatal("StudyEnter created a plan while the notebook add transaction held the lock")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit notebook add tx: %v", err)
	}
	select {
	case res := <-results:
		if res.err != nil {
			t.Fatalf("StudyEnter after lock release: %v", res.err)
		}
		if !res.view.HasPlan || res.view.PlannedN != 5 || res.view.TotalItems != 5 || res.view.CurrentHead == nil || res.view.CurrentHead.WordID != saved {
			t.Fatalf("StudyEnter after lock release view = %+v", res.view)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StudyEnter did not finish after the notebook add lock was released")
	}
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if len(words) != 5 || words[0] != saved {
		t.Fatalf("plan after serialized notebook add = %v, want saved word %s first", words, saved)
	}
	requireUniqueWordUIDs(t, words)
}

func TestNotebookRemoveSerializesWithStudyEnterLock(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	saved := wordID(5001)
	seedNotebookEntryAt(t, h.r, userID, saved, "manual", notebookStudyNow.Add(-time.Hour))
	ctx := context.Background()
	tx, err := h.r.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lock-holder tx: %v", err)
	}
	defer tx.Rollback(ctx)
	if err := h.r.AcquireStudyUserLock(ctx, tx, userID); err != nil {
		t.Fatalf("AcquireStudyUserLock: %v", err)
	}

	type removeResult struct {
		response NotebookRemoveResponse
		err      error
	}
	results := make(chan removeResult, 1)
	go func() {
		r, e := h.s.NotebookRemove(ctx, userID, saved)
		results <- removeResult{response: r, err: e}
	}()

	deadline := time.Now().Add(5 * time.Second)
	blocked := false
	for time.Now().Before(deadline) {
		var waiting int
		if err := h.r.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks
			WHERE locktype='advisory' AND NOT granted AND objsubid=1
				AND ((classid::bigint << 32) | objid::bigint) = ((0x535253::bigint << 40) | $1::bigint)`, userID).Scan(&waiting); err != nil {
			t.Fatalf("query pg_locks: %v", err)
		}
		if waiting > 0 {
			blocked = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case res := <-results:
		t.Fatalf("NotebookRemove finished while the per-user lock was held: response=%+v err=%v", res.response, res.err)
	default:
	}
	if !blocked {
		t.Fatal("NotebookRemove never blocked on the per-user study/notebook advisory lock")
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, saved); got != 1 {
		t.Fatalf("active saved rows while remove is blocked = %d, want 1", got)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit lock-holder tx: %v", err)
	}
	select {
	case res := <-results:
		if res.err != nil {
			t.Fatalf("NotebookRemove after lock release: %v", res.err)
		}
		if res.response.WordID != saved || !res.response.Removed {
			t.Fatalf("NotebookRemove after lock release = %+v", res.response)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("NotebookRemove did not finish after the lock was released")
	}
	var removedAt *time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT removed_at FROM notebook_entries WHERE user_id=$1 AND word_uid=$2`, userID, saved).Scan(&removedAt); err != nil {
		t.Fatal(err)
	}
	if removedAt == nil {
		t.Fatal("committed NotebookRemove left the entry active")
	}

	view, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter after remove: %v", err)
	}
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if !slices.Equal(words, expectedBookDraw(t, h, userID, "2026-12-17", env.bookUID, env.bookWords, 5)) {
		t.Fatalf("plan after committed notebook remove = %v, want 5 book draws without removed word", words)
	}
	if view.PlannedN != 5 || view.TotalItems != 5 || view.CurrentHead == nil || view.CurrentHead.WordID == saved {
		t.Fatalf("StudyEnter after remove view = %+v", view)
	}
	requireUniqueWordUIDs(t, words)
}

func TestStudyEnterNotebookConcurrentCallsCreateSinglePlan(t *testing.T) {
	env := newNotebookStudyEnv(t, 20)
	h, userID := env.h, env.userID
	saved := make([]string, 0, 15)
	for i := 0; i < 15; i++ {
		id := wordID(5001 + i)
		saved = append(saved, id)
		seedNotebookEntryAt(t, h.r, userID, id, "manual", notebookStudyNow.Add(-time.Hour+time.Duration(i)*time.Minute))
	}
	const callers = 8
	type enterResult struct {
		view StudyView
		err  error
	}
	results := make(chan enterResult, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := h.s.StudyEnter(context.Background(), userID)
			results <- enterResult{view: v, err: e}
		}()
	}
	wg.Wait()
	close(results)
	var planUID string
	for res := range results {
		if res.err != nil {
			t.Fatalf("concurrent StudyEnter: %v", res.err)
		}
		if !res.view.HasPlan || res.view.PlanUID == nil || res.view.PlannedN != 20 || res.view.TotalItems != 20 {
			t.Fatalf("concurrent StudyEnter view = %+v", res.view)
		}
		if planUID == "" {
			planUID = *res.view.PlanUID
		} else if *res.view.PlanUID != planUID {
			t.Fatalf("concurrent callers returned different plan UIDs: %s vs %s", *res.view.PlanUID, planUID)
		}
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_plans WHERE user_id=$1`, userID); got != 1 {
		t.Fatalf("study_plans after concurrent enters = %d, want 1", got)
	}
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if len(words) != 20 || !slices.Equal(words[:10], saved[:10]) {
		t.Fatalf("concurrent plan = %v, want ten saved words first", words)
	}
	requireUniqueWordUIDs(t, words)
}

func TestStudyEnterNotebookInstantSkipExcludesFromNextPlan(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	skipped, remaining := wordID(5001), wordID(5002)
	seedNotebookEntryAt(t, h.r, userID, skipped, "manual", notebookStudyNow.Add(-2*time.Hour))
	seedNotebookEntryAt(t, h.r, userID, remaining, "reading", notebookStudyNow.Add(-time.Hour))
	ctx := context.Background()

	first, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter: %v", err)
	}
	if !first.HasPlan || first.TotalItems != 5 || first.CurrentHead == nil || first.CurrentHead.WordID != skipped {
		t.Fatalf("day-one view = %+v", first)
	}
	if _, err := h.s.StudyAnswer(ctx, userID, skipped, "instant", 0, studyOp(9101)); err != nil {
		t.Fatalf("instant answer on notebook candidate: %v", err)
	}
	var fsrsState *string
	var skippedAt *time.Time
	if err := h.r.Pool.QueryRow(ctx, `SELECT fsrs_state, skipped_at FROM user_words WHERE user_id=$1 AND word_uid=$2`, userID, skipped).Scan(&fsrsState, &skippedAt); err != nil {
		t.Fatalf("query skipped notebook word: %v", err)
	}
	if skippedAt == nil || fsrsState != nil {
		t.Fatalf("instant skipped candidate state fsrs=%v skipped_at=%v, want skipped with cleared FSRS", fsrsState, skippedAt)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM study_attempts WHERE user_id=$1 AND word_uid=$2 AND stage='quick_known' AND choice='instant' AND review_record_id IS NULL`, userID, skipped); got != 1 {
		t.Fatalf("quick_known instant attempts = %d, want 1", got)
	}
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("compute calls after instant = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 0 {
		t.Fatalf("review_records after instant = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND word_uid=$2 AND removed_at IS NULL`, userID, skipped); got != 1 {
		t.Fatalf("instant removed or deactivated saved word: active rows = %d, want 1", got)
	}
	next, err := h.s.StudyNext(ctx, userID, skipped)
	if err != nil {
		t.Fatalf("StudyNext after instant: %v", err)
	}
	if next.AnsweredCount != 1 || next.CurrentHead == nil || next.CurrentHead.WordID != remaining {
		t.Fatalf("view after instant skip = %+v", next)
	}

	h.setNow(notebookStudyNow.Add(24 * time.Hour))
	dayTwo, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("day-two StudyEnter: %v", err)
	}
	if !dayTwo.HasPlan || dayTwo.LocalDate != "2026-12-18" || dayTwo.TotalItems != 5 {
		t.Fatalf("day-two view = %+v", dayTwo)
	}
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-18")
	if len(words) != 5 || words[0] != remaining || slices.Contains(words, skipped) {
		t.Fatalf("day-two plan = %v, want remaining saved %s first and skipped %s excluded", words, remaining, skipped)
	}
	wantBook := expectedBookDraw(t, h, userID, "2026-12-18", env.bookUID, env.bookWords, 4)
	if !slices.Equal(words[1:], wantBook) {
		t.Fatalf("day-two book backfill = %v, want %v (instant skip must not backfill another saved word)", words[1:], wantBook)
	}
	requireUniqueWordUIDs(t, words)
	if got := h.computeCallCount(); got != 0 {
		t.Fatalf("compute calls after day-two enter = %d, want 0", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM notebook_entries WHERE user_id=$1 AND removed_at IS NULL`, userID); got != 2 {
		t.Fatalf("active notebook entries after instant + day-two plan = %d, want 2", got)
	}
}

func TestNotebookWordLearningDoesNotInflateCurrentBookProgress(t *testing.T) {
	env := newNotebookStudyEnv(t, 5)
	h, userID := env.h, env.userID
	ctx := context.Background()
	inBook := wordID(1040) // index 39, already in the current book
	outOfBook := wordID(5001)
	seedNotebookEntryAt(t, h.r, userID, inBook, "manual", notebookStudyNow.Add(-2*time.Hour))
	seedNotebookEntryAt(t, h.r, userID, outOfBook, "reading", notebookStudyNow.Add(-time.Hour))

	settingsBefore, err := h.s.settings(ctx, userID)
	if err != nil {
		t.Fatalf("settings before: %v", err)
	}
	if settingsBefore.CurrentBookUID != env.bookUID {
		t.Fatalf("current book before = %q, want %q", settingsBefore.CurrentBookUID, env.bookUID)
	}
	bookBefore, ok, err := h.r.GetBook(ctx, userID, env.bookUID)
	if err != nil || !ok {
		t.Fatalf("GetBook before: ok=%v err=%v", ok, err)
	}
	if bookBefore.LearnedCount != 0 || bookBefore.TotalCount != 80 {
		t.Fatalf("book before learning = learned %d / total %d, want 0 / 80", bookBefore.LearnedCount, bookBefore.TotalCount)
	}
	listBefore, err := h.s.ListBooks(ctx, userID, "")
	if err != nil {
		t.Fatalf("ListBooks before: %v", err)
	}
	before := findBookResponse(t, listBefore, env.bookUID)
	if before.LearnedCount != 0 || before.Progress != 0 || before.TotalCount != 80 {
		t.Fatalf("ListBooks before learning = %+v", before)
	}
	detailBefore, err := h.s.BookDetail(ctx, userID, env.bookUID)
	if err != nil {
		t.Fatalf("BookDetail before: %v", err)
	}
	if detailBefore.LearnedCount != 0 || detailBefore.Progress != 0 || detailBefore.TotalCount != 80 {
		t.Fatalf("BookDetail before learning = %+v", detailBefore)
	}

	view, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("StudyEnter: %v", err)
	}
	if !view.HasPlan || view.TotalItems != 5 || view.CurrentHead == nil || view.CurrentHead.WordID != inBook {
		t.Fatalf("view = %+v", view)
	}
	words := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-17")
	if !slices.Equal(words[:2], []string{inBook, outOfBook}) {
		t.Fatalf("plan = %v, want saved words %s,%s first", words, inBook, outOfBook)
	}

	for i, word := range words {
		if _, err := h.s.StudyAnswer(ctx, userID, word, "known", 500, studyOp(9200+i)); err != nil {
			t.Fatalf("answer[%d] word %s: %v", i, word, err)
		}
		if _, err := h.s.StudyNext(ctx, userID, word); err != nil {
			t.Fatalf("next[%d] word %s: %v", i, word, err)
		}
	}
	if got := h.computeCallCount(); got != 1 {
		t.Fatalf("compute calls after completing plan = %d, want 1", got)
	}
	if got := countStudyRows(t, h.r, `SELECT count(*) FROM review_records WHERE user_id=$1`, userID); got != 5 {
		t.Fatalf("review_records after completing plan = %d, want 5", got)
	}

	bookAfter, ok, err := h.r.GetBook(ctx, userID, env.bookUID)
	if err != nil || !ok {
		t.Fatalf("GetBook after: ok=%v err=%v", ok, err)
	}
	// The plan learned the in-book saved word plus three drawn book words.
	// The fourth learned word is saved out of book and must not be counted.
	if bookAfter.LearnedCount != 4 || bookAfter.TotalCount != 80 {
		t.Fatalf("book after learning = learned %d / total %d, want only in-book plan words counted (4 / 80)", bookAfter.LearnedCount, bookAfter.TotalCount)
	}
	if !slices.Equal(bookAfter.WordUIDs, bookBefore.WordUIDs) || slices.Contains(bookAfter.WordUIDs, outOfBook) {
		t.Fatalf("book.word_uids changed or gained out-of-book saved word: len=%d", len(bookAfter.WordUIDs))
	}
	if _, ok := slices.BinarySearch(bookAfter.WordUIDs, outOfBook); ok {
		t.Fatalf("out-of-book saved word %s was written into book.word_uids", outOfBook)
	}
	listAfter, err := h.s.ListBooks(ctx, userID, "")
	if err != nil {
		t.Fatalf("ListBooks after: %v", err)
	}
	after := findBookResponse(t, listAfter, env.bookUID)
	if after.LearnedCount != 4 || after.TotalCount != 80 || after.Progress != percentage(4, 80) {
		t.Fatalf("ListBooks after learning = %+v, want learned 4 / total 80 / progress %d", after, percentage(4, 80))
	}
	detailAfter, err := h.s.BookDetail(ctx, userID, env.bookUID)
	if err != nil {
		t.Fatalf("BookDetail after: %v", err)
	}
	if detailAfter.LearnedCount != 4 || detailAfter.TotalCount != 80 || detailAfter.Progress != percentage(4, 80) {
		t.Fatalf("BookDetail after learning = %+v, want learned 4 / total 80 / progress %d", detailAfter, percentage(4, 80))
	}
	settingsAfter, err := h.s.settings(ctx, userID)
	if err != nil {
		t.Fatalf("settings after: %v", err)
	}
	if settingsAfter.CurrentBookUID != settingsBefore.CurrentBookUID {
		t.Fatalf("current_book changed after learning out-of-book saved word: got %q want %q", settingsAfter.CurrentBookUID, settingsBefore.CurrentBookUID)
	}
	for _, id := range []string{inBook, outOfBook} {
		var owner *string
		if err := h.r.Pool.QueryRow(ctx, `SELECT book_uid FROM user_words WHERE user_id=$1 AND word_uid=$2 AND fsrs_state IS NOT NULL`, userID, id).Scan(&owner); err != nil {
			t.Fatalf("learned saved word %s missing user_words row: %v", id, err)
		}
		if owner == nil || *owner != env.bookUID {
			t.Fatalf("learned saved word %s book_uid = %v, want plan book %q", id, owner, env.bookUID)
		}
	}

	h.setNow(notebookStudyNow.Add(24 * time.Hour))
	dayTwo, err := h.s.StudyEnter(ctx, userID)
	if err != nil {
		t.Fatalf("day-two StudyEnter: %v", err)
	}
	if !dayTwo.HasPlan || dayTwo.LocalDate != "2026-12-18" {
		t.Fatalf("day-two view = %+v", dayTwo)
	}
	dayTwoWords := studyPlanWordUIDsFor(t, h.r, userID, "2026-12-18")
	occurrences := 0
	for _, id := range dayTwoWords {
		if id == outOfBook {
			occurrences++
		}
	}
	if occurrences != 1 || !slices.Contains(dayTwoWords, inBook) {
		t.Fatalf("day-two review words = %v, want global due review to include learned saved words %s and %s exactly once", dayTwoWords, inBook, outOfBook)
	}
}

func findBookResponse(t *testing.T, books []BookResponse, bookUID string) BookResponse {
	t.Helper()
	for _, b := range books {
		if b.ID == bookUID {
			return b
		}
	}
	t.Fatalf("book %s not found in ListBooks response", bookUID)
	return BookResponse{}
}
