package domain

import "strings"

// Unified study flow (docs/design/26): one queue for every word, no new/review kind.
const (
	StateWaitingAnswer = "waiting_answer"
	StateShowingDetail = "showing_detail"
	StateDone          = "done"

	PhaseAnswer = "answer"
	PhaseDetail = "detail"

	StageReview      = "review"
	StageFirstRecall = "first_recall"
	StageQuickKnown  = "quick_known"

	ChoiceInstant = "instant"
	ChoiceUnknown = "unknown"
	ChoiceKnown   = "known"

	AnswerLimitMs     = 10000
	KnownEasyBeforeMs = 2000
	KnownGoodBeforeMs = 5000
)

// ValidChoice reports whether choice is one of the three card answers.
func ValidChoice(choice string) bool {
	return choice == ChoiceInstant || choice == ChoiceUnknown || choice == ChoiceKnown
}

// ChoiceRating maps a card choice and elapsed time to the FSRS rating.
// instant is a permanent exit with no rating (nil). unknown is always again;
// known uses the confirmed thresholds: <2s easy, 2s..<5s good, >=5s hard,
// except an answer recorded at the 10s limit is easy. Callers validate the
// 0..10000 integer range before calling this helper.
func ChoiceRating(choice string, elapsedMs int) (*string, bool) {
	if elapsedMs < 0 || elapsedMs > AnswerLimitMs {
		return nil, false
	}
	rating := ""
	switch choice {
	case ChoiceInstant:
		return nil, true
	case ChoiceUnknown:
		rating = "again"
	case ChoiceKnown:
		switch {
		case elapsedMs < KnownEasyBeforeMs:
			rating = "easy"
		case elapsedMs < KnownGoodBeforeMs:
			rating = "good"
		case elapsedMs < AnswerLimitMs:
			rating = "hard"
		default:
			rating = "easy"
		}
	default:
		return nil, false
	}
	return &rating, true
}

// StageForChoice picks the attempt stage. Only normal choices are scored;
// instant is a quick_known exit and has no rating or FSRS transition.
func StageForChoice(choice string, hadFSRS bool) string {
	if choice == ChoiceInstant {
		return StageQuickKnown
	}
	if hadFSRS {
		return StageReview
	}
	return StageFirstRecall
}

// ValidStageRating reports whether rating is valid for a scored attempt stage.
// The unified flow allows easy on first recall as well as review.
func ValidStageRating(stage, rating string) bool {
	switch stage {
	case StageFirstRecall, StageReview:
		return ValidRating(rating)
	default:
		return false
	}
}

// IsAnsweredStudyState counts an item already answered, including one waiting
// for the user to press next from its detail page.
func IsAnsweredStudyState(state string) bool {
	return state == StateShowingDetail || state == StateDone
}

// PlanItem is a freshly built plan row (before it receives a database id).
type PlanItem struct {
	WordUID   string
	State     string
	QueueRank int
}

// BuildStudyPlanItems assigns the single queue: reviews first in due order,
// then new words in learning order. All initial items wait for an answer.
func BuildStudyPlanItems(reviewIDs, newIDs []string) []PlanItem {
	out := make([]PlanItem, 0, len(reviewIDs)+len(newIDs))
	rank := 1
	for _, id := range reviewIDs {
		out = append(out, PlanItem{WordUID: id, State: StateWaitingAnswer, QueueRank: rank})
		rank++
	}
	for _, id := range newIDs {
		out = append(out, PlanItem{WordUID: id, State: StateWaitingAnswer, QueueRank: rank})
		rank++
	}
	return out
}

// ValidOperationID checks the canonical 8-4-4-4-12 UUID form accepted as the
// idempotency key. The client generates it once per user action.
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
