package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
)

func (a *API) healthz(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]any{"status": "ok", "service": "srs-service"})
}

func (a *API) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.Svc.Repo.Ping(ctx); err != nil {
		a.Log.Warn("readyz database ping failed", "err", err)
		writeEnvelope(w, http.StatusServiceUnavailable, errs.Internal, "数据库未就绪", nil)
		return
	}
	writeOK(w, map[string]any{"status": "ready"})
}

func (a *API) listBooks(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.ListBooks(r.Context(), currentUserID(r), strings.TrimSpace(r.URL.Query().Get("category")))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) bookDetail(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.BookDetail(r.Context(), currentUserID(r), chi.URLParam(r, "book_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) joinBook(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.JoinBook(r.Context(), currentUserID(r), chi.URLParam(r, "book_id"), bearerToken(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) switchBook(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.SwitchBook(r.Context(), currentUserID(r), chi.URLParam(r, "book_id"), bearerToken(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func queryInt(r *http.Request, key string, def int) (int, error) {
	s := strings.TrimSpace(r.URL.Query().Get(key))
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, errs.Paramf("%s 必须是整数", key)
	}
	return n, nil
}

func (a *API) today(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.StudyToday(r.Context(), currentUserID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) studyEnter(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.StudyEnter(r.Context(), currentUserID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) studyAnswer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WordUID     string `json:"word_uid"`
		Choice      string `json:"choice"`
		ElapsedMs   *int   `json:"elapsed_ms"`
		OperationID string `json:"operation_id"`
	}
	if err := decodeJSONStrict(w, r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if req.ElapsedMs == nil {
		a.fail(w, r, errs.Paramf("elapsed_ms 必须是 0–10000 的整数"))
		return
	}
	out, err := a.Svc.StudyAnswer(r.Context(), currentUserID(r), req.WordUID, req.Choice, *req.ElapsedMs, req.OperationID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) studyNext(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WordUID string `json:"word_uid"`
	}
	if err := decodeJSONStrict(w, r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.StudyNext(r.Context(), currentUserID(r), req.WordUID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) quickKnownList(w http.ResponseWriter, r *http.Request) {
	page, err := queryInt(r, "page", 1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 20)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.QuickKnownList(r.Context(), currentUserID(r), page, pageSize)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) wordChecklist(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.WordChecklist(r.Context(), currentUserID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) wordChecklistComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChecklistVersion string    `json:"checklist_version"`
		BookID           string    `json:"book_id"`
		CheckedWordIDs   *[]string `json:"checked_word_ids"`
	}
	if err := decodeJSONStrict(w, r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if req.CheckedWordIDs == nil {
		a.fail(w, r, errs.Paramf("checked_word_ids 必须是字符串数组，可为空数组"))
		return
	}
	out, err := a.Svc.WordChecklistComplete(r.Context(), currentUserID(r), req.ChecklistVersion, req.BookID, *req.CheckedWordIDs)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) wordChecklistSkip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChecklistVersion string `json:"checklist_version"`
		BookID           string `json:"book_id"`
	}
	if err := decodeJSONStrict(w, r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.WordChecklistSkip(r.Context(), currentUserID(r), req.ChecklistVersion, req.BookID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) quickKnownRestore(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.QuickKnownRestore(r.Context(), currentUserID(r), chi.URLParam(r, "word_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) state(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.State(r.Context(), currentUserID(r), chi.URLParam(r, "word_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) streak(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.Streak(r.Context(), currentUserID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) notebookList(w http.ResponseWriter, r *http.Request) {
	page, err := queryInt(r, "page", 1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 20)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.NotebookList(r.Context(), currentUserID(r), r.URL.Query().Get("source"), page, pageSize)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}
func (a *API) notebookAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WordID string `json:"word_id"`
		Source string `json:"source"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.NotebookAdd(r.Context(), currentUserID(r), req.WordID, req.Source)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}
func (a *API) notebookRemove(w http.ResponseWriter, r *http.Request) {
	out, err := a.Svc.NotebookRemove(r.Context(), currentUserID(r), chi.URLParam(r, "word_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func parsePathUserID(r *http.Request) (int64, error) {
	v, err := strconv.ParseInt(chi.URLParam(r, "user_id"), 10, 64)
	if err != nil || v <= 0 {
		return 0, errs.Paramf("user_id 非法")
	}
	return v, nil
}

func (a *API) internalStatesBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID  int64    `json:"user_id"`
		WordIDs []string `json:"word_ids"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.InternalStatesBatch(r.Context(), req.UserID, req.WordIDs)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) internalStates(w http.ResponseWriter, r *http.Request) {
	userID, err := parsePathUserID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 500)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.InternalStatesPage(r.Context(), userID, page, pageSize)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func parseRFC3339Param(raw, name string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, errs.Paramf("%s 必须是带时区的 ISO8601 时间", name)
	}
	return t, nil
}

func (a *API) internalExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawUID := strings.TrimSpace(q.Get("user_id"))
	uid, err := strconv.ParseInt(rawUID, 10, 64)
	if err != nil || uid <= 0 {
		a.fail(w, r, errs.Paramf("user_id 非法"))
		return
	}
	rawSince := strings.TrimSpace(q.Get("since"))
	if rawSince == "" {
		a.fail(w, r, errs.Paramf("since 必填"))
		return
	}
	since, err := parseRFC3339Param(rawSince, "since")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var until *time.Time
	if raw := strings.TrimSpace(q.Get("until")); raw != "" {
		t, err := parseRFC3339Param(raw, "until")
		if err != nil {
			a.fail(w, r, err)
			return
		}
		until = &t
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 1000)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.InternalExport(r.Context(), uid, since, until, page, pageSize)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) internalStudyAttemptsExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid, err := strconv.ParseInt(strings.TrimSpace(q.Get("user_id")), 10, 64)
	if err != nil || uid <= 0 {
		a.fail(w, r, errs.Paramf("user_id 非法"))
		return
	}
	rawSince := strings.TrimSpace(q.Get("since"))
	if rawSince == "" {
		a.fail(w, r, errs.Paramf("since 必填"))
		return
	}
	since, err := parseRFC3339Param(rawSince, "since")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var until *time.Time
	if raw := strings.TrimSpace(q.Get("until")); raw != "" {
		t, err := parseRFC3339Param(raw, "until")
		if err != nil {
			a.fail(w, r, err)
			return
		}
		until = &t
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 1000)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.Svc.InternalStudyAttemptsExport(r.Context(), uid, since, until, page, pageSize)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}

func (a *API) internalNotebookAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID int64  `json:"user_id"`
		WordID string `json:"word_id"`
		Source string `json:"source"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		a.fail(w, r, err)
		return
	}
	if req.UserID <= 0 {
		a.fail(w, r, errs.Paramf("user_id 必须是正整数"))
		return
	}
	if req.Source != "reading" {
		a.fail(w, r, errs.Paramf("source 只能为 reading"))
		return
	}
	out, err := a.Svc.NotebookAdd(r.Context(), req.UserID, req.WordID, req.Source)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, out)
}
