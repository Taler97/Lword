package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/service"
)

func studyAPIForValidation() *API {
	return &API{Svc: &service.Service{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func studyRequestWithClaims(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(r.Context(), claimsCtxKey{}, &auth.Claims{UserID: 7, Sub: "7"})
	return r.WithContext(ctx)
}

func studyAssertError(t *testing.T, w *httptest.ResponseRecorder, status, code int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP status = %d, want %d; body=%s", w.Code, status, w.Body.String())
	}
	var env struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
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

const studyTestOperationID = "00000000-0000-4000-8000-000000000001"

func validStudyAnswerFields() map[string]any {
	return map[string]any{
		"word_uid":     "w_00000001",
		"choice":       "known",
		"elapsed_ms":   500,
		"operation_id": studyTestOperationID,
	}
}

func jsonBody(t *testing.T, fields map[string]any) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStudyAnswerRejectsNonContractPayloadsBeforeBusinessLogic(t *testing.T) {
	a := studyAPIForValidation()
	tests := []struct {
		name   string
		mutate func(map[string]any)
		body   string
	}{
		{name: "unknown rating field", mutate: func(m map[string]any) { m["rating"] = "good" }},
		{name: "unknown hint field", mutate: func(m map[string]any) { m["hint_level"] = "none" }},
		{name: "missing elapsed", mutate: func(m map[string]any) { delete(m, "elapsed_ms") }},
		{name: "null elapsed", mutate: func(m map[string]any) { m["elapsed_ms"] = nil }},
		{name: "elapsed string", mutate: func(m map[string]any) { m["elapsed_ms"] = "500" }},
		{name: "elapsed float", mutate: func(m map[string]any) { m["elapsed_ms"] = 500.5 }},
		{name: "elapsed bool", mutate: func(m map[string]any) { m["elapsed_ms"] = true }},
		{name: "negative elapsed", mutate: func(m map[string]any) { m["elapsed_ms"] = -1 }},
		{name: "elapsed over limit", mutate: func(m map[string]any) { m["elapsed_ms"] = 10001 }},
		{name: "choice is a rating", mutate: func(m map[string]any) { m["choice"] = "easy" }},
		{name: "missing choice", mutate: func(m map[string]any) { delete(m, "choice") }},
		{name: "invalid word uid", mutate: func(m map[string]any) { m["word_uid"] = "w_1" }},
		{name: "missing word uid", mutate: func(m map[string]any) { delete(m, "word_uid") }},
		{name: "invalid operation id", mutate: func(m map[string]any) { m["operation_id"] = "not-a-uuid" }},
		{name: "missing operation id", mutate: func(m map[string]any) { delete(m, "operation_id") }},
		{name: "body array", body: "[]"},
		{name: "body null", body: "null"},
		{name: "trailing object", body: jsonBody(t, validStudyAnswerFields()) + `{"extra":true}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			if body == "" {
				fields := validStudyAnswerFields()
				tc.mutate(fields)
				body = jsonBody(t, fields)
			}
			w := httptest.NewRecorder()
			a.studyAnswer(w, studyRequestWithClaims(http.MethodPost, "/srs/study/answer", body))
			studyAssertError(t, w, 400, 10001)
		})
	}
}

func TestStudyNextRejectsOldOrUnexpectedFields(t *testing.T) {
	a := studyAPIForValidation()
	bodies := []string{
		`{"word_uid":"w_00000001","operation_id":"` + studyTestOperationID + `"}`,
		`{"word_uid":"w_00000001","elapsed_ms":500}`,
		`{"word_uid":"w_00000001","rating":"good"}`,
		`{"word_uid":"w_1"}`,
		`{}`,
		`null`,
		`[]`,
		`{"word_uid":"w_00000001"} {}`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			w := httptest.NewRecorder()
			a.studyNext(w, studyRequestWithClaims(http.MethodPost, "/srs/study/next", body))
			studyAssertError(t, w, 400, 10001)
		})
	}
}

func TestQuickKnownListRejectsBadPagination(t *testing.T) {
	a := studyAPIForValidation()
	queries := []string{
		"page=0", "page=-1", "page=abc", "page=9223372036854775808",
		"page_size=0", "page_size=-1", "page_size=101", "page_size=abc",
		"page=1&page_size=100000000000000000000",
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			target := "/srs/quick-known?" + query
			if _, err := url.ParseRequestURI(target); err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			a.quickKnownList(w, studyRequestWithClaims(http.MethodGet, target, ""))
			studyAssertError(t, w, 400, 10001)
		})
	}
}

func TestUnifiedStudyRouteSetReplacesLegacyActions(t *testing.T) {
	handler := New(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	routes, ok := handler.(chi.Routes)
	if !ok {
		t.Fatal("router does not implement chi.Routes")
	}
	seen := map[string]bool{}
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		seen[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"POST /srs/study/answer",
		"POST /srs/study/next",
		"GET /srs/quick-known",
	} {
		if !seen[want] {
			t.Errorf("missing route %s; routes=%v", want, seen)
		}
	}
	for _, gone := range []string{
		"POST /srs/study/learn-complete",
		"POST /srs/study/grade",
		"POST /srs/study/quick-known",
	} {
		if seen[gone] {
			t.Errorf("legacy route still registered: %s", gone)
		}
	}
}
