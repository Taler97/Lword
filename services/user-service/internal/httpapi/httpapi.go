// Package httpapi exposes the user-service HTTP contract and verifies auth-service tokens.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Taler97/retain-the-word/services/user-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/user-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/user-service/internal/repo"
	"github.com/Taler97/retain-the-word/services/user-service/internal/service"
)

type API struct {
	Svc      *service.Service
	Verifier *auth.Verifier
	Log      *slog.Logger
}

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
			status = http.StatusInternalServerError
		}
		writeEnvelope(w, status, apiErr.Code, apiErr.Msg, nil)
		return
	}
	// Never log the raw database error: pgx may include connection details.
	a.Log.Error("request failed", "path", r.URL.Path, "error_type", fmt.Sprintf("%T", err))
	writeEnvelope(w, http.StatusInternalServerError, errs.Internal, "服务内部错误", nil)
}

func bearerToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) < 7 || !strings.EqualFold(h[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

type claimsCtxKey struct{}

func (a *API) userAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, verr := a.Verifier.Verify(r.Context(), bearerToken(r), "user", "")
		if verr != nil {
			a.fail(w, r, verr)
			return
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey{}, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) serviceAuth(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, verr := a.Verifier.Verify(r.Context(), bearerToken(r), "service", scope)
			if verr != nil {
				a.fail(w, r, verr)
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
				a.Log.Error("handler panic", "path", r.URL.Path)
				writeEnvelope(w, http.StatusInternalServerError, errs.Internal, "服务内部错误", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, *errs.E) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, errs.Paramf("请求体过大")
		}
		return nil, errs.Paramf("读取请求体失败")
	}
	return body, nil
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
	r.Route("/users", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(a.userAuth)
			r.Get("/me/settings", a.getSettings)
			r.Put("/me/settings", a.putSettings)
			r.Get("/me/fsrs-model-status", a.fsrsStatus)
		})
		r.With(a.serviceAuth("users:settings:read")).Get("/internal/settings/{user_id}", a.internalGetSettings)
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(w, http.StatusNotFound, errs.NotFound, "接口不存在", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(w, http.StatusMethodNotAllowed, errs.NotFound, "方法不允许", nil)
	})
	return r
}

type settingsResponse struct {
	DailyRememberLimit int     `json:"daily_remember_limit"`
	CurrentBookUID     *string `json:"current_book_uid"`
	AutoPopupDiscern   bool    `json:"auto_popup_discern"`
	HintEnabled        bool    `json:"hint_enabled"`
	FSRSModelKind      string  `json:"fsrs_model_kind"`
	UpdatedAt          string  `json:"updated_at"`
}

func toSettingsResponse(s repo.Settings) settingsResponse {
	return settingsResponse{
		DailyRememberLimit: s.DailyRememberLimit, CurrentBookUID: s.CurrentBookUID,
		AutoPopupDiscern: s.AutoPopupDiscern, HintEnabled: s.HintEnabled,
		FSRSModelKind: s.FSRSModelKind, UpdatedAt: s.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
}

func (a *API) healthz(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]any{"status": "ok", "service": "user-service"})
}

func (a *API) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.Svc.Ping(ctx); err != nil {
		a.Log.Warn("readyz database ping failed", "error_type", fmt.Sprintf("%T", err))
		writeEnvelope(w, http.StatusServiceUnavailable, errs.Unavailable, "数据库未就绪", nil)
		return
	}
	writeOK(w, map[string]any{"status": "ready"})
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := a.Svc.Settings(r.Context(), currentUserID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, toSettingsResponse(s))
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	body, perr := readBody(w, r)
	if perr != nil {
		a.fail(w, r, perr)
		return
	}
	patch, perr := service.ParseSettingsPatch(body)
	if perr != nil {
		a.fail(w, r, perr)
		return
	}
	s, err := a.Svc.UpdateSettings(r.Context(), currentUserID(r), patch)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, toSettingsResponse(s))
}

type trainingStatus struct {
	Status        string  `json:"status"`
	ParamsVersion *string `json:"params_version"`
}
type fsrsStatusResponse struct {
	ModelKind string         `json:"model_kind"`
	Training  trainingStatus `json:"training"`
}

func (a *API) fsrsStatus(w http.ResponseWriter, r *http.Request) {
	s, err := a.Svc.FSRSStatus(r.Context(), currentUserID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, fsrsStatusResponse{ModelKind: s.FSRSModelKind, Training: trainingStatus{Status: "not_started", ParamsVersion: nil}})
}

func parsePositiveUserID(raw string) (int64, *errs.E) {
	if raw == "" {
		return 0, errs.Paramf("user_id 必须为正整数")
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, errs.Paramf("user_id 必须为正整数")
		}
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, errs.Paramf("user_id 必须为正整数")
	}
	return id, nil
}

func (a *API) internalGetSettings(w http.ResponseWriter, r *http.Request) {
	id, perr := parsePositiveUserID(chi.URLParam(r, "user_id"))
	if perr != nil {
		a.fail(w, r, perr)
		return
	}
	s, err := a.Svc.Settings(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeOK(w, toSettingsResponse(s))
}
