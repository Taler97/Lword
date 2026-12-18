package domain

import (
	"reflect"
	"testing"
)

func TestStageForState(t *testing.T) {
	cases := map[string]string{
		StateWaitingReview: StageReview,
		StateWaitingLearn:  StageLearn,
		StateWaitingRecall: StageFirstRecall,
	}
	for state, want := range cases {
		if got, ok := StageForState(state); !ok || got != want {
			t.Fatalf("StageForState(%q) = %q,%v want %q,true", state, got, ok, want)
		}
	}
	for _, state := range []string{"", StateDoneRemembered, StateDoneNotRemembered, "waiting"} {
		if got, ok := StageForState(state); ok || got != "" {
			t.Fatalf("StageForState(%q) = %q,%v want empty,false", state, got, ok)
		}
	}
}

func TestValidStageRating(t *testing.T) {
	cases := []struct {
		stage, rating string
		want          bool
	}{
		{StageReview, "again", true}, {StageReview, "hard", true}, {StageReview, "good", true}, {StageReview, "easy", true},
		{StageFirstRecall, "again", true}, {StageFirstRecall, "hard", true}, {StageFirstRecall, "good", true}, {StageFirstRecall, "easy", false},
		{StageLearn, "", false}, {StageLearn, "good", false},
		{StageQuickKnown, "", false}, {StageQuickKnown, "good", false},
		{"", "good", false}, {StageReview, "", false}, {StageReview, "Good", false},
	}
	for _, tc := range cases {
		if got := ValidStageRating(tc.stage, tc.rating); got != tc.want {
			t.Fatalf("ValidStageRating(%q,%q) = %v want %v", tc.stage, tc.rating, got, tc.want)
		}
	}
}

func TestNextStudyState(t *testing.T) {
	cases := []struct {
		state, rating string
		next          string
		reschedule    bool
		persisted     bool
		ok            bool
	}{
		{StateWaitingLearn, "", StateWaitingRecall, true, false, true},
		{StateWaitingLearn, "good", "", false, false, false},
		{StateWaitingRecall, "again", StateDoneNotRemembered, false, true, true},
		{StateWaitingRecall, "hard", StateDoneRemembered, false, true, true},
		{StateWaitingRecall, "good", StateDoneRemembered, false, true, true},
		{StateWaitingRecall, "easy", "", false, false, false},
		{StateWaitingReview, "again", StateWaitingReview, true, false, true},
		{StateWaitingReview, "hard", StateDoneRemembered, false, true, true},
		{StateWaitingReview, "good", StateDoneRemembered, false, true, true},
		{StateWaitingReview, "easy", StateDoneRemembered, false, true, true},
		{StateWaitingReview, "", "", false, false, false},
		{StateDoneRemembered, "good", "", false, false, false},
		{StateDoneNotRemembered, "again", "", false, false, false},
	}
	for _, tc := range cases {
		next, reschedule, persisted, ok := NextStudyState(tc.state, tc.rating)
		if next != tc.next || reschedule != tc.reschedule || persisted != tc.persisted || ok != tc.ok {
			t.Fatalf("NextStudyState(%q,%q) = %q,%v,%v,%v want %q,%v,%v,%v", tc.state, tc.rating, next, reschedule, persisted, ok, tc.next, tc.reschedule, tc.persisted, tc.ok)
		}
	}
}

func TestBuildStudyPlanItemsOrderAndKinds(t *testing.T) {
	got := BuildStudyPlanItems([]string{"w_r1", "w_r2"}, []string{"w_n1"})
	want := []PlanItem{
		{WordUID: "w_r1", Kind: ItemKindReview, State: StateWaitingReview, QueueRank: 1},
		{WordUID: "w_r2", Kind: ItemKindReview, State: StateWaitingReview, QueueRank: 2},
		{WordUID: "w_n1", Kind: ItemKindNew, State: StateWaitingLearn, QueueRank: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildStudyPlanItems = %+v want %+v", got, want)
	}
	if len(BuildStudyPlanItems(nil, nil)) != 0 {
		t.Fatal("empty plan should have no items")
	}
}

func TestIsWaitingStudyStateAndClosed(t *testing.T) {
	for _, state := range []string{StateWaitingReview, StateWaitingLearn, StateWaitingRecall} {
		if !IsWaitingStudyState(state) {
			t.Fatalf("%q should be waiting", state)
		}
	}
	for _, state := range []string{"", StateDoneRemembered, StateDoneNotRemembered} {
		if IsWaitingStudyState(state) {
			t.Fatalf("%q should not be waiting", state)
		}
	}
	if IsPlanClosed(20, 19, 1) {
		t.Fatal("one waiting item should keep the plan open")
	}
	if !IsPlanClosed(20, 20, 0) || !IsPlanClosed(20, 5, 0) {
		t.Fatal("N reached or no waiting items should close the plan")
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
