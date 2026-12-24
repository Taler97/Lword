package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

const (
	WordChecklistVersion  = "word-checklist-v1"
	wordChecklistPerBand  = 10
	wordChecklistMaxItems = 30

	WordChecklistAvailable   = "available"
	WordChecklistCompleted   = "completed"
	WordChecklistSkipped     = "skipped"
	WordChecklistUnavailable = "unavailable"
)

// WordChecklistItem is the minimal public item shape: lemma and id only.
type WordChecklistItem struct {
	WordID string `json:"word_id"`
	Lemma  string `json:"lemma"`
}

type WordChecklistResult struct {
	CheckedWordIDs []string `json:"checked_word_ids"`
	CheckedCount   int      `json:"checked_count"`
	CompletedAt    string   `json:"completed_at"`
}

type WordChecklistView struct {
	State            string               `json:"state"`
	ChecklistVersion string               `json:"checklist_version"`
	BookID           *string              `json:"book_id"`
	Items            []WordChecklistItem  `json:"items"`
	Result           *WordChecklistResult `json:"result"`
}

type QuickKnownRestoreResponse struct {
	WordID   string `json:"word_id"`
	Restored bool   `json:"restored"`
}

type WordChecklistCompleteRequest struct {
	ChecklistVersion string   `json:"checklist_version"`
	BookID           string   `json:"book_id"`
	CheckedWordIDs   []string `json:"checked_word_ids"`
}

type WordChecklistSkipRequest struct {
	ChecklistVersion string `json:"checklist_version"`
	BookID           string `json:"book_id"`
}

func checklistBookPtr(bookID string) *string {
	if bookID == "" {
		return nil
	}
	v := bookID
	return &v
}

func unavailableChecklistView() WordChecklistView {
	return WordChecklistView{State: WordChecklistUnavailable, ChecklistVersion: WordChecklistVersion, Items: []WordChecklistItem{}, Result: nil}
}

func completedChecklistView(row repo.ChecklistState) WordChecklistView {
	ids := row.CheckedWordIDs
	if ids == nil {
		ids = []string{}
	}
	completedAt := ""
	if row.CompletedAt != nil {
		completedAt = iso(*row.CompletedAt)
	}
	return WordChecklistView{
		State:            WordChecklistCompleted,
		ChecklistVersion: row.ChecklistVersion,
		BookID:           checklistBookPtr(row.BookUID),
		Items:            []WordChecklistItem{},
		Result:           &WordChecklistResult{CheckedWordIDs: ids, CheckedCount: len(ids), CompletedAt: completedAt},
	}
}

func skippedChecklistView(row repo.ChecklistState) WordChecklistView {
	return WordChecklistView{
		State:            WordChecklistSkipped,
		ChecklistVersion: row.ChecklistVersion,
		BookID:           checklistBookPtr(row.BookUID),
		Items:            []WordChecklistItem{},
		Result:           nil,
	}
}

// checklistDependencyError maps a user/word service dependency failure to the
// public 503/90002 envelope without leaking internal URLs or credentials.
func checklistDependencyError(err error) error {
	if err == nil {
		return nil
	}
	var dep *clients.DependencyError
	if errors.As(err, &dep) {
		return errs.DependencyUnavailablef("依赖服务暂不可用，请稍后重试")
	}
	return err
}

func checklistHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

// checklistSample recomputes the deterministic sample from the current book.
// It only reads word-service; a word missing lemma or freq_band is excluded.
func (s *Service) checklistSample(ctx context.Context, userID int64, book repo.Book) ([]WordChecklistItem, error) {
	ids := make([]string, 0, len(book.WordUIDs))
	seen := make(map[string]bool, len(book.WordUIDs))
	for _, id := range book.WordUIDs {
		if seen[id] || !domain.ValidWordUID(id) {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return []WordChecklistItem{}, nil
	}
	bands, err := s.Clients.BatchWordBands(ctx, ids)
	if err != nil {
		return nil, checklistDependencyError(err)
	}
	withBand := make([]string, 0, len(ids))
	bandByWord := make(map[string]int, len(ids))
	for _, id := range ids {
		raw, ok := bands[id]
		if !ok || raw == nil || *raw < 1 || *raw > 3 {
			continue
		}
		// Only literal band 1/2/3 values participate. Do not funnel an
		// out-of-range value into the middle pool through PickBand.
		band := *raw
		withBand = append(withBand, id)
		bandByWord[id] = band
	}
	if len(withBand) == 0 {
		return []WordChecklistItem{}, nil
	}
	words, err := s.Clients.BatchWords(ctx, withBand)
	if err != nil {
		return nil, checklistDependencyError(err)
	}
	seedPrefix := []string{WordChecklistVersion, strconv.FormatInt(userID, 10), book.BookUID}
	pools := map[int][]string{1: {}, 2: {}, 3: {}}
	for _, id := range withBand {
		w, ok := words[id]
		if !ok || strings.TrimSpace(w.Lemma) == "" {
			continue
		}
		band := bandByWord[id]
		pools[band] = append(pools[band], id)
	}
	selected := make([]string, 0, wordChecklistMaxItems)
	for band := 1; band <= 3; band++ {
		pool := pools[band]
		if len(pool) == 0 {
			continue
		}
		keyed := make(map[string]string, len(pool))
		order := make([]string, 0, len(pool))
		for _, id := range pool {
			h := checklistHash(WordChecklistVersion, strconv.FormatInt(userID, 10), book.BookUID, strconv.FormatInt(int64(band), 10), id)
			keyed[h+"|"+id] = id
			order = append(order, h+"|"+id)
		}
		sort.Strings(order)
		limit := wordChecklistPerBand
		if len(order) < limit {
			limit = len(order)
		}
		for _, k := range order[:limit] {
			selected = append(selected, keyed[k])
		}
	}
	if len(selected) == 0 {
		return []WordChecklistItem{}, nil
	}
	// Display order is deterministically shuffled with a seed that does not
	// include the frequency band, so bands are not visually grouped.
	type itemKey struct {
		hash string
		id   string
	}
	display := make([]itemKey, 0, len(selected))
	for _, id := range selected {
		display = append(display, itemKey{hash: checklistHash(seedPrefix[0], seedPrefix[1], seedPrefix[2], id), id: id})
	}
	sort.Slice(display, func(i, j int) bool {
		if display[i].hash != display[j].hash {
			return display[i].hash < display[j].hash
		}
		return display[i].id < display[j].id
	})
	items := make([]WordChecklistItem, 0, len(display))
	for _, d := range display {
		items = append(items, WordChecklistItem{WordID: d.id, Lemma: words[d.id].Lemma})
	}
	return items, nil
}

// WordChecklist returns the checklist state for the current user. It is
// read-only. Flag off always reads as unavailable; terminal rows are served
// without calling word-service, and available reads recompute the sample.
func (s *Service) WordChecklist(ctx context.Context, userID int64) (WordChecklistView, error) {
	if userID <= 0 {
		return WordChecklistView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	if !s.Cfg.WordChecklistEnabled {
		return unavailableChecklistView(), nil
	}
	row, exists, err := s.Repo.GetChecklistState(ctx, s.Repo.Pool, userID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if exists {
		if row.State == WordChecklistCompleted {
			return completedChecklistView(row), nil
		}
		return skippedChecklistView(row), nil
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return WordChecklistView{}, checklistDependencyError(err)
	}
	bookID := settings.CurrentBookUID
	if bookID == "" || !domain.ValidBookUID(bookID) {
		return unavailableChecklistView(), nil
	}
	view := WordChecklistView{State: WordChecklistUnavailable, ChecklistVersion: WordChecklistVersion, BookID: checklistBookPtr(bookID), Items: []WordChecklistItem{}}
	has, err := s.Repo.HasLearningData(ctx, s.Repo.Pool, userID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if has {
		return view, nil
	}
	book, ok, err := s.Repo.GetBook(ctx, userID, bookID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if !ok || unsupportedBook(book) || len(book.WordUIDs) == 0 {
		return view, nil
	}
	items, err := s.checklistSample(ctx, userID, book)
	if err != nil {
		return WordChecklistView{}, err
	}
	if len(items) == 0 {
		return view, nil
	}
	return WordChecklistView{State: WordChecklistAvailable, ChecklistVersion: WordChecklistVersion, BookID: checklistBookPtr(bookID), Items: items, Result: nil}, nil
}

func validateChecklistVersion(version string) error {
	if strings.TrimSpace(version) == "" || len(version) > 32 {
		return errs.Paramf("checklist_version 非法")
	}
	return nil
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, v := range a {
		set[v] = true
	}
	if len(set) != len(a) {
		return false
	}
	for _, v := range b {
		if !set[v] {
			return false
		}
	}
	return true
}

// WordChecklistComplete records the one-time checklist result and writes the
// checked words as existing skipped user_words rows in the same transaction.
func (s *Service) WordChecklistComplete(ctx context.Context, userID int64, version, bookID string, checked []string) (WordChecklistView, error) {
	if userID <= 0 {
		return WordChecklistView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	if err := validateChecklistVersion(version); err != nil {
		return WordChecklistView{}, err
	}
	if !domain.ValidBookUID(bookID) {
		return WordChecklistView{}, errs.Paramf("book_id 非法")
	}
	if len(checked) > wordChecklistMaxItems {
		return WordChecklistView{}, errs.Paramf("checked_word_ids 最多 30 个")
	}
	seen := make(map[string]bool, len(checked))
	for _, id := range checked {
		if !domain.ValidWordUID(id) {
			return WordChecklistView{}, errs.Paramf("checked_word_ids 中包含非法 word_id")
		}
		if seen[id] {
			return WordChecklistView{}, errs.Paramf("checked_word_ids 不能重复")
		}
		seen[id] = true
	}
	if checked == nil {
		checked = []string{}
	}
	if !s.Cfg.WordChecklistEnabled {
		return WordChecklistView{}, errs.BadStatef("词汇清单当前不可用")
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return WordChecklistView{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.LockUser(ctx, tx, userID); err != nil {
		return WordChecklistView{}, err
	}
	row, exists, err := s.Repo.GetChecklistState(ctx, tx, userID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if exists {
		if row.State == WordChecklistCompleted && row.ChecklistVersion == version && row.BookUID == bookID && sameStringSet(row.CheckedWordIDs, checked) {
			return completedChecklistView(row), nil
		}
		return WordChecklistView{}, errs.BadStatef("词汇清单已完成或已跳过，不能再次提交")
	}
	if version != WordChecklistVersion {
		return WordChecklistView{}, errs.BadStatef("checklist_version 已过期，请重新读取词汇清单")
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return WordChecklistView{}, checklistDependencyError(err)
	}
	if settings.CurrentBookUID == "" || settings.CurrentBookUID != bookID {
		return WordChecklistView{}, errs.BadStatef("当前词书已变更，请重新读取词汇清单")
	}
	has, err := s.Repo.HasLearningData(ctx, tx, userID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if has {
		return WordChecklistView{}, errs.BadStatef("已有学习记录或学习计划，不能参加词汇清单")
	}
	book, ok, err := s.Repo.GetBook(ctx, userID, bookID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if !ok || unsupportedBook(book) || len(book.WordUIDs) == 0 {
		return WordChecklistView{}, errs.BadStatef("当前词书不可用，请重新读取词汇清单")
	}
	items, err := s.checklistSample(ctx, userID, book)
	if err != nil {
		return WordChecklistView{}, err
	}
	if len(items) == 0 {
		return WordChecklistView{}, errs.BadStatef("当前没有可用的词汇清单样本")
	}
	sample := make(map[string]bool, len(items))
	for _, it := range items {
		sample[it.WordID] = true
	}
	for _, id := range checked {
		if !sample[id] {
			return WordChecklistView{}, errs.Paramf("checked_word_ids 包含样本之外的单词：%s", id)
		}
	}
	now := s.nowUTC()
	if err := s.Repo.InsertCompletedChecklist(ctx, tx, userID, version, bookID, checked, now); err != nil {
		return WordChecklistView{}, err
	}
	for _, id := range checked {
		if err := s.Repo.InstantSkipStudyWord(ctx, tx, userID, id, bookID, now); err != nil {
			return WordChecklistView{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return WordChecklistView{}, err
	}
	row = repo.ChecklistState{UserID: userID, ChecklistVersion: version, State: WordChecklistCompleted, BookUID: bookID, CheckedWordIDs: checked, CompletedAt: timePtrUTC(now), UpdatedAt: now}
	return completedChecklistView(row), nil
}

// WordChecklistSkip records the one-time "not now" result without touching any
// word row.
func (s *Service) WordChecklistSkip(ctx context.Context, userID int64, version, bookID string) (WordChecklistView, error) {
	if userID <= 0 {
		return WordChecklistView{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	if err := validateChecklistVersion(version); err != nil {
		return WordChecklistView{}, err
	}
	if !domain.ValidBookUID(bookID) {
		return WordChecklistView{}, errs.Paramf("book_id 非法")
	}
	if !s.Cfg.WordChecklistEnabled {
		return WordChecklistView{}, errs.BadStatef("词汇清单当前不可用")
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return WordChecklistView{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.LockUser(ctx, tx, userID); err != nil {
		return WordChecklistView{}, err
	}
	row, exists, err := s.Repo.GetChecklistState(ctx, tx, userID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if exists {
		if row.State == WordChecklistSkipped && row.ChecklistVersion == version && row.BookUID == bookID {
			return skippedChecklistView(row), nil
		}
		return WordChecklistView{}, errs.BadStatef("词汇清单已完成或已跳过，不能再次操作")
	}
	if version != WordChecklistVersion {
		return WordChecklistView{}, errs.BadStatef("checklist_version 已过期，请重新读取词汇清单")
	}
	settings, err := s.settings(ctx, userID)
	if err != nil {
		return WordChecklistView{}, checklistDependencyError(err)
	}
	if settings.CurrentBookUID == "" || settings.CurrentBookUID != bookID {
		return WordChecklistView{}, errs.BadStatef("当前词书已变更，请重新读取词汇清单")
	}
	has, err := s.Repo.HasLearningData(ctx, tx, userID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if has {
		return WordChecklistView{}, errs.BadStatef("已有学习记录或学习计划，不能跳过词汇清单")
	}
	book, ok, err := s.Repo.GetBook(ctx, userID, bookID)
	if err != nil {
		return WordChecklistView{}, err
	}
	if !ok || unsupportedBook(book) || len(book.WordUIDs) == 0 {
		return WordChecklistView{}, errs.BadStatef("当前词书不可用，请重新读取词汇清单")
	}
	now := s.nowUTC()
	if err := s.Repo.InsertSkippedChecklist(ctx, tx, userID, version, bookID, now); err != nil {
		return WordChecklistView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return WordChecklistView{}, err
	}
	row = repo.ChecklistState{UserID: userID, ChecklistVersion: version, State: WordChecklistSkipped, BookUID: bookID, CheckedWordIDs: []string{}, SkippedAt: timePtrUTC(now), UpdatedAt: now}
	return skippedChecklistView(row), nil
}

// QuickKnownRestore deletes the current user's skipped user_words row, putting
// the word back among the never-learned candidates. It never touches FSRS
// history, attempts, plans or the checklist snapshot, and never needs
// word-service. Unknown or no-longer-skipped words return restored=false.
func (s *Service) QuickKnownRestore(ctx context.Context, userID int64, wordID string) (QuickKnownRestoreResponse, error) {
	if userID <= 0 {
		return QuickKnownRestoreResponse{}, errs.Unauthorizedf(errs.Unauthorized, "未登录")
	}
	if !domain.ValidWordUID(wordID) {
		return QuickKnownRestoreResponse{}, errs.Paramf("word_id 必须是 w_ 后接 8 位数字")
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return QuickKnownRestoreResponse{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.LockUser(ctx, tx, userID); err != nil {
		return QuickKnownRestoreResponse{}, err
	}
	word, exists, err := s.Repo.LockUserWord(ctx, tx, userID, wordID)
	if err != nil {
		return QuickKnownRestoreResponse{}, err
	}
	if !exists || word.SkippedAt == nil {
		return QuickKnownRestoreResponse{WordID: wordID, Restored: false}, nil
	}
	deleted, err := s.Repo.DeleteSkippedWord(ctx, tx, userID, wordID)
	if err != nil {
		return QuickKnownRestoreResponse{}, err
	}
	if !deleted {
		return QuickKnownRestoreResponse{WordID: wordID, Restored: false}, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return QuickKnownRestoreResponse{}, err
	}
	return QuickKnownRestoreResponse{WordID: wordID, Restored: true}, nil
}
