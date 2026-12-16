// Command srsd is the srs-service HTTP entrypoint. It only wires dependencies;
// HTTP semantics live in internal/httpapi and business rules in internal/service.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/config"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/httpapi"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/repo"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/service"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		log.Error("srs-service configuration invalid", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r, err := repo.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("srs-service database pool failed", "err", err)
		os.Exit(1)
	}
	defer r.Close()

	// A cold database must not crash-loop the process: /healthz answers and
	// /readyz reports 503 until the pool is reachable.
	pingCtx, cancelPing := context.WithTimeout(ctx, 2*time.Second)
	if err := r.Ping(pingCtx); err != nil {
		log.Warn("srs-service database not ready at startup", "err", err)
	}
	cancelPing()

	verifier := auth.NewVerifier(auth.Options{
		JWKSURL:    cfg.JWKSURL,
		Issuer:     cfg.Issuer,
		Audience:   cfg.Audience,
		ClockSkew:  30 * time.Second,
		HTTPClient: &http.Client{Timeout: 3 * time.Second},
	})
	tokens := auth.NewTokenClient(cfg.AuthBaseURL+"/auth/service-token", cfg.ClientID, cfg.ClientSecret)
	downstream := clients.New(cfg.UserServiceURL, cfg.WordServiceURL, cfg.TrainServiceURL, tokens)
	downstream.TrainTimeout = cfg.TrainTimeout
	downstream.TrainRetries = cfg.TrainRetries

	svc := service.New(r, downstream, cfg, log)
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
		log.Info("srs-service listening", "addr", cfg.ListenAddr)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Warn("srs-service shutdown", "err", err)
		}
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("srs-service listen failed", "err", err)
			os.Exit(1)
		}
	}
}
