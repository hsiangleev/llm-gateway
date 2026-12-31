package config

import (
	"fmt"
	"net"
	"net/url"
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
	WebAuthnOrigin            string
	WebAuthnRPID              string
	InternalAPIBaseURL        string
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
	origin := strings.TrimSpace(os.Getenv("WEBAUTHN_ORIGIN"))
	rpID := strings.TrimSpace(os.Getenv("WEBAUTHN_RP_ID"))
	if (origin == "") != (rpID == "") {
		return c, fmt.Errorf("WEBAUTHN_ORIGIN and WEBAUTHN_RP_ID must be set together")
	}
	if origin != "" {
		normalizedOrigin, normalizedRPID, err := normalizeWebAuthn(origin, rpID)
		if err != nil {
			return c, err
		}
		c.WebAuthnOrigin = normalizedOrigin
		c.WebAuthnRPID = normalizedRPID
	}
	if v := strings.TrimSpace(os.Getenv("INTERNAL_API_BASE_URL")); v != "" {
		normalized, err := normalizeInternalAPIBaseURL(v)
		if err != nil {
			return c, err
		}
		c.InternalAPIBaseURL = normalized
	}
	return c, nil
}

// normalizeInternalAPIBaseURL prepares the optional LAN API address shown in
// the authenticated dashboard. It is a display value and does not change the
// addresses the gateway listens on.
func normalizeInternalAPIBaseURL(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("INTERNAL_API_BASE_URL must be an absolute http(s) URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("INTERNAL_API_BASE_URL must use http or https")
	}
	if u.User != nil {
		return "", fmt.Errorf("INTERNAL_API_BASE_URL must not contain userinfo")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", fmt.Errorf("INTERNAL_API_BASE_URL must not contain a query or fragment")
	}
	u.Scheme = scheme
	if u.Path == "" || u.Path == "/" {
		u.Path = "/v1"
		u.RawPath = ""
	} else {
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawPath = strings.TrimRight(u.RawPath, "/")
	}
	normalized := u.String()
	if len(normalized) > 2048 {
		return "", fmt.Errorf("INTERNAL_API_BASE_URL is too long")
	}
	return normalized, nil
}

// normalizeWebAuthn validates the fixed administration origin and the RP ID.
// WebAuthn must not infer either value from a request's Host or forwarding
// headers: the console is served through a fixed HTTPS domain.
func normalizeWebAuthn(origin, rpID string) (string, string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN must be an absolute http(s) origin")
	}
	if u.User != nil {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN must not contain userinfo")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN must contain only scheme, host, and optional port")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN is missing a hostname")
	}
	if net.ParseIP(strings.Trim(host, "[]")) != nil {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN must use a domain name, not an IP address")
	}
	if scheme != "https" && !(scheme == "http" && host == "localhost") {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN must use https (http is allowed only for localhost)")
	}
	if !validWebAuthnDomain(host) {
		return "", "", fmt.Errorf("WEBAUTHN_ORIGIN contains an invalid hostname")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("WEBAUTHN_ORIGIN contains an invalid port")
		}
		if (scheme == "https" && n == 443) || (scheme == "http" && n == 80) {
			port = ""
		} else {
			port = strconv.Itoa(n)
		}
	}
	normalizedRPID := strings.ToLower(rpID)
	if normalizedRPID != host {
		return "", "", fmt.Errorf("WEBAUTHN_RP_ID must equal the hostname of WEBAUTHN_ORIGIN")
	}
	authority := host
	if port != "" {
		authority += ":" + port
	}
	return scheme + "://" + authority, normalizedRPID, nil
}

func validWebAuthnDomain(host string) bool {
	if host == "" || len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}
