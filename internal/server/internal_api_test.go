package server

import (
	"net/http"
	"strings"
	"testing"

	"llm-gateway/internal/config"
)

func TestInternalAPIBaseURLVisibility(t *testing.T) {
	const internalURL = "http://192.168.31.5:19353/v1"
	f := newTestFixture(t, func(cfg *config.Config) {
		cfg.InternalAPIBaseURL = internalURL
	})

	// The unauthenticated state is sent before login, so it must not advertise
	// internal topology.
	status, data, _ := f.do(http.MethodGet, "/api/auth/state", nil, "", nil)
	if status != http.StatusOK || strings.Contains(string(data), "192.168.31.5") {
		t.Fatalf("unauthenticated state exposed internal address: status=%d body=%s", status, data)
	}
	if state := f.authState(); state.InternalAPIBaseURL != "" {
		t.Fatalf("unauthenticated state contains internal address: %+v", state)
	}

	status, st, raw := f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != "pending_setup" || strings.Contains(string(raw), "192.168.31.5") {
		t.Fatalf("pending login state exposed internal address: status=%d state=%+v body=%s", status, st, raw)
	}
	if st.InternalAPIBaseURL != "" {
		t.Fatalf("pending login state contains internal address: %+v", st)
	}

	f.initialAdminSetup()
	active := f.authState()
	if !active.Authenticated || active.InternalAPIBaseURL != internalURL {
		t.Fatalf("active state missing internal address: %+v", active)
	}

	status, data = f.postJSON("/api/auth/logout", map[string]any{})
	if status != http.StatusOK || strings.Contains(string(data), "192.168.31.5") {
		t.Fatalf("logout state exposed internal address: status=%d body=%s", status, data)
	}
}
