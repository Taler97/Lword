package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

// StudyHead is the server-derived head of the single plan queue. The client
// must submit this word and this stage; it cannot choose a word by id.
type StudyHead struct {
	WordID    string `json:"word_id"`
	Stage     string `json:"stage"`
	State     string `json:"state"`
	QueueRank int    `json:"queue_rank"`
}

// StudyView is the complete read model for GET /srs/today, enter, and both
// v2 submit responses. Before entering, has_plan is false and plan fields are
// zero/null; GET never creates a plan.
type StudyView struct {
	HasPlan            bool       `json:"has_plan"`
	PlanUID            *string    `json:"plan_uid"`
	LocalDate          string     `json:"local_date"`
	Timezone           string     `json:"timezone"`
	PlannedN           int        `json:"planned_n"`
	RememberedCount    int        `json:"remembered_count"`
	InitialReviewCount int        `json:"initial_review_count"`
	InitialNewCount    int        `json:"initial_new_count"`
	Closed             bool       `json:"closed"`
	CurrentHead        *StudyHead `json:"current_head"`
}

func presentStudyView(p repo.StudyPlan, items []repo.StudyItem) StudyView {
	remembered, waiting := 0, 0
	headIdx := -1
	for i := range items {
		switch {
		case items[i].State == domain.StateDoneRemembered:
			remembered++
		case domain.IsWaitingStudyState(items[i].State):
			waiting++
			if headIdx == -1 || items[i].QueueRank < items[headIdx].QueueRank {
				headIdx = i
			}
		}
	}
	uid := p.PlanUID
	v := StudyView{
		HasPlan:            true,
		PlanUID:            &uid,
		LocalDate:          p.LocalDate,
		Timezone:           p.Timezone,
		PlannedN:           p.PlannedN,
		RememberedCount:    remembered,
		InitialReviewCount: p.InitialReviewCount,
		InitialNewCount:    p.InitialNewCount,
		Closed:             domain.IsPlanClosed(p.PlannedN, remembered, waiting),
	}
	if v.Closed {
		return v
	}
	if headIdx >= 0 {
		it := items[headIdx]
		stage, ok := domain.StageForState(it.State)
		if ok {
			v.CurrentHead = &StudyHead{WordID: it.WordUID, Stage: stage, State: it.State, QueueRank: it.QueueRank}
		}
	}
	return v
}

func (s *Service) emptyStudyView(ctx context.Context) StudyView {
	loc := s.location(ctx)
	return StudyView{LocalDate: domain.LocalDate(s.nowUTC(), loc), Timezone: loc.String()}
}

// StudyToday only reads. It never creates a plan or changes the queue.
func (s *Service) StudyToday(ctx context.Context, userID int64) (StudyView, error) {
	if userID <= 0 {
		return StudyView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	loc := s.location(ctx)
	date := domain.LocalDate(s.nowUTC(), loc)
	p, ok, err := s.Repo.GetStudyPlan(ctx, s.Repo.Pool, userID, date)
	if err != nil {
		return StudyView{}, err
	}
	if !ok {
		return StudyView{LocalDate: date, Timezone: loc.String()}, nil
	}
	items, err := s.Repo.ListStudyItems(ctx, s.Repo.Pool, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func (s *Service) loadStudyView(ctx context.Context, q repo.DBTX, userID int64, p repo.StudyPlan) (StudyView, error) {
	items, err := s.Repo.ListStudyItems(ctx, q, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

// StudyEnter creates the fixed plan for (user, local_date) once. A concurrent
// first entry loses the unique-key race and reads the winner's snapshot.
func (s *Service) StudyEnter(ctx context.Context, userID int64) (StudyView, error) {
	if userID <= 0 {
		return StudyView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	if p, ok, err := s.Repo.GetStudyPlan(ctx, s.Repo.Pool, userID, date); err != nil {
		return StudyView{}, err
	} else if ok {
		return s.loadStudyView(ctx, s.Repo.Pool, userID, p)
	}

	settings, err := s.settings(ctx, userID)
	if err != nil {
		return StudyView{}, err
	}
	b, err := s.resolveBook(ctx, userID, "", settings)
	if err != nil {
		return StudyView{}, err
	}
	n := settings.DailyRememberLimit
	if n < 5 {
		n = 5
	}
	if n > 50 {
		n = 50
	}

	cutoff := domain.TomorrowStartUTC(now, loc)
	reviewIDs, err := s.Repo.StudyReviewCandidates(ctx, s.Repo.Pool, userID, cutoff, n)
	if err != nil {
		return StudyView{}, err
	}
	unavailable, err := s.Repo.StudyUnavailableWordUIDs(ctx, s.Repo.Pool, userID)
	if err != nil {
		return StudyView{}, err
	}
	candidates := make([]string, 0, len(b.WordUIDs))
	for _, id := range b.WordUIDs {
		if !unavailable[id] {
			candidates = append(candidates, id)
		}
	}
	newIDs := []string{}
	needNew := n - len(reviewIDs)
	if needNew > 0 && len(candidates) > 0 {
		bands, err := s.bandsFor(ctx, candidates)
		if err != nil {
			return StudyView{}, err
		}
		pools := map[int][]string{1: {}, 2: {}, 3: {}}
		for _, id := range candidates {
			band := domain.PickBand(bands[id])
			pools[band] = append(pools[band], id)
		}
		seed := fmt.Sprintf("%d|%s|%s|study-v2", userID, date, b.BookUID)
		newIDs = domain.Draw(pools, needNew, seed).WordIDs
	}
	// initial_new_count is the number of new-word slots in the fixed plan
	// (N - initial_review_count), even when the candidate pool has fewer words
	// than slots. In that case the queue can legitimately run dry before N.
	plan := repo.StudyPlan{UserID: userID, LocalDate: date, Timezone: loc.String(), BookUID: b.BookUID,
		PlannedN: n, InitialReviewCount: len(reviewIDs), InitialNewCount: needNew}
	plan.PlanUID, err = newUUID()
	if err != nil {
		return StudyView{}, err
	}
	built := domain.BuildStudyPlanItems(reviewIDs, newIDs)
	items := make([]repo.StudyItem, 0, len(built))
	for _, it := range built {
		items = append(items, repo.StudyItem{WordUID: it.WordUID, Kind: it.Kind, State: it.State, QueueRank: it.QueueRank})
	}

	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	insertedPlan, inserted, err := s.Repo.InsertStudyPlan(ctx, tx, plan)
	if err != nil {
		_ = tx.Rollback(ctx)
		return StudyView{}, err
	}
	if !inserted {
		_ = tx.Rollback(ctx)
		winner, ok, gerr := s.Repo.GetStudyPlan(ctx, s.Repo.Pool, userID, date)
		if gerr != nil {
			return StudyView{}, gerr
		}
		if !ok {
			return StudyView{}, errs.InternalErr("今日计划并发创建失败，请重试")
		}
		return s.loadStudyView(ctx, s.Repo.Pool, userID, winner)
	}
	for i := range items {
		items[i].PlanID = insertedPlan.ID
	}
	if err := s.Repo.InsertStudyItems(ctx, tx, items); err != nil {
		_ = tx.Rollback(ctx)
		return StudyView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	// InsertStudyItems does not scan ids, and the read model never needs them.
	return presentStudyView(insertedPlan, items), nil
}

func (s *Service) planForToday(ctx context.Context, userID int64) (repo.StudyPlan, *time.Location, time.Time, error) {
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	p, ok, err := s.Repo.GetStudyPlan(ctx, s.Repo.Pool, userID, date)
	if err != nil {
		return repo.StudyPlan{}, nil, now, err
	}
	if !ok {
		return repo.StudyPlan{}, nil, now, errs.BadStatef("今天尚未进入学习流程，请先 POST /srs/study/enter")
	}
	ploc := domain.ResolveLocation(p.Timezone, s.Cfg.DefaultTZ)
	if domain.LocalDate(now, ploc) != p.LocalDate {
		return repo.StudyPlan{}, nil, now, errs.BadStatef("该计划已不属于今天的当地日，请重新进入")
	}
	return p, ploc, now, nil
}

func headIndex(items []repo.StudyItem) int {
	idx := -1
	for i := range items {
		if domain.IsWaitingStudyState(items[i].State) && (idx == -1 || items[i].QueueRank < items[idx].QueueRank) {
			idx = i
		}
	}
	return idx
}

func maxQueueRank(items []repo.StudyItem) int {
	max := 0
	for i := range items {
		if items[i].QueueRank > max {
			max = items[i].QueueRank
		}
	}
	return max
}

func sameAttempt(a repo.StudyAttempt, planID int64, wordUID, stage, rating string) bool {
	if a.PlanID != planID || a.WordUID != wordUID || a.Stage != stage {
		return false
	}
	if stage == domain.StageLearn || stage == domain.StageQuickKnown {
		return a.Rating == nil
	}
	return a.Rating != nil && *a.Rating == rating
}

// SubmitStudyLearn is POST /srs/study/learn-complete. It has no rating and
// never writes FSRS. It moves the waiting_learn item behind the queue.
func (s *Service) SubmitStudyLearn(ctx context.Context, userID int64, wordUID, operationID string) (StudyView, error) {
	if !domain.ValidWordUID(wordUID) {
		return StudyView{}, errs.Paramf("word_uid 非法：%s", wordUID)
	}
	if !domain.ValidOperationID(operationID) {
		return StudyView{}, errs.Paramf("operation_id 必须是 UUID")
	}
	pre, _, now, err := s.planForToday(ctx, userID)
	if err != nil {
		return StudyView{}, err
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	defer tx.Rollback(ctx)
	p, ok, err := s.Repo.LockStudyPlan(ctx, tx, userID, pre.LocalDate)
	if err != nil {
		return StudyView{}, err
	}
	if !ok {
		return StudyView{}, errs.BadStatef("今日计划已不存在，请刷新")
	}
	items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	if a, exists, err := s.Repo.GetStudyAttemptByOperation(ctx, tx, userID, operationID); err != nil {
		return StudyView{}, err
	} else if exists {
		if !sameAttempt(a, p.ID, wordUID, domain.StageLearn, "") {
			return StudyView{}, errs.BadStatef("operation_id 已用于其他学习动作")
		}
		return presentStudyView(p, items), nil
	}
	hi := headIndex(items)
	if hi < 0 || countRemembered(items) >= p.PlannedN {
		return StudyView{}, errs.BadStatef("今日学习计划已结束")
	}
	head := items[hi]
	if head.WordUID != wordUID {
		return StudyView{}, errs.BadStatef("只能提交当前队首词，请刷新后重试")
	}
	if head.State != domain.StateWaitingLearn {
		return StudyView{}, errs.BadStatef("当前队首不是待学新词")
	}
	nextState, _, _, ok := domain.NextStudyState(head.State, "")
	if !ok {
		return StudyView{}, errs.BadStatef("当前状态不允许学完动作")
	}
	rank := maxQueueRank(items) + 1
	if err := s.Repo.UpdateStudyItem(ctx, tx, head.ID, nextState, rank); err != nil {
		return StudyView{}, err
	}
	if _, err := s.Repo.InsertStudyAttempt(ctx, tx, repo.StudyAttemptInsert{UserID: userID, PlanID: p.ID, WordUID: wordUID, Stage: domain.StageLearn, OperationID: operationID, CreatedAt: now}); err != nil {
		return StudyView{}, err
	}
	items[hi].State = nextState
	items[hi].QueueRank = rank
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

// SubmitStudyQuickKnown is POST /srs/study/quick-known. The current new-word
// head is retired permanently as a skipped user_words row, without FSRS or a
// review_records write. It still counts as remembered and consumes one of the
// frozen plan's planned_n slots; its queue_rank does not change.
func (s *Service) SubmitStudyQuickKnown(ctx context.Context, userID int64, wordUID, operationID string) (StudyView, error) {
	if !domain.ValidWordUID(wordUID) {
		return StudyView{}, errs.Paramf("word_uid 非法：%s", wordUID)
	}
	if !domain.ValidOperationID(operationID) {
		return StudyView{}, errs.Paramf("operation_id 必须是 UUID")
	}
	pre, ploc, now, err := s.planForToday(ctx, userID)
	if err != nil {
		return StudyView{}, err
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	defer tx.Rollback(ctx)
	p, ok, err := s.Repo.LockStudyPlan(ctx, tx, userID, pre.LocalDate)
	if err != nil {
		return StudyView{}, err
	}
	if !ok {
		return StudyView{}, errs.BadStatef("今日计划已不存在，请刷新")
	}
	if domain.LocalDate(now, ploc) != p.LocalDate {
		return StudyView{}, errs.BadStatef("该计划已不属于今天的当地日，请重新进入")
	}
	items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	// The accepted ledger is checked before the current-head guards: a retry
	// returns the latest view even after the head has moved or the plan closed.
	if a, exists, err := s.Repo.GetStudyAttemptByOperation(ctx, tx, userID, operationID); err != nil {
		return StudyView{}, err
	} else if exists {
		if !sameAttempt(a, p.ID, wordUID, domain.StageQuickKnown, "") {
			return StudyView{}, errs.BadStatef("operation_id 已用于其他学习动作")
		}
		return presentStudyView(p, items), nil
	}
	hi := headIndex(items)
	if hi < 0 || countRemembered(items) >= p.PlannedN {
		return StudyView{}, errs.BadStatef("今日学习计划已结束")
	}
	head := items[hi]
	if head.WordUID != wordUID {
		return StudyView{}, errs.BadStatef("只能提交当前队首词，请刷新后重试")
	}
	if head.Kind != domain.ItemKindNew || head.State != domain.StateWaitingLearn {
		return StudyView{}, errs.BadStatef("当前队首不是待学新词")
	}
	if _, exists, err := s.Repo.GetUserWord(ctx, tx, userID, wordUID); err != nil {
		return StudyView{}, err
	} else if exists {
		return StudyView{}, errs.BadStatef("该词已有学习记录，请刷新后重试")
	}
	if err := s.Repo.UpdateStudyItem(ctx, tx, head.ID, domain.StateDoneRemembered, head.QueueRank); err != nil {
		return StudyView{}, err
	}
	if err := s.Repo.InsertSkippedWord(ctx, tx, userID, wordUID, p.BookUID, now); err != nil {
		return StudyView{}, err
	}
	if _, err := s.Repo.InsertStudyAttempt(ctx, tx, repo.StudyAttemptInsert{UserID: userID, PlanID: p.ID, WordUID: wordUID, Stage: domain.StageQuickKnown, OperationID: operationID, CreatedAt: now}); err != nil {
		return StudyView{}, err
	}
	items[hi].State = domain.StateDoneRemembered
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

func countRemembered(items []repo.StudyItem) int {
	n := 0
	for i := range items {
		if items[i].State == domain.StateDoneRemembered {
			n++
		}
	}
	return n
}

// SubmitStudyGrade is POST /srs/study/grade. The stage is derived from the
// locked plan head, never from the request. All writes and the idempotency
// ledger row commit or roll back together.
func (s *Service) SubmitStudyGrade(ctx context.Context, userID int64, wordUID, rating, hintLevel, operationID string) (StudyView, error) {
	if !domain.ValidWordUID(wordUID) {
		return StudyView{}, errs.Paramf("word_uid 非法：%s", wordUID)
	}
	if !domain.ValidRating(rating) {
		return StudyView{}, errs.Paramf("rating 非法：%s", rating)
	}
	if hintLevel == "" {
		hintLevel = "none"
	}
	if !domain.ValidHint(hintLevel) {
		return StudyView{}, errs.Paramf("hint_level 非法：%s", hintLevel)
	}
	effective, ok := domain.EffectiveRating(rating, hintLevel)
	if !ok {
		return StudyView{}, errs.Paramf("评分参数非法")
	}
	if !domain.ValidOperationID(operationID) {
		return StudyView{}, errs.Paramf("operation_id 必须是 UUID")
	}
	pre, ploc, now, err := s.planForToday(ctx, userID)
	if err != nil {
		return StudyView{}, err
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	defer tx.Rollback(ctx)
	p, ok, err := s.Repo.LockStudyPlan(ctx, tx, userID, pre.LocalDate)
	if err != nil {
		return StudyView{}, err
	}
	if !ok {
		return StudyView{}, errs.BadStatef("今日计划已不存在，请刷新")
	}
	if domain.LocalDate(now, ploc) != p.LocalDate {
		return StudyView{}, errs.BadStatef("该计划已不属于今天的当地日，请重新进入")
	}
	items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	// operation_id is the idempotency key. An accepted retry must return the
	// current view even when the head has already advanced to another waiting
	// word or stage; compare it with the accepted ledger, not the current head.
	if a, exists, err := s.Repo.GetStudyAttemptByOperation(ctx, tx, userID, operationID); err != nil {
		return StudyView{}, err
	} else if exists {
		if a.PlanID != p.ID || a.WordUID != wordUID || a.Rating == nil || *a.Rating != effective ||
			(a.Stage != domain.StageReview && a.Stage != domain.StageFirstRecall) ||
			!domain.ValidStageRating(a.Stage, *a.Rating) {
			return StudyView{}, errs.BadStatef("operation_id 已用于其他学习动作")
		}
		return presentStudyView(p, items), nil
	}
	hi := headIndex(items)
	headState := ""
	if hi >= 0 {
		headState = items[hi].State
	}
	stage, _ := domain.StageForState(headState)
	if stage != domain.StageReview && stage != domain.StageFirstRecall {
		if hi < 0 || countRemembered(items) >= p.PlannedN {
			return StudyView{}, errs.BadStatef("今日学习计划已结束")
		}
		return StudyView{}, errs.BadStatef("当前队首是学习阶段，请先调用 learn-complete")
	}
	if hi < 0 || countRemembered(items) >= p.PlannedN {
		return StudyView{}, errs.BadStatef("今日学习计划已结束")
	}
	head := items[hi]
	if head.WordUID != wordUID {
		return StudyView{}, errs.BadStatef("只能提交当前队首词，请刷新后重试")
	}
	if !domain.ValidStageRating(stage, rating) {
		return StudyView{}, errs.BadStatef("当前阶段不接受该评分")
	}
	nextState, _, persisted, ok := domain.NextStudyState(head.State, effective)
	if !ok {
		return StudyView{}, errs.BadStatef("当前状态不接受该评分")
	}

	// review + again is a pure requeue: no compute, no user_words change and
	// no review_records row. It is still recorded in study_attempts.
	if stage == domain.StageReview && !persisted {
		rank := maxQueueRank(items) + 1
		if err := s.Repo.UpdateStudyItem(ctx, tx, head.ID, nextState, rank); err != nil {
			return StudyView{}, err
		}
		if _, err := s.Repo.InsertStudyAttempt(ctx, tx, repo.StudyAttemptInsert{UserID: userID, PlanID: p.ID, WordUID: wordUID, Stage: stage, Rating: &effective, OperationID: operationID, CreatedAt: now}); err != nil {
			return StudyView{}, err
		}
		items[hi].State = nextState
		items[hi].QueueRank = rank
		if err := tx.Commit(ctx); err != nil {
			return StudyView{}, err
		}
		return presentStudyView(p, items), nil
	}

	var reviewID *int64
	if stage == domain.StageReview {
		uw, exists, err := s.Repo.GetUserWord(ctx, tx, userID, wordUID)
		if err != nil {
			return StudyView{}, err
		}
		if !exists || uw.FSRSState == nil || uw.SkippedAt != nil || uw.LastReviewAt == nil || uw.NextReviewAt == nil {
			return StudyView{}, errs.BadStatef("该词学习状态不完整，请刷新后重试")
		}
		elapsed := domain.ElapsedDays(*uw.LastReviewAt, now, ploc)
		outcome, degraded := s.Clients.Compute(ctx, clients.ComputeRequest{UserID: userID, WordID: wordUID, Rating: effective,
			HintLevel: hintLevel, ReviewedAt: now.UTC().Format(time.RFC3339Nano), ElapsedDays: &elapsed,
			Stability: cloneFloat(uw.Stability), Difficulty: cloneFloat(uw.Difficulty)})
		if degraded || outcome == nil {
			return StudyView{}, errs.DependencyUnavailablef("评分暂不可用，本次未保存，请稍后用同一 operation_id 重试")
		}
		intervalAfter := outcome.NextIntervalDays
		nextReview := domain.ApplyInterval(now, intervalAfter, ploc)
		intervalBefore := domain.DaysBetween(*uw.LastReviewAt, *uw.NextReviewAt, ploc)
		sn, dn := outcome.NewStability, outcome.NewDifficulty
		consecutive := domain.NextConsecutiveCorrect(uw.ConsecutiveCorrectNoHint, effective, hintLevel)
		lapses := uw.LapseCount
		if effective == "again" {
			lapses++
		}
		totalHints := uw.TotalHints
		if hintLevel != "none" {
			totalHints++
		}
		mastery := domain.DeriveMastery(true, &sn, consecutive)
		stateAfter := domain.NextState(*uw.FSRSState, effective)
		upd := repo.WordUpdate{FSRSState: stateAfter, Stability: &sn, Difficulty: &dn, NextReviewAt: nextReview, LastReviewAt: now,
			ReviewCount: uw.ReviewCount + 1, LapseCount: lapses, LastRating: effective, ConsecutiveCorrectNoHint: consecutive, TotalHints: totalHints, Mastery: mastery}
		if err := s.Repo.UpdateWord(ctx, tx, userID, wordUID, upd); err != nil {
			return StudyView{}, err
		}
		rid, err := s.Repo.InsertReviewReturningID(ctx, tx, repo.ReviewInsert{UserID: userID, WordUID: wordUID, Rating: effective, HintLevel: hintLevel,
			StateBefore: cloneString(uw.FSRSState), StabilityBefore: cloneFloat(uw.Stability), DifficultyBefore: cloneFloat(uw.Difficulty),
			IntervalBefore: &intervalBefore, ElapsedDays: &elapsed, StateAfter: stateAfter, StabilityAfter: &sn, DifficultyAfter: &dn,
			ScheduledDays: &intervalAfter, ModelKind: outcome.ModelKind, ReviewedAt: now})
		if err != nil {
			return StudyView{}, err
		}
		reviewID = &rid
	} else {
		// First recall establishes the initial FSRS state. All three ratings
		// target the next local midnight, regardless of compute's first interval.
		outcome, degraded := s.Clients.Compute(ctx, clients.ComputeRequest{UserID: userID, WordID: wordUID, Rating: effective,
			HintLevel: hintLevel, ReviewedAt: now.UTC().Format(time.RFC3339Nano)})
		if degraded || outcome == nil {
			return StudyView{}, errs.DependencyUnavailablef("评分暂不可用，本次未保存，请稍后用同一 operation_id 重试")
		}
		if _, exists, err := s.Repo.GetUserWord(ctx, tx, userID, wordUID); err != nil {
			return StudyView{}, err
		} else if exists {
			return StudyView{}, errs.BadStatef("该词已有学习记录，请刷新后重试")
		}
		nextReview := domain.TomorrowStartUTC(now, ploc)
		scheduledDays := domain.DaysBetween(now, nextReview, ploc)
		sn, dn := outcome.NewStability, outcome.NewDifficulty
		consecutive := domain.NextConsecutiveCorrect(0, effective, hintLevel)
		totalHints := 0
		if hintLevel != "none" {
			totalHints = 1
		}
		mastery := domain.DeriveMastery(true, &sn, consecutive)
		stateAfter := domain.NextState("", effective)
		if err := s.Repo.InsertFirstRecallWord(ctx, tx, userID, wordUID, p.BookUID, stateAfter, sn, dn, nextReview, now, effective, consecutive, totalHints, mastery); err != nil {
			return StudyView{}, err
		}
		rid, err := s.Repo.InsertReviewReturningID(ctx, tx, repo.ReviewInsert{UserID: userID, WordUID: wordUID, Rating: effective, HintLevel: hintLevel,
			StateAfter: stateAfter, StabilityAfter: &sn, DifficultyAfter: &dn, ScheduledDays: &scheduledDays, ModelKind: outcome.ModelKind, ReviewedAt: now})
		if err != nil {
			return StudyView{}, err
		}
		reviewID = &rid
	}
	if err := s.Repo.UpdateStudyItem(ctx, tx, head.ID, nextState, head.QueueRank); err != nil {
		return StudyView{}, err
	}
	if _, err := s.Repo.InsertStudyAttempt(ctx, tx, repo.StudyAttemptInsert{UserID: userID, PlanID: p.ID, WordUID: wordUID, Stage: stage,
		Rating: &effective, OperationID: operationID, CreatedAt: now, ReviewRecordID: reviewID}); err != nil {
		return StudyView{}, err
	}
	items[hi].State = nextState
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

type StudyAttemptExport struct {
	WordID      string  `json:"word_id"`
	Stage       string  `json:"stage"`
	Rating      *string `json:"rating"`
	OperationID string  `json:"operation_id"`
	CreatedAt   string  `json:"created_at"`
}

type StudyAttemptsExportResponse struct {
	Attempts []StudyAttemptExport `json:"attempts"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
	Total    int                  `json:"total"`
}

// InternalStudyAttemptsExport is the stats-service-only read channel for the
// accepted action ledger. It does not expose internal numeric ids.
func (s *Service) InternalStudyAttemptsExport(ctx context.Context, userID int64, since time.Time, until *time.Time, page, pageSize int) (StudyAttemptsExportResponse, error) {
	if userID <= 0 {
		return StudyAttemptsExportResponse{}, errs.Paramf("user_id 非法")
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 1000
	}
	maxSize := s.Cfg.ExportMaxPageSize
	if maxSize <= 0 {
		maxSize = 1000
	}
	if pageSize > maxSize {
		pageSize = maxSize
	}
	rows, total, err := s.Repo.ExportStudyAttempts(ctx, userID, since, until, pageSize, (page-1)*pageSize)
	if err != nil {
		return StudyAttemptsExportResponse{}, err
	}
	out := make([]StudyAttemptExport, 0, len(rows))
	for _, a := range rows {
		out = append(out, StudyAttemptExport{WordID: a.WordUID, Stage: a.Stage, Rating: a.Rating, OperationID: a.OperationID, CreatedAt: iso(a.CreatedAt)})
	}
	return StudyAttemptsExportResponse{Attempts: out, Page: page, PageSize: pageSize, Total: total}, nil
}
