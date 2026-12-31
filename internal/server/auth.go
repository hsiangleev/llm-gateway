package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"llm-gateway/internal/secure"
	"llm-gateway/internal/store"
)

const (
	sessionCookieName = "gw_session"
	trustCookieName   = "gw_trust"
	sessionCookiePath = "/api"
	trustCookiePath   = "/api/auth"

	pendingSessionTTL = 15 * time.Minute
	activeSessionTTL  = 12 * time.Hour
	trustedDeviceTTL  = 7 * 24 * time.Hour

	maxPendingTOTPFailures = 5
	recoveryCodeCount      = 10
)

type authState struct {
	Authenticated          bool   `json:"authenticated"`
	Stage                  string `json:"stage"`
	Username               string `json:"username,omitempty"`
	Version                string `json:"version"`
	TOTPEnabled            bool   `json:"totp_enabled"`
	PasskeyEnabled         bool   `json:"passkey_enabled"`
	PasskeyLoginAvailable  bool   `json:"passkey_login_available"`
	InternalAPIBaseURL     string `json:"internal_api_base_url,omitempty"`
	SessionExpiresAt       *int64 `json:"session_expires_at,omitempty"`
	TrustExpiresAt         *int64 `json:"trust_expires_at,omitempty"`
	RecoveryCodesRemaining int    `json:"recovery_codes_remaining"`
	RecoveryLogin          bool   `json:"recovery_login,omitempty"`
}

type setupResponse struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauth_url"`
	QRDataURL  string `json:"qr_data_url"`
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expiresAt int64) {
	expires := time.UnixMilli(expiresAt)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     sessionCookiePath,
		Expires:  expires,
		MaxAge:   max(1, int(time.Until(expires).Seconds())),
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     sessionCookiePath,
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) setTrustCookie(w http.ResponseWriter, token string, expiresAt int64) {
	expires := time.UnixMilli(expiresAt)
	http.SetCookie(w, &http.Cookie{
		Name:     trustCookieName,
		Value:    token,
		Path:     trustCookiePath,
		Expires:  expires,
		MaxAge:   max(1, int(time.Until(expires).Seconds())),
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearTrustCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     trustCookieName,
		Value:    "",
		Path:     trustCookiePath,
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) currentTrust(r *http.Request) *store.TrustedDevice {
	c, err := r.Cookie(trustCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	d, err := s.store.GetTrustedDeviceByTokenHash(r.Context(), secure.SHA256Hex(c.Value))
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("trusted device lookup failed", "error", err)
		}
		return nil
	}
	if d.ExpiresAt <= time.Now().UnixMilli() {
		_ = s.store.DeleteTrustedDevice(context.Background(), d.ID)
		return nil
	}
	return d
}

func (s *Server) buildAuthState(ctx context.Context, sess *store.Session, trust *store.TrustedDevice, admin *store.Admin) authState {
	st := authState{Stage: "none", Version: Version}
	if admin != nil {
		st.TOTPEnabled = admin.TOTPEnabled
	}
	if s.webauthn != nil {
		st.PasskeyEnabled = true
		if n, err := s.store.CountWebAuthnCredentials(ctx); err == nil && n > 0 {
			st.PasskeyLoginAvailable = true
		}
	}
	if sess != nil {
		if sess.Stage == store.StageActive {
			st.Authenticated = true
			st.InternalAPIBaseURL = s.cfg.InternalAPIBaseURL
		}
		st.Stage = sess.Stage
		expires := sess.ExpiresAt
		st.SessionExpiresAt = &expires
		st.RecoveryLogin = sess.RecoveryLogin
		if admin != nil {
			st.Username = admin.Username
		}
	}
	if trust != nil && trust.ExpiresAt > time.Now().UnixMilli() {
		expires := trust.ExpiresAt
		st.TrustExpiresAt = &expires
	}
	if admin != nil && admin.TOTPEnabled {
		if n, err := s.store.CountUnusedRecoveryCodes(ctx); err == nil {
			st.RecoveryCodesRemaining = n
		}
	}
	return st
}

func (s *Server) authStateFromRequest(r *http.Request) (authState, error) {
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		return authState{}, err
	}
	sess := s.currentSession(r, "")
	trust := s.currentTrust(r)
	return s.buildAuthState(r.Context(), sess, trust, admin), nil
}

func (s *Server) handleAuthState(w http.ResponseWriter, r *http.Request) {
	st, err := s.authStateFromRequest(r)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	ip := clientIP(r)
	if !s.passwordAttemptAllowed(w, ip, now) {
		return
	}
	var req loginRequest
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	passwordOK, verifyErr := secure.VerifyPassword(admin.PasswordHash, req.Password)
	if verifyErr != nil {
		writeServerError(w, verifyErr)
		return
	}
	usernameOK := subtle.ConstantTimeCompare([]byte(admin.Username), []byte(req.Username)) == 1
	if !usernameOK || !passwordOK {
		s.pwdLimit.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	s.pwdLimit.reset(ip)

	// Replace a session from the same browser. Other active sessions are not
	// touched; this is a single-operator console but multiple browsers may be
	// signed in.
	if old := s.currentSession(r, ""); old != nil {
		_ = s.store.DeleteSession(r.Context(), old.ID)
	}

	trust := s.currentTrust(r)
	if admin.TOTPEnabled && trust != nil {
		_ = s.store.TouchTrustedDevice(r.Context(), trust.ID)
		token, sess, err := s.newSession(r, store.StageActive, activeSessionTTL, false)
		if err != nil {
			writeServerError(w, err)
			return
		}
		s.setSessionCookie(w, token, sess.ExpiresAt)
		st := s.buildAuthState(r.Context(), sess, trust, admin)
		writeJSON(w, http.StatusOK, st)
		return
	}

	stage := store.StagePendingTOTP
	if !admin.TOTPEnabled {
		stage = store.StagePendingSetup
	}
	token, sess, err := s.newSession(r, stage, pendingSessionTTL, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.setSessionCookie(w, token, sess.ExpiresAt)
	st := s.buildAuthState(r.Context(), sess, nil, admin)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) newSession(r *http.Request, stage string, ttl time.Duration, recoveryLogin bool) (string, *store.Session, error) {
	token, err := secure.RandomToken(32)
	if err != nil {
		return "", nil, err
	}
	expires := time.Now().Add(ttl).UnixMilli()
	sess, err := s.store.CreateSession(r.Context(), secure.SHA256Hex(token), stage, expires, recoveryLogin, truncateText(r.UserAgent(), 300), clientIP(r))
	if err != nil {
		return "", nil, err
	}
	return token, sess, nil
}

// issueTrust creates a new seven-day trust record for this browser. Any trust
// token already present on the request is deliberately replaced: this helper is
// only called after a fresh second-factor verification (TOTP, recovery code, or
// passkey) or from a reset flow.
func (s *Server) issueTrust(w http.ResponseWriter, r *http.Request) (*store.TrustedDevice, error) {
	if c, err := r.Cookie(trustCookieName); err == nil && c.Value != "" {
		_ = s.store.DeleteTrustedDeviceByTokenHash(r.Context(), secure.SHA256Hex(c.Value))
	}
	token, err := secure.RandomToken(32)
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(trustedDeviceTTL).UnixMilli()
	device, err := s.store.CreateTrustedDevice(r.Context(), secure.SHA256Hex(token), expires, truncateText(r.UserAgent(), 300), clientIP(r))
	if err != nil {
		return nil, err
	}
	s.setTrustCookie(w, token, device.ExpiresAt)
	return device, nil
}

func (s *Server) completePendingLogin(w http.ResponseWriter, r *http.Request, oldSess *store.Session, recoveryLogin bool) (authState, error) {
	token, sess, err := s.newSession(r, store.StageActive, activeSessionTTL, recoveryLogin)
	if err != nil {
		return authState{}, err
	}
	s.setSessionCookie(w, token, sess.ExpiresAt)
	_ = s.store.DeleteSession(r.Context(), oldSess.ID)
	trust, err := s.issueTrust(w, r)
	if err != nil {
		return authState{}, err
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		return authState{}, err
	}
	return s.buildAuthState(r.Context(), sess, trust, admin), nil
}

func (s *Server) currentPendingSession(r *http.Request, stages ...string) *store.Session {
	sess := s.currentSession(r, "")
	if sess == nil {
		return nil
	}
	for _, stage := range stages {
		if sess.Stage == stage {
			return sess
		}
	}
	return nil
}

func (s *Server) handleTOTPSetupStart(w http.ResponseWriter, r *http.Request) {
	sess := s.currentSession(r, store.StagePendingSetup)
	if sess == nil {
		writeError(w, http.StatusConflict, "pending_setup_required", "请先输入管理员密码")
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	if admin.TOTPEnabled {
		writeError(w, http.StatusConflict, "totp_already_enabled", "TOTP 已启用")
		return
	}
	setup, err := s.prepareTOTPSetup(r.Context(), admin, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, setup)
}

func (s *Server) prepareTOTPSetup(ctx context.Context, admin *store.Admin, forceNew bool) (*setupResponse, error) {
	secret := ""
	if !forceNew && admin.TOTPPendingSecretEnc != "" {
		plain, err := s.cipher.Decrypt(admin.TOTPPendingSecretEnc)
		if err != nil {
			return nil, err
		}
		secret = plain
	}
	if secret == "" {
		newSecret, err := secure.NewTOTPSecret()
		if err != nil {
			return nil, err
		}
		encrypted, err := s.cipher.Encrypt(newSecret)
		if err != nil {
			return nil, err
		}
		if err := s.store.SetTOTPPendingSecret(ctx, encrypted); err != nil {
			return nil, err
		}
		secret = newSecret
	}
	uri := secure.TOTPURI(s.cfg.TOTPIssuer, admin.Username, secret)
	qr, err := secure.TOTPQRDataURL(uri)
	if err != nil {
		return nil, err
	}
	return &setupResponse{Secret: secret, OTPAuthURL: uri, QRDataURL: qr}, nil
}

func (s *Server) handleTOTPSetupConfirm(w http.ResponseWriter, r *http.Request) {
	sess := s.currentSession(r, store.StagePendingSetup)
	if sess == nil {
		writeError(w, http.StatusConflict, "pending_setup_required", "请先输入管理员密码")
		return
	}
	if !s.verifyAttemptAllowed(w, r) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	if admin.TOTPPendingSecretEnc == "" {
		writeError(w, http.StatusConflict, "totp_setup_not_started", "请先获取 TOTP 设置二维码")
		return
	}
	secret, err := s.cipher.Decrypt(admin.TOTPPendingSecretEnc)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !secure.ValidateTOTP(secret, req.Code, time.Now()) {
		s.failPendingVerification(w, r, sess, "TOTP 验证码错误")
		return
	}
	s.totpLimit.reset(clientIP(r))
	codes, hashes, err := newRecoverySet()
	if err != nil {
		writeServerError(w, err)
		return
	}
	if err := s.store.PromoteTOTPAndReplaceRecoveryCodes(r.Context(), hashes); err != nil {
		writeServerError(w, err)
		return
	}
	st, err := s.completePendingLogin(w, r, sess, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": st, "recovery_codes": codes})
}

func newRecoverySet() ([]string, []string, error) {
	codes, err := secure.NewRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, nil, err
	}
	hashes := make([]string, 0, len(codes))
	for _, code := range codes {
		hashes = append(hashes, secure.HashRecoveryCode(code))
	}
	return codes, hashes, nil
}

func (s *Server) handleTOTPVerify(w http.ResponseWriter, r *http.Request) {
	sess := s.currentSession(r, store.StagePendingTOTP)
	if sess == nil {
		writeError(w, http.StatusConflict, "pending_totp_required", "请先输入管理员密码")
		return
	}
	if !s.verifyAttemptAllowed(w, r) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	secret, err := s.cipher.Decrypt(admin.TOTPSecretEnc)
	if err != nil || secret == "" {
		writeServerError(w, errors.New("TOTP secret unavailable"))
		return
	}
	if !secure.ValidateTOTP(secret, req.Code, time.Now()) {
		s.failPendingVerification(w, r, sess, "TOTP 验证码错误")
		return
	}
	s.totpLimit.reset(clientIP(r))
	st, err := s.completePendingLogin(w, r, sess, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleRecoveryVerify(w http.ResponseWriter, r *http.Request) {
	sess := s.currentSession(r, store.StagePendingTOTP)
	if sess == nil {
		writeError(w, http.StatusConflict, "pending_totp_required", "请先输入管理员密码")
		return
	}
	if !s.verifyAttemptAllowed(w, r) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	ok, err := s.store.ConsumeRecoveryCode(r.Context(), secure.HashRecoveryCode(req.Code))
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !ok {
		s.failPendingVerification(w, r, sess, "恢复码无效或已使用")
		return
	}
	s.totpLimit.reset(clientIP(r))
	st, err := s.completePendingLogin(w, r, sess, true)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) failPendingVerification(w http.ResponseWriter, r *http.Request, sess *store.Session, message string) {
	now := time.Now()
	s.totpLimit.fail(clientIP(r), now)
	sess.Failures++
	_ = s.store.SetSessionFailures(context.Background(), sess.ID, sess.Failures)
	if sess.Failures >= maxPendingTOTPFailures {
		_ = s.store.DeleteSession(context.Background(), sess.ID)
		s.clearSessionCookie(w)
		writeError(w, http.StatusUnauthorized, "verification_locked", "验证失败次数过多，请重新登录")
		return
	}
	writeError(w, http.StatusUnauthorized, "invalid_code", message)
}

func (s *Server) passwordAttemptAllowed(w http.ResponseWriter, ip string, now time.Time) bool {
	ok, wait := s.pwdLimit.allow(ip, now)
	if ok {
		return true
	}
	s.writeRateLimited(w, wait, "尝试过于频繁，请稍后再试")
	return false
}

func (s *Server) verifyAttemptAllowed(w http.ResponseWriter, r *http.Request) bool {
	ok, wait := s.totpLimit.allow(clientIP(r), time.Now())
	if ok {
		return true
	}
	s.writeRateLimited(w, wait, "验证尝试过于频繁，请稍后再试")
	return false
}

func (s *Server) writeRateLimited(w http.ResponseWriter, wait time.Duration, message string) {
	seconds := int(wait.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests, "rate_limited", message)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	_ = s.store.DeleteSession(r.Context(), sess.ID)
	s.clearSessionCookie(w)
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	trust := s.currentTrust(r)
	st := s.buildAuthState(r.Context(), nil, trust, admin)
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleLogoutAndRevokeDevice(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	_ = s.store.DeleteSession(r.Context(), sess.ID)
	if trust := s.currentTrust(r); trust != nil {
		_ = s.store.DeleteTrustedDevice(r.Context(), trust.ID)
	}
	s.clearSessionCookie(w)
	s.clearTrustCookie(w)
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	st := s.buildAuthState(r.Context(), nil, nil, admin)
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

type deviceResponse struct {
	ID         int64  `json:"id"`
	CreatedAt  int64  `json:"created_at"`
	ExpiresAt  int64  `json:"expires_at"`
	LastUsedAt int64  `json:"last_used_at"`
	UserAgent  string `json:"user_agent"`
	IP         string `json:"ip"`
	Current    bool   `json:"current"`
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	devices, err := s.store.ListTrustedDevices(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	cur := s.currentTrust(r)
	out := make([]deviceResponse, 0, len(devices))
	now := time.Now().UnixMilli()
	for _, d := range devices {
		if d.ExpiresAt <= now {
			continue
		}
		out = append(out, deviceResponse{ID: d.ID, CreatedAt: d.CreatedAt, ExpiresAt: d.ExpiresAt,
			LastUsedAt: d.LastUsedAt, UserAgent: d.UserAgent, IP: d.IP, Current: cur != nil && cur.ID == d.ID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "session_expires_at": sess.ExpiresAt})
}

func (s *Server) handleRevokeAllDevices(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	if err := s.store.RevokeAllAuth(r.Context()); err != nil {
		writeServerError(w, err)
		return
	}
	s.clearSessionCookie(w)
	s.clearTrustCookie(w)
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	st := s.buildAuthState(r.Context(), nil, nil, admin)
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	now := time.Now()
	ip := clientIP(r)
	if !s.passwordAttemptAllowed(w, ip, now) {
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	ok, err := secure.VerifyPassword(admin.PasswordHash, req.CurrentPassword)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !ok {
		s.pwdLimit.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid_password", "当前密码错误")
		return
	}
	s.pwdLimit.reset(ip)
	if err := secure.ValidatePassword(req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.CurrentPassword), []byte(req.NewPassword)) == 1 {
		writeError(w, http.StatusBadRequest, "same_password", "新密码不能与当前密码相同")
		return
	}
	hash, err := secure.HashPassword(req.NewPassword)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if err := s.store.UpdateAdminPassword(r.Context(), hash); err != nil {
		writeServerError(w, err)
		return
	}
	s.clearSessionCookie(w)
	s.clearTrustCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	now := time.Now()
	ip := clientIP(r)
	if !s.passwordAttemptAllowed(w, ip, now) {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	ok, err := secure.VerifyPassword(admin.PasswordHash, req.Password)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !ok {
		s.pwdLimit.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid_password", "当前密码错误")
		return
	}
	s.pwdLimit.reset(ip)
	codes, hashes, err := newRecoverySet()
	if err != nil {
		writeServerError(w, err)
		return
	}
	if err := s.store.ReplaceRecoveryCodes(r.Context(), hashes); err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Server) handleTOTPRebindStart(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	now := time.Now()
	ip := clientIP(r)
	if !s.passwordAttemptAllowed(w, ip, now) || !s.verifyAttemptAllowed(w, r) {
		return
	}
	var req struct {
		Password     string `json:"password"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	ok, err := secure.VerifyPassword(admin.PasswordHash, req.Password)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !ok {
		s.pwdLimit.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid_password", "当前密码错误")
		return
	}
	consumed, err := s.store.ConsumeRecoveryCode(r.Context(), secure.HashRecoveryCode(req.RecoveryCode))
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !consumed {
		s.totpLimit.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid_recovery_code", "恢复码无效或已使用")
		return
	}
	s.pwdLimit.reset(ip)
	s.totpLimit.reset(ip)
	setup, err := s.prepareTOTPSetup(r.Context(), admin, true)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, setup)
}

func (s *Server) handleTOTPRebindConfirm(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	if !s.verifyAttemptAllowed(w, r) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	if admin.TOTPPendingSecretEnc == "" {
		writeError(w, http.StatusConflict, "totp_setup_not_started", "请先开始重新绑定")
		return
	}
	secret, err := s.cipher.Decrypt(admin.TOTPPendingSecretEnc)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !secure.ValidateTOTP(secret, req.Code, time.Now()) {
		s.totpLimit.fail(clientIP(r), time.Now())
		writeError(w, http.StatusUnauthorized, "invalid_code", "TOTP 验证码错误")
		return
	}
	s.totpLimit.reset(clientIP(r))
	codes, hashes, err := newRecoverySet()
	if err != nil {
		writeServerError(w, err)
		return
	}
	if err := s.store.PromoteTOTPAndReplaceRecoveryCodes(r.Context(), hashes); err != nil {
		writeServerError(w, err)
		return
	}
	// Re-binding is a recovery-sensitive action: invalidate every other
	// browser/session after the new secret is confirmed.
	if err := s.store.RevokeAllAuth(r.Context()); err != nil {
		writeServerError(w, err)
		return
	}
	token, sess, err := s.newSession(r, store.StageActive, activeSessionTTL, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.setSessionCookie(w, token, sess.ExpiresAt)
	trust, err := s.issueTrust(w, r)
	if err != nil {
		writeServerError(w, err)
		return
	}
	admin, err = s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	st := s.buildAuthState(r.Context(), sess, trust, admin)
	writeJSON(w, http.StatusOK, map[string]any{"state": st, "recovery_codes": codes})
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
			return first
		}
	}
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func truncateText(value string, maxRunes int) string {
	r := []rune(value)
	if len(r) <= maxRunes {
		return value
	}
	return string(r[:maxRunes]) + "…"
}
