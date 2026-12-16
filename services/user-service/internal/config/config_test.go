package config

import (
	"strings"
	"testing"
)

func clearUserEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"USER_DATABASE_URL", "USER_LISTEN_ADDR", "USER_AUTH_JWKS_URL",
		"USER_AUTH_ISSUER", "USER_AUTH_AUDIENCE",
	} {
		t.Setenv(k, "")
	}
}

func TestLoadMissingRequired(t *testing.T) {
	clearUserEnv(t)
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "USER_DATABASE_URL") || !strings.Contains(err.Error(), "USER_AUTH_JWKS_URL") {
		t.Fatalf("Load() error = %v, want both required env names", err)
	}

	t.Setenv("USER_DATABASE_URL", "postgres://user:pass@db.invalid/svc_user")
	_, err = Load()
	if err == nil || strings.Contains(err.Error(), "USER_DATABASE_URL") || !strings.Contains(err.Error(), "USER_AUTH_JWKS_URL") {
		t.Fatalf("Load() error = %v, want only missing JWKS URL", err)
	}

	t.Setenv("USER_AUTH_JWKS_URL", "http://auth.invalid/auth/.well-known/jwks.json")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8002" || cfg.Issuer != "auth-service" || cfg.Audience != "retain-the-word" {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestLoadTrimsAndOverrides(t *testing.T) {
	clearUserEnv(t)
	t.Setenv("USER_DATABASE_URL", "  postgres://user:pass@db.invalid/svc_user  ")
	t.Setenv("USER_LISTEN_ADDR", " 127.0.0.1:18002 ")
	t.Setenv("USER_AUTH_JWKS_URL", " http://auth.invalid/jwks.json ")
	t.Setenv("USER_AUTH_ISSUER", " issuer-test ")
	t.Setenv("USER_AUTH_AUDIENCE", " audience-test ")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != "postgres://user:pass@db.invalid/svc_user" ||
		cfg.ListenAddr != "127.0.0.1:18002" ||
		cfg.JWKSURL != "http://auth.invalid/jwks.json" ||
		cfg.Issuer != "issuer-test" || cfg.Audience != "audience-test" {
		t.Fatalf("Load() = %+v", cfg)
	}
}
