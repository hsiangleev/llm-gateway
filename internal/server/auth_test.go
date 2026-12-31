package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"llm-gateway/internal/store"
)

func TestAdminAuthenticationLifecycle(t *testing.T) {
	f := newTestFixture(t, nil)

	initial := f.authState()
	if initial.Authenticated || initial.Stage != "none" || initial.TOTPEnabled {
		t.Fatalf("unexpected initial state: %+v", initial)
	}
	if status, _ := f.postJSON("/api/auth/login", map[string]string{"username": testAdminUsername, "password": "wrong"}); status != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", status)
	}

	_ = f.initialAdminSetup()
	if st := f.authState(); !st.Authenticated || st.Stage != store.StageActive || !st.TOTPEnabled || st.RecoveryCodesRemaining != recoveryCodeCount {
		t.Fatalf("unexpected active state: %+v", st)
	}
	if status, _, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusOK {
		t.Fatalf("active admin could not list keys: status %d", status)
	}
	activeState := f.authState()
	if activeState.SessionExpiresAt == nil || activeState.TrustExpiresAt == nil {
		t.Fatalf("missing expiry in %+v", activeState)
	}
	now := time.Now().UnixMilli()
	assertTTL(t, "session", *activeState.SessionExpiresAt-now, activeSessionTTL)
	assertTTL(t, "trust", *activeState.TrustExpiresAt-now, trustedDeviceTTL)
	firstTrustExpiry := *activeState.TrustExpiresAt

	// Normal logout ends the session but deliberately keeps this browser's
	// seven-day TOTP trust.
	status, data := f.postJSON("/api/auth/logout", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("logout status %d: %s", status, data)
	}
	loggedOut := decodeBody[struct {
		State authState `json:"state"`
	}](t, data).State
	if loggedOut.Authenticated || loggedOut.Stage != "none" || loggedOut.TrustExpiresAt == nil || *loggedOut.TrustExpiresAt != firstTrustExpiry {
		t.Fatalf("normal logout did not keep trust: %+v", loggedOut)
	}
	if status, _, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("keys remained accessible after logout: %d", status)
	}

	// Password login inside the trust window skips TOTP and does not extend
	// the original trust expiry.
	status, st, raw := f.login(testAdminPassword)
	if status != http.StatusOK || !st.Authenticated || st.Stage != store.StageActive {
		t.Fatalf("trusted login failed: status=%d state=%+v body=%s", status, st, raw)
	}
	if st.TrustExpiresAt == nil || *st.TrustExpiresAt != firstTrustExpiry {
		t.Fatalf("trusted login changed trust expiry: %+v vs %d", st.TrustExpiresAt, firstTrustExpiry)
	}
	status, data = f.postJSON("/api/auth/logout", map[string]any{})
	if status != http.StatusOK {
		t.Fatal("second logout failed")
	}

	// Expire the trusted device server-side. Re-login must now require TOTP.
	if _, err := f.store.DB().Exec(`UPDATE trusted_devices SET expires_at = ?`, time.Now().Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	status, st, raw = f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP || st.Authenticated || st.TrustExpiresAt != nil {
		t.Fatalf("expired trust did not require TOTP: status=%d state=%+v body=%s", status, st, raw)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("TOTP verify failed: %d %s", status, data)
	}
	active := decodeBody[struct {
		State authState `json:"state"`
	}](t, data).State
	if !active.Authenticated || active.TrustExpiresAt == nil || *active.TrustExpiresAt <= firstTrustExpiry {
		t.Fatalf("verification did not establish a fresh trust window: %+v", active)
	}
	secondTrustExpiry := *active.TrustExpiresAt

	status, data, _ = f.do(http.MethodGet, "/api/auth/devices", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("device list failed: %d %s", status, data)
	}
	devices := decodeBody[struct {
		Devices []deviceResponse `json:"devices"`
	}](t, data).Devices
	if len(devices) != 1 || !devices[0].Current {
		t.Fatalf("unexpected devices: %+v", devices)
	}

	// The distinct "logout and revoke this device" action removes trust too.
	status, data = f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("logout-and-revoke failed: %d %s", status, data)
	}
	revoked := decodeBody[struct {
		State authState `json:"state"`
	}](t, data).State
	if revoked.Authenticated || revoked.TrustExpiresAt != nil {
		t.Fatalf("device trust survived revocation: %+v", revoked)
	}
	status, st, _ = f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("revoked trust did not require TOTP: %+v", st)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("verify after revoke failed: %d %s", status, data)
	}
	postRevokeState := decodeBody[struct {
		State authState `json:"state"`
	}](t, data).State
	if postRevokeState.TrustExpiresAt == nil || *postRevokeState.TrustExpiresAt <= secondTrustExpiry {
		t.Fatalf("new trust window was not created: %+v", postRevokeState)
	}

	// Changing the password revokes every session and trusted device.
	newPassword := "new-admin-password-456"
	body, _ := json.Marshal(map[string]string{"current_password": testAdminPassword, "new_password": newPassword})
	status, data, _ = f.do(http.MethodPut, "/api/auth/password", body, "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("password change failed: %d %s", status, data)
	}
	if status, _, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("session survived password change: %d", status)
	}
	if status, _, _ := f.login(testAdminPassword); status != http.StatusUnauthorized {
		t.Fatalf("old password still accepted: %d", status)
	}
	status, st, _ = f.login(newPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("new password login: status=%d state=%+v", status, st)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("verify after password change failed: %d %s", status, data)
	}

	// "Revoke all devices" logs the current session out as well.
	status, data = f.postJSON("/api/auth/devices/revoke-all", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("revoke all failed: %d %s", status, data)
	}
	noTrust := decodeBody[struct {
		State authState `json:"state"`
	}](t, data).State
	if noTrust.Authenticated || noTrust.TrustExpiresAt != nil {
		t.Fatalf("revoke-all state: %+v", noTrust)
	}
}

func assertTTL(t *testing.T, name string, got int64, want time.Duration) {
	t.Helper()
	wantMS := want.Milliseconds()
	// Allow for clock progression while the request was in flight.
	if got > wantMS || got < wantMS-30_000 {
		t.Fatalf("%s TTL = %dms, want about %dms", name, got, wantMS)
	}
}

func TestRecoveryCodeAndTOTPRebind(t *testing.T) {
	f := newTestFixture(t, nil)
	codes := f.initialAdminSetup()
	oldSecret := f.adminTOTPSecret

	if status, _ := f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{}); status != http.StatusOK {
		t.Fatal("logout-and-revoke failed")
	}
	status, st, _ := f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("expected pending TOTP, got %+v", st)
	}
	status, data := f.postJSON("/api/auth/recovery/verify", map[string]string{"code": codes[0]})
	if status != http.StatusOK {
		t.Fatalf("recovery login failed: %d %s", status, data)
	}
	recovered := decodeBody[struct {
		State authState `json:"state"`
	}](t, data).State
	if !recovered.Authenticated || !recovered.RecoveryLogin {
		t.Fatalf("recovery login not marked: %+v", recovered)
	}

	// A recovery code plus the password starts a TOTP re-bind.
	status, setupRaw := f.postJSON("/api/auth/totp/rebind/start", map[string]string{
		"password": testAdminPassword, "recovery_code": codes[1],
	})
	if status != http.StatusOK {
		t.Fatalf("rebind start failed: %d %s", status, setupRaw)
	}
	setup := decodeBody[setupResponse](t, setupRaw)
	if setup.Secret == "" || setup.Secret == oldSecret {
		t.Fatal("re-bind did not issue a fresh TOTP secret")
	}
	f.adminTOTPSecret = setup.Secret
	status, data = f.postJSON("/api/auth/totp/rebind/confirm", map[string]string{"code": f.totpCode(setup.Secret)})
	if status != http.StatusOK {
		t.Fatalf("rebind confirm failed: %d %s", status, data)
	}
	rebound := decodeBody[struct {
		State         authState `json:"state"`
		RecoveryCodes []string  `json:"recovery_codes"`
	}](t, data)
	if !rebound.State.Authenticated || len(rebound.RecoveryCodes) != recoveryCodeCount {
		t.Fatalf("unexpected rebind response: %+v", rebound)
	}
	newCodes := rebound.RecoveryCodes
	if newCodes[0] == codes[0] || newCodes[1] == codes[1] {
		t.Fatal("recovery codes were not rotated")
	}

	// Old recovery codes are gone after rotation, but the new TOTP works.
	if status, _ := f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{}); status != http.StatusOK {
		t.Fatal("logout failed")
	}
	status, st, _ = f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("expected pending TOTP after rebind logout: %+v", st)
	}
	status, data = f.postJSON("/api/auth/recovery/verify", map[string]string{"code": codes[2]})
	if status != http.StatusUnauthorized {
		t.Fatalf("old recovery code was accepted after rotation: %d %s", status, data)
	}
	status, data = f.postJSON("/api/auth/recovery/verify", map[string]string{"code": newCodes[0]})
	if status != http.StatusOK {
		t.Fatalf("new recovery code rejected: %d %s", status, data)
	}
	if status, _ := f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{}); status != http.StatusOK {
		t.Fatal("logout after recovery failed")
	}
	status, st, _ = f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("expected pending TOTP: %+v", st)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("new TOTP rejected: %d %s", status, data)
	}
}
