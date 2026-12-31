package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llm-gateway/internal/config"
	"llm-gateway/internal/store"
)

func TestProtectedRoutesRejectUnauthenticatedAndPendingSessions(t *testing.T) {
	f := newTestFixture(t, nil)

	protectedAdminRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/auth/logout"},
		{http.MethodPost, "/api/auth/logout-and-revoke-device"},
		{http.MethodGet, "/api/auth/devices"},
		{http.MethodPost, "/api/auth/devices/revoke-all"},
		{http.MethodPut, "/api/auth/password"},
		{http.MethodPost, "/api/auth/recovery-codes/regenerate"},
		{http.MethodPost, "/api/auth/totp/rebind/start"},
		{http.MethodPost, "/api/auth/totp/rebind/confirm"},
		{http.MethodGet, "/api/keys"},
		{http.MethodPost, "/api/keys"},
		{http.MethodPatch, "/api/keys/1"},
		{http.MethodDelete, "/api/keys/1"},
		{http.MethodPost, "/api/keys/1/reveal"},
		{http.MethodGet, "/api/channels"},
		{http.MethodPost, "/api/channels"},
		{http.MethodPatch, "/api/channels/1"},
		{http.MethodDelete, "/api/channels/1"},
		{http.MethodGet, "/api/channels/1/models"},
		{http.MethodGet, "/api/routes"},
		{http.MethodPost, "/api/routes"},
		{http.MethodPatch, "/api/routes/1"},
		{http.MethodDelete, "/api/routes/1"},
		{http.MethodGet, "/api/logs"},
		{http.MethodGet, "/api/logs/1"},
		{http.MethodGet, "/api/stats"},
		{http.MethodGet, "/api/stats/calendar"},
	}
	for _, tc := range protectedAdminRoutes {
		body := []byte(nil)
		if tc.method != http.MethodGet {
			body = []byte("{}")
		}
		status, response, _ := f.do(tc.method, tc.path, body, "application/json", nil)
		if status != http.StatusUnauthorized || !strings.Contains(string(response), "admin_auth_required") {
			t.Errorf("%s %s without admin session: status=%d body=%s", tc.method, tc.path, status, response)
		}
	}

	v1Routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/v1/models", ""},
		{http.MethodPost, "/v1/chat/completions", `{"model":"x","messages":[]}`},
		{http.MethodPost, "/v1/images/generations", `{"model":"x","prompt":"x"}`},
		{http.MethodPost, "/v1/images/edits", `{}`},
	}
	for _, tc := range v1Routes {
		status, response, headers := f.do(tc.method, tc.path, []byte(tc.body), "application/json", nil)
		if status != http.StatusUnauthorized || !strings.Contains(string(response), "invalid_api_key") || headers.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s %s without API key: status=%d headers=%v body=%s", tc.method, tc.path, status, headers, response)
		}
		status, response, _ = f.do(tc.method, tc.path, []byte(tc.body), "application/json",
			map[string]string{"Authorization": "Bearer definitely-not-a-valid-key"})
		if status != http.StatusUnauthorized || !strings.Contains(string(response), "invalid_api_key") {
			t.Errorf("%s %s with invalid key: status=%d body=%s", tc.method, tc.path, status, response)
		}
	}

	// A password-verified-but-TOTP-pending session is not an admin session.
	status, st, raw := f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingSetup {
		t.Fatalf("expected pending setup after first password: status=%d state=%+v body=%s", status, st, raw)
	}
	status, response, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil)
	if status != http.StatusUnauthorized || !strings.Contains(string(response), "admin_auth_required") {
		t.Fatalf("pending setup session entered a protected admin API: status=%d body=%s", status, response)
	}
}

func TestDeletedAPIKeyIsImmediatelyRejected(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()

	var upstreamCalls atomic.Int32
	up := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"revoke-test","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	})
	channel := f.createChannel("revoke-up", up.server.URL, "sk-revoke-test", true, false)
	f.createRoute("revoke-chat", store.CapabilityChat, "revoke-model", channel.ID, 100)
	key := f.createAPIKey("to-delete")
	authHeaders := map[string]string{"Authorization": "Bearer " + key.Secret}

	if status, _, _ := f.do(http.MethodGet, "/v1/models", nil, "", authHeaders); status != http.StatusOK {
		t.Fatalf("fresh key could not list models: %d", status)
	}
	chatRequest := []byte(`{"model":"revoke-chat","messages":[{"role":"user","content":"hello"}]}`)
	if status, response, _ := f.do(http.MethodPost, "/v1/chat/completions", chatRequest, "application/json", authHeaders); status != http.StatusOK {
		t.Fatalf("fresh key could not call chat: %d %s", status, response)
	}
	if got := upstreamCalls.Load(); got != 1 {
		t.Fatalf("upstream calls before delete = %d, want 1", got)
	}

	status, response, _ := f.do(http.MethodDelete, fmt.Sprintf("/api/keys/%d", key.Key.ID), nil, "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("delete key: status=%d body=%s", status, response)
	}
	status, response, _ = f.do(http.MethodPost, fmt.Sprintf("/api/keys/%d/reveal", key.Key.ID), []byte("{}"), "application/json", nil)
	if status != http.StatusNotFound {
		t.Fatalf("deleted key was still revealable: status=%d body=%s", status, response)
	}

	for _, tc := range []struct {
		method  string
		path    string
		body    []byte
		headers map[string]string
	}{
		{http.MethodGet, "/v1/models", nil, authHeaders},
		{http.MethodPost, "/v1/chat/completions", chatRequest, authHeaders},
		{http.MethodGet, "/v1/models", nil, map[string]string{"X-API-Key": key.Secret}},
	} {
		status, response, headers := f.do(tc.method, tc.path, tc.body, "application/json", tc.headers)
		if status != http.StatusUnauthorized || !strings.Contains(string(response), "invalid_api_key") || headers.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("deleted key %s %s: status=%d headers=%v body=%s", tc.method, tc.path, status, headers, response)
		}
	}
	if got := upstreamCalls.Load(); got != 1 {
		t.Fatalf("deleted key reached an upstream: calls=%d", got)
	}

	// Creating a new key with the same display name must not reuse/revive the deleted secret.
	replacement := f.createAPIKey("to-delete")
	if replacement.Secret == key.Secret || replacement.Key.ID == key.Key.ID {
		t.Fatal("new key reused the deleted key's secret or ID")
	}
	if status, _, _ := f.do(http.MethodGet, "/v1/models", nil, "", authHeaders); status != http.StatusUnauthorized {
		t.Fatalf("old deleted key became valid again after creating a same-name key: %d", status)
	}
	if status, _, _ := f.do(http.MethodGet, "/v1/models", nil, "",
		map[string]string{"Authorization": "Bearer " + replacement.Secret}); status != http.StatusOK {
		t.Fatalf("replacement key was not usable: %d", status)
	}
}

func TestExpiredOrForgedAdminSessionsAreRejected(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()
	if status, _, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusOK {
		t.Fatalf("fresh admin session could not list keys: %d", status)
	}

	// The browser still holds a cookie, but the server-side session has expired.
	if _, err := f.store.DB().Exec(`UPDATE sessions SET expires_at = ? WHERE stage = 'active'`, time.Now().Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if status, response, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil); status != http.StatusUnauthorized || !strings.Contains(string(response), "admin_auth_required") {
		t.Fatalf("expired session still accepted: status=%d body=%s", status, response)
	}

	// Forged session cookie must not be accepted.
	if status, _, _ := f.do(http.MethodGet, "/api/keys", nil, "", map[string]string{
		"Cookie": "gw_session=this-is-a-forged-session-token",
	}); status != http.StatusUnauthorized {
		t.Fatalf("forged session cookie accepted: %d", status)
	}
}

func TestCookieAndResponseSecurityHeaders(t *testing.T) {
	f := newTestFixture(t, func(cfg *config.Config) { cfg.CookieSecure = true })
	status, response, headers := f.do(http.MethodPost, "/api/auth/login",
		[]byte(`{"username":"admin","password":"`+testAdminPassword+`"}`), "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("login for cookie test: %d %s", status, response)
	}
	cookies := strings.Join(headers.Values("Set-Cookie"), "\n")
	for _, attribute := range []string{"gw_session=", "Path=/api", "HttpOnly", "Secure", "SameSite=Strict", "Max-Age="} {
		if !strings.Contains(cookies, attribute) {
			t.Errorf("session cookie lacks %q: %s", attribute, cookies)
		}
	}

	_, _, stateHeaders := f.do(http.MethodGet, "/api/auth/state", nil, "", nil)
	if stateHeaders.Get("Cache-Control") != "no-store" {
		t.Errorf("auth API Cache-Control = %q, want no-store", stateHeaders.Get("Cache-Control"))
	}
	_, _, staticHeaders := f.do(http.MethodGet, "/", nil, "", nil)
	for key, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := staticHeaders.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	csp := staticHeaders.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("unexpected CSP: %s", csp)
	}
	if staticHeaders.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("unexpected CORS allow-origin header: %s", staticHeaders.Get("Access-Control-Allow-Origin"))
	}
}
