package service

import (
	"context"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
)

const (
	QuickKnownPageSizeDefault = 20
	QuickKnownPageSizeMax     = 100
)

// QuickKnownWord is the six-field public WordRef used by the 秒杀名单. It
// deliberately does not expose frequency metadata from the internal batch API.
type QuickKnownWord struct {
	WordID     string  `json:"word_id"`
	Lemma      string  `json:"lemma"`
	PhoneticUK *string `json:"phonetic_uk"`
	PhoneticUS *string `json:"phonetic_us"`
	Pos        *string `json:"pos"`
	GlossZh    *string `json:"gloss_zh"`
}

type QuickKnownItem struct {
	WordID    string          `json:"word_id"`
	SkippedAt string          `json:"skipped_at"`
	Word      *QuickKnownWord `json:"word"`
}

type QuickKnownListResponse struct {
	Items    []QuickKnownItem `json:"items"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
	Total    int              `json:"total"`
}

// QuickKnownList powers the 秒杀名单. It includes every skipped row, old
// quick-known rows included; per-word removal goes through QuickKnownRestore.
func (s *Service) QuickKnownList(ctx context.Context, userID int64, page, pageSize int) (QuickKnownListResponse, error) {
	if userID <= 0 {
		return QuickKnownListResponse{}, errs.Unauthorizedf(errs.Unauthorized, "用户身份无效")
	}
	if page < 1 {
		return QuickKnownListResponse{}, errs.Paramf("page 必须是正整数")
	}
	if pageSize < 1 || pageSize > QuickKnownPageSizeMax {
		return QuickKnownListResponse{}, errs.Paramf("page_size 必须在 1–100 之间")
	}
	var offset int64 = 9223372036854775807
	if int64(page-1) <= offset/int64(pageSize) {
		offset = int64(page-1) * int64(pageSize)
	}
	rows, total, err := s.Repo.ListSkippedWords(ctx, s.Repo.Pool, userID, pageSize, offset)
	if err != nil {
		return QuickKnownListResponse{}, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.WordUID)
	}
	words := map[string]clients.Word{}
	if len(ids) > 0 {
		words, err = s.Clients.BatchWords(ctx, ids)
		if err != nil {
			return QuickKnownListResponse{}, errs.DependencyUnavailablef("词库服务暂不可用，秒杀名单读取失败")
		}
	}
	items := make([]QuickKnownItem, 0, len(rows))
	for _, row := range rows {
		item := QuickKnownItem{WordID: row.WordUID, SkippedAt: iso(row.SkippedAt)}
		if w, ok := words[row.WordUID]; ok {
			item.Word = &QuickKnownWord{WordID: w.WordID, Lemma: w.Lemma, PhoneticUK: w.PhoneticUK, PhoneticUS: w.PhoneticUS, Pos: w.Pos, GlossZh: w.GlossZh}
		}
		items = append(items, item)
	}
	return QuickKnownListResponse{Items: items, Page: page, PageSize: pageSize, Total: total}, nil
}
