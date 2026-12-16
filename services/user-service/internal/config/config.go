// Package config loads user-service configuration exclusively from environment.
package config

import (
	"errors"
	"os"
	"strings"
)

type Config struct {
	DatabaseURL string
	ListenAddr  string
	JWKSURL     string
	Issuer      string
	Audience    string
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

// Load requires an explicit database DSN and JWKS URL. It intentionally has
// no default database, signing secret, internal token or legacy auth toggle.
func Load() (Config, error) {
	c := Config{
		DatabaseURL: env("USER_DATABASE_URL", ""),
		ListenAddr:  env("USER_LISTEN_ADDR", ":8002"),
		JWKSURL:     env("USER_AUTH_JWKS_URL", ""),
		Issuer:      env("USER_AUTH_ISSUER", "auth-service"),
		Audience:    env("USER_AUTH_AUDIENCE", "retain-the-word"),
	}
	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "USER_DATABASE_URL")
	}
	if c.JWKSURL == "" {
		missing = append(missing, "USER_AUTH_JWKS_URL")
	}
	if len(missing) > 0 {
		return c, errors.New("missing required configuration: " + strings.Join(missing, ", "))
	}
	return c, nil
}
