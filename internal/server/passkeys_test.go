package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/go-webauthn/webauthn/webauthn"

	"llm-gateway/internal/config"
	"llm-gateway/internal/store"
)

type testPasskeyBeginResponse struct {
	CeremonyID string `json:"ceremony_id"`
	Options    struct {
		PublicKey struct {
			Challenge      string `json:"challenge"`
			Timeout        int    `json:"timeout"`
			RelyingPartyID string `json:"rpId"`
			RelyingParty   struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"rp"`
			User struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				DisplayName string `json:"displayName"`
			} `json:"user"`
			ExcludeCredentials []struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"excludeCredentials"`
			AllowCredentials []struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"allowCredentials"`
			AuthenticatorSelection struct {
				ResidentKey      string `json:"residentKey"`
				UserVerification string `json:"userVerification"`
			} `json:"authenticatorSelection"`
			UserVerification string `json:"userVerification"`
		} `json:"publicKey"`
	} `json:"options"`
}

func testErrorCode(t *testing.T, data []byte) string {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("decode error response: %v (%s)", err, data)
	}
	return body.Error.Code
}

func insertFakePasskey(t *testing.T, f *testFixture, name, credentialID string, backupEligible, backupState bool) store.WebAuthnCredential {
	t.Helper()
	credential := webauthn.Credential{
		ID:        []byte(credentialID),
		PublicKey: []byte{0x01, 0x02, 0x03},
		Flags: webauthn.CredentialFlags{
			UserPresent:    true,
			UserVerified:   true,
			BackupEligible: backupEligible,
			BackupState:    backupState,
		},
	}
	raw, err := json.Marshal(credential)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := f.server.cipher.Encrypt(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	record, err := f.store.CreateWebAuthnCredential(
		context.Background(),
		base64.RawURLEncoding.EncodeToString(credential.ID),
		name,
		encrypted,
		maxPasskeysPerAdmin,
	)
	if err != nil {
		t.Fatal(err)
	}
	return *record
}

func testPasskeyList(t *testing.T, f *testFixture) []passkeyResponse {
	t.Helper()
	status, data, _ := f.do(http.MethodGet, "/api/auth/passkeys", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("passkey list status %d: %s", status, data)
	}
	body := decodeBody[struct {
		Passkeys []passkeyResponse `json:"passkeys"`
	}](t, data)
	return body.Passkeys
}

func TestPasskeyFeatureIsOptionalAndTOTPStillWorks(t *testing.T) {
	f := newTestFixture(t, nil)
	initial := f.authState()
	if initial.PasskeyEnabled || initial.PasskeyLoginAvailable {
		t.Fatalf("passkeys unexpectedly enabled: %+v", initial)
	}
	f.initialAdminSetup()
	state := f.authState()
	if state.PasskeyEnabled || state.PasskeyLoginAvailable || !state.TOTPEnabled {
		t.Fatalf("unexpected state with passkeys unconfigured: %+v", state)
	}
	status, data, _ := f.do(http.MethodGet, "/api/auth/passkeys", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("disabled list status %d: %s", status, data)
	}
	list := decodeBody[struct {
		Enabled  bool  `json:"enabled"`
		Passkeys []any `json:"passkeys"`
		Max      int   `json:"max_passkeys"`
	}](t, data)
	if list.Enabled || len(list.Passkeys) != 0 || list.Max != maxPasskeysPerAdmin {
		t.Fatalf("unexpected disabled list: %+v", list)
	}

	status, data = f.postJSON("/api/auth/passkeys/register/begin", map[string]string{
		"password": testAdminPassword,
		"name":     "Laptop",
	})
	if status != http.StatusForbidden || testErrorCode(t, data) != "passkey_disabled" {
		t.Fatalf("disabled registration begin: status=%d body=%s", status, data)
	}
	if status, data = f.postJSON("/api/auth/passkeys/register/complete", map[string]any{"ceremony_id": "anything", "credential": map[string]any{}}); status != http.StatusForbidden || testErrorCode(t, data) != "passkey_disabled" {
		t.Fatalf("disabled registration complete: status=%d body=%s", status, data)
	}
	if status, data = f.postJSON("/api/auth/passkeys/login/begin", map[string]any{}); status != http.StatusForbidden || testErrorCode(t, data) != "passkey_disabled" {
		t.Fatalf("disabled login begin: status=%d body=%s", status, data)
	}

	// TOTP and recovery codes are still the complete fallback when the
	// optional passkey feature is not configured.
	if status, data = f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{}); status != http.StatusOK {
		t.Fatalf("logout failed: %d %s", status, data)
	}
	status, st, raw := f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("expected pending TOTP, got status=%d state=%+v body=%s", status, st, raw)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("TOTP verification failed with passkeys disabled: %d %s", status, data)
	}
}

func TestPasskeyRegistrationAndPendingLoginSafety(t *testing.T) {
	f := newTestFixture(t, func(cfg *config.Config) {
		cfg.WebAuthnOrigin = "http://localhost:3000"
		cfg.WebAuthnRPID = "localhost"
	})
	f.initialAdminSetup()

	state := f.authState()
	if !state.PasskeyEnabled || state.PasskeyLoginAvailable {
		t.Fatalf("unexpected configured state with no passkeys: %+v", state)
	}

	// Registration begins only after re-verifying the current password and
	// validates the name before creating a ceremony.
	status, data := f.postJSON("/api/auth/passkeys/register/begin", map[string]string{
		"password": "wrong-password",
		"name":     "Laptop",
	})
	if status != http.StatusUnauthorized || testErrorCode(t, data) != "invalid_password" {
		t.Fatalf("registration begin with wrong password: status=%d body=%s", status, data)
	}
	status, data = f.postJSON("/api/auth/passkeys/register/begin", map[string]string{
		"password": testAdminPassword,
		"name":     "   ",
	})
	if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_name" {
		t.Fatalf("registration begin with blank name: status=%d body=%s", status, data)
	}
	status, data = f.postJSON("/api/auth/passkeys/register/begin", map[string]string{
		"password": testAdminPassword,
		"name":     "我的笔记本电脑",
	})
	if status != http.StatusOK {
		t.Fatalf("registration begin failed: status=%d body=%s", status, data)
	}
	registration := decodeBody[testPasskeyBeginResponse](t, data)
	pk := registration.Options.PublicKey
	if registration.CeremonyID == "" || pk.Challenge == "" || pk.RelyingParty.ID != "localhost" ||
		pk.User.ID == "" || pk.AuthenticatorSelection.UserVerification != "required" ||
		pk.AuthenticatorSelection.ResidentKey != "preferred" || len(pk.ExcludeCredentials) != 0 {
		t.Fatalf("unexpected registration options: %+v", registration)
	}

	// A malformed attestation is rejected. The ceremony is one-time, so a
	// replay returns the explicit expired/invalid registration error.
	malformedFinish := map[string]any{
		"ceremony_id": registration.CeremonyID,
		"credential":  map[string]any{"id": "not-a-real-attestation"},
	}
	status, data = f.postJSON("/api/auth/passkeys/register/complete", malformedFinish)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "passkey_registration_failed" {
		t.Fatalf("malformed registration finish: status=%d body=%s", status, data)
	}
	status, data = f.postJSON("/api/auth/passkeys/register/complete", malformedFinish)
	if status != http.StatusConflict || testErrorCode(t, data) != "passkey_registration_expired" {
		t.Fatalf("registration ceremony replay: status=%d body=%s", status, data)
	}
	if len(testPasskeyList(t, f)) != 0 {
		t.Fatal("failed registration created a passkey")
	}

	first := insertFakePasskey(t, f, "Laptop", "fake-credential-one", true, true)
	second := insertFakePasskey(t, f, "Phone", "fake-credential-two", false, false)
	state = f.authState()
	if !state.PasskeyLoginAvailable {
		t.Fatalf("passkey login should be available: %+v", state)
	}
	passkeys := testPasskeyList(t, f)
	if len(passkeys) != 2 || passkeys[0].Name != "Laptop" || !passkeys[0].BackupEligible || !passkeys[0].BackupState ||
		passkeys[1].Name != "Phone" || passkeys[1].BackupEligible || passkeys[1].BackupState {
		t.Fatalf("unexpected passkey list: %+v", passkeys)
	}

	status, data = f.patchJSON(fmt.Sprintf("/api/auth/passkeys/%d", first.ID), map[string]string{"name": "工作电脑"})
	if status != http.StatusOK {
		t.Fatalf("rename failed: %d %s", status, data)
	}
	if status, data = f.patchJSON(fmt.Sprintf("/api/auth/passkeys/%d", first.ID), map[string]string{"name": ""}); status != http.StatusBadRequest {
		t.Fatalf("blank rename status %d: %s", status, data)
	}
	if status, data = f.patchJSON("/api/auth/passkeys/99999", map[string]string{"name": "Missing"}); status != http.StatusNotFound {
		t.Fatalf("missing rename status %d: %s", status, data)
	}
	passkeys = testPasskeyList(t, f)
	if passkeys[0].Name != "工作电脑" {
		t.Fatalf("renamed passkey not returned: %+v", passkeys[0])
	}

	// New-device login: password first, then an assertion ceremony for the
	// credential list. Repeated invalid assertions share the existing pending
	// verification limit and eventually lock the pending session.
	if status, data = f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{}); status != http.StatusOK {
		t.Fatalf("logout before passkey login failed: %d %s", status, data)
	}
	status, st, raw := f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP || !st.PasskeyLoginAvailable {
		t.Fatalf("expected pending TOTP with passkeys available: status=%d state=%+v body=%s", status, st, raw)
	}
	for attempt := 0; attempt < maxPendingTOTPFailures; attempt++ {
		status, data = f.postJSON("/api/auth/passkeys/login/begin", map[string]any{})
		if status != http.StatusOK {
			t.Fatalf("login begin attempt %d failed: %d %s", attempt, status, data)
		}
		loginBegin := decodeBody[testPasskeyBeginResponse](t, data)
		pk := loginBegin.Options.PublicKey
		if loginBegin.CeremonyID == "" || pk.Challenge == "" || pk.RelyingPartyID != "localhost" ||
			pk.UserVerification != "required" || len(pk.AllowCredentials) != 2 {
			t.Fatalf("unexpected assertion options: %+v", loginBegin)
		}
		status, data = f.postJSON("/api/auth/passkeys/login/complete", map[string]any{
			"ceremony_id": loginBegin.CeremonyID,
			"credential":  map[string]any{"id": "not-a-real-assertion"},
		})
		wantCode := "invalid_code"
		if attempt == maxPendingTOTPFailures-1 {
			wantCode = "verification_locked"
		}
		if status != http.StatusUnauthorized || testErrorCode(t, data) != wantCode {
			t.Fatalf("invalid assertion attempt %d: status=%d body=%s want code %s", attempt, status, data, wantCode)
		}
	}
	if state := f.authState(); state.Stage != "none" || state.Authenticated {
		t.Fatalf("pending session survived verification lockout: %+v", state)
	}

	// Invalid assertions never delete credentials, and TOTP remains a working
	// fallback. A successful TOTP verification starts a new active session and
	// fresh seven-day trust.
	status, st, raw = f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("login after lockout: status=%d state=%+v body=%s", status, st, raw)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("TOTP fallback failed after passkey failures: %d %s", status, data)
	}
	state = f.authState()
	if !state.Authenticated || state.TrustExpiresAt == nil || !state.TOTPEnabled || !state.PasskeyLoginAvailable ||
		state.RecoveryCodesRemaining != recoveryCodeCount {
		t.Fatalf("unexpected state after fallback login: %+v", state)
	}
	if passkeys = testPasskeyList(t, f); len(passkeys) != 2 {
		t.Fatalf("failed assertions changed passkeys: %+v", passkeys)
	}

	// Deletion requires the current password, removes only the selected key,
	// and leaves the session, device trust, TOTP, recovery codes, and other
	// passkeys intact.
	deletePath := fmt.Sprintf("/api/auth/passkeys/%d/delete", first.ID)
	status, data = f.postJSON(deletePath, map[string]string{"password": "wrong-password"})
	if status != http.StatusUnauthorized || testErrorCode(t, data) != "invalid_password" {
		t.Fatalf("delete with wrong password: status=%d body=%s", status, data)
	}
	if status, _, _ = f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusOK {
		t.Fatalf("wrong delete password revoked session: %d", status)
	}
	if passkeys = testPasskeyList(t, f); len(passkeys) != 2 {
		t.Fatalf("wrong delete password changed passkeys: %+v", passkeys)
	}
	status, data = f.postJSON(deletePath, map[string]string{"password": testAdminPassword})
	if status != http.StatusOK {
		t.Fatalf("delete passkey failed: %d %s", status, data)
	}
	state = f.authState()
	if !state.Authenticated || state.TrustExpiresAt == nil || !state.TOTPEnabled ||
		!state.PasskeyLoginAvailable || state.RecoveryCodesRemaining != recoveryCodeCount {
		t.Fatalf("delete passkey had unexpected auth side effects: %+v", state)
	}
	if status, _, _ = f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusOK {
		t.Fatalf("delete passkey ended active session: %d", status)
	}
	status, data, _ = f.do(http.MethodGet, "/api/auth/devices", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("device list after delete: %d %s", status, data)
	}
	devices := decodeBody[struct {
		Devices []deviceResponse `json:"devices"`
	}](t, data).Devices
	if len(devices) != 1 || !devices[0].Current {
		t.Fatalf("delete passkey changed trusted devices: %+v", devices)
	}
	if passkeys = testPasskeyList(t, f); len(passkeys) != 1 || passkeys[0].ID != second.ID {
		t.Fatalf("delete removed the wrong passkeys: %+v", passkeys)
	}

	status, data = f.postJSON(fmt.Sprintf("/api/auth/passkeys/%d/delete", second.ID), map[string]string{"password": testAdminPassword})
	if status != http.StatusOK {
		t.Fatalf("delete last passkey failed: %d %s", status, data)
	}
	if state = f.authState(); state.PasskeyLoginAvailable {
		t.Fatalf("login availability remained after deleting the last passkey: %+v", state)
	}

	// With no passkeys left, a fresh password login stays on the TOTP flow and
	// passkey login begin returns a clear (non-500) conflict.
	if status, data = f.postJSON("/api/auth/logout-and-revoke-device", map[string]any{}); status != http.StatusOK {
		t.Fatalf("final logout failed: %d %s", status, data)
	}
	status, st, _ = f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingTOTP {
		t.Fatalf("final password login: status=%d state=%+v", status, st)
	}
	status, data = f.postJSON("/api/auth/passkeys/login/begin", map[string]any{})
	if status != http.StatusConflict || testErrorCode(t, data) != "passkey_not_registered" {
		t.Fatalf("login begin without passkeys: status=%d body=%s", status, data)
	}
	status, data = f.postJSON("/api/auth/totp/verify", map[string]string{"code": f.totpCode(f.adminTOTPSecret)})
	if status != http.StatusOK {
		t.Fatalf("final TOTP fallback failed: %d %s", status, data)
	}
}
