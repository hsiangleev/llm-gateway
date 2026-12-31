package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"llm-gateway/internal/secure"
	"llm-gateway/internal/store"
)

const (
	passkeyCeremonyTTL   = 5 * time.Minute
	maxPasskeysPerAdmin  = 10
	passkeyNameMaxLength = 64
)

type passkeyUser struct {
	id          []byte
	name        string
	displayName string
	credentials []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.id }
func (u *passkeyUser) WebAuthnName() string                       { return u.name }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

type passkeyRegistrationPayload struct {
	Session webauthn.SessionData `json:"session"`
	Name    string               `json:"name"`
}

type passkeyLoginPayload struct {
	Session webauthn.SessionData `json:"session"`
}

type passkeyResponse struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	CreatedAt      int64  `json:"created_at"`
	LastUsedAt     *int64 `json:"last_used_at,omitempty"`
	BackupEligible bool   `json:"backup_eligible"`
	BackupState    bool   `json:"backup_state"`
}

type passkeyFinishRequest struct {
	CeremonyID string          `json:"ceremony_id"`
	Credential json.RawMessage `json:"credential"`
}

func writePasskeyDisabled(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "passkey_disabled", "通行密钥功能未启用")
}

func validatePasskeyName(value string) (string, error) {
	name, err := validateDisplayName(value, passkeyNameMaxLength)
	if err != nil {
		return "", err
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("名称不能包含控制字符")
	}
	return name, nil
}

func (s *Server) passkeyEnabled() bool {
	return s.webauthn != nil
}

func (s *Server) loadPasskeyUser(ctx context.Context, admin *store.Admin, createHandle bool) (*passkeyUser, error) {
	handle := admin.WebAuthnUserHandle
	if handle == "" {
		if !createHandle {
			return nil, errors.New("administrator WebAuthn user handle is unavailable")
		}
		candidate, err := secure.RandomToken(32)
		if err != nil {
			return nil, err
		}
		handle, err = s.store.EnsureWebAuthnUserHandle(ctx, candidate)
		if err != nil {
			return nil, err
		}
		admin.WebAuthnUserHandle = handle
	}
	userHandle, err := base64.RawURLEncoding.DecodeString(handle)
	if err != nil || len(userHandle) < 16 {
		return nil, errors.New("stored WebAuthn user handle is invalid")
	}
	records, err := s.store.ListWebAuthnCredentials(ctx)
	if err != nil {
		return nil, err
	}
	credentials := make([]webauthn.Credential, 0, len(records))
	for _, record := range records {
		credential, err := s.decryptPasskeyCredential(record)
		if err != nil {
			return nil, err
		}
		credentials = append(credentials, credential)
	}
	return &passkeyUser{
		id:          userHandle,
		name:        admin.Username,
		displayName: admin.Username,
		credentials: credentials,
	}, nil
}

func (s *Server) decryptPasskeyCredential(record store.WebAuthnCredential) (webauthn.Credential, error) {
	plaintext, err := s.cipher.Decrypt(record.CredentialEnc)
	if err != nil {
		return webauthn.Credential{}, fmt.Errorf("decrypt passkey credential %d: %w", record.ID, err)
	}
	var credential webauthn.Credential
	if err := json.Unmarshal([]byte(plaintext), &credential); err != nil {
		return webauthn.Credential{}, fmt.Errorf("decode passkey credential %d: %w", record.ID, err)
	}
	if len(credential.ID) == 0 || base64.RawURLEncoding.EncodeToString(credential.ID) != record.CredentialID {
		return webauthn.Credential{}, fmt.Errorf("passkey credential %d ID does not match its record", record.ID)
	}
	return credential, nil
}

func passkeyResponseFrom(record store.WebAuthnCredential, credential webauthn.Credential) passkeyResponse {
	return passkeyResponse{
		ID:             record.ID,
		Name:           record.Name,
		CreatedAt:      record.CreatedAt,
		LastUsedAt:     record.LastUsedAt,
		BackupEligible: credential.Flags.BackupEligible,
		BackupState:    credential.Flags.BackupState,
	}
}

func (s *Server) handlePasskeysList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	passkeys := make([]passkeyResponse, 0)
	if s.passkeyEnabled() {
		records, err := s.store.ListWebAuthnCredentials(r.Context())
		if err != nil {
			writeServerError(w, err)
			return
		}
		for _, record := range records {
			credential, err := s.decryptPasskeyCredential(record)
			if err != nil {
				writeServerError(w, err)
				return
			}
			passkeys = append(passkeys, passkeyResponseFrom(record, credential))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":      s.passkeyEnabled(),
		"passkeys":     passkeys,
		"max_passkeys": maxPasskeysPerAdmin,
	})
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	if !s.passkeyEnabled() {
		writePasskeyDisabled(w)
		return
	}
	now := time.Now()
	ip := clientIP(r)
	if !s.passwordAttemptAllowed(w, ip, now) {
		return
	}
	var req struct {
		Password string `json:"password"`
		Name     string `json:"name"`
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
	name, err := validatePasskeyName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_name", err.Error())
		return
	}
	count, err := s.store.CountWebAuthnCredentials(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	if count >= maxPasskeysPerAdmin {
		writeError(w, http.StatusConflict, "passkey_limit_reached", fmt.Sprintf("最多添加 %d 个通行密钥", maxPasskeysPerAdmin))
		return
	}
	user, err := s.loadPasskeyUser(r.Context(), admin, true)
	if err != nil {
		writeServerError(w, err)
		return
	}
	exclusions := make([]protocol.CredentialDescriptor, 0, len(user.credentials))
	for i := range user.credentials {
		exclusions = append(exclusions, user.credentials[i].Descriptor())
	}
	creation, session, err := s.webauthn.BeginRegistration(user,
		webauthn.WithExclusions(exclusions),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
	)
	if err != nil {
		writeServerError(w, err)
		return
	}
	ceremonyID, err := s.savePasskeyCeremony(r.Context(), sess.ID, store.WebAuthnPurposeRegister,
		passkeyRegistrationPayload{Session: *session, Name: name})
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ceremony_id": ceremonyID, "options": creation})
}

func (s *Server) savePasskeyCeremony(ctx context.Context, sessionID int64, purpose string, payload any) (string, error) {
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encrypted, err := s.cipher.Encrypt(string(plaintext))
	if err != nil {
		return "", err
	}
	ceremonyID, err := secure.RandomToken(32)
	if err != nil {
		return "", err
	}
	expiresAt := time.Now().Add(passkeyCeremonyTTL).UnixMilli()
	if err := s.store.CreateWebAuthnCeremony(ctx, ceremonyID, sessionID, purpose, encrypted, expiresAt); err != nil {
		return "", err
	}
	return ceremonyID, nil
}

func newWebAuthnFinishRequest(ctx context.Context, raw json.RawMessage) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

func (s *Server) handlePasskeyRegisterComplete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	if !s.passkeyEnabled() {
		writePasskeyDisabled(w)
		return
	}
	var req passkeyFinishRequest
	if !readAdminJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.CeremonyID) == "" || len(bytes.TrimSpace(req.Credential)) == 0 ||
		bytes.Equal(bytes.TrimSpace(req.Credential), []byte("null")) {
		writeError(w, http.StatusBadRequest, "invalid_request", "缺少通行密钥注册信息")
		return
	}
	encryptedPayload, ok, err := s.store.ConsumeWebAuthnCeremony(r.Context(), req.CeremonyID, sess.ID, store.WebAuthnPurposeRegister)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusConflict, "passkey_registration_expired", "添加通行密钥的请求已过期，请重试")
		return
	}
	plaintext, err := s.cipher.Decrypt(encryptedPayload)
	if err != nil {
		writeServerError(w, err)
		return
	}
	var payload passkeyRegistrationPayload
	if err := json.Unmarshal([]byte(plaintext), &payload); err != nil {
		writeServerError(w, fmt.Errorf("decode passkey registration ceremony: %w", err))
		return
	}
	if !payload.Session.Expires.IsZero() && payload.Session.Expires.Before(time.Now()) {
		writeError(w, http.StatusConflict, "passkey_registration_expired", "添加通行密钥的请求已过期，请重试")
		return
	}
	name, err := validatePasskeyName(payload.Name)
	if err != nil {
		writeServerError(w, fmt.Errorf("stored passkey name is invalid: %w", err))
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	user, err := s.loadPasskeyUser(r.Context(), admin, true)
	if err != nil {
		writeServerError(w, err)
		return
	}
	finishRequest, err := newWebAuthnFinishRequest(r.Context(), req.Credential)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "通行密钥注册信息格式错误")
		return
	}
	credential, err := s.webauthn.FinishRegistration(user, payload.Session, finishRequest)
	if err != nil {
		slog.Warn("passkey registration verification failed", "error", err)
		writeError(w, http.StatusBadRequest, "passkey_registration_failed", "通行密钥注册验证失败，请重试")
		return
	}
	if !credential.Flags.UserVerified {
		writeError(w, http.StatusBadRequest, "passkey_verification_required", "通行密钥未完成用户验证，请重试")
		return
	}
	credentialID := base64.RawURLEncoding.EncodeToString(credential.ID)
	if credentialID == "" {
		writeServerError(w, errors.New("passkey credential ID is empty"))
		return
	}
	plainCredential, err := json.Marshal(credential)
	if err != nil {
		writeServerError(w, err)
		return
	}
	encryptedCredential, err := s.cipher.Encrypt(string(plainCredential))
	if err != nil {
		writeServerError(w, err)
		return
	}
	record, err := s.store.CreateWebAuthnCredential(r.Context(), credentialID, name, encryptedCredential, maxPasskeysPerAdmin)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrWebAuthnCredentialLimit):
			writeError(w, http.StatusConflict, "passkey_limit_reached", fmt.Sprintf("最多添加 %d 个通行密钥", maxPasskeysPerAdmin))
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, "passkey_already_registered", "该通行密钥已经注册")
		default:
			writeServerError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": passkeyResponseFrom(*record, *credential)})
}

func (s *Server) handlePasskeyRename(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	if !s.passkeyEnabled() {
		writePasskeyDisabled(w)
		return
	}
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	name, err := validatePasskeyName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_name", err.Error())
		return
	}
	updated, err := s.store.UpdateWebAuthnCredentialName(r.Context(), id, name)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !updated {
		writeError(w, http.StatusNotFound, "not_found", "通行密钥不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	if !s.passkeyEnabled() {
		writePasskeyDisabled(w)
		return
	}
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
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
	passwordOK, err := secure.VerifyPassword(admin.PasswordHash, req.Password)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !passwordOK {
		s.pwdLimit.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid_password", "当前密码错误")
		return
	}
	s.pwdLimit.reset(ip)
	deleted, err := s.store.DeleteWebAuthnCredential(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "not_found", "通行密钥不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.passkeyEnabled() {
		writePasskeyDisabled(w)
		return
	}
	sess := s.currentSession(r, store.StagePendingTOTP)
	if sess == nil {
		writeError(w, http.StatusConflict, "pending_totp_required", "请先输入管理员密码")
		return
	}
	if !s.verifyAttemptAllowed(w, r) {
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	user, err := s.loadPasskeyUser(r.Context(), admin, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if len(user.credentials) == 0 {
		writeError(w, http.StatusConflict, "passkey_not_registered", "尚未添加通行密钥，请使用 TOTP 或恢复码")
		return
	}
	assertion, session, err := s.webauthn.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		writeServerError(w, err)
		return
	}
	ceremonyID, err := s.savePasskeyCeremony(r.Context(), sess.ID, store.WebAuthnPurposeLogin,
		passkeyLoginPayload{Session: *session})
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ceremony_id": ceremonyID, "options": assertion})
}

func (s *Server) handlePasskeyLoginComplete(w http.ResponseWriter, r *http.Request) {
	if !s.passkeyEnabled() {
		writePasskeyDisabled(w)
		return
	}
	sess := s.currentSession(r, store.StagePendingTOTP)
	if sess == nil {
		writeError(w, http.StatusConflict, "pending_totp_required", "请先输入管理员密码")
		return
	}
	if !s.verifyAttemptAllowed(w, r) {
		return
	}
	var req passkeyFinishRequest
	if !readAdminJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.CeremonyID) == "" || len(bytes.TrimSpace(req.Credential)) == 0 ||
		bytes.Equal(bytes.TrimSpace(req.Credential), []byte("null")) {
		writeError(w, http.StatusBadRequest, "invalid_request", "缺少通行密钥验证信息")
		return
	}
	encryptedPayload, ok, err := s.store.ConsumeWebAuthnCeremony(r.Context(), req.CeremonyID, sess.ID, store.WebAuthnPurposeLogin)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !ok {
		s.failPendingVerification(w, r, sess, "通行密钥验证已过期或无效，请重试")
		return
	}
	plaintext, err := s.cipher.Decrypt(encryptedPayload)
	if err != nil {
		writeServerError(w, err)
		return
	}
	var payload passkeyLoginPayload
	if err := json.Unmarshal([]byte(plaintext), &payload); err != nil {
		writeServerError(w, fmt.Errorf("decode passkey login ceremony: %w", err))
		return
	}
	admin, err := s.store.GetAdmin(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	user, err := s.loadPasskeyUser(r.Context(), admin, false)
	if err != nil {
		writeServerError(w, err)
		return
	}
	finishRequest, err := newWebAuthnFinishRequest(r.Context(), req.Credential)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "通行密钥验证信息格式错误")
		return
	}
	updated, err := s.webauthn.FinishLogin(user, payload.Session, finishRequest)
	if err != nil {
		slog.Warn("passkey login verification failed", "error", err)
		s.failPendingVerification(w, r, sess, "通行密钥验证失败，请重试")
		return
	}
	if updated.Authenticator.CloneWarning {
		slog.Warn("passkey signature counter regression rejected")
		s.failPendingVerification(w, r, sess, "通行密钥签名计数器异常，验证已被拒绝")
		return
	}
	credentialID := base64.RawURLEncoding.EncodeToString(updated.ID)
	plainCredential, err := json.Marshal(updated)
	if err != nil {
		writeServerError(w, err)
		return
	}
	encryptedCredential, err := s.cipher.Encrypt(string(plainCredential))
	if err != nil {
		writeServerError(w, err)
		return
	}
	persisted, err := s.store.UpdateWebAuthnCredentialUse(r.Context(), credentialID, encryptedCredential)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !persisted {
		writeServerError(w, errors.New("verified passkey credential no longer exists"))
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
