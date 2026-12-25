package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

func TestSwitchActionForPlanMatrix(t *testing.T) {
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	valid := func(repo.StudyPlan, time.Time) bool { return true }
	invalid := func(repo.StudyPlan, time.Time) bool { return false }
	for _, tc := range []struct {
		name   string
		plan   repo.StudyPlan
		target string
		valid  func(repo.StudyPlan, time.Time) bool
		want   string
	}{
		{name: "no plan is separate", plan: repo.StudyPlan{}, target: "b_new", valid: valid, want: TodayPlanActionNoPlan},
		{name: "crossed day does not revive plan", plan: repo.StudyPlan{RoundNo: 1, BookUID: "b_old", LocalDate: "2026-12-23"}, target: "b_new", valid: invalid, want: TodayPlanActionNoPlan},
		{name: "round one same book", plan: repo.StudyPlan{ID: 1, RoundNo: 1, BookUID: "b_old", LocalDate: "2026-12-24"}, target: "b_old", valid: valid, want: TodayPlanActionSameBook},
		{name: "round one different book", plan: repo.StudyPlan{ID: 1, RoundNo: 1, BookUID: "b_old", LocalDate: "2026-12-24"}, target: "b_new", valid: valid, want: TodayPlanActionResetCreated},
		{name: "round two same book", plan: repo.StudyPlan{ID: 1, RoundNo: 2, BookUID: "b_old", LocalDate: "2026-12-24"}, target: "b_old", valid: valid, want: TodayPlanActionSameBook},
		{name: "round two different book", plan: repo.StudyPlan{ID: 1, RoundNo: 2, BookUID: "b_old", LocalDate: "2026-12-24"}, target: "b_new", valid: valid, want: TodayPlanActionAlreadyReset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := switchActionForPlan(tc.plan, tc.target, now, tc.valid); got != tc.want {
				t.Fatalf("switchActionForPlan() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStudyViewCarriesPlanLabelsOrNulls(t *testing.T) {
	v := presentStudyView(repo.StudyPlan{
		PlanUID: "plan-uid", LocalDate: "2026-12-24", Timezone: "Asia/Shanghai",
		BookUID: "b_history", RoundNo: 2, PlannedN: 5,
	}, []repo.StudyItem{})
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		BookUID *string `json:"book_uid"`
		RoundNo *int    `json:"round_no"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.BookUID == nil || *got.BookUID != "b_history" || got.RoundNo == nil || *got.RoundNo != 2 {
		t.Fatalf("StudyView labels = book_uid %v round_no %v; raw=%s", got.BookUID, got.RoundNo, raw)
	}

	empty, err := json.Marshal(StudyView{})
	if err != nil {
		t.Fatal(err)
	}
	var beforeEnter map[string]json.RawMessage
	if err := json.Unmarshal(empty, &beforeEnter); err != nil {
		t.Fatal(err)
	}
	if string(beforeEnter["book_uid"]) != "null" || string(beforeEnter["round_no"]) != "null" {
		t.Fatalf("before-enter labels must be explicit nulls; raw=%s", empty)
	}
}
