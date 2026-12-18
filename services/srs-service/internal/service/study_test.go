package service

import (
	"context"
	"testing"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

func TestPresentStudyView(t *testing.T) {
	plan := repo.StudyPlan{PlanUID: "00000000-0000-4000-8000-000000000001", LocalDate: "2026-12-17", Timezone: "Asia/Shanghai",
		PlannedN: 5, InitialReviewCount: 2, InitialNewCount: 3}
	items := []repo.StudyItem{
		{WordUID: "w_00000001", Kind: domain.ItemKindReview, State: domain.StateWaitingReview, QueueRank: 3},
		{WordUID: "w_00000002", Kind: domain.ItemKindReview, State: domain.StateDoneRemembered, QueueRank: 1},
		{WordUID: "w_00000003", Kind: domain.ItemKindNew, State: domain.StateWaitingLearn, QueueRank: 4},
		{WordUID: "w_00000004", Kind: domain.ItemKindNew, State: domain.StateDoneNotRemembered, QueueRank: 2},
	}
	view := presentStudyView(plan, items)
	if !view.HasPlan || view.PlanUID == nil || *view.PlanUID != plan.PlanUID || view.RememberedCount != 1 ||
		view.PlannedN != 5 || view.InitialReviewCount != 2 || view.InitialNewCount != 3 || view.Closed {
		t.Fatalf("view = %+v", view)
	}
	if view.CurrentHead == nil || view.CurrentHead.WordID != "w_00000001" || view.CurrentHead.Stage != domain.StageReview {
		t.Fatalf("head should be lowest-rank waiting item: %+v", view.CurrentHead)
	}

	// A queue may run dry before N. That closes the plan and must not expose a head.
	view = presentStudyView(plan, []repo.StudyItem{
		{WordUID: "w_00000002", Kind: domain.ItemKindReview, State: domain.StateDoneRemembered, QueueRank: 1},
		{WordUID: "w_00000004", Kind: domain.ItemKindNew, State: domain.StateDoneNotRemembered, QueueRank: 2},
	})
	if !view.Closed || view.CurrentHead != nil || view.RememberedCount != 1 {
		t.Fatalf("early-drained view = %+v", view)
	}

	// Reaching N closes the plan even if a waiting row exists defensively.
	plan.PlannedN = 1
	view = presentStudyView(plan, []repo.StudyItem{
		{WordUID: "w_00000002", Kind: domain.ItemKindReview, State: domain.StateDoneRemembered, QueueRank: 1},
		{WordUID: "w_00000001", Kind: domain.ItemKindReview, State: domain.StateWaitingReview, QueueRank: 2},
	})
	if !view.Closed || view.CurrentHead != nil || view.RememberedCount != 1 {
		t.Fatalf("N-reached view = %+v", view)
	}
}

func TestStudyWriteValidation(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	bad := []string{"", "w_1", "u_00000001", "w_0000000", "w_0000000x", "W_00000001"}
	for _, word := range bad {
		_, err := s.SubmitStudyLearn(ctx, 7, word, "00000000-0000-4000-8000-000000000000")
		wantAPIError(t, err, 10001, 400)
		_, err = s.SubmitStudyQuickKnown(ctx, 7, word, "00000000-0000-4000-8000-000000000000")
		wantAPIError(t, err, 10001, 400)
		_, err = s.SubmitStudyGrade(ctx, 7, word, "good", "", "00000000-0000-4000-8000-000000000000")
		wantAPIError(t, err, 10001, 400)
	}
	for _, op := range []string{"", "not-a-uuid", "00000000-0000-4000-8000-00000000000", "00000000-0000-4000-8000-00000000000g"} {
		_, err := s.SubmitStudyLearn(ctx, 7, "w_00000001", op)
		wantAPIError(t, err, 10001, 400)
		_, err = s.SubmitStudyQuickKnown(ctx, 7, "w_00000001", op)
		wantAPIError(t, err, 10001, 400)
		_, err = s.SubmitStudyGrade(ctx, 7, "w_00000001", "good", "none", op)
		wantAPIError(t, err, 10001, 400)
	}
	for _, rating := range []string{"", "Good", "easyy"} {
		_, err := s.SubmitStudyGrade(ctx, 7, "w_00000001", rating, "none", "00000000-0000-4000-8000-000000000000")
		wantAPIError(t, err, 10001, 400)
	}
	for _, hint := range []string{"bad", "None"} {
		_, err := s.SubmitStudyGrade(ctx, 7, "w_00000001", "good", hint, "00000000-0000-4000-8000-000000000000")
		wantAPIError(t, err, 10001, 400)
	}
	// "again" + hint normalizes to again; an invalid pair is rejected before DB access.
	_, err := s.SubmitStudyGrade(ctx, 7, "w_00000001", "easy", "definition", "00000000-0000-4000-8000-000000000000")
	wantAPIError(t, err, 10001, 400)
}

func TestSameAttempt(t *testing.T) {
	rating := "good"
	a := repo.StudyAttempt{PlanID: 9, WordUID: "w_00000001", Stage: domain.StageReview, Rating: &rating}
	if !sameAttempt(a, 9, "w_00000001", domain.StageReview, "good") {
		t.Fatal("identical grade attempt should match")
	}
	if sameAttempt(a, 9, "w_00000001", domain.StageFirstRecall, "good") || sameAttempt(a, 9, "w_00000002", domain.StageReview, "good") || sameAttempt(a, 9, "w_00000001", domain.StageReview, "hard") {
		t.Fatal("different plan/word/stage/rating must not match")
	}
	learn := repo.StudyAttempt{PlanID: 9, WordUID: "w_00000001", Stage: domain.StageLearn}
	if !sameAttempt(learn, 9, "w_00000001", domain.StageLearn, "") {
		t.Fatal("identical learn attempt should match")
	}
	if sameAttempt(learn, 9, "w_00000001", domain.StageReview, "good") {
		t.Fatal("learn attempt must not match a grade")
	}
	quickKnown := repo.StudyAttempt{PlanID: 9, WordUID: "w_00000001", Stage: domain.StageQuickKnown}
	if !sameAttempt(quickKnown, 9, "w_00000001", domain.StageQuickKnown, "") {
		t.Fatal("identical quick-known attempt should match")
	}
	if sameAttempt(quickKnown, 9, "w_00000001", domain.StageLearn, "") ||
		sameAttempt(quickKnown, 9, "w_00000001", domain.StageReview, "good") {
		t.Fatal("quick-known must only replay as quick-known")
	}
	badRating := "good"
	quickKnown.Rating = &badRating
	if sameAttempt(quickKnown, 9, "w_00000001", domain.StageQuickKnown, "") {
		t.Fatal("quick-known attempt with a rating must not match")
	}
}
