package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"llm-gateway/internal/config"
	"llm-gateway/internal/secure"
	"llm-gateway/internal/store"
	"llm-gateway/web"
)

// Version is overridden at build time with -X. Tagged Docker releases inject
// the Git tag (for example "v1.2.3"); local builds show "dev".
var Version = "dev"

type Server struct {
	cfg       config.Config
	store     *store.Store
	cipher    *secure.Cipher
	client    *http.Client
	pwdLimit  *failureLimiter
	totpLimit *failureLimiter
	webauthn  *webauthn.WebAuthn

	// allowPrivateImageHosts is only set in tests so the image proxy can reach
	// httptest servers on loopback addresses.
	allowPrivateImageHosts bool
	playgroundImage        *http.Client
	pricingURL             string
	pricingFXURL           string
	pricingMu              sync.Mutex
}

func New(cfg config.Config, st *store.Store, cipher *secure.Cipher) (*Server, error) {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: cfg.UpstreamResponseHeaderTTL,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	srv := &Server{
		cfg:       cfg,
		store:     st,
		cipher:    cipher,
		client:    client,
		pwdLimit:  newFailureLimiter(10, 15*time.Minute),
		totpLimit: newFailureLimiter(20, 15*time.Minute),
	}
	if cfg.WebAuthnOrigin != "" || cfg.WebAuthnRPID != "" {
		if cfg.WebAuthnOrigin == "" || cfg.WebAuthnRPID == "" {
			return nil, errors.New("WEBAUTHN_ORIGIN and WEBAUTHN_RP_ID must be configured together")
		}
		manager, err := webauthn.New(&webauthn.Config{
			RPID:          cfg.WebAuthnRPID,
			RPDisplayName: cfg.TOTPIssuer,
			RPOrigins:     []string{cfg.WebAuthnOrigin},
			Timeouts: webauthn.TimeoutsConfig{
				Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyCeremonyTTL, TimeoutUVD: passkeyCeremonyTTL},
				Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyCeremonyTTL, TimeoutUVD: passkeyCeremonyTTL},
			},
		})
		if err != nil {
			return nil, fmt.Errorf("configure passkeys: %w", err)
		}
		srv.webauthn = manager
	}
	srv.playgroundImage = srv.newPlaygroundImageClient()
	srv.pricingURL = defaultPricingURL
	srv.pricingFXURL = defaultPricingFXURL
	return srv, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/models", s.handleModels)
	mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("POST /v1/images/generations", s.handleImageGenerations)
	mux.HandleFunc("POST /v1/images/edits", s.handleImageEdits)

	mux.HandleFunc("GET /api/auth/state", s.handleAuthState)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/totp/setup", s.handleTOTPSetupStart)
	mux.HandleFunc("POST /api/auth/totp/setup/confirm", s.handleTOTPSetupConfirm)
	mux.HandleFunc("POST /api/auth/totp/verify", s.handleTOTPVerify)
	mux.HandleFunc("POST /api/auth/recovery/verify", s.handleRecoveryVerify)
	mux.Handle("POST /api/auth/logout", s.active(s.handleLogout))
	mux.Handle("POST /api/auth/logout-and-revoke-device", s.active(s.handleLogoutAndRevokeDevice))
	mux.Handle("GET /api/auth/devices", s.active(s.handleListDevices))
	mux.Handle("POST /api/auth/devices/revoke-all", s.active(s.handleRevokeAllDevices))
	mux.Handle("PUT /api/auth/password", s.active(s.handleChangePassword))
	mux.Handle("POST /api/auth/recovery-codes/regenerate", s.active(s.handleRegenerateRecoveryCodes))
	mux.Handle("POST /api/auth/totp/rebind/start", s.active(s.handleTOTPRebindStart))
	mux.Handle("POST /api/auth/totp/rebind/confirm", s.active(s.handleTOTPRebindConfirm))
	mux.Handle("GET /api/auth/passkeys", s.active(s.handlePasskeysList))
	mux.Handle("POST /api/auth/passkeys/register/begin", s.active(s.handlePasskeyRegisterBegin))
	mux.Handle("POST /api/auth/passkeys/register/complete", s.active(s.handlePasskeyRegisterComplete))
	mux.Handle("PATCH /api/auth/passkeys/{id}", s.active(s.handlePasskeyRename))
	mux.Handle("POST /api/auth/passkeys/{id}/delete", s.active(s.handlePasskeyDelete))
	mux.HandleFunc("POST /api/auth/passkeys/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/auth/passkeys/login/complete", s.handlePasskeyLoginComplete)

	mux.Handle("GET /api/keys", s.active(s.handleKeysList))
	mux.Handle("POST /api/keys", s.active(s.handleKeysCreate))
	mux.Handle("PATCH /api/keys/{id}", s.active(s.handleKeysUpdate))
	mux.Handle("DELETE /api/keys/{id}", s.active(s.handleKeysDelete))
	mux.Handle("POST /api/keys/{id}/reveal", s.active(s.handleKeysReveal))

	mux.Handle("GET /api/channels", s.active(s.handleChannelsList))
	mux.Handle("POST /api/channels", s.active(s.handleChannelsCreate))
	mux.Handle("PATCH /api/channels/{id}", s.active(s.handleChannelsUpdate))
	mux.Handle("DELETE /api/channels/{id}", s.active(s.handleChannelsDelete))
	mux.Handle("GET /api/channels/{id}/models", s.active(s.handleChannelModels))

	mux.Handle("GET /api/routes", s.active(s.handleRoutesList))
	mux.Handle("POST /api/routes", s.active(s.handleRoutesCreate))
	mux.Handle("PATCH /api/routes/{id}", s.active(s.handleRoutesUpdate))
	mux.Handle("DELETE /api/routes/{id}", s.active(s.handleRoutesDelete))

	mux.Handle("GET /api/logs", s.active(s.handleLogsList))
	mux.Handle("GET /api/logs/{id}", s.active(s.handleLogDetail))
	mux.Handle("GET /api/stats", s.active(s.handleStats))
	mux.Handle("GET /api/stats/calendar", s.active(s.handleStatsCalendar))
	mux.Handle("GET /api/usage-imports", s.active(s.handleUsageImportsList))
	mux.Handle("POST /api/usage-imports/usage-badge", s.active(s.handleUsageImportCreate))
	mux.Handle("DELETE /api/usage-imports/{id}", s.active(s.handleUsageImportDelete))
	mux.Handle("GET /api/pricing", s.active(s.handlePricingStatus))
	mux.Handle("GET /api/pricing/models", s.active(s.handlePricingModels))
	mux.Handle("GET /api/pricing/providers", s.active(s.handlePricingProviders))
	mux.Handle("GET /api/pricing/time-rules", s.active(s.handlePricingTimeRulesList))
	mux.Handle("POST /api/pricing/time-rules", s.active(s.handlePricingTimeRuleCreate))
	mux.Handle("PATCH /api/pricing/time-rules/{id}", s.active(s.handlePricingTimeRuleUpdate))
	mux.Handle("DELETE /api/pricing/time-rules/{id}", s.active(s.handlePricingTimeRuleDelete))
	mux.Handle("POST /api/pricing/sync", s.active(s.handlePricingSync))
	mux.Handle("GET /api/playground/image", s.active(s.handlePlaygroundImage))

	mux.HandleFunc("/", s.handleStatic)

	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("unhandled panic", "panic", rec, "path", r.URL.Path, "stack", string(debug.Stack()))
				// If a response has already started, attempting another write
				// would corrupt it. The connection is closed by net/http.
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": Version})
}

func (s *Server) Cleanup(ctx context.Context) {
	now := time.Now()
	s.pwdLimit.cleanup(now)
	s.totpLimit.cleanup(now)
	if err := s.store.CleanupExpired(ctx); err != nil {
		slog.Warn("cleanup expired auth records failed", "error", err)
	}
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Message string `json:"message"`
	Type    string `json:"type,omitempty"`
	Code    string `json:"code,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// writeError emits the common error envelope. The same shape is accepted by
// OpenAI-compatible clients and by the admin dashboard.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Message: message, Type: "invalid_request_error", Code: code}})
}

func writeServerError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "服务器内部错误")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	if limit <= 0 {
		limit = 1 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Reject trailing non-whitespace values. A second Decode must hit EOF.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("请求包含多余的 JSON 内容")
		}
		return err
	}
	return nil
}

func isBodyTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

// readAdminJSON decodes a small admin request and writes the appropriate error
// response itself when decoding fails.
func readAdminJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := decodeJSON(w, r, dst, 1<<20); err != nil {
		if isBodyTooLarge(err) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大")
		} else {
			writeError(w, http.StatusBadRequest, "invalid_request", "请求格式错误")
		}
		return false
	}
	return true
}

func parseID(value string) (int64, bool) {
	var id int64
	if value == "" {
		return 0, false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	if _, err := fmt.Sscanf(value, "%d", &id); err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	clean := path.Clean(r.URL.Path)
	if strings.HasPrefix(clean, "/api") || strings.HasPrefix(clean, "/v1") {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	rel := strings.TrimPrefix(clean, "/")
	if rel == "." || rel == "" {
		rel = "index.html"
	}
	name := "dist/" + rel
	data, err := fs.ReadFile(web.Dist, name)
	if err != nil {
		if strings.HasPrefix(rel, "assets/") || strings.Contains(path.Base(rel), ".") {
			http.NotFound(w, r)
			return
		}
		data, err = fs.ReadFile(web.Dist, "dist/index.html")
		if err != nil {
			http.Error(w, "dashboard not built", http.StatusServiceUnavailable)
			return
		}
		rel = "index.html"
	}
	if rel == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else if strings.HasPrefix(rel, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, rel, time.Time{}, bytes.NewReader(data))
}

// activeHandler is an admin handler that always has a valid 12-hour session.
type activeHandler func(w http.ResponseWriter, r *http.Request, sess *store.Session)

func (s *Server) active(h activeHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.currentSession(r, store.StageActive)
		if sess == nil {
			s.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "admin_auth_required", "请先登录管理后台")
			return
		}
		h(w, r, sess)
	}
}

func (s *Server) currentSession(r *http.Request, stage string) *store.Session {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	sess, err := s.store.GetSessionByTokenHash(r.Context(), secure.SHA256Hex(c.Value))
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("session lookup failed", "error", err)
		}
		return nil
	}
	if sess.ExpiresAt <= time.Now().UnixMilli() {
		_ = s.store.DeleteSession(context.Background(), sess.ID)
		return nil
	}
	if stage != "" && sess.Stage != stage {
		return nil
	}
	return sess
}
