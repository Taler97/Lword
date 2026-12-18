package domain

import "strings"

// v2 study plan item kinds, states, and attempt stages.
const (
	ItemKindReview = "review"
	ItemKindNew    = "new"

	StateWaitingReview     = "waiting_review"
	StateWaitingLearn      = "waiting_learn"
	StateWaitingRecall     = "waiting_recall"
	StateDoneRemembered    = "done_remembered"
	StateDoneNotRemembered = "done_not_remembered"

	StageReview      = "review"
	StageFirstRecall = "first_recall"
	StageLearn       = "learn"
	// StageQuickKnown is an attempt-ledger-only stage for the new-word
	// "秒了" action; it is never a queue-head stage returned by StageForState.
	StageQuickKnown = "quick_known"
)

// StageForState maps the queue head's stored state to the action stage the
// server exposes. The client never chooses review vs first_recall itself.
func StageForState(state string) (string, bool) {
	switch state {
	case StateWaitingReview:
		return StageReview, true
	case StateWaitingLearn:
		return StageLearn, true
	case StateWaitingRecall:
		return StageFirstRecall, true
	default:
		return "", false
	}
}

// ValidStageRating reports whether rating is accepted for stage. Learn is an
// action without a rating; first recall has no easy; review has all four.
func ValidStageRating(stage, rating string) bool {
	switch stage {
	case StageLearn:
		return false
	case StageFirstRecall:
		return rating == "again" || rating == "hard" || rating == "good"
	case StageReview:
		return ValidRating(rating)
	default:
		return false
	}
}

// NextStudyState is the pure queue transition. reschedule means the item goes
// to the tail after the accepted action; persisted means a final grade that
// must be settled with FSRS.
func NextStudyState(state, rating string) (next string, reschedule, persisted, ok bool) {
	switch state {
	case StateWaitingLearn:
		if rating == "" {
			return StateWaitingRecall, true, false, true
		}
	case StateWaitingRecall:
		switch rating {
		case "again":
			return StateDoneNotRemembered, false, true, true
		case "hard", "good":
			return StateDoneRemembered, false, true, true
		}
	case StateWaitingReview:
		switch rating {
		case "again":
			return StateWaitingReview, true, false, true
		case "hard", "good", "easy":
			return StateDoneRemembered, false, true, true
		}
	}
	return "", false, false, false
}

func IsWaitingStudyState(state string) bool {
	return state == StateWaitingReview || state == StateWaitingLearn || state == StateWaitingRecall
}

func IsPlanClosed(plannedN, remembered, waiting int) bool {
	return remembered >= plannedN || waiting == 0
}

// PlanItem is a freshly built plan row (before it receives a database id).
type PlanItem struct {
	WordUID   string
	Kind      string
	State     string
	QueueRank int
}

// BuildStudyPlanItems assigns the single queue: reviews first in due order,
// then new words in learning order. All initial items are waiting.
func BuildStudyPlanItems(reviewIDs, newIDs []string) []PlanItem {
	out := make([]PlanItem, 0, len(reviewIDs)+len(newIDs))
	rank := 1
	for _, id := range reviewIDs {
		out = append(out, PlanItem{WordUID: id, Kind: ItemKindReview, State: StateWaitingReview, QueueRank: rank})
		rank++
	}
	for _, id := range newIDs {
		out = append(out, PlanItem{WordUID: id, Kind: ItemKindNew, State: StateWaitingLearn, QueueRank: rank})
		rank++
	}
	return out
}

// ValidOperationID checks the canonical 8-4-4-4-12 UUID form accepted as the
// v2 idempotency key. The client generates it once per user action.
func ValidOperationID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return strings.Count(s, "-") == 4
}
