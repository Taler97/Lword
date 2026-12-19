package domain

import (
	"reflect"
	"testing"
)

func TestValidChoice(t *testing.T) {
	for _, choice := range []string{ChoiceInstant, ChoiceUnknown, ChoiceKnown} {
		if !ValidChoice(choice) {
			t.Fatalf("ValidChoice(%q) = false", choice)
		}
	}
	for _, choice := range []string{"", "easy", "KNOWN", " instant"} {
		if ValidChoice(choice) {
			t.Fatalf("ValidChoice(%q) = true", choice)
		}
	}
}

func TestChoiceRatingBoundaries(t *testing.T) {
	cases := []struct {
		choice string
		ms     int
		want   string
		has    bool
	}{
		{ChoiceKnown, 0, "easy", true},
		{ChoiceKnown, 1999, "easy", true},
		{ChoiceKnown, 2000, "good", true},
		{ChoiceKnown, 4999, "good", true},
		{ChoiceKnown, 5000, "hard", true},
		{ChoiceKnown, 9999, "hard", true},
		{ChoiceKnown, 10000, "easy", true},
		{ChoiceUnknown, 0, "again", true},
		{ChoiceUnknown, 5000, "again", true},
		{ChoiceUnknown, 10000, "again", true},
		{ChoiceInstant, 0, "", true},
		{ChoiceInstant, 9999, "", true},
		{ChoiceInstant, 10000, "", true},
		{ChoiceKnown, -1, "", false},
		{ChoiceKnown, 10001, "", false},
		{ChoiceUnknown, 10001, "", false},
		{ChoiceInstant, -1, "", false},
		{ChoiceInstant, 10001, "", false},
		{"", 1000, "", false},
		{"easy", 1000, "", false},
	}
	for _, tc := range cases {
		got, ok := ChoiceRating(tc.choice, tc.ms)
		if ok != tc.has {
			t.Fatalf("ChoiceRating(%q,%d) ok=%v want %v", tc.choice, tc.ms, ok, tc.has)
		}
		if tc.want == "" {
			if got != nil {
				t.Fatalf("ChoiceRating(%q,%d) rating=%q want nil", tc.choice, tc.ms, *got)
			}
			continue
		}
		if got == nil || *got != tc.want {
			t.Fatalf("ChoiceRating(%q,%d) rating=%v want %q", tc.choice, tc.ms, got, tc.want)
		}
	}
	// instant is a successful no-rating mapping at every valid elapsed value.
	for _, ms := range []int{0, 5000, 10000} {
		if got, ok := ChoiceRating(ChoiceInstant, ms); !ok || got != nil {
			t.Fatalf("ChoiceRating(instant,%d) = %v,%v want nil,true", ms, got, ok)
		}
	}
}

func TestStageForChoice(t *testing.T) {
	cases := []struct {
		choice  string
		hadFSRS bool
		want    string
	}{
		{ChoiceInstant, true, StageQuickKnown},
		{ChoiceInstant, false, StageQuickKnown},
		{ChoiceUnknown, true, StageReview},
		{ChoiceUnknown, false, StageFirstRecall},
		{ChoiceKnown, true, StageReview},
		{ChoiceKnown, false, StageFirstRecall},
	}
	for _, tc := range cases {
		if got := StageForChoice(tc.choice, tc.hadFSRS); got != tc.want {
			t.Fatalf("StageForChoice(%q,%v) = %q want %q", tc.choice, tc.hadFSRS, got, tc.want)
		}
	}
}

func TestValidStageRating(t *testing.T) {
	for _, stage := range []string{StageReview, StageFirstRecall} {
		for _, rating := range []string{"again", "hard", "good", "easy"} {
			if !ValidStageRating(stage, rating) {
				t.Fatalf("ValidStageRating(%q,%q) = false", stage, rating)
			}
		}
		for _, rating := range []string{"", "Good", "manual"} {
			if ValidStageRating(stage, rating) {
				t.Fatalf("ValidStageRating(%q,%q) = true", stage, rating)
			}
		}
	}
	for _, tc := range [][2]string{{StageQuickKnown, ""}, {StageQuickKnown, "good"}, {"", "good"}, {"learn", "good"}} {
		if ValidStageRating(tc[0], tc[1]) {
			t.Fatalf("ValidStageRating(%q,%q) = true", tc[0], tc[1])
		}
	}
}

func TestIsAnsweredStudyState(t *testing.T) {
	if !IsAnsweredStudyState(StateShowingDetail) || !IsAnsweredStudyState(StateDone) {
		t.Fatal("showing_detail and done must count as answered")
	}
	for _, state := range []string{StateWaitingAnswer, "waiting_review", "waiting_learn", ""} {
		if IsAnsweredStudyState(state) {
			t.Fatalf("%q must not count as answered", state)
		}
	}
}

func TestBuildStudyPlanItemsUnifiedQueue(t *testing.T) {
	got := BuildStudyPlanItems([]string{"w_r1", "w_r2"}, []string{"w_n1"})
	want := []PlanItem{
		{WordUID: "w_r1", State: StateWaitingAnswer, QueueRank: 1},
		{WordUID: "w_r2", State: StateWaitingAnswer, QueueRank: 2},
		{WordUID: "w_n1", State: StateWaitingAnswer, QueueRank: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildStudyPlanItems = %+v want %+v", got, want)
	}
	if len(BuildStudyPlanItems(nil, nil)) != 0 {
		t.Fatal("empty plan should have no items")
	}
}

func TestValidOperationID(t *testing.T) {
	valid := []string{
		"00000000-0000-4000-8000-000000000000",
		"ABCDEF12-3456-7890-ABCD-EF1234567890",
	}
	for _, id := range valid {
		if !ValidOperationID(id) {
			t.Fatalf("ValidOperationID(%q) = false", id)
		}
	}
	invalid := []string{
		"", "not-a-uuid", "00000000-0000-4000-8000-00000000000", "00000000000040008000000000000000",
		"00000000_0000-4000-8000-000000000000", "00000000-0000-4000-8000-00000000000g",
		"00000000-0000-4000-8000-000000000000-",
	}
	for _, id := range invalid {
		if ValidOperationID(id) {
			t.Fatalf("ValidOperationID(%q) = true", id)
		}
	}
}
