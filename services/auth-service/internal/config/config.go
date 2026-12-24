// Package config 读取 auth-service 环境变量并在启动时校验。
package config

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Taler97/retain-the-word/services/auth-service/internal/token"
)

type Config struct {
	DatabaseURL        string
	HTTPAddr           string
	JWTIssuer          string
	JWTAudience        string
	JWTActiveKID       string
	JWTPrivateKey      ed25519.PrivateKey
	JWTExtraPublicKeys map[string]ed25519.PublicKey
	AccessTTL          time.Duration
	RefreshTTL         time.Duration
	ServiceTokenTTL    time.Duration
	LoginMaxFailures   int
	LoginLockDuration  time.Duration
	ClockSkew          time.Duration
	DBMaxConns         int32
	LogLevel           string

	// 邮箱验证码注册（Resend）。密钥只从环境变量读取，不进入日志或默认配置文件。
	ResendAPIKey         string
	EmailFrom            string
	EmailCodePepper      string
	EmailCodeTTL         time.Duration
	EmailCodeCooldown    time.Duration
	EmailCodeMaxAttempts int
	EmailCodeHourlyLimit int
}

func env(name, def string) string {
	return strings.TrimSpace(os.Getenv(name))
}

func envOr(name, def string) string {
	if v := env(name, ""); v != "" {
		return v
	}
	return def
}

func envInt(name string, def int) (int, error) {
	raw := env(name, "")
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s 不是整数", name)
	}
	return v, nil
}

// Load 读取配置；必填项缺失或密钥非法时返回错误。
func Load() (Config, error) {
	var cfg Config
	cfg.DatabaseURL = env("AUTH_DATABASE_URL", "")
	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("AUTH_DATABASE_URL 未配置")
	}
	cfg.HTTPAddr = envOr("AUTH_HTTP_ADDR", ":8001")
	cfg.JWTIssuer = envOr("AUTH_JWT_ISSUER", "auth-service")
	cfg.JWTAudience = envOr("AUTH_JWT_AUDIENCE", "retain-the-word")
	cfg.JWTActiveKID = env("AUTH_JWT_ACTIVE_KID", "")
	if cfg.JWTActiveKID == "" {
		return cfg, fmt.Errorf("AUTH_JWT_ACTIVE_KID 未配置")
	}
	privText := env("AUTH_JWT_PRIVATE_KEY", "")
	if privText == "" {
		return cfg, fmt.Errorf("AUTH_JWT_PRIVATE_KEY 未配置")
	}
	priv, err := token.DecodeEd25519Seed(privText)
	if err != nil {
		return cfg, fmt.Errorf("AUTH_JWT_PRIVATE_KEY 非法: %w", err)
	}
	cfg.JWTPrivateKey = priv
	cfg.JWTExtraPublicKeys = map[string]ed25519.PublicKey{}
	if extra := env("AUTH_JWT_EXTRA_PUBLIC_KEYS", ""); extra != "" {
		var raw map[string]string
		if err := json.Unmarshal([]byte(extra), &raw); err != nil {
			return cfg, fmt.Errorf("AUTH_JWT_EXTRA_PUBLIC_KEYS 不是合法 JSON 对象: %w", err)
		}
		for kid, text := range raw {
			pub, err := token.DecodeEd25519Public(text)
			if err != nil {
				return cfg, fmt.Errorf("AUTH_JWT_EXTRA_PUBLIC_KEYS[%s] 非法: %w", kid, err)
			}
			cfg.JWTExtraPublicKeys[kid] = pub
		}
	}
	access, err := envInt("AUTH_ACCESS_TTL_SECONDS", 900)
	if err != nil {
		return cfg, err
	}
	refresh, err := envInt("AUTH_REFRESH_TTL_SECONDS", 30*24*3600)
	if err != nil {
		return cfg, err
	}
	svcTTL, err := envInt("AUTH_SERVICE_TOKEN_TTL_SECONDS", 900)
	if err != nil {
		return cfg, err
	}
	maxFail, err := envInt("AUTH_LOGIN_MAX_FAILURES", 5)
	if err != nil {
		return cfg, err
	}
	lockSec, err := envInt("AUTH_LOGIN_LOCK_SECONDS", 900)
	if err != nil {
		return cfg, err
	}
	skewSec, err := envInt("AUTH_CLOCK_SKEW_SECONDS", 30)
	if err != nil {
		return cfg, err
	}
	maxConns, err := envInt("AUTH_DB_MAX_CONNS", 10)
	if err != nil {
		return cfg, err
	}
	if access <= 0 || refresh <= 0 || svcTTL <= 0 || maxFail <= 0 || lockSec <= 0 || maxConns <= 0 || skewSec < 0 {
		return cfg, fmt.Errorf("TTL/阈值/连接数配置必须为正数")
	}
	cfg.AccessTTL = time.Duration(access) * time.Second
	cfg.RefreshTTL = time.Duration(refresh) * time.Second
	cfg.ServiceTokenTTL = time.Duration(svcTTL) * time.Second
	cfg.LoginMaxFailures = maxFail
	cfg.LoginLockDuration = time.Duration(lockSec) * time.Second
	cfg.ClockSkew = time.Duration(skewSec) * time.Second
	cfg.DBMaxConns = int32(maxConns)
	cfg.LogLevel = strings.ToLower(envOr("AUTH_LOG_LEVEL", "info"))

	cfg.ResendAPIKey = env("AUTH_RESEND_API_KEY", "")
	cfg.EmailFrom = env("AUTH_EMAIL_FROM", "")
	cfg.EmailCodePepper = env("AUTH_EMAIL_CODE_PEPPER", "")
	if cfg.ResendAPIKey == "" {
		return cfg, fmt.Errorf("AUTH_RESEND_API_KEY 未配置")
	}
	if cfg.EmailFrom == "" {
		return cfg, fmt.Errorf("AUTH_EMAIL_FROM 未配置")
	}
	if len(cfg.EmailCodePepper) < 32 {
		return cfg, fmt.Errorf("AUTH_EMAIL_CODE_PEPPER 至少需要 32 个字符")
	}
	emailCodeTTL, err := envInt("AUTH_EMAIL_CODE_TTL_SECONDS", 600)
	if err != nil {
		return cfg, err
	}
	emailCodeCooldown, err := envInt("AUTH_EMAIL_CODE_COOLDOWN_SECONDS", 60)
	if err != nil {
		return cfg, err
	}
	emailCodeMaxAttempts, err := envInt("AUTH_EMAIL_CODE_MAX_ATTEMPTS", 5)
	if err != nil {
		return cfg, err
	}
	emailCodeHourlyLimit, err := envInt("AUTH_EMAIL_CODE_HOURLY_LIMIT", 5)
	if err != nil {
		return cfg, err
	}
	if emailCodeTTL <= 0 || emailCodeCooldown <= 0 || emailCodeMaxAttempts <= 0 || emailCodeHourlyLimit <= 0 {
		return cfg, fmt.Errorf("邮箱验证码 TTL/冷却/次数/额度配置必须为正数")
	}
	cfg.EmailCodeTTL = time.Duration(emailCodeTTL) * time.Second
	cfg.EmailCodeCooldown = time.Duration(emailCodeCooldown) * time.Second
	cfg.EmailCodeMaxAttempts = emailCodeMaxAttempts
	cfg.EmailCodeHourlyLimit = emailCodeHourlyLimit
	return cfg, nil
}
