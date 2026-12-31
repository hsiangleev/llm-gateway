package config

import (
	"strings"
	"testing"
)

func TestLoadWebAuthnConfig(t *testing.T) {
	cases := []struct {
		name       string
		origin     string
		rpID       string
		wantOrigin string
		wantRPID   string
		wantErr    string
	}{
		{name: "disabled"},
		{
			name:       "https default port and case normalization",
			origin:     "https://AI.Example.com:443/",
			rpID:       "AI.Example.com",
			wantOrigin: "https://ai.example.com",
			wantRPID:   "ai.example.com",
		},
		{
			name:       "https custom port",
			origin:     "https://ai.example.com:8443",
			rpID:       "ai.example.com",
			wantOrigin: "https://ai.example.com:8443",
			wantRPID:   "ai.example.com",
		},
		{
			name:       "localhost http for local testing",
			origin:     "http://localhost:3000",
			rpID:       "localhost",
			wantOrigin: "http://localhost:3000",
			wantRPID:   "localhost",
		},
		{
			name:       "localhost https",
			origin:     "https://localhost",
			rpID:       "localhost",
			wantOrigin: "https://localhost",
			wantRPID:   "localhost",
		},
		{name: "missing rp id", origin: "https://ai.example.com", wantErr: "set together"},
		{name: "missing origin", rpID: "ai.example.com", wantErr: "set together"},
		{name: "plain http remote host", origin: "http://ai.example.com", rpID: "ai.example.com", wantErr: "must use https"},
		{name: "plain http lan ip", origin: "http://192.168.1.20:19353", rpID: "192.168.1.20", wantErr: "not an IP address"},
		{name: "https ip", origin: "https://192.168.1.20", rpID: "192.168.1.20", wantErr: "not an IP address"},
		{name: "https ipv6", origin: "https://[::1]", rpID: "::1", wantErr: "not an IP address"},
		{name: "path", origin: "https://ai.example.com/admin", rpID: "ai.example.com", wantErr: "only scheme"},
		{name: "query", origin: "https://ai.example.com?x=1", rpID: "ai.example.com", wantErr: "only scheme"},
		{name: "empty query", origin: "https://ai.example.com?", rpID: "ai.example.com", wantErr: "only scheme"},
		{name: "fragment", origin: "https://ai.example.com#section", rpID: "ai.example.com", wantErr: "only scheme"},
		{name: "userinfo", origin: "https://admin:secret@ai.example.com", rpID: "ai.example.com", wantErr: "userinfo"},
		{name: "mismatched rp id", origin: "https://ai.example.com", rpID: "example.com", wantErr: "must equal"},
		{name: "port in rp id", origin: "https://ai.example.com", rpID: "ai.example.com:443", wantErr: "must equal"},
		{name: "relative origin", origin: "/admin", rpID: "ai.example.com", wantErr: "absolute"},
		{name: "unsupported scheme", origin: "ftp://ai.example.com", rpID: "ai.example.com", wantErr: "must use https"},
		{name: "invalid hostname", origin: "https://bad_host.example.com", rpID: "bad_host.example.com", wantErr: "invalid hostname"},
		{name: "invalid port", origin: "https://ai.example.com:99999", rpID: "ai.example.com", wantErr: "invalid port"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WEBAUTHN_ORIGIN", tc.origin)
			t.Setenv("WEBAUTHN_RP_ID", tc.rpID)
			t.Setenv("INTERNAL_API_BASE_URL", "")
			t.Setenv("DATA_DIR", t.TempDir())
			t.Setenv("TZ", "Asia/Shanghai")
			cfg, err := Load()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Load() error = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.WebAuthnOrigin != tc.wantOrigin || cfg.WebAuthnRPID != tc.wantRPID {
				t.Fatalf("WebAuthn config = (%q, %q), want (%q, %q)",
					cfg.WebAuthnOrigin, cfg.WebAuthnRPID, tc.wantOrigin, tc.wantRPID)
			}
		})
	}
}

func TestLoadInternalAPIBaseURL(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    string
		wantErr string
	}{
		{name: "disabled"},
		{name: "lan IP with default v1", value: "http://192.168.31.5:19353", want: "http://192.168.31.5:19353/v1"},
		{name: "explicit v1 and trailing slash", value: " http://192.168.31.5:19353/v1/ ", want: "http://192.168.31.5:19353/v1"},
		{name: "custom path", value: "https://internal.example.com/prefix/v1/", want: "https://internal.example.com/prefix/v1"},
		{name: "relative URL", value: "/v1", wantErr: "absolute"},
		{name: "unsupported scheme", value: "ftp://192.168.31.5/v1", wantErr: "must use http or https"},
		{name: "userinfo", value: "http://user:pass@192.168.31.5/v1", wantErr: "userinfo"},
		{name: "query", value: "http://192.168.31.5/v1?x=1", wantErr: "query or fragment"},
		{name: "fragment", value: "http://192.168.31.5/v1#x", wantErr: "query or fragment"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WEBAUTHN_ORIGIN", "")
			t.Setenv("WEBAUTHN_RP_ID", "")
			t.Setenv("INTERNAL_API_BASE_URL", tc.value)
			t.Setenv("DATA_DIR", t.TempDir())
			t.Setenv("TZ", "Asia/Shanghai")
			cfg, err := Load()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Load() error = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.InternalAPIBaseURL != tc.want {
				t.Fatalf("InternalAPIBaseURL = %q, want %q", cfg.InternalAPIBaseURL, tc.want)
			}
		})
	}
}
