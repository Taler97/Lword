// Package service orchestrates the v2 study domain over the four SRS tables.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/config"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

type Service struct {
	Repo    *repo.Repo
	Clients *clients.Client
	Cfg     config.Config
	Log     *slog.Logger
	Now     func() time.Time
}

func New(r *repo.Repo, c *clients.Client, cfg config.Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{Repo: r, Clients: c, Cfg: cfg, Log: log, Now: time.Now}
}

func (s *Service) nowUTC() time.Time { return s.Now().UTC() }

type tzKey struct{}

func WithTimezone(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, tzKey{}, name)
}
func (s *Service) location(ctx context.Context) *time.Location {
	name, _ := ctx.Value(tzKey{}).(string)
	return domain.ResolveLocation(name, s.Cfg.DefaultTZ)
}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := iso(*t)
	return &v
}
func timePtrUTC(t time.Time) *time.Time { u := t.UTC(); return &u }
func cloneFloat(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

type settingsView struct {
	DailyRememberLimit int
	CurrentBookUID     string
	HintEnabled        bool
	FSRSModelKind      string
}

func (s *Service) settings(ctx context.Context, userID int64) (settingsView, error) {
	raw, err := s.Clients.Settings(ctx, userID)
	if err != nil {
		return settingsView{}, err
	}
	v := settingsView{DailyRememberLimit: s.Cfg.DefaultDailyRememberLimit, HintEnabled: s.Cfg.DefaultHintEnabled, FSRSModelKind: s.Cfg.DefaultModelKind}
	if v.FSRSModelKind != "personalized" {
		v.FSRSModelKind = "universal"
	}
	if raw.DailyRememberLimit != nil {
		v.DailyRememberLimit = *raw.DailyRememberLimit
	}
	if raw.HintEnabled != nil {
		v.HintEnabled = *raw.HintEnabled
	}
	if raw.CurrentBookUID != nil {
		v.CurrentBookUID = *raw.CurrentBookUID
	}
	if raw.FSRSModelKind != nil {
		if *raw.FSRSModelKind == "universal" || *raw.FSRSModelKind == "personalized" {
			v.FSRSModelKind = *raw.FSRSModelKind
		}
	}
	return v, nil
}

func (s *Service) defaultSettings() settingsView {
	k := s.Cfg.DefaultModelKind
	if k != "personalized" {
		k = "universal"
	}
	return settingsView{DailyRememberLimit: s.Cfg.DefaultDailyRememberLimit, HintEnabled: s.Cfg.DefaultHintEnabled, FSRSModelKind: k}
}

// ---------- books ----------

type BookResponse struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	TotalCount    int            `json:"total_count"`
	LearnedCount  int            `json:"learned_count"`
	Progress      int            `json:"progress"`
	Joined        bool           `json:"joined"`
	IsCurrent     bool           `json:"is_current"`
	Completed     bool           `json:"completed"`
	Category      string         `json:"category"`
	Difficulty    int            `json:"difficulty"`
	BandRemaining map[string]int `json:"band_remaining,omitempty"`
}

type JoinResponse struct {
	BookID       string `json:"book_id"`
	IsCurrent    bool   `json:"is_current"`
	Progress     int    `json:"progress"`
	TotalCount   int    `json:"total_count"`
	LearnedCount int    `json:"learned_count"`
	Completed    bool   `json:"completed"`
}

func percentage(learned, total int) int {
	if total <= 0 {
		return 0
	}
	v := int(math.RoundToEven(float64(learned) * 100 / float64(total)))
	if v > 100 {
		v = 100
	}
	if v < 0 {
		v = 0
	}
	return v
}

func presentBook(b repo.Book, currentUID string) BookResponse {
	p := percentage(b.LearnedCount, b.TotalCount)
	isCurrent := currentUID != "" && currentUID == b.BookUID
	return BookResponse{ID: b.BookUID, Name: b.Name, Description: "", TotalCount: b.TotalCount, LearnedCount: b.LearnedCount,
		Progress: p, Joined: isCurrent, IsCurrent: isCurrent, Completed: p >= 98, Category: b.Category, Difficulty: b.Difficulty}
}

func (s *Service) ListBooks(ctx context.Context, userID int64, category string) ([]BookResponse, error) {
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return nil, err
	}
	books, err := s.Repo.ListBooks(ctx, userID, category)
	if err != nil {
		return nil, err
	}
	out := make([]BookResponse, 0, len(books))
	for _, b := range books {
		out = append(out, presentBook(b, settings.CurrentBookUID))
	}
	return out, nil
}

func unsupportedBook(b repo.Book) bool { return b.Kind != "" && b.Kind != "static" }

func (s *Service) BookDetail(ctx context.Context, userID int64, bookUID string) (BookResponse, error) {
	if !domain.ValidBookUID(bookUID) {
		return BookResponse{}, errs.Paramf("book_id 非法：%s", bookUID)
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return BookResponse{}, err
	}
	b, ok, err := s.Repo.GetBook(ctx, userID, bookUID)
	if err != nil {
		return BookResponse{}, err
	}
	if !ok {
		return BookResponse{}, errs.BookNotFoundf("词书不存在：%s", bookUID)
	}
	if unsupportedBook(b) {
		return BookResponse{}, errs.Paramf("动态词书暂不支持：%s", bookUID)
	}
	out := presentBook(b, settings.CurrentBookUID)
	existing, err := s.Repo.ExistingWordUIDs(ctx, s.Repo.Pool, userID, b.WordUIDs)
	if err != nil {
		return BookResponse{}, err
	}
	remaining := make([]string, 0, len(b.WordUIDs))
	for _, id := range b.WordUIDs {
		if !existing[id] {
			remaining = append(remaining, id)
		}
	}
	bands, err := s.bandsFor(ctx, remaining)
	if err != nil {
		return BookResponse{}, err
	}
	counts := map[string]int{"1": 0, "2": 0, "3": 0}
	for _, id := range remaining {
		counts[strconv.Itoa(bands[id])]++
	}
	out.BandRemaining = counts
	return out, nil
}

func (s *Service) JoinBook(ctx context.Context, userID int64, bookUID, userToken string) (JoinResponse, error) {
	if !domain.ValidBookUID(bookUID) {
		return JoinResponse{}, errs.Paramf("book_id 非法：%s", bookUID)
	}
	if userToken == "" {
		return JoinResponse{}, errs.Unauthorizedf(errs.Unauthorized, "缺少用户 access token")
	}
	b, err := s.availableBook(ctx, userID, bookUID)
	if err != nil {
		return JoinResponse{}, err
	}
	if err := s.setCurrentBookChecked(ctx, userID, bookUID, userToken); err != nil {
		return JoinResponse{}, err
	}
	return joinResponseFor(b, bookUID), nil
}

// availableBook applies the join/switch book validation without changing any
// state. Dynamic books remain unsupported for these entry points.
func (s *Service) availableBook(ctx context.Context, userID int64, bookUID string) (repo.Book, error) {
	b, ok, err := s.Repo.GetBook(ctx, userID, bookUID)
	if err != nil {
		return repo.Book{}, err
	}
	if !ok {
		return repo.Book{}, errs.BookNotFoundf("词书不存在：%s", bookUID)
	}
	if unsupportedBook(b) {
		return repo.Book{}, errs.Paramf("动态词书暂不支持：%s", bookUID)
	}
	return b, nil
}

// setCurrentBookChecked writes the preference through user-service with the
// caller's token, then confirms the read-back. A false 200 must not report
// success or proceed to temporary study-plan changes.
func (s *Service) setCurrentBookChecked(ctx context.Context, userID int64, bookUID, userToken string) error {
	if err := s.Clients.SetCurrentBook(ctx, userToken, bookUID); err != nil {
		return err
	}
	// A v1 user-service may answer 200 while ignoring current_book_uid. Do not
	// report a false success: read it back before answering.
	readBack, err := s.Clients.Settings(ctx, userID)
	if err != nil {
		return err
	}
	if readBack.CurrentBookUID == nil || *readBack.CurrentBookUID != bookUID {
		return &clients.DependencyError{Service: "user-service", Message: "current_book_uid 未生效"}
	}
	return nil
}

func joinResponseFor(b repo.Book, bookUID string) JoinResponse {
	p := percentage(b.LearnedCount, b.TotalCount)
	return JoinResponse{BookID: bookUID, IsCurrent: true, Progress: p, TotalCount: b.TotalCount, LearnedCount: b.LearnedCount, Completed: p >= 98}
}

func (s *Service) resolveBook(ctx context.Context, userID int64, explicit string, settings settingsView) (repo.Book, error) {
	bookUID := explicit
	if bookUID == "" {
		bookUID = settings.CurrentBookUID
	}
	if bookUID == "" {
		return repo.Book{}, errs.Paramf("尚未选择词书：先 POST /srs/books/{book_id}/join")
	}
	if !domain.ValidBookUID(bookUID) {
		return repo.Book{}, errs.Paramf("book_id 非法：%s", bookUID)
	}
	b, ok, err := s.Repo.GetBook(ctx, userID, bookUID)
	if err != nil {
		return repo.Book{}, err
	}
	if !ok {
		return repo.Book{}, errs.BookNotFoundf("词书不存在：%s", bookUID)
	}
	if unsupportedBook(b) {
		return repo.Book{}, errs.Paramf("动态词书暂不支持：%s", bookUID)
	}
	return b, nil
}

// ---------- draw ----------

type DrawWord struct {
	WordID   string `json:"word_id"`
	FreqBand int    `json:"freq_band"`
}

type DrawResponse struct {
	DrawDate          string         `json:"draw_date"`
	BookID            string         `json:"book_id"`
	Words             []DrawWord     `json:"words"`
	PerBand           map[string]int `json:"per_band"`
	Backlog           int            `json:"backlog"`
	NewWordsEffective int            `json:"new_words_effective"`
	Shortage          int            `json:"shortage"`
	Reused            bool           `json:"reused"`
	Cursor            int            `json:"cursor"`
	Total             int            `json:"total"`
	Done              bool           `json:"done"`
}

func (s *Service) bandsFor(ctx context.Context, ids []string) (map[string]int, error) {
	out := make(map[string]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	bands, err := s.Clients.BatchWordBands(ctx, ids)
	if err != nil {
		return nil, err
	}
	missing := 0
	for _, id := range ids {
		band := 2
		if fb, ok := bands[id]; ok && fb != nil {
			band = domain.PickBand(*fb)
		} else {
			missing++
		}
		out[id] = band
	}
	if missing > 0 {
		s.Log.Warn("word frequency band unavailable; falling back to band 2", "missing", missing)
	}
	return out, nil
}

func drawWords(ids []string, bands map[string]int) []DrawWord {
	out := make([]DrawWord, 0, len(ids))
	for _, id := range ids {
		out = append(out, DrawWord{WordID: id, FreqBand: bands[id]})
	}
	return out
}

func perBandCount(words []DrawWord) map[string]int {
	out := map[string]int{"1": 0, "2": 0, "3": 0}
	for _, w := range words {
		out[strconv.Itoa(domain.PickBand(w.FreqBand))]++
	}
	return out
}

func (s *Service) existingDrawResponse(ctx context.Context, d repo.Draw, n, backlog int) (DrawResponse, error) {
	bands, err := s.bandsFor(ctx, d.WordUIDs)
	if err != nil {
		return DrawResponse{}, err
	}
	words := drawWords(d.WordUIDs, bands)
	return DrawResponse{DrawDate: d.DrawDate.UTC().Format("2006-01-02"), BookID: d.BookUID, Words: words, PerBand: perBandCount(words), Backlog: backlog,
		NewWordsEffective: n, Shortage: 0, Reused: true, Cursor: d.Cursor, Total: len(words), Done: d.Cursor >= len(words)}, nil
}

func (s *Service) ensureDraw(ctx context.Context, userID int64, b repo.Book, date string, n, backlog int) (DrawResponse, error) {
	d, ok, err := s.Repo.GetDraw(ctx, s.Repo.Pool, userID, date, b.BookUID)
	if err != nil {
		return DrawResponse{}, err
	}
	if ok {
		return s.existingDrawResponse(ctx, d, n, backlog)
	}

	existing, err := s.Repo.ExistingWordUIDs(ctx, s.Repo.Pool, userID, b.WordUIDs)
	if err != nil {
		return DrawResponse{}, err
	}
	candidates := make([]string, 0, len(b.WordUIDs))
	for _, id := range b.WordUIDs {
		if !existing[id] {
			candidates = append(candidates, id)
		}
	}
	bands, err := s.bandsFor(ctx, candidates)
	if err != nil {
		return DrawResponse{}, err
	}
	pools := map[int][]string{1: {}, 2: {}, 3: {}}
	for _, id := range candidates {
		band := domain.PickBand(bands[id])
		pools[band] = append(pools[band], id)
	}
	seed := fmt.Sprintf("%d|%s|%s", userID, date, b.BookUID)
	result := domain.Draw(pools, n, seed)
	inserted, err := s.Repo.InsertDrawIfAbsent(ctx, s.Repo.Pool, userID, date, b.BookUID, result.WordIDs)
	if err != nil {
		return DrawResponse{}, err
	}
	if !inserted {
		d, ok, err = s.Repo.GetDraw(ctx, s.Repo.Pool, userID, date, b.BookUID)
		if err != nil {
			return DrawResponse{}, err
		}
		if !ok {
			return DrawResponse{}, errs.InternalErr("抽词写入冲突，请重试")
		}
		return s.existingDrawResponse(ctx, d, n, backlog)
	}
	words := make([]DrawWord, 0, len(result.WordIDs))
	for _, id := range result.WordIDs {
		words = append(words, DrawWord{WordID: id, FreqBand: domain.PickBand(bands[id])})
	}
	per := map[string]int{"1": 0, "2": 0, "3": 0}
	for _, band := range domain.Bands {
		per[strconv.Itoa(band)] = result.PerBand[band]
	}
	return DrawResponse{DrawDate: date, BookID: b.BookUID, Words: words, PerBand: per, Backlog: backlog, NewWordsEffective: n, Shortage: result.Shortage,
		Reused: false, Cursor: 0, Total: len(words), Done: len(words) == 0}, nil
}

func (s *Service) legacyDraw(ctx context.Context, userID int64, explicitBook string) (DrawResponse, error) {
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return DrawResponse{}, err
	}
	if explicitBook != "" && !domain.ValidBookUID(explicitBook) {
		return DrawResponse{}, errs.Paramf("book_id 非法：%s", explicitBook)
	}
	b, err := s.resolveBook(ctx, userID, explicitBook, settings)
	if err != nil {
		return DrawResponse{}, err
	}
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	backlog, err := s.Repo.CountDue(ctx, s.Repo.Pool, userID, now)
	if err != nil {
		return DrawResponse{}, err
	}
	n := domain.EffectiveNewWordCount(settings.DailyRememberLimit, backlog)
	return s.ensureDraw(ctx, userID, b, date, n, backlog)
}

// ---------- today / sessions ----------

type TodayItem struct {
	WordID       string  `json:"word_id"`
	Kind         string  `json:"kind"`
	NextReviewAt *string `json:"next_review_at"`
	OverdueDays  int     `json:"overdue_days"`
	Band         *int    `json:"band"`
	LastResult   *string `json:"last_result"`
}
type TodaySections struct {
	Again []TodayItem `json:"again"`
	Due   []TodayItem `json:"due"`
	New   []TodayItem `json:"new"`
}
type TodayResponse struct {
	Date              string        `json:"date"`
	Total             int           `json:"total"`
	Backlog           int           `json:"backlog"`
	DeferredDue       int           `json:"deferred_due"`
	NewWordsEffective int           `json:"new_words_effective"`
	Sections          TodaySections `json:"sections"`
}

func presentToday(items []domain.TodayItem) []TodayItem {
	out := make([]TodayItem, 0, len(items))
	for _, it := range items {
		out = append(out, TodayItem{WordID: it.WordID, Kind: it.Kind, NextReviewAt: isoPtr(it.NextReviewAt), OverdueDays: it.OverdueDays, Band: it.Band, LastResult: it.LastResult})
	}
	return out
}

func (s *Service) legacyToday(ctx context.Context, userID int64) (TodayResponse, error) {
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return TodayResponse{}, err
	}
	b, err := s.resolveBook(ctx, userID, "", settings)
	if err != nil {
		return TodayResponse{}, err
	}
	now, loc := s.nowUTC(), s.location(ctx)
	backlog, err := s.Repo.CountDue(ctx, s.Repo.Pool, userID, now)
	if err != nil {
		return TodayResponse{}, err
	}
	date := domain.LocalDate(now, loc)
	n := domain.EffectiveNewWordCount(settings.DailyRememberLimit, backlog)
	draw, err := s.ensureDraw(ctx, userID, b, date, n, backlog)
	if err != nil {
		return TodayResponse{}, err
	}
	states, err := s.Repo.DueStates(ctx, s.Repo.Pool, userID, now)
	if err != nil {
		return TodayResponse{}, err
	}
	todayStart := domain.TodayStartUTC(now, loc)
	var again, due []domain.TodayItem
	for _, w := range states {
		kind := domain.Classify(w.NextReviewAt, w.LastRating, now, todayStart)
		if kind == "" {
			continue
		}
		item := domain.TodayItem{WordID: w.WordUID, Kind: kind, NextReviewAt: w.NextReviewAt, LastResult: w.LastRating}
		if kind == "again" {
			again = append(again, item)
		} else {
			due = append(due, item)
		}
	}
	var news []domain.TodayItem
	if draw.Cursor < len(draw.Words) {
		for _, w := range draw.Words[draw.Cursor:] {
			band := w.FreqBand
			news = append(news, domain.TodayItem{WordID: w.WordID, Kind: "new", Band: &band})
		}
	}
	plan := domain.BuildToday(again, due, news, settings.DailyRememberLimit, domain.BacklogBatch)
	return TodayResponse{Date: date, Total: len(plan.Items), Backlog: plan.Backlog, DeferredDue: plan.DeferredDue, NewWordsEffective: plan.NewWordsEffective,
		Sections: TodaySections{Again: presentToday(plan.Again), Due: presentToday(plan.Due), New: presentToday(plan.New)}}, nil
}

type SessionWord struct {
	WordID   string `json:"word_id"`
	Index    int    `json:"index"`
	FreqBand *int   `json:"freq_band,omitempty"`
}
type NewSessionResponse struct {
	Kind   string        `json:"kind"`
	Total  int           `json:"total"`
	Cursor int           `json:"cursor"`
	Done   bool          `json:"done"`
	Words  []SessionWord `json:"words"`
}
type ReviewSessionResponse struct {
	Kind     string        `json:"kind"`
	Total    int           `json:"total"`
	Returned int           `json:"returned"`
	Limit    int           `json:"limit"`
	Words    []SessionWord `json:"words"`
}

func (s *Service) legacySessionNew(ctx context.Context, userID int64, cursorParam *int) (NewSessionResponse, error) {
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return NewSessionResponse{}, err
	}
	b, err := s.resolveBook(ctx, userID, "", settings)
	if err != nil {
		return NewSessionResponse{}, err
	}
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	backlog, err := s.Repo.CountDue(ctx, s.Repo.Pool, userID, now)
	if err != nil {
		return NewSessionResponse{}, err
	}
	n := domain.EffectiveNewWordCount(settings.DailyRememberLimit, backlog)
	draw, err := s.ensureDraw(ctx, userID, b, date, n, backlog)
	if err != nil {
		return NewSessionResponse{}, err
	}
	if cursorParam != nil {
		if *cursorParam < 0 {
			return NewSessionResponse{}, errs.Paramf("cursor 不能为负数")
		}
		if *cursorParam != draw.Cursor {
			return NewSessionResponse{}, errs.Conflictf("cursor 不匹配：当前游标为 %d", draw.Cursor)
		}
	}
	start := draw.Cursor
	if start > len(draw.Words) {
		start = len(draw.Words)
	}
	words := make([]SessionWord, 0, len(draw.Words)-start)
	for i := start; i < len(draw.Words); i++ {
		w := draw.Words[i]
		band := w.FreqBand
		words = append(words, SessionWord{WordID: w.WordID, Index: i, FreqBand: &band})
	}
	return NewSessionResponse{Kind: "new", Total: len(draw.Words), Cursor: draw.Cursor, Done: draw.Cursor >= len(draw.Words), Words: words}, nil
}

func (s *Service) legacySessionReview(ctx context.Context, userID int64) (ReviewSessionResponse, error) {
	now := s.nowUTC()
	rows, err := s.Repo.DueStates(ctx, s.Repo.Pool, userID, now)
	if err != nil {
		return ReviewSessionResponse{}, err
	}
	total := len(rows)
	limit := s.Cfg.SessionReviewLimit
	if limit <= 0 {
		limit = 500
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	words := make([]SessionWord, 0, len(rows))
	for i, w := range rows {
		words = append(words, SessionWord{WordID: w.WordUID, Index: i})
	}
	return ReviewSessionResponse{Kind: "review", Total: total, Returned: len(words), Limit: limit, Words: words}, nil
}

// ---------- submit new ----------

type SubmitNewResponse struct {
	WordID       string `json:"word_id"`
	Rating       string `json:"rating"`
	NextReviewAt string `json:"next_review_at"`
	NextIndex    int    `json:"next_index"`
	Cursor       int    `json:"cursor"`
	Total        int    `json:"total"`
	Done         bool   `json:"done"`
	ModelKind    string `json:"model_kind"`
	Degraded     bool   `json:"degraded"`
	HintEnabled  bool   `json:"hint_enabled"`
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Service) legacySubmitNew(ctx context.Context, userID int64, wordUID, selfEval string) (SubmitNewResponse, error) {
	if !domain.ValidWordUID(wordUID) {
		return SubmitNewResponse{}, errs.Paramf("word_id 非法：%s", wordUID)
	}
	rating, ok := domain.SelfEvalToRating(selfEval)
	if !ok {
		return SubmitNewResponse{}, errs.Paramf("self_eval 非法：%s", selfEval)
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return SubmitNewResponse{}, err
	}
	b, err := s.resolveBook(ctx, userID, "", settings)
	if err != nil {
		return SubmitNewResponse{}, err
	}
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	draw, exists, err := s.Repo.GetDraw(ctx, s.Repo.Pool, userID, date, b.BookUID)
	if err != nil {
		return SubmitNewResponse{}, err
	}
	if !exists {
		return SubmitNewResponse{}, errs.BadStatef("今天还没有抽词")
	}
	if draw.Cursor >= len(draw.WordUIDs) {
		return SubmitNewResponse{}, errs.Conflictf("今天的新词已经全部处理")
	}
	if draw.WordUIDs[draw.Cursor] != wordUID {
		return SubmitNewResponse{}, errs.Conflictf("只能提交当前游标指向的新词")
	}
	if _, exists, err := s.Repo.GetUserWord(ctx, s.Repo.Pool, userID, wordUID); err != nil {
		return SubmitNewResponse{}, err
	} else if exists {
		return SubmitNewResponse{}, errs.Conflictf("该词已有学习记录，不能重复提交")
	}
	outcome, degraded := s.Clients.Compute(ctx, clients.ComputeRequest{UserID: userID, WordID: wordUID, Rating: rating, HintLevel: "none", ReviewedAt: now.UTC().Format(time.RFC3339Nano)})
	var stability, difficulty *float64
	modelKind := settings.FSRSModelKind
	if !degraded && outcome != nil {
		sn, dn := outcome.NewStability, outcome.NewDifficulty
		stability, difficulty = &sn, &dn
		modelKind = outcome.ModelKind
	}
	nextReview := domain.TomorrowStartUTC(now, loc)
	consecutive := domain.NextConsecutiveCorrect(0, rating, "none")
	mastery := "learning"
	scheduledDays := 0

	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return SubmitNewResponse{}, err
	}
	defer tx.Rollback(ctx)
	locked, ok, err := s.Repo.LockDraw(ctx, tx, userID, date, b.BookUID)
	if err != nil {
		return SubmitNewResponse{}, err
	}
	if !ok {
		return SubmitNewResponse{}, errs.Conflictf("今日抽词状态已变化，请刷新")
	}
	if locked.Cursor >= len(locked.WordUIDs) || locked.WordUIDs[locked.Cursor] != wordUID {
		return SubmitNewResponse{}, errs.Conflictf("新词游标已变化，请刷新后重试")
	}
	if _, exists, err := s.Repo.LockUserWord(ctx, tx, userID, wordUID); err != nil {
		return SubmitNewResponse{}, err
	} else if exists {
		return SubmitNewResponse{}, errs.Conflictf("该词已有学习记录，不能重复提交")
	}
	if err := s.Repo.InsertLearnedWord(ctx, tx, userID, wordUID, "learning", stability, difficulty, nextReview, now, rating, consecutive, mastery, selfEval, b.BookUID); err != nil {
		if isUniqueViolation(err) {
			return SubmitNewResponse{}, errs.Conflictf("该词已有学习记录，不能重复提交")
		}
		return SubmitNewResponse{}, err
	}
	ri := repo.ReviewInsert{UserID: userID, WordUID: wordUID, Rating: rating, HintLevel: "none", StateAfter: "learning",
		StabilityAfter: stability, DifficultyAfter: difficulty, ScheduledDays: &scheduledDays, ModelKind: modelKind, ReviewedAt: now}
	if err := s.Repo.InsertReview(ctx, tx, ri); err != nil {
		return SubmitNewResponse{}, err
	}
	advanced, err := s.Repo.AdvanceCursor(ctx, tx, locked.ID, locked.Cursor)
	if err != nil {
		return SubmitNewResponse{}, err
	}
	if !advanced {
		return SubmitNewResponse{}, errs.Conflictf("新词游标已变化，请刷新后重试")
	}
	if err := tx.Commit(ctx); err != nil {
		return SubmitNewResponse{}, err
	}
	cursor := locked.Cursor + 1
	return SubmitNewResponse{WordID: wordUID, Rating: rating, NextReviewAt: iso(nextReview), NextIndex: cursor, Cursor: cursor, Total: len(locked.WordUIDs),
		Done: cursor >= len(locked.WordUIDs), ModelKind: modelKind, Degraded: degraded, HintEnabled: settings.HintEnabled}, nil
}

// ---------- submit review ----------

type SubmitReviewResponse struct {
	WordID         string   `json:"word_id"`
	Rating         string   `json:"rating"`
	RatingInput    string   `json:"rating_input"`
	HintLevel      string   `json:"hint_level"`
	IntervalBefore int      `json:"interval_before"`
	IntervalAfter  int      `json:"interval_after"`
	NextReviewAt   string   `json:"next_review_at"`
	Stability      *float64 `json:"stability"`
	Difficulty     *float64 `json:"difficulty"`
	Mastery        string   `json:"mastery"`
	Lapses         int      `json:"lapses"`
	LapseCount     int      `json:"lapse_count"`
	ModelKind      string   `json:"model_kind"`
	Degraded       bool     `json:"degraded"`
	RemainingDue   int      `json:"remaining_due"`
	Done           bool     `json:"done"`
	FSRSState      string   `json:"fsrs_state"`
	ReviewCount    int      `json:"review_count"`
}

func (s *Service) legacySubmitReview(ctx context.Context, userID int64, wordUID, rating, hintLevel string) (SubmitReviewResponse, error) {
	if !domain.ValidWordUID(wordUID) {
		return SubmitReviewResponse{}, errs.Paramf("word_id 非法：%s", wordUID)
	}
	if !domain.ValidRating(rating) {
		return SubmitReviewResponse{}, errs.Paramf("rating 非法：%s", rating)
	}
	if hintLevel == "" {
		hintLevel = "none"
	}
	if !domain.ValidHint(hintLevel) {
		return SubmitReviewResponse{}, errs.Paramf("hint_level 非法：%s", hintLevel)
	}
	if _, ok := domain.EffectiveRating(rating, hintLevel); !ok {
		return SubmitReviewResponse{}, errs.Paramf("评分参数非法")
	}
	now, loc := s.nowUTC(), s.location(ctx)
	pre, exists, err := s.Repo.GetUserWord(ctx, s.Repo.Pool, userID, wordUID)
	if err != nil {
		return SubmitReviewResponse{}, err
	}
	if !exists || pre.FSRSState == nil || pre.SkippedAt != nil {
		return SubmitReviewResponse{}, errs.Conflictf("该词尚未学习或已跳过")
	}
	if pre.NextReviewAt == nil || pre.NextReviewAt.After(now) {
		return SubmitReviewResponse{}, errs.Conflictf("该词尚未到期，不能提交复习")
	}
	if pre.LastReviewAt == nil {
		return SubmitReviewResponse{}, errs.Conflictf("该词学习状态不完整，不能提交复习")
	}

	effective, _ := domain.EffectiveRating(rating, hintLevel)
	intervalBefore := domain.DaysBetween(*pre.LastReviewAt, *pre.NextReviewAt, loc)
	elapsed := domain.ElapsedDays(*pre.LastReviewAt, now, loc)
	outcome, degraded := s.Clients.Compute(ctx, clients.ComputeRequest{UserID: userID, WordID: wordUID, Rating: effective,
		HintLevel: hintLevel, ReviewedAt: now.UTC().Format(time.RFC3339Nano),
		ElapsedDays: &elapsed, Stability: cloneFloat(pre.Stability), Difficulty: cloneFloat(pre.Difficulty)})
	var intervalAfter int
	var nextReview time.Time
	stabilityAfter, difficultyAfter := cloneFloat(pre.Stability), cloneFloat(pre.Difficulty)
	var modelKind string
	if degraded || outcome == nil {
		intervalAfter = intervalBefore
		nextReview = domain.DegradedNextReview(now)
		if settings, serr := s.settings(ctx, userID); serr == nil {
			modelKind = settings.FSRSModelKind
		} else {
			modelKind = s.defaultSettings().FSRSModelKind
			s.Log.Warn("review degraded and user settings unavailable; using default model kind", "err", serr)
		}
		degraded = true
	} else {
		intervalAfter = outcome.NextIntervalDays
		nextReview = domain.ApplyInterval(now, intervalAfter, loc)
		sn, dn := outcome.NewStability, outcome.NewDifficulty
		stabilityAfter, difficultyAfter = &sn, &dn
		modelKind = outcome.ModelKind
	}
	if modelKind != "universal" && modelKind != "personalized" {
		modelKind = "universal"
	}
	consecutive := domain.NextConsecutiveCorrect(pre.ConsecutiveCorrectNoHint, effective, hintLevel)
	lapses := pre.LapseCount
	if effective == "again" {
		lapses++
	}
	totalHints := pre.TotalHints
	if hintLevel != "none" {
		totalHints++
	}
	mastery := domain.DeriveMastery(true, stabilityAfter, consecutive)
	stateAfter := domain.NextState(*pre.FSRSState, effective)

	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return SubmitReviewResponse{}, err
	}
	defer tx.Rollback(ctx)
	cur, ok, err := s.Repo.LockUserWord(ctx, tx, userID, wordUID)
	if err != nil {
		return SubmitReviewResponse{}, err
	}
	if !ok || cur.FSRSState == nil || cur.SkippedAt != nil {
		return SubmitReviewResponse{}, errs.Conflictf("该词学习状态已变化，请重试")
	}
	if cur.ReviewCount != pre.ReviewCount || cur.NextReviewAt == nil || cur.NextReviewAt.After(now) {
		return SubmitReviewResponse{}, errs.Conflictf("该词学习状态已变化或已不在到期队列，请刷新后重试")
	}
	upd := repo.WordUpdate{FSRSState: stateAfter, Stability: stabilityAfter, Difficulty: difficultyAfter, NextReviewAt: nextReview, LastReviewAt: now,
		ReviewCount: cur.ReviewCount + 1, LapseCount: lapses, LastRating: effective, ConsecutiveCorrectNoHint: consecutive, TotalHints: totalHints, Mastery: mastery}
	if err := s.Repo.UpdateWord(ctx, tx, userID, wordUID, upd); err != nil {
		return SubmitReviewResponse{}, err
	}
	ri := repo.ReviewInsert{UserID: userID, WordUID: wordUID, Rating: effective, HintLevel: hintLevel, StateBefore: cloneString(cur.FSRSState),
		StabilityBefore: cloneFloat(cur.Stability), DifficultyBefore: cloneFloat(cur.Difficulty), IntervalBefore: &intervalBefore, ElapsedDays: &elapsed,
		StateAfter: stateAfter, StabilityAfter: stabilityAfter, DifficultyAfter: difficultyAfter, ScheduledDays: &intervalAfter, ModelKind: modelKind, ReviewedAt: now}
	if err := s.Repo.InsertReview(ctx, tx, ri); err != nil {
		return SubmitReviewResponse{}, err
	}
	remaining := 0
	if n, cerr := s.Repo.CountDue(ctx, tx, userID, now); cerr == nil {
		remaining = n
	} else {
		s.Log.Warn("count remaining due after review failed", "err", cerr)
	}
	if err := tx.Commit(ctx); err != nil {
		return SubmitReviewResponse{}, err
	}
	return SubmitReviewResponse{WordID: wordUID, Rating: effective, RatingInput: rating, HintLevel: hintLevel, IntervalBefore: intervalBefore, IntervalAfter: intervalAfter,
		NextReviewAt: iso(nextReview), Stability: stabilityAfter, Difficulty: difficultyAfter, Mastery: mastery, Lapses: lapses, LapseCount: lapses,
		ModelKind: modelKind, Degraded: degraded, RemainingDue: remaining, Done: remaining == 0, FSRSState: stateAfter, ReviewCount: cur.ReviewCount + 1}, nil
}

func cloneString(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// ---------- skip / state / streak ----------

type SkipResponse struct {
	WordID string `json:"word_id"`
	Status string `json:"status"`
	Cursor int    `json:"cursor"`
	Done   bool   `json:"done"`
}

func (s *Service) legacySkip(ctx context.Context, userID int64, wordUID string) (SkipResponse, error) {
	if !domain.ValidWordUID(wordUID) {
		return SkipResponse{}, errs.Paramf("word_id 非法：%s", wordUID)
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return SkipResponse{}, err
	}
	b, err := s.resolveBook(ctx, userID, "", settings)
	if err != nil {
		return SkipResponse{}, err
	}
	now, loc := s.nowUTC(), s.location(ctx)
	date := domain.LocalDate(now, loc)
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return SkipResponse{}, err
	}
	defer tx.Rollback(ctx)
	draw, ok, err := s.Repo.LockDraw(ctx, tx, userID, date, b.BookUID)
	if err != nil {
		return SkipResponse{}, err
	}
	if !ok {
		return SkipResponse{}, errs.BadStatef("今天还没有抽词")
	}
	if draw.Cursor >= len(draw.WordUIDs) {
		return SkipResponse{}, errs.Conflictf("今天的新词已经全部处理")
	}
	if draw.WordUIDs[draw.Cursor] != wordUID {
		return SkipResponse{}, errs.Conflictf("只能跳过当前游标指向的新词")
	}
	if _, exists, err := s.Repo.LockUserWord(ctx, tx, userID, wordUID); err != nil {
		return SkipResponse{}, err
	} else if exists {
		return SkipResponse{}, errs.Conflictf("该词已有学习记录，不能跳过")
	}
	if err := s.Repo.InsertSkippedWord(ctx, tx, userID, wordUID, b.BookUID, now); err != nil {
		if isUniqueViolation(err) {
			return SkipResponse{}, errs.Conflictf("该词已有学习记录，不能跳过")
		}
		return SkipResponse{}, err
	}
	advanced, err := s.Repo.AdvanceCursor(ctx, tx, draw.ID, draw.Cursor)
	if err != nil {
		return SkipResponse{}, err
	}
	if !advanced {
		return SkipResponse{}, errs.Conflictf("新词游标已变化，请刷新后重试")
	}
	if err := tx.Commit(ctx); err != nil {
		return SkipResponse{}, err
	}
	cursor := draw.Cursor + 1
	return SkipResponse{WordID: wordUID, Status: "skipped", Cursor: cursor, Done: cursor >= len(draw.WordUIDs)}, nil
}

type StateResponse struct {
	WordID                   string   `json:"word_id"`
	FSRSState                *string  `json:"fsrs_state"`
	Mastery                  string   `json:"mastery"`
	Stability                *float64 `json:"stability"`
	Difficulty               *float64 `json:"difficulty"`
	NextReviewAt             *string  `json:"next_review_at"`
	LastReviewedAt           *string  `json:"last_reviewed_at"`
	LastResult               *string  `json:"last_result"`
	Lapses                   int      `json:"lapses"`
	LapseCount               int      `json:"lapse_count"`
	ReviewCount              int      `json:"review_count"`
	ConsecutiveCorrectNoHint int      `json:"consecutive_correct_no_hint"`
	TotalHints               int      `json:"total_hints"`
	SkippedAt                *string  `json:"skipped_at"`
	InitialSelfEval          *string  `json:"initial_self_eval"`
	BookUID                  *string  `json:"book_uid"`
}

func (s *Service) State(ctx context.Context, userID int64, wordUID string) (StateResponse, error) {
	if !domain.ValidWordUID(wordUID) {
		return StateResponse{}, errs.Paramf("word_id 非法：%s", wordUID)
	}
	w, exists, err := s.Repo.GetUserWord(ctx, s.Repo.Pool, userID, wordUID)
	if err != nil {
		return StateResponse{}, err
	}
	if !exists || w.FSRSState == nil {
		out := StateResponse{WordID: wordUID, Mastery: "new"}
		if exists {
			out.SkippedAt = isoPtr(w.SkippedAt)
			out.BookUID = w.BookUID
		}
		return out, nil
	}
	mastery := "new"
	if w.Mastery != nil {
		mastery = *w.Mastery
	}
	return StateResponse{WordID: wordUID, FSRSState: w.FSRSState, Mastery: mastery, Stability: w.Stability, Difficulty: w.Difficulty,
		NextReviewAt: isoPtr(w.NextReviewAt), LastReviewedAt: isoPtr(w.LastReviewAt), LastResult: w.LastRating,
		Lapses: w.LapseCount, LapseCount: w.LapseCount, ReviewCount: w.ReviewCount, ConsecutiveCorrectNoHint: w.ConsecutiveCorrectNoHint,
		TotalHints: w.TotalHints, SkippedAt: isoPtr(w.SkippedAt), InitialSelfEval: w.InitialSelfEval, BookUID: w.BookUID}, nil
}

type StreakResponse struct {
	Current     int  `json:"current"`
	Longest     int  `json:"longest"`
	ActiveToday bool `json:"active_today"`
}

func localDayAsUTC(t time.Time, loc *time.Location) time.Time {
	lt := t.UTC().In(loc)
	y, m, d := lt.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (s *Service) Streak(ctx context.Context, userID int64) (StreakResponse, error) {
	loc, now := s.location(ctx), s.nowUTC()
	stamps, err := s.Repo.StudyAttemptDates(ctx, userID)
	if err != nil {
		return StreakResponse{}, err
	}
	days := make([]time.Time, 0, len(stamps))
	for _, ts := range stamps {
		days = append(days, localDayAsUTC(ts, loc))
	}
	today := localDayAsUTC(now, loc)
	current, longest := domain.ComputeStreak(days, today)
	return StreakResponse{Current: current, Longest: longest, ActiveToday: domain.IsActiveToday(days, today)}, nil
}

// ---------- internal reads ----------

type StateItem struct {
	WordID       string   `json:"word_id"`
	Mastery      *string  `json:"mastery"`
	Stability    *float64 `json:"stability"`
	Difficulty   *float64 `json:"difficulty"`
	NextReviewAt *string  `json:"next_review_at"`
	LastResult   *string  `json:"last_result"`
	Lapses       int      `json:"lapses"`
	FSRSState    *string  `json:"fsrs_state"`
	ReviewCount  int      `json:"review_count"`
}

func stateItem(w repo.UserWord) StateItem {
	return StateItem{WordID: w.WordUID, Mastery: w.Mastery, Stability: w.Stability, Difficulty: w.Difficulty, NextReviewAt: isoPtr(w.NextReviewAt),
		LastResult: w.LastRating, Lapses: w.LapseCount, FSRSState: w.FSRSState, ReviewCount: w.ReviewCount}
}

type StatesBatchResponse struct {
	States []StateItem `json:"states"`
}

func (s *Service) InternalStatesBatch(ctx context.Context, userID int64, wordIDs []string) (StatesBatchResponse, error) {
	if userID <= 0 {
		return StatesBatchResponse{}, errs.Paramf("user_id 非法")
	}
	unique := make([]string, 0, len(wordIDs))
	seen := map[string]bool{}
	for _, id := range wordIDs {
		if !domain.ValidWordUID(id) {
			return StatesBatchResponse{}, errs.Paramf("word_id 非法：%s", id)
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return StatesBatchResponse{}, errs.Paramf("word_ids 不能为空")
	}
	limit := s.Cfg.InternalBatchLimit
	if limit <= 0 {
		limit = 2000
	}
	if len(unique) > limit {
		return StatesBatchResponse{}, errs.New(errs.Quota, 400, fmt.Sprintf("word_ids 超过上限 %d，实际 %d", limit, len(unique)))
	}
	rows, err := s.Repo.StatesByUIDs(ctx, s.Repo.Pool, userID, unique)
	if err != nil {
		return StatesBatchResponse{}, err
	}
	found := make(map[string]StateItem, len(rows))
	for _, w := range rows {
		found[w.WordUID] = stateItem(w)
	}
	out := make([]StateItem, 0, len(rows))
	for _, id := range unique {
		if item, ok := found[id]; ok {
			out = append(out, item)
		}
	}
	return StatesBatchResponse{States: out}, nil
}

type StatesPageResponse struct {
	Deprecated      bool        `json:"deprecated"`
	DeprecationNote string      `json:"deprecation_note"`
	States          []StateItem `json:"states"`
	Page            int         `json:"page"`
	PageSize        int         `json:"page_size"`
	Total           int         `json:"total"`
}

func (s *Service) InternalStatesPage(ctx context.Context, userID int64, page, pageSize int) (StatesPageResponse, error) {
	if userID <= 0 {
		return StatesPageResponse{}, errs.Paramf("user_id 非法")
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 1
	}
	maxSize := s.Cfg.InternalPageSize
	if maxSize <= 0 {
		maxSize = 500
	}
	if pageSize > maxSize {
		pageSize = maxSize
	}
	rows, total, err := s.Repo.StatesPage(ctx, userID, pageSize, (page-1)*pageSize)
	if err != nil {
		return StatesPageResponse{}, err
	}
	states := make([]StateItem, 0, len(rows))
	for _, w := range rows {
		states = append(states, stateItem(w))
	}
	return StatesPageResponse{Deprecated: true, DeprecationNote: "改用 POST /srs/internal/states/batch", States: states, Page: page, PageSize: pageSize, Total: total}, nil
}

type ExportRecord struct {
	WordID           string   `json:"word_id"`
	Rating           string   `json:"rating"`
	HintLevel        string   `json:"hint_level"`
	ReviewedAt       string   `json:"reviewed_at"`
	IntervalBefore   *int     `json:"interval_before"`
	IntervalAfter    *int     `json:"interval_after"`
	StabilityBefore  *float64 `json:"stability_before"`
	StabilityAfter   *float64 `json:"stability_after"`
	StateBefore      *string  `json:"state_before"`
	StateAfter       string   `json:"state_after"`
	DifficultyBefore *float64 `json:"difficulty_before"`
	DifficultyAfter  *float64 `json:"difficulty_after"`
	ElapsedDays      *int     `json:"elapsed_days"`
	ScheduledDays    *int     `json:"scheduled_days"`
	ModelKind        string   `json:"model_kind"`
	FSRSVersion      *int16   `json:"fsrs_version"`
}

type ExportResponse struct {
	Records  []ExportRecord `json:"records"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
	Total    int            `json:"total"`
}

func (s *Service) InternalExport(ctx context.Context, userID int64, since time.Time, until *time.Time, page, pageSize int) (ExportResponse, error) {
	if userID <= 0 {
		return ExportResponse{}, errs.Paramf("user_id 非法")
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
	rows, total, err := s.Repo.ExportReviews(ctx, userID, since, until, pageSize, (page-1)*pageSize)
	if err != nil {
		return ExportResponse{}, err
	}
	records := make([]ExportRecord, 0, len(rows))
	for _, r := range rows {
		records = append(records, ExportRecord{WordID: r.WordUID, Rating: r.Rating, HintLevel: r.HintLevel, ReviewedAt: iso(r.ReviewedAt),
			IntervalBefore: r.IntervalBefore, IntervalAfter: r.ScheduledDays, StabilityBefore: r.StabilityBefore, StabilityAfter: r.StabilityAfter,
			StateBefore: r.StateBefore, StateAfter: r.StateAfter, DifficultyBefore: r.DifficultyBefore, DifficultyAfter: r.DifficultyAfter,
			ElapsedDays: r.ElapsedDays, ScheduledDays: r.ScheduledDays, ModelKind: r.ModelKind, FSRSVersion: r.FSRSVersion})
	}
	return ExportResponse{Records: records, Page: page, PageSize: pageSize, Total: total}, nil
}
