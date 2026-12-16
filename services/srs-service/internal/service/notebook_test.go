package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
)

func wantAPIError(t *testing.T, err error, code, status int) {
	t.Helper()
	var apiErr *errs.E
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *errs.E code=%d status=%d", err, code, status)
	}
	if apiErr.Code != code || apiErr.HTTP != status {
		t.Fatalf("err code/status = %d/%d, want %d/%d (%s)", apiErr.Code, apiErr.HTTP, code, status, apiErr.Msg)
	}
}

func TestNotebookListValidation(t *testing.T) {
	s := &Service{}
	cases := []struct {
		name     string
		userID   int64
		source   string
		page     int
		pageSize int
		http     int
		code     int
	}{
		{"user required", 0, "", 1, 20, 401, 20001},
		{"source invalid", 7, "story", 1, 20, 400, 10001},
		{"page zero", 7, "", 0, 20, 400, 10001},
		{"page negative", 7, "", -1, 20, 400, 10001},
		{"page_size zero", 7, "", 1, 0, 400, 10001},
		{"page_size too large", 7, "", 1, 101, 400, 10001},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.NotebookList(context.Background(), tc.userID, tc.source, tc.page, tc.pageSize)
			wantAPIError(t, err, tc.code, tc.http)
		})
	}
}

func TestNotebookAddValidation(t *testing.T) {
	s := &Service{}
	badWords := []string{"", "545", "u_00000545", "w_545", "w_0000054x", "w_000005450", "W_00000545"}
	for _, word := range badWords {
		_, err := s.NotebookAdd(context.Background(), 7, word, "manual")
		wantAPIError(t, err, 10001, 400)
	}
	for _, source := range []string{"", "story", "Reading", "reading "} {
		_, err := s.NotebookAdd(context.Background(), 7, "w_00000545", source)
		wantAPIError(t, err, 10001, 400)
	}
	_, err := s.NotebookAdd(context.Background(), 0, "w_00000545", "manual")
	wantAPIError(t, err, 20001, 401)
}

func TestNotebookRemoveValidation(t *testing.T) {
	s := &Service{}
	for _, word := range []string{"", "545", "u_00000545", "w_545", "w_00000545x"} {
		_, err := s.NotebookRemove(context.Background(), 7, word)
		wantAPIError(t, err, 10001, 400)
	}
	_, err := s.NotebookRemove(context.Background(), 0, "w_00000545")
	wantAPIError(t, err, 20001, 401)
}

func TestNotebookItemConvertsStoredUTCAndTruncatesMilliseconds(t *testing.T) {
	loc := time.FixedZone("client", 8*3600)
	got := notebookItem(repo.NotebookEntry{WordUID: "w_00000545", Source: "reading", AddedAt: time.Date(2026, 12, 16, 15, 30, 12, 345678901, loc)})
	want := NotebookItem{WordID: "w_00000545", Source: "reading", AddedAt: "2026-12-16T07:30:12.345Z"}
	if got != want {
		t.Fatalf("notebookItem = %+v, want %+v", got, want)
	}
}

func TestValidNotebookSourceExact(t *testing.T) {
	for _, source := range []string{"srs", "reading", "manual"} {
		if !validNotebookSource(source) {
			t.Fatalf("%q should be valid", source)
		}
	}
	for _, source := range []string{"", "SRS", "manual ", "story"} {
		if validNotebookSource(source) {
			t.Fatalf("%q should be invalid", source)
		}
	}
}
