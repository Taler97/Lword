// Package httpapi 提供 auth-service 的 chi 路由、鉴权中间件与 JSON 信封。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/id"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/service"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
	"github.com/go-chi/chi/v5"
)

const maxBodyBytes = 64 * 1024

type API struct {
	Svc    *service.Service
	Tokens *token.Manager
}

func New(svc *service.Service, tokens *token.Manager) http.Handler {
	a := &API{Svc: svc, Tokens: tokens}
	r := chi.NewRouter()
	r.Use(a.requestIDMiddleware)
	r.Use(a.recoverMiddleware)
	r.Use(a.accessLogMiddleware)

	r.Route("/auth", func(r chi.Router) {
		r.Get("/healthz", a.handleHealth)
		r.Get("/.well-known/jwks.json", a.handleJWKS)
		r.Post("/email/code", a.handleEmailCode)
		r.Post("/register", a.handleRegister)
		r.Post("/login", a.handleLogin)
		r.Post("/refresh", a.handleRefresh)
		r.Post("/logout", a.handleLogout)
		r.Post("/service-token", a.handleServiceToken)

		r.Group(func(r chi.Router) {
			r.Use(a.userAuthMiddleware)
			r.Post("/logout-all", a.handleLogoutAll)
			r.Post("/change-password", a.handleChangePassword)
			r.Get("/me", a.handleMe)
		})

		r.Group(func(r chi.Router) {
			r.Use(a.serviceAuthMiddleware("auth:introspect"))
			r.Post("/introspect", a.handleIntrospect)
		})
	})
	return r
}

type envelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, envelope{Code: 0, Message: "ok", Data: data})
}

func writeError(w http.ResponseWriter, status, code int, message string) {
	writeJSON(w, status, envelope{Code: code, Message: message, Data: nil})
}

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, 10001, "参数错误")
	case errors.Is(err, service.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, 20001, "邮箱或密码错误")
	case errors.Is(err, service.ErrEmailCodeInvalid):
		writeError(w, http.StatusBadRequest, 20006, "邮箱验证码无效或已过期")
	case errors.Is(err, service.ErrEmailCodeSend):
		slog.Warn("email code delivery failed", "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusServiceUnavailable, 90002, "邮箱验证码暂时无法发送，请稍后再试")
	case errors.Is(err, service.ErrEmailExists):
		writeError(w, http.StatusConflict, 50001, "邮箱已注册")
	case errors.Is(err, service.ErrAccountDisabled):
		writeError(w, http.StatusForbidden, 20004, "账号已禁用")
	case errors.Is(err, service.ErrAccountNotFound):
		writeError(w, http.StatusUnauthorized, 20001, "用户不存在")
	case errors.Is(err, service.ErrRefreshInvalid):
		writeError(w, http.StatusUnauthorized, 20003, "refresh token 无效")
	case errors.Is(err, service.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, 20005, "登录尝试过于频繁，请稍后再试")
	case errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, 30001, "无权限")
	default:
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, 90001, "服务内部错误")
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return service.ErrInvalidInput
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return service.ErrInvalidInput
	}
	return nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (a *API) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid, err := id.Hex(8)
		if err != nil || rid == "" {
			rid = "unknown"
		}
		w.Header().Set("X-Request-Id", rid)
		ctx := context.WithValue(r.Context(), requestIDKey{}, rid)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type requestIDKey struct{}

func (a *API) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered", "method", r.Method, "path", r.URL.Path, "panic", rec)
				writeError(w, http.StatusInternalServerError, 90001, "服务内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (a *API) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		slog.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", r.Context().Value(requestIDKey{}),
		)
	})
}

type claimsKey struct{}

func claimsFrom(r *http.Request) token.Claims {
	c, _ := r.Context().Value(claimsKey{}).(token.Claims)
	return c
}

func bearerToken(r *http.Request) (string, bool) {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return "", false
	}
	parts := strings.SplitN(h, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", false
	}
	return token, true
}

func (a *API) userAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, 20001, "缺少 Authorization: Bearer <token>")
			return
		}
		c, err := a.Tokens.Verify(raw)
		if err != nil {
			if errors.Is(err, token.ErrExpired) {
				writeError(w, http.StatusUnauthorized, 20002, "token 已过期")
			} else {
				writeError(w, http.StatusUnauthorized, 20001, "token 无效")
			}
			return
		}
		if c.TokenUse != token.UserTokenUse {
			writeError(w, http.StatusForbidden, 30001, "token 类型不匹配")
			return
		}
		if _, err := c.UserID(); err != nil {
			writeError(w, http.StatusUnauthorized, 20001, "token 无效")
			return
		}
		ctx := context.WithValue(r.Context(), claimsKey{}, c)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) serviceAuthMiddleware(requiredScope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearerToken(r)
			if !ok {
				writeError(w, http.StatusUnauthorized, 20001, "缺少 Authorization: Bearer <token>")
				return
			}
			c, err := a.Tokens.Verify(raw)
			if err != nil {
				if errors.Is(err, token.ErrExpired) {
					writeError(w, http.StatusUnauthorized, 20002, "token 已过期")
				} else {
					writeError(w, http.StatusUnauthorized, 20001, "token 无效")
				}
				return
			}
			if c.TokenUse != token.ServiceTokenUse || !c.HasScope(requiredScope) {
				writeError(w, http.StatusForbidden, 30001, "无权限")
				return
			}
			ctx := context.WithValue(r.Context(), claimsKey{}, c)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func userIDFrom(r *http.Request) (int64, bool) {
	c := claimsFrom(r)
	userID, err := c.UserID()
	if err != nil {
		return 0, false
	}
	return userID, true
}

func (a *API) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	dbOK := a.Svc.Ping(ctx) == nil
	writeOK(w, map[string]any{"status": "ok", "db": dbOK, "service": "auth-service"})
}

func (a *API) handleJWKS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, a.Tokens.JWKS())
}

func (a *API) handleRegister(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Email     string  `json:"email"`
		Password  string  `json:"password"`
		EmailCode string  `json:"email_code"`
		Nickname  *string `json:"nickname"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	pair, err := a.Svc.Register(r.Context(), req.Email, req.Password, req.EmailCode, req.Nickname)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, pair)
}

func (a *API) handleEmailCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	cooldown, err := a.Svc.SendEmailCode(r.Context(), req.Email)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, struct {
		CooldownSeconds int `json:"cooldown_seconds"`
	}{CooldownSeconds: cooldown})
}

func (a *API) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	pair, err := a.Svc.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, pair)
}

func (a *API) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	pair, err := a.Svc.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, pair)
}

func (a *API) handleLogout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	if err := a.Svc.Logout(r.Context(), req.RefreshToken); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, nil)
}

func (a *API) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFrom(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, 20001, "token 无效")
		return
	}
	if err := a.Svc.LogoutAll(r.Context(), userID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, nil)
}

func (a *API) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFrom(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, 20001, "token 无效")
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	if err := a.Svc.ChangePassword(r.Context(), userID, req.OldPassword, req.NewPassword); err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, nil)
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFrom(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, 20001, "token 无效")
		return
	}
	user, err := a.Svc.Me(r.Context(), userID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, user)
}

func (a *API) handleServiceToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	tok, err := a.Svc.IssueServiceToken(r.Context(), req.ClientID, req.ClientSecret)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, tok)
}

func (a *API) handleIntrospect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeServiceError(w, r, err)
		return
	}
	res, err := a.Svc.Introspect(r.Context(), req.Token)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeOK(w, res)
}
