// Package httpapi exposes the SRS HTTP contract and verifies auth-service tokens.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/service"
)

type API struct {
	Svc      *service.Service
	Verifier *auth.Verifier
	Log      *slog.Logger
}

type claimsCtxKey struct{}

type envelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func writeEnvelope(w http.ResponseWriter, status, code int, message string, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{Code: code, Message: message, Data: data})
}
func writeOK(w http.ResponseWriter, data any) { writeEnvelope(w, http.StatusOK, 0, "ok", data) }

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *errs.E
	if errors.As(err, &apiErr) {
		status := apiErr.HTTP
		if status == 0 {
			status = 500
		}
		writeEnvelope(w, status, apiErr.Code, apiErr.Msg, nil)
		return
	}
	var dep *clients.DependencyError
	if errors.As(err, &dep) {
		a.Log.Warn("upstream dependency unavailable", "service", dep.Service, "status", dep.Status, "path", r.URL.Path, "detail", dep.Message)
		writeEnvelope(w, http.StatusBadGateway, errs.Internal, "依赖服务暂不可用", nil)
		return
	}
	a.Log.Error("request failed", "path", r.URL.Path, "err", err)
	writeEnvelope(w, http.StatusInternalServerError, errs.Internal, "服务内部错误", nil)
}

func bearerToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) < 7 || !strings.EqualFold(h[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

func (a *API) userAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, verr := a.Verifier.Verify(r.Context(), bearerToken(r), "user", "")
		if verr != nil {
			writeEnvelope(w, verr.HTTP, verr.Code, verr.Message, nil)
			return
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey{}, claims)
		ctx = service.WithTimezone(ctx, r.Header.Get("X-User-TZ"))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) serviceAuth(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, verr := a.Verifier.Verify(r.Context(), bearerToken(r), "service", scope)
			if verr != nil {
				writeEnvelope(w, verr.HTTP, verr.Code, verr.Message, nil)
				return
			}
			ctx := context.WithValue(r.Context(), claimsCtxKey{}, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func claimsFrom(ctx context.Context) *auth.Claims {
	c, _ := ctx.Value(claimsCtxKey{}).(*auth.Claims)
	return c
}
func currentUserID(r *http.Request) int64 {
	if c := claimsFrom(r.Context()); c != nil {
		return c.UserID
	}
	return 0
}

func (a *API) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				a.Log.Error("handler panic", "path", r.URL.Path, "panic", rec)
				writeEnvelope(w, http.StatusInternalServerError, errs.Internal, "服务内部错误", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, optional bool) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(dst)
	if err == io.EOF {
		if optional {
			return nil
		}
		return errs.Paramf("缺少请求体")
	}
	if err != nil {
		return errs.Paramf("请求体不是有效 JSON")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errs.Paramf("请求体必须是单个 JSON 对象")
	}
	return nil
}

// decodeJSONStrict is used by the unified study action endpoints: they accept
// exactly the documented fields and do not silently ignore e.g. rating or
// hint_level aliases sent by an old client.
func decodeJSONStrict(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errs.Paramf("请求体不是有效的学习动作 JSON，或包含不支持的字段")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errs.Paramf("请求体必须是单个 JSON 对象")
	}
	return nil
}

func New(svc *service.Service, verifier *auth.Verifier, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	a := &API{Svc: svc, Verifier: verifier, Log: log}
	r := chi.NewRouter()
	r.Use(a.recoverPanic)
	r.Get("/healthz", a.healthz)
	r.Get("/readyz", a.readyz)
	r.Route("/srs", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(a.userAuth)
			r.Get("/books", a.listBooks)
			r.Get("/books/{book_id}", a.bookDetail)
			r.Post("/books/{book_id}/join", a.joinBook)
			if svc != nil && svc.Cfg.BookSwitchResetEnabled {
				r.Post("/books/{book_id}/switch", a.switchBook)
			}
			r.Get("/today", a.today)
			r.Post("/study/enter", a.studyEnter)
			r.Post("/study/answer", a.studyAnswer)
			r.Post("/study/next", a.studyNext)
			r.Get("/quick-known", a.quickKnownList)
			r.Post("/quick-known/{word_id}/restore", a.quickKnownRestore)
			r.Get("/word-checklist", a.wordChecklist)
			r.Post("/word-checklist/complete", a.wordChecklistComplete)
			r.Post("/word-checklist/skip", a.wordChecklistSkip)
			r.Get("/state/{word_id}", a.state)
			r.Get("/streak", a.streak)
			r.Get("/notebook", a.notebookList)
			r.Post("/notebook/add", a.notebookAdd)
			r.Delete("/notebook/{word_id}", a.notebookRemove)
		})
		r.With(a.serviceAuth("srs:states:read")).Post("/internal/states/batch", a.internalStatesBatch)
		r.With(a.serviceAuth("srs:states:read")).Get("/internal/states/{user_id}", a.internalStates)
		r.With(a.serviceAuth("srs:reviews:export")).Get("/internal/reviews/export", a.internalExport)
		r.With(a.serviceAuth("srs:attempts:export")).Get("/internal/study-attempts/export", a.internalStudyAttemptsExport)
		r.With(a.serviceAuth("srs:notebook:write")).Post("/internal/notebook/add", a.internalNotebookAdd)
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(w, 404, errs.NotFound, "接口不存在", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(w, 405, errs.NotFound, "方法不允许", nil)
	})
	return r
}
