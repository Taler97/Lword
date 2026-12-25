// Package config loads SRS configuration exclusively from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DatabaseURL, ListenAddr                                                     string
	JWKSURL, Issuer, Audience, AuthBaseURL, ClientID, ClientSecret              string
	UserServiceURL, WordServiceURL, TrainServiceURL                             string
	TrainTimeout                                                                time.Duration
	TrainRetries                                                                int
	DefaultTZ                                                                   string
	DefaultDailyRememberLimit                                                   int
	DefaultHintEnabled                                                          bool
	DefaultModelKind                                                            string
	BookSwitchResetEnabled                                                      bool
	WordChecklistEnabled                                                        bool
	InternalBatchLimit, InternalPageSize, SessionReviewLimit, ExportMaxPageSize int
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}
func envInt(key string, def int) (int, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return n, nil
}
func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

func Load() (Config, error) {
	c := Config{}
	c.DatabaseURL = env("SRS_DATABASE_URL", "")
	c.ListenAddr = env("SRS_LISTEN_ADDR", ":8003")
	c.AuthBaseURL = strings.TrimRight(env("SRS_AUTH_BASE_URL", ""), "/")
	c.JWKSURL = env("SRS_AUTH_JWKS_URL", "")
	if c.JWKSURL == "" && c.AuthBaseURL != "" {
		c.JWKSURL = c.AuthBaseURL + "/auth/.well-known/jwks.json"
	}
	c.Issuer = env("SRS_AUTH_ISSUER", "auth-service")
	c.Audience = env("SRS_AUTH_AUDIENCE", "retain-the-word")
	c.ClientID = env("SRS_SERVICE_CLIENT_ID", "")
	c.ClientSecret = env("SRS_SERVICE_CLIENT_SECRET", "")
	c.UserServiceURL = env("SRS_USER_SERVICE_URL", "http://127.0.0.1:8002")
	c.WordServiceURL = env("SRS_WORD_SERVICE_URL", "http://127.0.0.1:3002")
	c.TrainServiceURL = env("SRS_TRAIN_SERVICE_URL", "http://127.0.0.1:8005")
	tm, err := envInt("SRS_TRAIN_TIMEOUT_MS", 300)
	if err != nil {
		return c, err
	}
	c.TrainTimeout = time.Duration(tm) * time.Millisecond
	c.TrainRetries, err = envInt("SRS_TRAIN_RETRIES", 1)
	if err != nil {
		return c, err
	}
	c.DefaultTZ = env("SRS_DEFAULT_TZ", "Asia/Shanghai")
	c.DefaultDailyRememberLimit, err = envInt("SRS_DEFAULT_DAILY_REMEMBER_LIMIT", 20)
	if err != nil {
		return c, err
	}
	c.DefaultHintEnabled = envBool("SRS_DEFAULT_HINT_ENABLED", true)
	c.DefaultModelKind = env("SRS_DEFAULT_MODEL_KIND", "universal")
	c.BookSwitchResetEnabled = envBool("SRS_BOOK_SWITCH_RESET_ENABLED", false)
	c.WordChecklistEnabled = envBool("SRS_WORD_CHECKLIST_ENABLED", false)
	c.InternalBatchLimit, err = envInt("SRS_INTERNAL_BATCH_LIMIT", 2000)
	if err != nil {
		return c, err
	}
	c.InternalPageSize, err = envInt("SRS_INTERNAL_PAGE_SIZE", 500)
	if err != nil {
		return c, err
	}
	c.SessionReviewLimit = 500
	c.ExportMaxPageSize = 1000
	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "SRS_DATABASE_URL")
	}
	if c.JWKSURL == "" {
		missing = append(missing, "SRS_AUTH_JWKS_URL or SRS_AUTH_BASE_URL")
	}
	if c.AuthBaseURL == "" {
		missing = append(missing, "SRS_AUTH_BASE_URL")
	}
	if c.ClientID == "" {
		missing = append(missing, "SRS_SERVICE_CLIENT_ID")
	}
	if c.ClientSecret == "" {
		missing = append(missing, "SRS_SERVICE_CLIENT_SECRET")
	}
	if len(missing) > 0 {
		return c, errors.New("missing required configuration: " + strings.Join(missing, ", "))
	}
	return c, nil
}
