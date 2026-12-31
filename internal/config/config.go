package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config contains the process-wide settings. All durations and limits are
// intentionally conservative defaults and can be overridden by environment.
type Config struct {
	ListenAddr                string
	DataDir                   string
	DBPath                    string
	MasterKey                 string
	AdminUsername             string
	AdminPassword             string
	TOTPIssuer                string
	CookieSecure              bool
	Timezone                  *time.Location
	MaxRequestBodyBytes       int64
	MaxUpstreamResponseBytes  int64
	UpstreamResponseHeaderTTL time.Duration
}

func Load() (Config, error) {
	c := Config{
		ListenAddr:                env("LISTEN_ADDR", ":3000"),
		DataDir:                   env("DATA_DIR", "./data"),
		MasterKey:                 strings.TrimSpace(os.Getenv("MASTER_KEY")),
		AdminUsername:             env("ADMIN_USERNAME", "admin"),
		AdminPassword:             os.Getenv("ADMIN_PASSWORD"),
		TOTPIssuer:                env("TOTP_ISSUER", "LLM Gateway"),
		CookieSecure:              true,
		MaxRequestBodyBytes:       64 << 20,
		MaxUpstreamResponseBytes:  64 << 20,
		UpstreamResponseHeaderTTL: 600 * time.Second,
	}
	if v, ok := os.LookupEnv("COOKIE_SECURE"); ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return c, fmt.Errorf("invalid COOKIE_SECURE: %w", err)
		}
		c.CookieSecure = b
	}
	tzName := env("TZ", "Asia/Shanghai")
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return c, fmt.Errorf("invalid TZ %q: %w", tzName, err)
	}
	c.Timezone = loc
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return c, fmt.Errorf("resolve DATA_DIR: %w", err)
	}
	c.DataDir = abs
	c.DBPath = filepath.Join(abs, "gateway.db")

	if c.AdminUsername == "" {
		return c, fmt.Errorf("ADMIN_USERNAME must not be empty")
	}
	if v := strings.TrimSpace(os.Getenv("MAX_REQUEST_BODY_MB")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 512 {
			return c, fmt.Errorf("MAX_REQUEST_BODY_MB must be between 1 and 512")
		}
		c.MaxRequestBodyBytes = n << 20
	}
	if v := strings.TrimSpace(os.Getenv("MAX_UPSTREAM_RESPONSE_MB")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 2048 {
			return c, fmt.Errorf("MAX_UPSTREAM_RESPONSE_MB must be between 1 and 2048")
		}
		c.MaxUpstreamResponseBytes = n << 20
	}
	if v := strings.TrimSpace(os.Getenv("UPSTREAM_RESPONSE_HEADER_TIMEOUT_SECONDS")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 86400 {
			return c, fmt.Errorf("UPSTREAM_RESPONSE_HEADER_TIMEOUT_SECONDS must be between 1 and 86400")
		}
		c.UpstreamResponseHeaderTTL = time.Duration(n) * time.Second
	}
	return c, nil
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}
