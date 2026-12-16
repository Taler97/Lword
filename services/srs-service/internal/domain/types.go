// Package domain holds the deterministic study rules. It has no database or network imports.
package domain

import (
	"regexp"
	"time"
)

const (
	BacklogBatch = 150
	MinNewWords  = 5
)

var (
	wordUIDRE = regexp.MustCompile(`^w_[0-9]{8}$`)
	bookUIDRE = regexp.MustCompile(`^b_[a-z0-9_]{1,29}$`)
)

func ValidWordUID(s string) bool  { return len(s) <= 32 && wordUIDRE.MatchString(s) }
func ValidBookUID(s string) bool  { return len(s) <= 32 && bookUIDRE.MatchString(s) }
func ValidSelfEval(s string) bool { _, ok := SelfEvalToRating(s); return ok }
func ValidRating(s string) bool   { _, ok := RatingToGrade[s]; return ok }
func ValidHint(s string) bool     { return s == "none" || s == "l1" || s == "l2" || s == "l3" }

func SelfEvalToRating(s string) (string, bool) {
	switch s {
	case "unknown":
		return "again", true
	case "vague":
		return "hard", true
	case "known":
		return "good", true
	}
	return "", false
}

var RatingToGrade = map[string]int{"again": 1, "hard": 2, "good": 3, "easy": 4}

func EffectiveRating(rating, hint string) (string, bool) {
	if !ValidRating(rating) || !ValidHint(hint) {
		return "", false
	}
	if rating == "again" {
		return "again", true
	}
	if hint == "l3" {
		return "again", true
	}
	if (hint == "l1" || hint == "l2") && (rating == "good" || rating == "easy") {
		return "hard", true
	}
	return rating, true
}

func NextConsecutiveCorrect(prev int, rating, hint string) int {
	if hint == "none" && (rating == "good" || rating == "easy") {
		if prev < 0 {
			prev = 0
		}
		return prev + 1
	}
	return 0
}

func DeriveMastery(reviewed bool, stability *float64, consecutive int) string {
	if !reviewed {
		return "new"
	}
	s := 0.0
	if stability != nil {
		s = *stability
	}
	if consecutive >= 3 && s >= 30 {
		return "mastered"
	}
	if s >= 7 || consecutive >= 2 {
		return "familiar"
	}
	return "learning"
}

// NextState is the proposed v2 state transition: a review that is failed
// enters relearning; a successful relearning/review returns to review.
func NextState(prev, rating string) string {
	switch prev {
	case "review":
		if rating == "again" {
			return "relearning"
		}
		return "review"
	case "relearning":
		if rating == "again" {
			return "relearning"
		}
		return "review"
	case "learning":
		if rating == "again" {
			return "learning"
		}
		return "review"
	}
	return "learning"
}

type TodayItem struct {
	WordID       string     `json:"word_id"`
	Kind         string     `json:"kind"`
	NextReviewAt *time.Time `json:"next_review_at"`
	OverdueDays  int        `json:"overdue_days"`
	Band         *int       `json:"band"`
	LastResult   *string    `json:"last_result"`
}

type TodayPlan struct {
	Items             []TodayItem
	Again             []TodayItem
	Due               []TodayItem
	New               []TodayItem
	DeferredDue       int
	Backlog           int
	NewWordsEffective int
}

func EffectiveNewWordCount(configured, backlog int) int {
	if configured < 0 {
		configured = 0
	}
	if configured == 0 {
		return 0
	}
	if backlog <= BacklogBatch {
		return configured
	}
	half := (configured + 1) / 2
	if half < MinNewWords {
		return MinNewWords
	}
	return half
}

func Classify(next *time.Time, lastResult *string, now, todayStart time.Time) string {
	if next != nil && next.After(now) {
		return ""
	}
	if lastResult != nil && *lastResult == "again" && (next == nil || next.Before(todayStart)) {
		return "again"
	}
	return "due"
}

func sortDue(items []TodayItem) {
	// stable insertion sort by next_review_at (nil first), then word_id
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			a, b := items[j-1], items[j]
			aZero := a.NextReviewAt == nil
			bZero := b.NextReviewAt == nil
			less := false
			if aZero != bZero {
				less = bZero
			} else if !aZero {
				if b.NextReviewAt.Before(*a.NextReviewAt) {
					less = true
				} else if a.NextReviewAt.Equal(*b.NextReviewAt) && b.WordID < a.WordID {
					less = true
				}
			} else if b.WordID < a.WordID {
				less = true
			}
			if !less {
				break
			}
			items[j-1], items[j] = items[j], items[j-1]
		}
	}
}

func BuildToday(again, due, newItems []TodayItem, configured int, batch int) TodayPlan {
	a := append([]TodayItem(nil), again...)
	d := append([]TodayItem(nil), due...)
	sortDue(a)
	sortDue(d)
	n := append([]TodayItem(nil), newItems...)
	for i := 1; i < len(n); i++ {
		for j := i; j > 0; j-- {
			x, y := n[j-1], n[j]
			xb, yb := 2, 2
			if x.Band != nil {
				xb = *x.Band
			}
			if y.Band != nil {
				yb = *y.Band
			}
			if xb < yb || (xb == yb && x.WordID <= y.WordID) {
				break
			}
			n[j-1], n[j] = n[j], n[j-1]
		}
	}
	backlog := len(a) + len(d)
	effective := EffectiveNewWordCount(configured, backlog)
	if batch < 0 {
		batch = 0
	}
	deferred := 0
	if len(d) > batch {
		deferred = len(d) - batch
		d = d[:batch]
	}
	if len(n) > effective {
		n = n[:effective]
	}
	items := make([]TodayItem, 0, len(a)+len(d)+len(n))
	items = append(items, a...)
	items = append(items, d...)
	items = append(items, n...)
	return TodayPlan{Items: items, Again: a, Due: d, New: n, DeferredDue: deferred, Backlog: backlog, NewWordsEffective: effective}
}
