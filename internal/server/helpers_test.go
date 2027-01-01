package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"llm-gateway/internal/config"
	"llm-gateway/internal/secure"
	"llm-gateway/internal/store"
)

const testAdminUsername = "admin"
const testAdminPassword = "admin-password-123"

type testFixture struct {
	t               *testing.T
	cfg             config.Config
	store           *store.Store
	server          *Server
	httpServer      *httptest.Server
	baseURL         string
	client          *http.Client
	adminTOTPSecret string
}

func newTestFixture(t *testing.T, mutate func(*config.Config)) *testFixture {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	cfg := config.Config{
		ListenAddr:                ":0",
		DataDir:                   dataDir,
		DBPath:                    filepath.Join(dataDir, "test.db"),
		AdminUsername:             testAdminUsername,
		AdminPassword:             testAdminPassword,
		TOTPIssuer:                "LLM Gateway Test",
		CookieSecure:              false,
		Timezone:                  loc,
		MaxRequestBodyBytes:       8 << 20,
		MaxUpstreamResponseBytes:  8 << 20,
		UpstreamResponseHeaderTTL: 2 * time.Second,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	masterKey := make([]byte, secure.MasterKeyBytes)
	for i := range masterKey {
		masterKey[i] = byte(i + 11)
	}
	cipher, err := secure.NewCipher(masterKey)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath, cfg.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := secure.HashPassword(testAdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SeedAdmin(context.Background(), testAdminUsername, hash); err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, st, cipher)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Handler())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	t.Cleanup(func() {
		httpServer.Close()
		_ = st.Close()
	})
	return &testFixture{t: t, cfg: cfg, store: st, server: srv, httpServer: httpServer,
		baseURL: httpServer.URL, client: client}
}

func (f *testFixture) do(method, path string, body []byte, contentType string, headers map[string]string) (int, []byte, http.Header) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.baseURL+path, bytes.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, data, resp.Header
}

func (f *testFixture) postJSON(path string, payload any) (int, []byte) {
	f.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	status, data, _ := f.do(http.MethodPost, path, body, "application/json", nil)
	return status, data
}

func (f *testFixture) patchJSON(path string, payload any) (int, []byte) {
	f.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	status, data, _ := f.do(http.MethodPatch, path, body, "application/json", nil)
	return status, data
}

func decodeBody[T any](t *testing.T, data []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode %s: %v", string(data), err)
	}
	return out
}

func (f *testFixture) authState() authState {
	f.t.Helper()
	status, data, _ := f.do(http.MethodGet, "/api/auth/state", nil, "", nil)
	if status != http.StatusOK {
		f.t.Fatalf("auth state status %d: %s", status, data)
	}
	return decodeBody[authState](f.t, data)
}

func (f *testFixture) login(password string) (int, authState, []byte) {
	f.t.Helper()
	status, data := f.postJSON("/api/auth/login", map[string]string{"username": testAdminUsername, "password": password})
	if status == http.StatusOK {
		return status, decodeBody[authState](f.t, data), data
	}
	return status, authState{}, data
}

func (f *testFixture) totpCode(secret string) string {
	f.t.Helper()
	code, err := secure.TOTPCode(secret, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return code
}

func (f *testFixture) initialAdminSetup() []string {
	f.t.Helper()
	status, st, raw := f.login(testAdminPassword)
	if status != http.StatusOK || st.Stage != store.StagePendingSetup {
		f.t.Fatalf("initial login: status=%d state=%+v body=%s", status, st, raw)
	}
	status, setupRaw := f.postJSON("/api/auth/totp/setup", map[string]any{})
	if status != http.StatusOK {
		f.t.Fatalf("TOTP setup status %d: %s", status, setupRaw)
	}
	setup := decodeBody[setupResponse](f.t, setupRaw)
	if setup.Secret == "" || setup.QRDataURL == "" {
		f.t.Fatalf("invalid setup response: %+v", setup)
	}
	f.adminTOTPSecret = setup.Secret
	status, confirmRaw := f.postJSON("/api/auth/totp/setup/confirm", map[string]string{"code": f.totpCode(setup.Secret)})
	if status != http.StatusOK {
		f.t.Fatalf("TOTP confirm status %d: %s", status, confirmRaw)
	}
	confirmed := decodeBody[struct {
		State         authState `json:"state"`
		RecoveryCodes []string  `json:"recovery_codes"`
	}](f.t, confirmRaw)
	if !confirmed.State.Authenticated || confirmed.State.Stage != store.StageActive || len(confirmed.RecoveryCodes) != recoveryCodeCount {
		f.t.Fatalf("unexpected confirmation: %+v", confirmed)
	}
	return confirmed.RecoveryCodes
}

type keyCreateResponse struct {
	Key    apiKeyResponse `json:"key"`
	Secret string         `json:"secret"`
}

func (f *testFixture) createAPIKey(name string) keyCreateResponse {
	f.t.Helper()
	status, data := f.postJSON("/api/keys", map[string]string{"name": name})
	if status != http.StatusCreated {
		f.t.Fatalf("create key status %d: %s", status, data)
	}
	return decodeBody[keyCreateResponse](f.t, data)
}

func (f *testFixture) createChannel(name, baseURL, apiKey string, enabled, inject bool, pricingProvider ...string) channelResponse {
	f.t.Helper()
	payload := map[string]any{
		"name": name, "base_url": baseURL, "api_key": apiKey, "enabled": enabled, "inject_stream_usage": inject,
	}
	if len(pricingProvider) > 0 {
		payload["pricing_provider"] = pricingProvider[0]
	}
	status, data := f.postJSON("/api/channels", payload)
	if status != http.StatusCreated {
		f.t.Fatalf("create channel status %d: %s", status, data)
	}
	return decodeBody[struct {
		Channel channelResponse `json:"channel"`
	}](f.t, data).Channel
}

func (f *testFixture) createRoute(alias, capability, upstreamModel string, channelID int64, priority int) routeResponse {
	f.t.Helper()
	status, data := f.postJSON("/api/routes", map[string]any{
		"alias": alias, "capability": capability, "upstream_model": upstreamModel,
		"channel_id": channelID, "priority": priority, "enabled": true,
	})
	if status != http.StatusCreated {
		f.t.Fatalf("create route status %d: %s", status, data)
	}
	return decodeBody[struct {
		Route routeResponse `json:"route"`
	}](f.t, data).Route
}

type upstreamCall struct {
	Method        string
	Path          string
	RawQuery      string
	Authorization string
	ContentType   string
	Body          []byte
}

type testUpstream struct {
	server *httptest.Server
}

func newTestUpstream(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body []byte)) *testUpstream {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		handler(w, r, body)
	}))
	t.Cleanup(server.Close)
	return &testUpstream{server: server}
}

func upstreamCallFrom(r *http.Request, body []byte) upstreamCall {
	return upstreamCall{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery,
		Authorization: r.Header.Get("Authorization"), ContentType: r.Header.Get("Content-Type"), Body: body}
}

func (f *testFixture) waitForRequestLog(requestID string) (store.RequestLog, store.RequestLog) {
	f.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		status, data, _ := f.do(http.MethodGet, "/api/logs?request_id="+requestID+"&page_size=10", nil, "", nil)
		if status == http.StatusOK {
			list := decodeBody[struct {
				Items []store.RequestLog `json:"items"`
			}](f.t, data)
			if len(list.Items) == 1 && list.Items[0].Status != "pending" {
				summary := list.Items[0]
				status, detailData, _ := f.do(http.MethodGet, "/api/logs/"+strconvInt64(summary.ID), nil, "", nil)
				if status != http.StatusOK {
					f.t.Fatalf("log detail status %d: %s", status, detailData)
				}
				detail := decodeBody[struct {
					Log store.RequestLog `json:"log"`
				}](f.t, detailData).Log
				return summary, detail
			}
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("request %s was not logged in time (last status=%d data=%s)", requestID, status, data)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func strconvInt64(v int64) string {
	return strconv.FormatInt(v, 10)
}

func containsAny(s string, values ...string) bool {
	for _, value := range values {
		if strings.Contains(s, value) {
			return true
		}
	}
	return false
}
