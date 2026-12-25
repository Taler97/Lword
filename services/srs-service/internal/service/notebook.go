package service

import (
	"context"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

const (
	NotebookPageSizeDefault = 20
	NotebookPageSizeMax     = 100
)

type NotebookItem struct {
	WordID  string `json:"word_id"`
	Source  string `json:"source"`
	AddedAt string `json:"added_at"`
}

type NotebookListResponse struct {
	Items    []NotebookItem `json:"items"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
	Total    int            `json:"total"`
}

type NotebookRemoveResponse struct {
	WordID  string `json:"word_id"`
	Removed bool   `json:"removed"`
}

func validNotebookSource(source string) bool {
	return source == "srs" || source == "reading" || source == "manual"
}

func notebookItem(e repo.NotebookEntry) NotebookItem {
	return NotebookItem{WordID: e.WordUID, Source: e.Source, AddedAt: iso(e.AddedAt)}
}

func (s *Service) NotebookList(ctx context.Context, userID int64, source string, page, pageSize int) (NotebookListResponse, error) {
	if userID <= 0 {
		return NotebookListResponse{}, errs.Unauthorizedf(errs.Unauthorized, "用户身份无效")
	}
	if source != "" && !validNotebookSource(source) {
		return NotebookListResponse{}, errs.Paramf("source 非法")
	}
	if page < 1 {
		return NotebookListResponse{}, errs.Paramf("page 必须是正整数")
	}
	if pageSize < 1 || pageSize > NotebookPageSizeMax {
		return NotebookListResponse{}, errs.Paramf("page_size 必须在 1–100 之间")
	}
	// page is a positive integer. Saturate the offset for huge but valid values
	// so the query still returns the correct empty page plus total.
	var offset int64 = 9223372036854775807
	if int64(page-1) <= offset/int64(pageSize) {
		offset = int64(page-1) * int64(pageSize)
	}
	entries, total, err := s.Repo.ListNotebook(ctx, s.Repo.Pool, userID, source, pageSize, offset)
	if err != nil {
		return NotebookListResponse{}, err
	}
	items := make([]NotebookItem, 0, len(entries))
	for _, e := range entries {
		items = append(items, notebookItem(e))
	}
	return NotebookListResponse{Items: items, Page: page, PageSize: pageSize, Total: total}, nil
}

func (s *Service) NotebookAdd(ctx context.Context, userID int64, wordUID, source string) (NotebookItem, error) {
	if userID <= 0 {
		return NotebookItem{}, errs.Unauthorizedf(errs.Unauthorized, "用户身份无效")
	}
	if !domain.ValidWordUID(wordUID) {
		return NotebookItem{}, errs.Paramf("word_id 非法")
	}
	if !validNotebookSource(source) {
		return NotebookItem{}, errs.Paramf("source 非法")
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return NotebookItem{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.AcquireStudyUserLock(ctx, tx, userID); err != nil {
		return NotebookItem{}, err
	}
	e, err := s.Repo.UpsertNotebook(ctx, tx, userID, wordUID, source)
	if err != nil {
		return NotebookItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return NotebookItem{}, err
	}
	return notebookItem(e), nil
}

func (s *Service) NotebookRemove(ctx context.Context, userID int64, wordUID string) (NotebookRemoveResponse, error) {
	if userID <= 0 {
		return NotebookRemoveResponse{}, errs.Unauthorizedf(errs.Unauthorized, "用户身份无效")
	}
	if !domain.ValidWordUID(wordUID) {
		return NotebookRemoveResponse{}, errs.Paramf("word_id 非法")
	}
	tx, err := s.Repo.Begin(ctx)
	if err != nil {
		return NotebookRemoveResponse{}, err
	}
	defer tx.Rollback(ctx)
	if err := s.Repo.AcquireStudyUserLock(ctx, tx, userID); err != nil {
		return NotebookRemoveResponse{}, err
	}
	if err := s.Repo.RemoveNotebook(ctx, tx, userID, wordUID); err != nil {
		return NotebookRemoveResponse{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return NotebookRemoveResponse{}, err
	}
	return NotebookRemoveResponse{WordID: wordUID, Removed: true}, nil
}
