package server

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestIsPublicImageIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.0.1", "169.254.169.254",
		"100.64.0.1", "0.0.0.0", "198.18.0.1", "240.0.0.1",
		"::1", "fc00::1", "fe80::1", "2001:db8::1", "::ffff:127.0.0.1",
	}
	for _, raw := range blocked {
		if isPublicImageIP(net.ParseIP(raw)) {
			t.Fatalf("%s should be blocked", raw)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		if !isPublicImageIP(net.ParseIP(raw)) {
			t.Fatalf("%s should be allowed", raw)
		}
	}
}

func TestPlaygroundImageProxy(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()

	upstream := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, "PNGDATA")
		case "/vector.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = io.WriteString(w, "<svg></svg>")
		case "/plain":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html></html>")
		default:
			http.NotFound(w, r)
		}
	})
	proxy := "/api/playground/image?url=" + url.QueryEscape(upstream.server.URL+"/ok.png")

	// Admin session is required.
	req, err := http.NewRequest(http.MethodGet, f.baseURL+proxy, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated image proxy status %d", resp.StatusCode)
	}

	// Loopback targets are blocked by default.
	status, data, _ := f.do(http.MethodGet, proxy, nil, "", nil)
	if status != http.StatusBadRequest || !strings.Contains(string(data), "image_host_blocked") {
		t.Fatalf("private host should be blocked: %d %s", status, data)
	}

	// Allow the httptest loopback server and verify the passthrough.
	f.server.allowPrivateImageHosts = true
	status, data, headers := f.do(http.MethodGet, proxy, nil, "", nil)
	if status != http.StatusOK || string(data) != "PNGDATA" {
		t.Fatalf("image proxy failed: %d %s", status, data)
	}
	if headers.Get("Content-Type") != "image/png" || headers.Get("Content-Length") != "7" {
		t.Fatalf("unexpected image headers: %+v", headers)
	}
	if !strings.Contains(headers.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("missing sandbox CSP on image response: %q", headers.Get("Content-Security-Policy"))
	}

	// Non-raster types are rejected.
	for _, name := range []string{"vector.svg", "plain"} {
		status, data, _ = f.do(http.MethodGet, "/api/playground/image?url="+
			url.QueryEscape(upstream.server.URL+"/"+name), nil, "", nil)
		if status != http.StatusBadGateway || !strings.Contains(string(data), "unsupported_image_type") {
			t.Fatalf("%s should be rejected: %d %s", name, status, data)
		}
	}

	// Invalid or missing URL.
	status, data, _ = f.do(http.MethodGet, "/api/playground/image?url="+
		url.QueryEscape("file:///etc/passwd"), nil, "", nil)
	if status != http.StatusBadRequest || !strings.Contains(string(data), "invalid_url") {
		t.Fatalf("file scheme should be rejected: %d %s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, "/api/playground/image", nil, "", nil)
	if status != http.StatusBadRequest || !strings.Contains(string(data), "invalid_url") {
		t.Fatalf("missing url should be rejected: %d %s", status, data)
	}
}
