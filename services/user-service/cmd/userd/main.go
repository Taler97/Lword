// Command userd is the user-service HTTP entrypoint. It only wires config, the
// pgx store, the JWKS verifier and HTTP serving.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Taler97/retain-the-word/services/user-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/user-service/internal/config"
	"github.com/Taler97/retain-the-word/services/user-service/internal/httpapi"
	"github.com/Taler97/retain-the-word/services/user-service/internal/repo"
	"github.com/Taler97/retain-the-word/services/user-service/internal/service"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		log.Error("user-service configuration invalid", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := repo.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("user-service database pool failed", "error_type", fmt.Sprintf("%T", err))
		os.Exit(1)
	}
	defer store.Close()

	// A cold database must not crash-loop the process: /healthz answers and
	// /readyz reports 503 until the pool is reachable.
	pingCtx, cancelPing := context.WithTimeout(ctx, 2*time.Second)
	if err := store.Ping(pingCtx); err != nil {
		log.Warn("user-service database not ready at startup", "error_type", fmt.Sprintf("%T", err))
	}
	cancelPing()

	verifier := auth.NewVerifier(auth.Options{
		JWKSURL:    cfg.JWKSURL,
		Issuer:     cfg.Issuer,
		Audience:   cfg.Audience,
		ClockSkew:  30 * time.Second,
		HTTPClient: &http.Client{Timeout: 3 * time.Second},
	})
	svc := service.New(store)
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           httpapi.New(svc, verifier, log),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Info("user-service listening", "addr", cfg.ListenAddr)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Warn("user-service shutdown", "error_type", fmt.Sprintf("%T", err))
		}
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("user-service listen failed", "error_type", fmt.Sprintf("%T", err))
			os.Exit(1)
		}
	}
}
