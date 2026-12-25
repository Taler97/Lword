package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

// StudyTiming is the single source of the three time thresholds for every
// answer card. It is present even when the user has no plan for today.
type StudyTiming struct {
	AnswerLimitMs     int `json:"answer_limit_ms"`
	KnownEasyBeforeMs int `json:"known_easy_before_ms"`
	KnownGoodBeforeMs int `json:"known_good_before_ms"`
}

func studyTiming() StudyTiming {
	return StudyTiming{AnswerLimitMs: domain.AnswerLimitMs, KnownEasyBeforeMs: domain.KnownEasyBeforeMs, KnownGoodBeforeMs: domain.KnownGoodBeforeMs}
}

// StudyHead is the only word the client may submit and its current phase.
// The server derives it from the fixed queue; it never exposes old stages.
type StudyHead struct {
	WordID string `json:"word_id"`
	Phase  string `json:"phase"`
}

// StudyView is the complete read model for GET /srs/today, enter, answer and
// next. Before entering, has_plan is false and plan fields are zero/null.
type StudyView struct {
	HasPlan       bool        `json:"has_plan"`
	PlanUID       *string     `json:"plan_uid"`
	LocalDate     string      `json:"local_date"`
	Timezone      string      `json:"timezone"`
	BookUID       *string     `json:"book_uid"`
	RoundNo       *int        `json:"round_no"`
	PlannedN      int         `json:"planned_n"`
	TotalItems    int         `json:"total_items"`
	AnsweredCount int         `json:"answered_count"`
	Closed        bool        `json:"closed"`
	Timing        StudyTiming `json:"timing"`
	CurrentHead   *StudyHead  `json:"current_head"`
}

func presentStudyView(p repo.StudyPlan, items []repo.StudyItem) StudyView {
	answered, done := 0, 0
	headIdx := -1
	for i := range items {
		switch items[i].State {
		case domain.StateShowingDetail:
			answered++
		case domain.StateDone:
			answered++
			done++
		case domain.StateWaitingAnswer:
		default:
			continue
		}
		if items[i].State != domain.StateDone && (headIdx == -1 || items[i].QueueRank < items[headIdx].QueueRank) {
			headIdx = i
		}
	}
	uid := p.PlanUID
	bookUID := p.BookUID
	roundNo := p.RoundNo
	v := StudyView{
		HasPlan:       true,
		PlanUID:       &uid,
		LocalDate:     p.LocalDate,
		Timezone:      p.Timezone,
		BookUID:       &bookUID,
		RoundNo:       &roundNo,
		PlannedN:      p.PlannedN,
		TotalItems:    len(items),
		AnsweredCount: answered,
		Closed:        done == len(items),
		Timing:        studyTiming(),
	}
	if v.Closed || headIdx < 0 {
		return v
	}
	head := items[headIdx]
	phase := domain.PhaseAnswer
	if head.State == domain.StateShowingDetail {
		phase = domain.PhaseDetail
	}
	v.CurrentHead = &StudyHead{WordID: head.WordUID, Phase: phase}
	return v
}

func (s *Service) emptyStudyView(ctx context.Context) StudyView {
	loc := s.location(ctx)
	return StudyView{LocalDate: domain.LocalDate(s.nowUTC(), loc), Timezone: loc.String(), Timing: studyTiming()}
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
		return StudyView{LocalDate: date, Timezone: loc.String(), Timing: studyTiming()}, nil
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

// filterNotebookStudyCandidates picks at most min(needNew, floor(n/2)) active
// notebook words that pass the shared learned/skipped/pending exclusion. The
// input order is the persisted notebook candidate order (added_at, word_uid).
func filterNotebookStudyCandidates(active []string, unavailable map[string]bool, needNew, n int) []string {
	limit := n / 2
	if needNew < limit {
		limit = needNew
	}
	if limit <= 0 {
		return nil
	}
	out := make([]string, 0, limit)
	for _, id := range active {
		if unavailable[id] {
			continue
		}
		out = append(out, id)
		if len(out) == limit {
			break
		}
	}
	return out
}

// bookStudyCandidates builds the current-book new-word pool, dropping words
// that are unavailable and notebook words already selected for this plan.
func bookStudyCandidates(bookWordUIDs []string, unavailable, selected map[string]bool) []string {
	out := make([]string, 0, len(bookWordUIDs))
	for _, id := range bookWordUIDs {
		if unavailable[id] || selected[id] {
			continue
		}
		out = append(out, id)
	}
	return out
}

// StudyEnter creates the fixed plan for (user, local_date) once. Before a new
// day's plan is built, any overdue pending answers from older plans are
// synchronously settled with the same settlement routine as the sweeper.
//
// When a plan is actually created, due reviews come first; up to
// min(needNew, floor(N/2)) new slots then go to the user's earliest active
// notebook words that are still learnable. Only the remaining new slots use
// the current book's 5:3:2 draw, excluding notebook words already picked.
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

	if err := s.settleDueStudyPlans(ctx, userID, now); err != nil {
		return StudyView{}, err
	}

	// Serialize first-plan creation with word-checklist complete/skip and
	// quick-known restore for the same user. The lock is held until the plan
	// transaction commits (or rolls back).
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.LockUser(ctx, tx, userID); err != nil {
		return StudyView{}, err
	}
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
	plan, items, err := s.buildStudyPlan(ctx, tx, userID, date, loc.String(), loc, b, settings, 1, now)
	if err != nil {
		return StudyView{}, err
	}

	insertedPlan, inserted, err := s.Repo.InsertStudyPlan(ctx, tx, plan)
	if err != nil {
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
		return StudyView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	return presentStudyView(insertedPlan, items), nil
}

// buildStudyPlan is the single plan-building algorithm shared by enter
// (round 1) and switch (round 2). Callers decide the date, timezone snapshot,
// book and round; the new round never rewrites an existing plan or item.
func (s *Service) buildStudyPlan(ctx context.Context, q repo.DBTX, userID int64, localDate, timezone string, loc *time.Location, b repo.Book, settings settingsView, roundNo int, now time.Time) (repo.StudyPlan, []repo.StudyItem, error) {
	n := settings.DailyRememberLimit
	if n < 5 {
		n = 5
	}
	if n > 50 {
		n = 50
	}
	cutoff := domain.TomorrowStartUTC(now, loc)
	reviewIDs, err := s.Repo.StudyReviewCandidates(ctx, q, userID, cutoff, n)
	if err != nil {
		return repo.StudyPlan{}, nil, err
	}
	unavailable, err := s.Repo.StudyUnavailableWordUIDs(ctx, q, userID)
	if err != nil {
		return repo.StudyPlan{}, nil, err
	}
	needNew := n - len(reviewIDs)
	if needNew < 0 {
		needNew = 0
	}
	newIDs := []string{}
	if needNew > 0 {
		activeNotebook, err := s.Repo.NotebookCandidateWordUIDs(ctx, q, userID)
		if err != nil {
			return repo.StudyPlan{}, nil, err
		}
		notebookIDs := filterNotebookStudyCandidates(activeNotebook, unavailable, needNew, n)
		notebookSelected := make(map[string]bool, len(notebookIDs))
		for _, id := range notebookIDs {
			notebookSelected[id] = true
		}
		newIDs = append(newIDs, notebookIDs...)
		if remaining := needNew - len(notebookIDs); remaining > 0 {
			candidates := bookStudyCandidates(b.WordUIDs, unavailable, notebookSelected)
			if len(candidates) > 0 {
				bands, err := s.bandsFor(ctx, candidates)
				if err != nil {
					return repo.StudyPlan{}, nil, err
				}
				pools := map[int][]string{1: {}, 2: {}, 3: {}}
				for _, id := range candidates {
					band := domain.PickBand(bands[id])
					pools[band] = append(pools[band], id)
				}
				seed := fmt.Sprintf("%d|%s|%s|study-v2", userID, localDate, b.BookUID)
				newIDs = append(newIDs, domain.Draw(pools, remaining, seed).WordIDs...)
			}
		}
	}
	plan := repo.StudyPlan{UserID: userID, LocalDate: localDate, Timezone: timezone, BookUID: b.BookUID, PlannedN: n, RoundNo: roundNo}
	plan.PlanUID, err = newUUID()
	if err != nil {
		return repo.StudyPlan{}, nil, err
	}
	built := domain.BuildStudyPlanItems(reviewIDs, newIDs)
	items := make([]repo.StudyItem, 0, len(built))
	for _, it := range built {
		items = append(items, repo.StudyItem{WordUID: it.WordUID, State: it.State, QueueRank: it.QueueRank})
	}
	return plan, items, nil
}

func headIndex(items []repo.StudyItem) int {
	idx := -1
	for i := range items {
		if items[i].State == domain.StateDone {
			continue
		}
		if idx == -1 || items[i].QueueRank < items[idx].QueueRank {
			idx = i
		}
	}
	return idx
}

func countAnswered(items []repo.StudyItem) int {
	n := 0
	for i := range items {
		if domain.IsAnsweredStudyState(items[i].State) {
			n++
		}
	}
	return n
}

func planNextReviewUTC(p repo.StudyPlan, loc *time.Location) (time.Time, error) {
	day, err := time.ParseInLocation("2006-01-02", p.LocalDate, loc)
	if err != nil {
		return time.Time{}, err
	}
	return domain.TomorrowStartUTC(day, loc), nil
}

// StudyAnswer is POST /srs/study/answer. An accepted normal answer only
// records a pending attempt and moves the current head to detail. When it
// makes every item answered, the same transaction settles one batch for all
// pending attempts. instant is the permanent-exit side path: no compute and
// no review_records, but it still counts as an answered item.
func (s *Service) StudyAnswer(ctx context.Context, userID int64, wordUID, choice string, elapsedMs int, operationID string) (StudyView, error) {
	if userID <= 0 {
		return StudyView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	if !domain.ValidWordUID(wordUID) {
		return StudyView{}, errs.Paramf("word_uid 必须是 w_ 后接 8 位数字")
	}
	if !domain.ValidChoice(choice) {
		return StudyView{}, errs.Paramf("choice 非法")
	}
	if elapsedMs < 0 || elapsedMs > domain.AnswerLimitMs {
		return StudyView{}, errs.Paramf("elapsed_ms 必须是 0–10000 的整数")
	}
	if !domain.ValidOperationID(operationID) {
		return StudyView{}, errs.Paramf("operation_id 必须是 UUID")
	}
	rating, ok := domain.ChoiceRating(choice, elapsedMs)
	if !ok {
		return StudyView{}, errs.Paramf("choice 与 elapsed_ms 非法")
	}

	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.LockUser(ctx, tx, userID); err != nil {
		return StudyView{}, err
	}

	p, hasPlan, err := s.Repo.LockStudyPlan(ctx, tx, userID, date)
	if err != nil {
		return StudyView{}, err
	}
	// The accepted operation is the idempotency key. Replay is checked before
	// current head/state guards and compares only the original payload. It
	// works after next or across days and never changes state.
	if a, exists, err := s.Repo.GetStudyAttemptByOperation(ctx, tx, userID, operationID); err != nil {
		return StudyView{}, err
	} else if exists {
		if a.WordUID != wordUID || a.Choice == nil || *a.Choice != choice || a.ElapsedMs == nil || *a.ElapsedMs != elapsedMs {
			return StudyView{}, errs.BadStatef("operation_id 已用于其他学习动作")
		}
		if !hasPlan {
			return s.emptyStudyView(ctx), nil
		}
		items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
		if err != nil {
			return StudyView{}, err
		}
		return presentStudyView(p, items), nil
	}
	if !hasPlan {
		return StudyView{}, errs.BadStatef("今天尚未进入学习流程，请先 POST /srs/study/enter")
	}
	items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	hi := headIndex(items)
	if hi < 0 {
		return StudyView{}, errs.BadStatef("今日学习任务已结束")
	}
	head := items[hi]
	if head.State == domain.StateShowingDetail {
		return StudyView{}, errs.BadStatef("当前词已作答，请先调用 next")
	}
	if head.State != domain.StateWaitingAnswer {
		return StudyView{}, errs.BadStatef("学习计划状态不一致，请刷新后重试")
	}
	if head.WordUID != wordUID {
		return StudyView{}, errs.BadStatef("只能回答当前队首词，请刷新后重试")
	}

	hadFSRS := false
	if choice != domain.ChoiceInstant {
		if uw, exists, err := s.Repo.GetUserWord(ctx, tx, userID, wordUID); err != nil {
			return StudyView{}, err
		} else if exists && uw.FSRSState != nil {
			hadFSRS = true
		}
	}
	stage := domain.StageForChoice(choice, hadFSRS)
	if choice == domain.ChoiceInstant {
		if err := s.Repo.InstantSkipStudyWord(ctx, tx, userID, wordUID, p.BookUID, now); err != nil {
			return StudyView{}, err
		}
	}
	if _, err := s.Repo.InsertStudyAttempt(ctx, tx, repo.StudyAttemptInsert{
		UserID: userID, PlanID: p.ID, WordUID: wordUID, Stage: stage, Rating: rating,
		Choice: &choice, ElapsedMs: &elapsedMs, OperationID: operationID, CreatedAt: now,
	}); err != nil {
		return StudyView{}, err
	}
	if err := s.Repo.UpdateStudyItem(ctx, tx, head.ID, domain.StateShowingDetail, head.QueueRank); err != nil {
		return StudyView{}, err
	}
	items[hi].State = domain.StateShowingDetail

	if countAnswered(items) == len(items) {
		if _, err := s.settlePendingAttempts(ctx, tx, userID, p); err != nil {
			return StudyView{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

// StudyNext is POST /srs/study/next. It only acknowledges the current detail
// page: done + advance. It never computes, never writes an attempt, and a
// retry for a word already done on today's plan is a no-op read.
func (s *Service) StudyNext(ctx context.Context, userID int64, wordUID string) (StudyView, error) {
	if userID <= 0 {
		return StudyView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	if !domain.ValidWordUID(wordUID) {
		return StudyView{}, errs.Paramf("word_uid 必须是 w_ 后接 8 位数字")
	}
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return StudyView{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.LockUser(ctx, tx, userID); err != nil {
		return StudyView{}, err
	}
	p, ok, err := s.Repo.LockStudyPlan(ctx, tx, userID, date)
	if err != nil {
		return StudyView{}, err
	}
	if !ok {
		return StudyView{}, errs.BadStatef("今天尚未进入学习流程，请先 POST /srs/study/enter")
	}
	items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
	if err != nil {
		return StudyView{}, err
	}
	idx := -1
	for i := range items {
		if items[i].WordUID == wordUID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return StudyView{}, errs.BadStatef("该词不在今天的计划中")
	}
	if items[idx].State == domain.StateDone {
		return presentStudyView(p, items), nil
	}
	hi := headIndex(items)
	if hi != idx || items[idx].State != domain.StateShowingDetail {
		return StudyView{}, errs.BadStatef("只能对当前详情页的词调用 next")
	}
	if err := s.Repo.UpdateStudyItem(ctx, tx, items[idx].ID, domain.StateDone, items[idx].QueueRank); err != nil {
		return StudyView{}, err
	}
	items[idx].State = domain.StateDone
	if err := tx.Commit(ctx); err != nil {
		return StudyView{}, err
	}
	return presentStudyView(p, items), nil
}

// settlePendingAttempts is the single FSRS settlement entry used by the last
// answer, the midnight sweeper and enter's synchronous fallback. It takes all
// pending normal attempts of one plan (never instant), calls compute-batch
// once, and only after success writes the records, backfills attempt ids and
// updates user_words. Any dependency failure is 503/90002 so callers roll
// back their entire transaction. Success leaves item states untouched.
func (s *Service) settlePendingAttempts(ctx context.Context, tx pgx.Tx, userID int64, p repo.StudyPlan) ([]repo.StudyAttempt, error) {
	pending, err := s.Repo.ListPendingStudyAttempts(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return pending, nil
	}
	ploc := domain.ResolveLocation(p.Timezone, s.Cfg.DefaultTZ)
	pre := make([]repo.UserWord, len(pending))
	preOK := make([]bool, len(pending))
	batch := make([]clients.ComputeBatchItem, 0, len(pending))
	for i := range pending {
		a := pending[i]
		if a.Rating == nil || !domain.ValidStageRating(a.Stage, *a.Rating) {
			return nil, errs.BadStatef("待结算记录状态不一致，请刷新后重试")
		}
		uw, exists, err := s.Repo.LockUserWord(ctx, tx, userID, a.WordUID)
		if err != nil {
			return nil, err
		}
		if exists && uw.SkippedAt != nil {
			return nil, errs.BadStatef("待结算词已退出学习，请刷新后重试")
		}
		pre[i], preOK[i] = uw, exists
		item := clients.ComputeBatchItem{ItemID: a.OperationID, WordID: a.WordUID, Rating: *a.Rating, HintLevel: "none", ReviewedAt: a.CreatedAt.UTC().Format(time.RFC3339Nano)}
		if a.Stage == domain.StageReview {
			if !exists || uw.FSRSState == nil || uw.LastReviewAt == nil || uw.NextReviewAt == nil || uw.Stability == nil || uw.Difficulty == nil {
				return nil, errs.BadStatef("待结算复习记录状态不完整，请刷新后重试")
			}
			elapsed := domain.ElapsedDays(*uw.LastReviewAt, a.CreatedAt, ploc)
			item.ElapsedDays = &elapsed
			item.Stability = cloneFloat(uw.Stability)
			item.Difficulty = cloneFloat(uw.Difficulty)
		} else if a.Stage == domain.StageFirstRecall {
			if exists && uw.FSRSState != nil {
				return nil, errs.BadStatef("待结算首评记录状态不一致，请刷新后重试")
			}
		} else {
			return nil, errs.BadStatef("待结算记录阶段非法，请刷新后重试")
		}
		batch = append(batch, item)
	}

	outcome, degraded := s.Clients.ComputeBatch(ctx, userID, batch)
	if degraded || outcome == nil || len(outcome.Results) != len(pending) {
		return nil, errs.DependencyUnavailablef("评分服务暂不可用，本批未结算，请稍后重试")
	}
	for i := range pending {
		if outcome.Results[i].ItemID != pending[i].OperationID {
			return nil, errs.DependencyUnavailablef("评分服务返回的结果不匹配，本批未结算，请稍后重试")
		}
	}

	for i := range pending {
		a := pending[i]
		res := outcome.Results[i]
		rating := *a.Rating
		reviewedAt := a.CreatedAt.UTC()
		sn, dn := res.NewStability, res.NewDifficulty
		if a.Stage == domain.StageReview {
			uw := pre[i]
			elapsed := domain.ElapsedDays(*uw.LastReviewAt, reviewedAt, ploc)
			nextReview := domain.ApplyInterval(reviewedAt, res.NextIntervalDays, ploc)
			intervalBefore := domain.DaysBetween(*uw.LastReviewAt, *uw.NextReviewAt, ploc)
			consecutive := domain.NextConsecutiveCorrect(uw.ConsecutiveCorrectNoHint, rating, "none")
			lapses := uw.LapseCount
			if rating == "again" {
				lapses++
			}
			mastery := domain.DeriveMastery(true, &sn, consecutive)
			stateAfter := domain.NextState(*uw.FSRSState, rating)
			if err := s.Repo.UpdateWord(ctx, tx, userID, a.WordUID, repo.WordUpdate{FSRSState: stateAfter, Stability: &sn, Difficulty: &dn,
				NextReviewAt: nextReview, LastReviewAt: reviewedAt, ReviewCount: uw.ReviewCount + 1, LapseCount: lapses,
				LastRating: rating, ConsecutiveCorrectNoHint: consecutive, TotalHints: uw.TotalHints, Mastery: mastery}); err != nil {
				return nil, err
			}
			scheduled := res.NextIntervalDays
			rid, err := s.Repo.InsertReviewReturningID(ctx, tx, repo.ReviewInsert{UserID: userID, WordUID: a.WordUID, Rating: rating, HintLevel: "none",
				StateBefore: cloneString(uw.FSRSState), StabilityBefore: cloneFloat(uw.Stability), DifficultyBefore: cloneFloat(uw.Difficulty),
				IntervalBefore: &intervalBefore, ElapsedDays: &elapsed, StateAfter: stateAfter, StabilityAfter: &sn, DifficultyAfter: &dn,
				ScheduledDays: &scheduled, ModelKind: outcome.ModelKind, ReviewedAt: reviewedAt})
			if err != nil {
				return nil, err
			}
			if err := s.Repo.SetStudyAttemptReviewRecord(ctx, tx, a.ID, rid); err != nil {
				return nil, err
			}
			continue
		}

		// first_recall: the next review is the midnight after the plan's own
		// local_date, regardless of when this settlement happens.
		nextReview, err := planNextReviewUTC(p, ploc)
		if err != nil {
			return nil, err
		}
		scheduledDays := domain.DaysBetween(reviewedAt, nextReview, ploc)
		consecutive := domain.NextConsecutiveCorrect(0, rating, "none")
		mastery := domain.DeriveMastery(true, &sn, consecutive)
		stateAfter := domain.NextState("", rating)
		if err := s.Repo.UpsertFirstRecallWord(ctx, tx, userID, a.WordUID, p.BookUID, stateAfter, sn, dn, nextReview, reviewedAt, rating, consecutive, 0, mastery); err != nil {
			return nil, err
		}
		rid, err := s.Repo.InsertReviewReturningID(ctx, tx, repo.ReviewInsert{UserID: userID, WordUID: a.WordUID, Rating: rating, HintLevel: "none",
			StateAfter: stateAfter, StabilityAfter: &sn, DifficultyAfter: &dn, ScheduledDays: &scheduledDays, ModelKind: outcome.ModelKind, ReviewedAt: reviewedAt})
		if err != nil {
			return nil, err
		}
		if err := s.Repo.SetStudyAttemptReviewRecord(ctx, tx, a.ID, rid); err != nil {
			return nil, err
		}
	}
	return pending, nil
}

// settleDueStudyPlans is enter's synchronous fallback. It settles every due
// plan for this user; a dependency error aborts before a new plan is created.
func (s *Service) settleDueStudyPlans(ctx context.Context, userID int64, now time.Time) error {
	plans, err := s.Repo.ListDueStudyPlans(ctx, s.Repo.Pool, userID, now)
	if err != nil {
		return err
	}
	for _, p := range plans {
		if err := s.settleDueStudyPlan(ctx, p.ID); err != nil {
			return err
		}
	}
	return nil
}

// settleDueStudyPlan locks one due plan, rechecks pending under the lock and
// settles that plan in one batch. After success only the pending-associated
// showing_detail items become done; waiting_answer items are not fabricated.
func (s *Service) settleDueStudyPlan(ctx context.Context, planID int64) error {
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	p, ok, err := s.Repo.LockStudyPlanByID(ctx, tx, planID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	pending, err := s.Repo.ListPendingStudyAttempts(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	items, err := s.Repo.ListStudyItems(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	settled, err := s.settlePendingAttempts(ctx, tx, p.UserID, p)
	if err != nil {
		return err
	}
	settledWords := make(map[string]bool, len(settled))
	for _, a := range settled {
		settledWords[a.WordUID] = true
	}
	for i := range items {
		if items[i].State == domain.StateShowingDetail && settledWords[items[i].WordUID] {
			if err := s.Repo.UpdateStudyItem(ctx, tx, items[i].ID, domain.StateDone, items[i].QueueRank); err != nil {
				return err
			}
			items[i].State = domain.StateDone
		}
	}
	return tx.Commit(ctx)
}

// SweepDueStudy scans and settles all due users' plans. One plan's failure is
// logged and returned but does not prevent other due plans from being tried.
func (s *Service) SweepDueStudy(ctx context.Context, now time.Time) error {
	plans, err := s.Repo.ListDueStudyPlans(ctx, s.Repo.Pool, 0, now)
	if err != nil {
		return err
	}
	var firstErr error
	for _, p := range plans {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.settleDueStudyPlan(ctx, p.ID); err != nil {
			if s.Log != nil {
				s.Log.Error("study midnight settlement failed", "plan_uid", p.PlanUID, "err", err)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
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
