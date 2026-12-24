package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/config"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/httpapi"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/mail"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/service"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/store"
	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
)

func main() {
	if err := run(); err != nil {
		slog.Error("auth-service 启动失败", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	switch strings.ToLower(cfg.LogLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	startCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := store.New(startCtx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Ping(startCtx); err != nil {
		slog.Warn("数据库暂时不可用，服务仍会启动，健康检查将报告 db=false", "err", err)
	}

	tokens, err := token.NewManager(cfg.JWTIssuer, cfg.JWTAudience, cfg.JWTActiveKID, cfg.JWTPrivateKey, cfg.JWTExtraPublicKeys, cfg.ClockSkew)
	if err != nil {
		return err
	}
	svc := service.New(st, tokens, cfg)
	svc.EmailSender = mail.NewResend(cfg.ResendAPIKey, cfg.EmailFrom)
	handler := httpapi.New(svc, tokens)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() {
		slog.Info("auth-service 已启动", "addr", cfg.HTTPAddr, "issuer", tokens.Issuer(), "audience", tokens.Audience())
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		slog.Info("auth-service 已优雅关闭")
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
