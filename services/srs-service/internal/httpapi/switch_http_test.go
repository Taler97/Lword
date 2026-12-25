package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/config"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/service"
)

func TestBookSwitchRouteIsRegisteredOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		svc := &service.Service{Cfg: config.Config{BookSwitchResetEnabled: enabled}}
		handler := New(svc, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		routes, ok := handler.(chi.Routes)
		if !ok {
			t.Fatal("router does not implement chi.Routes")
		}
		found := false
		if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			if method == "POST" && route == "/srs/books/{book_id}/switch" {
				found = true
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if found != enabled {
			t.Fatalf("switch route registered = %v, want %v", found, enabled)
		}
	}
}

func TestBookSwitchValidationRunsBeforeRepositoryAccess(t *testing.T) {
	api := &API{
		Svc: &service.Service{Cfg: config.Config{BookSwitchResetEnabled: true}},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	t.Run("invalid book id", func(t *testing.T) {
		w := httptest.NewRecorder()
		api.switchBook(w, switchRequestWithBook("bad!"))
		studyAssertError(t, w, http.StatusBadRequest, 10001)
	})
	t.Run("missing user token", func(t *testing.T) {
		w := httptest.NewRecorder()
		api.switchBook(w, switchRequestWithBook("b_valid"))
		studyAssertError(t, w, http.StatusUnauthorized, 20001)
	})
	t.Run("flag off hides endpoint", func(t *testing.T) {
		api.Svc.Cfg.BookSwitchResetEnabled = false
		w := httptest.NewRecorder()
		api.switchBook(w, switchRequestWithBook("b_valid"))
		studyAssertError(t, w, http.StatusNotFound, 40001)
	})
}

func switchRequestWithBook(bookUID string) *http.Request {
	r := studyRequestWithClaims(http.MethodPost, "/srs/books/"+bookUID+"/switch", "")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("book_id", bookUID)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}
