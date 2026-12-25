package service

import (
	"context"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

const (
	TodayPlanActionNoPlan       = "no_plan"
	TodayPlanActionSameBook     = "same_book"
	TodayPlanActionResetCreated = "reset_created"
	TodayPlanActionAlreadyReset = "already_reset"
)

// SwitchResponse keeps the join payload and adds the outcome for today's plan
// plus the post-switch study view.
type SwitchResponse struct {
	JoinResponse
	TodayPlanAction string    `json:"today_plan_action"`
	Study           StudyView `json:"study"`
}

// validTodayPlan prevents a crossed-day plan found through a request timezone
// from being revived as today's plan and reset.
func (s *Service) validTodayPlan(p repo.StudyPlan, now time.Time) bool {
	loc := domain.ResolveLocation(p.Timezone, s.Cfg.DefaultTZ)
	return domain.LocalDate(now, loc) == p.LocalDate
}

func switchActionForPlan(p repo.StudyPlan, target string, now time.Time, valid func(repo.StudyPlan, time.Time) bool) string {
	if p.ID == 0 || !valid(p, now) {
		return TodayPlanActionNoPlan
	}
	if p.RoundNo == 2 {
		if p.BookUID == target {
			return TodayPlanActionSameBook
		}
		return TodayPlanActionAlreadyReset
	}
	if p.BookUID == target {
		return TodayPlanActionSameBook
	}
	return TodayPlanActionResetCreated
}

// SwitchBook changes the user's current-book preference and, when eligible,
// archives round 1 and creates round 2 exactly once for the local date. It
// never settles or touches FSRS state and never calls word-service on no-op
// branches.
func (s *Service) SwitchBook(ctx context.Context, userID int64, bookUID, userToken string) (SwitchResponse, error) {
	if !s.Cfg.BookSwitchResetEnabled {
		return SwitchResponse{}, errs.NotFoundf("接口不存在")
	}
	if !domain.ValidBookUID(bookUID) {
		return SwitchResponse{}, errs.Paramf("book_id 非法：%s", bookUID)
	}
	if userToken == "" {
		return SwitchResponse{}, errs.Unauthorizedf(errs.Unauthorized, "缺少用户 access token")
	}
	b, err := s.availableBook(ctx, userID, bookUID)
	if err != nil {
		return SwitchResponse{}, err
	}
	// The user-service write and read-back happen before any plan work. If
	// this fails, today's plan is untouched and the client may safely retry.
	if err := s.setCurrentBookChecked(ctx, userID, bookUID, userToken); err != nil {
		return SwitchResponse{}, err
	}
	out := SwitchResponse{JoinResponse: joinResponseFor(b, bookUID)}
	now := s.nowUTC()
	date := domain.LocalDate(now, s.location(ctx))

	p, ok, err := s.Repo.GetStudyPlan(ctx, s.Repo.Pool, userID, date)
	if err != nil {
		return SwitchResponse{}, err
	}
	if !ok || !s.validTodayPlan(p, now) {
		out.TodayPlanAction = TodayPlanActionNoPlan
		out.Study = s.emptyStudyView(ctx)
		return out, nil
	}
	action := switchActionForPlan(p, bookUID, now, s.validTodayPlan)
	if action != TodayPlanActionResetCreated {
		study, err := s.loadStudyView(ctx, s.Repo.Pool, userID, p)
		if err != nil {
			return SwitchResponse{}, err
		}
		out.TodayPlanAction = action
		out.Study = study
		return out, nil
	}

	// Read N only once the request is eligible for a reset. The freshly set
	// current book is already verified by the read-back above.
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return SwitchResponse{}, err
	}

	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return SwitchResponse{}, err
	}
	defer tx.Rollback(ctx)

	// Word-data transitions for one user share the same transaction-scoped
	// advisory lock. Keep it ahead of the plan row lock (and follow the same
	// order as study enter / notebook changes) to avoid a lock-order cycle.
	if err := s.Repo.LockStudyUserData(ctx, tx, userID); err != nil {
		return SwitchResponse{}, err
	}
	locked, ok, err := s.Repo.LockStudyPlan(ctx, tx, userID, date)
	if err != nil {
		return SwitchResponse{}, err
	}
	if !ok {
		_ = tx.Rollback(ctx)
		return s.switchResolveExisting(ctx, out, userID, date, bookUID, now)
	}
	if switchActionForPlan(locked, bookUID, now, s.validTodayPlan) != TodayPlanActionResetCreated {
		_ = tx.Rollback(ctx)
		return s.switchResolveExisting(ctx, out, userID, date, bookUID, now)
	}

	// The new round copies the replaced plan's date and timezone snapshot.
	loc := domain.ResolveLocation(locked.Timezone, s.Cfg.DefaultTZ)
	plan, items, err := s.buildStudyPlan(ctx, tx, userID, locked.LocalDate, locked.Timezone, loc, b, settings, 2, now)
	if err != nil {
		return SwitchResponse{}, err
	}
	if _, ok, err := s.Repo.SupersedeStudyPlan(ctx, tx, locked.ID, now); err != nil {
		return SwitchResponse{}, err
	} else if !ok {
		_ = tx.Rollback(ctx)
		return s.switchResolveExisting(ctx, out, userID, date, bookUID, now)
	}
	insertedPlan, inserted, err := s.Repo.InsertStudyPlan(ctx, tx, plan)
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			return s.switchResolveExisting(ctx, out, userID, date, bookUID, now)
		}
		return SwitchResponse{}, err
	}
	if !inserted {
		// Roll back both the archive and the INSERT; the winner's current plan
		// remains the only visible round.
		_ = tx.Rollback(ctx)
		return s.switchResolveExisting(ctx, out, userID, date, bookUID, now)
	}
	for i := range items {
		items[i].PlanID = insertedPlan.ID
	}
	if err := s.Repo.InsertStudyItems(ctx, tx, items); err != nil {
		return SwitchResponse{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SwitchResponse{}, err
	}
	out.TodayPlanAction = TodayPlanActionResetCreated
	out.Study = presentStudyView(insertedPlan, items)
	return out, nil
}

// switchResolveExisting resolves a lost row-lock race or unique-conflict
// rollback by reading the winning current plan. It never reports
// reset_created because this request did not commit a new round.
func (s *Service) switchResolveExisting(ctx context.Context, out SwitchResponse, userID int64, date, target string, now time.Time) (SwitchResponse, error) {
	p, ok, err := s.Repo.GetStudyPlan(ctx, s.Repo.Pool, userID, date)
	if err != nil {
		return SwitchResponse{}, err
	}
	if !ok || !s.validTodayPlan(p, now) {
		out.TodayPlanAction = TodayPlanActionNoPlan
		out.Study = s.emptyStudyView(ctx)
		return out, nil
	}
	action := switchActionForPlan(p, target, now, s.validTodayPlan)
	if action == TodayPlanActionResetCreated {
		// A still-reset-eligible current plan means an unrelated unique
		// collision (for example a plan_uid clash) rolled us back. Retrying the
		// request is safe; do not claim that this attempt created a round.
		return SwitchResponse{}, errs.InternalErr("换书并发状态冲突，请重试")
	}
	study, err := s.loadStudyView(ctx, s.Repo.Pool, userID, p)
	if err != nil {
		return SwitchResponse{}, err
	}
	out.TodayPlanAction = action
	out.Study = study
	return out, nil
}
