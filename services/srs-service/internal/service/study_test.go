package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

func TestPresentStudyViewUnified(t *testing.T) {
	plan := repo.StudyPlan{PlanUID: "00000000-0000-4000-8000-000000000001", LocalDate: "2026-12-19", Timezone: "Asia/Shanghai", PlannedN: 5}
	items := []repo.StudyItem{
		{WordUID: "w_00000001", State: domain.StateDone, QueueRank: 1},
		{WordUID: "w_00000002", State: domain.StateShowingDetail, QueueRank: 2},
		{WordUID: "w_00000003", State: domain.StateWaitingAnswer, QueueRank: 3},
		{WordUID: "w_00000004", State: domain.StateWaitingAnswer, QueueRank: 4},
	}
	view := presentStudyView(plan, items)
	if !view.HasPlan || view.PlanUID == nil || *view.PlanUID != plan.PlanUID || view.TotalItems != 4 || view.PlannedN != 5 {
		t.Fatalf("view identity/totals = %+v", view)
	}
	if view.AnsweredCount != 2 || view.Closed {
		t.Fatalf("answered/closed = %d/%v want 2/false", view.AnsweredCount, view.Closed)
	}
	if view.Timing.AnswerLimitMs != 10000 || view.Timing.KnownEasyBeforeMs != 2000 || view.Timing.KnownGoodBeforeMs != 5000 {
		t.Fatalf("timing = %+v", view.Timing)
	}
	if view.CurrentHead == nil || view.CurrentHead.WordID != "w_00000002" || view.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("head should be the lowest-rank non-done showing_detail item: %+v", view.CurrentHead)
	}

	// Everything done closes the plan, even if total_items is below the original N.
	view = presentStudyView(plan, []repo.StudyItem{
		{WordUID: "w_00000001", State: domain.StateDone, QueueRank: 1},
		{WordUID: "w_00000002", State: domain.StateDone, QueueRank: 2},
	})
	if !view.Closed || view.CurrentHead != nil || view.AnsweredCount != 2 || view.TotalItems != 2 {
		t.Fatalf("closed view = %+v", view)
	}

	// showing_detail counts as answered; only done closes all of the work.
	view = presentStudyView(plan, []repo.StudyItem{
		{WordUID: "w_00000001", State: domain.StateShowingDetail, QueueRank: 1},
	})
	if view.Closed || view.AnsweredCount != 1 || view.CurrentHead == nil || view.CurrentHead.Phase != domain.PhaseDetail {
		t.Fatalf("single detail view = %+v", view)
	}

	// waiting answer is the first phase and is not counted as answered.
	view = presentStudyView(plan, []repo.StudyItem{
		{WordUID: "w_00000003", State: domain.StateWaitingAnswer, QueueRank: 7},
	})
	if view.Closed || view.AnsweredCount != 0 || view.CurrentHead == nil || view.CurrentHead.WordID != "w_00000003" || view.CurrentHead.Phase != domain.PhaseAnswer {
		t.Fatalf("single waiting view = %+v", view)
	}
}

func TestStudyViewJSONShape(t *testing.T) {
	view := presentStudyView(repo.StudyPlan{PlanUID: "00000000-0000-4000-8000-000000000001", LocalDate: "2026-12-19", Timezone: "Asia/Shanghai", PlannedN: 5}, []repo.StudyItem{{WordUID: "w_00000001", State: domain.StateWaitingAnswer, QueueRank: 1}})
	b, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"has_plan", "plan_uid", "local_date", "timezone", "planned_n", "total_items", "answered_count", "closed", "timing", "current_head"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("StudyView JSON missing %q: %s", k, b)
		}
	}
	for _, k := range []string{"remembered_count", "initial_review_count", "initial_new_count"} {
		if _, ok := got[k]; ok {
			t.Fatalf("StudyView JSON still has removed field %q: %s", k, b)
		}
	}
	timing, ok := got["timing"].(map[string]any)
	if !ok || len(timing) != 3 {
		t.Fatalf("timing JSON = %#v", got["timing"])
	}
	for _, k := range []string{"answer_limit_ms", "known_easy_before_ms", "known_good_before_ms"} {
		if _, ok := timing[k]; !ok {
			t.Fatalf("timing JSON missing %q: %s", k, b)
		}
	}
	head := got["current_head"].(map[string]any)
	if head["word_id"] != "w_00000001" || head["phase"] != "answer" || len(head) != 2 {
		t.Fatalf("current_head JSON = %#v", head)
	}
}

func TestStudyActionValidation(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	op := "00000000-0000-4000-8000-000000000000"
	for _, word := range []string{"", "w_1", "u_00000001", "w_0000000", "w_0000000x", "W_00000001"} {
		_, err := s.StudyAnswer(ctx, 7, word, "known", 1000, op)
		wantAPIError(t, err, 10001, 400)
		_, err = s.StudyNext(ctx, 7, word)
		wantAPIError(t, err, 10001, 400)
	}
	for _, choice := range []string{"", "easy", "Good", " known"} {
		_, err := s.StudyAnswer(ctx, 7, "w_00000001", choice, 1000, op)
		wantAPIError(t, err, 10001, 400)
	}
	for _, elapsed := range []int{-1, 10001, 100000} {
		_, err := s.StudyAnswer(ctx, 7, "w_00000001", "known", elapsed, op)
		wantAPIError(t, err, 10001, 400)
		_, err = s.StudyAnswer(ctx, 7, "w_00000001", "instant", elapsed, op)
		wantAPIError(t, err, 10001, 400)
	}
	for _, opID := range []string{"", "not-a-uuid", "00000000-0000-4000-8000-00000000000", "00000000-0000-4000-8000-00000000000g"} {
		_, err := s.StudyAnswer(ctx, 7, "w_00000001", "unknown", 1000, opID)
		wantAPIError(t, err, 10001, 400)
	}
	_, err := s.StudyAnswer(ctx, 0, "w_00000001", "known", 1000, op)
	wantAPIError(t, err, 20001, 401)
	_, err = s.StudyNext(ctx, 0, "w_00000001")
	wantAPIError(t, err, 20001, 401)
}
