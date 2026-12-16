package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/service"
)

type notebookEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func notebookAPIForValidation() *API {
	return &API{
		Svc: &service.Service{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func notebookUserRequest(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(r.Context(), claimsCtxKey{}, &auth.Claims{UserID: 7, Sub: "7"})
	return r.WithContext(ctx)
}

func notebookAssertError(t *testing.T, w *httptest.ResponseRecorder, status, code int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP status = %d, want %d; body=%s", w.Code, status, w.Body.String())
	}
	var env notebookEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("response is not JSON envelope: %v; body=%s", err, w.Body.String())
	}
	if env.Code != code {
		t.Fatalf("code = %d, want %d; body=%s", env.Code, code, w.Body.String())
	}
	if string(env.Data) != "null" {
		t.Fatalf("error data = %s, want null", string(env.Data))
	}
}

func TestNotebookListBadQueryReturns10001(t *testing.T) {
	a := notebookAPIForValidation()
	for _, target := range []string{
		"/srs/notebook?page=0",
		"/srs/notebook?page=-1",
		"/srs/notebook?page=abc",
		"/srs/notebook?page=99999999999999999999999999",
		"/srs/notebook?page_size=0",
		"/srs/notebook?page_size=101",
		"/srs/notebook?page_size=abc",
		"/srs/notebook?source=story",
		"/srs/notebook?source=Reading",
	} {
		t.Run(target, func(t *testing.T) {
			w := httptest.NewRecorder()
			a.notebookList(w, notebookUserRequest(http.MethodGet, target, ""))
			notebookAssertError(t, w, 400, 10001)
		})
	}
}

func TestNotebookAddBadInputReturns10001(t *testing.T) {
	a := notebookAPIForValidation()
	bodies := []string{
		"",
		`{"word_id":"w_00000545"}`,
		`{"source":"manual"}`,
		`{"word_id":"545","source":"manual"}`,
		`{"word_id":"w_00000545","source":"story"}`,
		`{"word_id":`,
		`[]`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			w := httptest.NewRecorder()
			a.notebookAdd(w, notebookUserRequest(http.MethodPost, "/srs/notebook/add", body))
			notebookAssertError(t, w, 400, 10001)
		})
	}
}

func TestNotebookRemoveBadPathReturns10001(t *testing.T) {
	a := notebookAPIForValidation()
	for _, word := range []string{"545", "w_0000054x", "w_545"} {
		t.Run(word, func(t *testing.T) {
			r := notebookUserRequest(http.MethodDelete, "/srs/notebook/"+word, "")
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("word_id", word)
			r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
			w := httptest.NewRecorder()
			a.notebookRemove(w, r)
			notebookAssertError(t, w, 400, 10001)
		})
	}
}

func TestInternalNotebookAddBadInputReturns10001(t *testing.T) {
	a := notebookAPIForValidation()
	bodies := []string{
		"",
		`{"user_id":0,"word_id":"w_00000545","source":"reading"}`,
		`{"user_id":-1,"word_id":"w_00000545","source":"reading"}`,
		`{"user_id":"7","word_id":"w_00000545","source":"reading"}`,
		`{"word_id":"w_00000545","source":"reading"}`,
		`{"user_id":7,"word_id":"545","source":"reading"}`,
		`{"user_id":7,"word_id":"w_00000545","source":"manual"}`,
		`{"user_id":7,"word_id":"w_00000545"}`,
		`null`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/srs/internal/notebook/add", strings.NewReader(body))
			w := httptest.NewRecorder()
			a.internalNotebookAdd(w, r)
			notebookAssertError(t, w, 400, 10001)
		})
	}
}
