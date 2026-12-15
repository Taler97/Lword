package domain

import (
	"testing"
	"time"
)

func TestSelfEvalAndRatingMapping(t *testing.T) {
	for in, want := range map[string]string{"unknown": "again", "vague": "hard", "known": "good"} {
		got, ok := SelfEvalToRating(in)
		if !ok || got != want {
			t.Errorf("SelfEvalToRating(%q)=(%q,%v)", in, got, ok)
		}
	}
	if _, ok := SelfEvalToRating("easy"); ok {
		t.Fatal("self evaluation does not have easy")
	}
	for rating, grade := range RatingToGrade {
		if grade < 1 || grade > 4 || !ValidRating(rating) {
			t.Fatalf("bad rating mapping %q=%d", rating, grade)
		}
	}
	if ValidRating("unknown") || ValidRating("") {
		t.Fatal("invalid rating accepted")
	}
}

func TestEffectiveRatingHintOverrides(t *testing.T) {
	cases := [][3]string{
		{"good", "none", "good"}, {"easy", "none", "easy"}, {"hard", "none", "hard"}, {"again", "none", "again"},
		{"good", "l1", "hard"}, {"easy", "l1", "hard"}, {"good", "l2", "hard"}, {"easy", "l2", "hard"},
		{"good", "l3", "again"}, {"easy", "l3", "again"}, {"hard", "l3", "again"},
		{"again", "l1", "again"}, {"again", "l3", "again"}, {"hard", "l1", "hard"}, {"hard", "l2", "hard"},
	}
	for _, c := range cases {
		got, ok := EffectiveRating(c[0], c[1])
		if !ok || got != c[2] {
			t.Errorf("EffectiveRating(%q,%q)=(%q,%v) want %q", c[0], c[1], got, ok, c[2])
		}
	}
	if _, ok := EffectiveRating("good", "l4"); ok {
		t.Fatal("bad hint must be rejected")
	}
	if _, ok := EffectiveRating("nonsense", "none"); ok {
		t.Fatal("bad rating must be rejected")
	}
	if ValidHint("l4") || !ValidHint("none") {
		t.Fatal("hint validation mismatch")
	}
}

func TestCountsMasteryAndStateTransitions(t *testing.T) {
	for _, tc := range []struct {
		prev         int
		rating, hint string
		want         int
	}{
		{2, "good", "none", 3}, {2, "easy", "none", 3}, {2, "hard", "none", 0}, {2, "again", "none", 0}, {2, "good", "l1", 0}, {-5, "again", "none", 0},
	} {
		if got := NextConsecutiveCorrect(tc.prev, tc.rating, tc.hint); got != tc.want {
			t.Errorf("count(%d,%q,%q)=%d", tc.prev, tc.rating, tc.hint, got)
		}
	}
	if got := DeriveMastery(false, nil, 0); got != "new" {
		t.Errorf("unreviewed mastery=%s", got)
	}
	if got := DeriveMastery(true, ptr(1.0), 0); got != "learning" {
		t.Errorf("learning mastery=%s", got)
	}
	if got := DeriveMastery(true, ptr(8.0), 0); got != "familiar" {
		t.Errorf("stable familiar=%s", got)
	}
	if got := DeriveMastery(true, ptr(1.0), 2); got != "familiar" {
		t.Errorf("consecutive familiar=%s", got)
	}
	if got := DeriveMastery(true, ptr(30.0), 3); got != "mastered" {
		t.Errorf("mastered=%s", got)
	}
	if got := DeriveMastery(true, ptr(100.0), 2); got != "familiar" {
		t.Errorf("stable but not consecutive=%s", got)
	}
	if got := DeriveMastery(true, ptr(10.0), 5); got != "familiar" {
		t.Errorf("consecutive but unstable=%s", got)
	}
	if got := DeriveMastery(true, nil, 0); got != "learning" {
		t.Errorf("nil stability mastery=%s", got)
	}
	states := map[[2]string]string{
		{"review", "again"}: "relearning", {"review", "good"}: "review",
		{"relearning", "again"}: "relearning", {"relearning", "hard"}: "review",
		{"learning", "again"}: "learning", {"learning", "good"}: "review",
	}
	for in, want := range states {
		if got := NextState(in[0], in[1]); got != want {
			t.Errorf("NextState(%q,%q)=%q want %q", in[0], in[1], got, want)
		}
	}
}

func ptr(v float64) *float64 { return &v }

func TestBuildTodayOrderingAndCaps(t *testing.T) {
	t1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	band := func(n int) *int { return &n }
	again := []TodayItem{{WordID: "w_00000001", Kind: "again", NextReviewAt: &t1}}
	due := []TodayItem{
		{WordID: "w_00000020", Kind: "due", NextReviewAt: &t3},
		{WordID: "w_00000010", Kind: "due", NextReviewAt: &t1},
		{WordID: "w_00000030", Kind: "due", NextReviewAt: &t2},
	}
	newItems := []TodayItem{
		{WordID: "w_00000003", Kind: "new", Band: band(3)},
		{WordID: "w_00000002", Kind: "new", Band: band(1)},
		{WordID: "w_00000001", Kind: "new", Band: band(2)},
	}
	plan := BuildToday(again, due, newItems, 10, 150)
	want := []string{"w_00000001", "w_00000010", "w_00000030", "w_00000020", "w_00000002", "w_00000001", "w_00000003"}
	if len(plan.Items) != len(want) {
		t.Fatalf("items=%d want=%d", len(plan.Items), len(want))
	}
	for i := range want {
		if plan.Items[i].WordID != want[i] {
			t.Fatalf("item[%d]=%s want %s; all=%v", i, plan.Items[i].WordID, want[i], plan.Items)
		}
	}
	if plan.Backlog != 4 || plan.NewWordsEffective != 10 {
		t.Fatalf("backlog=%d newEffective=%d", plan.Backlog, plan.NewWordsEffective)
	}
}

func TestBuildTodayBacklogAndNewCount(t *testing.T) {
	tm := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	due := make([]TodayItem, 200)
	for i := range due {
		due[i] = TodayItem{WordID: "w_" + pad(i), Kind: "due", NextReviewAt: &tm}
	}
	again := make([]TodayItem, 5)
	b := 1
	for i := range again {
		again[i] = TodayItem{WordID: "w_" + pad(900+i), Kind: "again", NextReviewAt: &tm, Band: &b}
	}
	plan := BuildToday(again, due, nil, 0, 150)
	if len(plan.Due) != 150 || plan.DeferredDue != 50 || len(plan.Again) != 5 || plan.Backlog != 205 || len(plan.Items) != 155 {
		t.Fatalf("due=%d deferred=%d again=%d backlog=%d items=%d", len(plan.Due), plan.DeferredDue, len(plan.Again), plan.Backlog, len(plan.Items))
	}
	if plan.NewWordsEffective != 0 {
		t.Fatalf("configured zero effective=%d", plan.NewWordsEffective)
	}
	more := BuildToday(nil, due[:151], nil, 20, 150)
	if more.Backlog != 151 || more.NewWordsEffective != 10 {
		t.Fatalf("backlog=%d effective=%d", more.Backlog, more.NewWordsEffective)
	}
	empty := BuildToday(nil, nil, nil, 20, 150)
	if len(empty.Items) != 0 || empty.DeferredDue != 0 || empty.NewWordsEffective != 20 {
		t.Fatalf("empty plan=%+v", empty)
	}
}

func pad(n int) string {
	s := "00000000"
	digits := "0123456789"
	for i := 7; i >= 0 && n > 0; i-- {
		s = s[:i] + string(digits[n%10]) + s[i+1:]
		n /= 10
	}
	return s
}

func TestEffectiveNewWordCount(t *testing.T) {
	cases := [][3]int{{20, 0, 20}, {20, 150, 20}, {20, 151, 10}, {40, 300, 20}, {5, 999, 5}, {6, 999, 5}, {10, 999, 5}, {11, 999, 6}, {0, 999, 0}, {-3, 0, 0}}
	for _, c := range cases {
		if got := EffectiveNewWordCount(c[0], c[1]); got != c[2] {
			t.Errorf("EffectiveNewWordCount(%d,%d)=%d want %d", c[0], c[1], got, c[2])
		}
	}
}

func TestClassify(t *testing.T) {
	now := time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	start := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	future := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	good, again := "good", "again"
	if k := Classify(&future, &good, now, start); k != "" {
		t.Fatalf("future classified as %q", k)
	}
	yesterday := time.Date(2026, 12, 10, 5, 0, 0, 0, time.UTC)
	if k := Classify(&yesterday, &again, now, start); k != "again" {
		t.Fatalf("again classified as %q", k)
	}
	today := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	if k := Classify(&today, &good, now, start); k != "due" {
		t.Fatalf("due classified as %q", k)
	}
	if k := Classify(nil, nil, now, start); k != "due" {
		t.Fatalf("nil schedule classified as %q", k)
	}
}
