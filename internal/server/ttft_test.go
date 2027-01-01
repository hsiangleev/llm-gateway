package server

import (
	"io"
	"math"
	"net/http"
	"testing"
	"time"

	"llm-gateway/internal/store"
)

func TestSSELineFirstTokenDetection(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n", false},
		{"data: {\"choices\":[{\"delta\":{\"content\":\"\"}}]}\n", false},
		{"data: {\"choices\":[{\"delta\":{\"content\":null}}]}\n", false},
		{"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n", true},
		{"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think\"}}]}\n", true},
		{"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"call_1\"}]}}]}\n", true},
		{"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n", false},
		{"data: [DONE]\n", false},
		{": ping\n", false},
		{"\n", false},
	}
	for _, tc := range cases {
		if got := sseLineHasToken([]byte(tc.line)); got != tc.want {
			t.Fatalf("sseLineHasToken(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestStreamFirstTokenLatencyRecorded(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()

	upstream := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		// Role-only chunk arrives immediately and must not count as a token.
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		time.Sleep(40 * time.Millisecond)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1,\"total_tokens\":6}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	channel := f.createChannel("ttft-channel", upstream.server.URL+"/v1", upstreamKey, true, true)
	f.createRoute("ttft-chat", store.CapabilityChat, "ttft-upstream", channel.ID, 100)
	key := f.createAPIKey("ttft-key")

	body := []byte(`{"model":"ttft-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	status, data, headers := f.do(http.MethodPost, "/v1/chat/completions", body, "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusOK {
		t.Fatalf("stream request status %d: %s", status, data)
	}
	_, detail := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if detail.FirstTokenMS == nil {
		t.Fatalf("stream request did not record first_token_ms: %+v", detail)
	}
	if *detail.FirstTokenMS < 20 {
		t.Fatalf("first_token_ms = %d, expected >= 20 (role-only chunk must be ignored)", *detail.FirstTokenMS)
	}
	if detail.LatencyMS < *detail.FirstTokenMS {
		t.Fatalf("latency_ms %d is less than first_token_ms %d", detail.LatencyMS, *detail.FirstTokenMS)
	}

	status, data, _ = f.do(http.MethodGet, "/api/stats?days=1", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("stats status %d: %s", status, data)
	}
	stats := decodeBody[store.StatsResult](t, data)
	if stats.Totals.AvgFirstTokenMS == nil || math.Abs(*stats.Totals.AvgFirstTokenMS-float64(*detail.FirstTokenMS)) > 0.001 {
		t.Fatalf("stats avg first token = %v, want %d", stats.Totals.AvgFirstTokenMS, *detail.FirstTokenMS)
	}
	if len(stats.ByModel) != 1 || stats.ByModel[0].AvgFirstTokenMS == nil {
		t.Fatalf("by-model avg first token missing: %+v", stats.ByModel)
	}
	var seriesCount int
	for _, point := range stats.Series {
		if point.AvgFirstTokenMS != nil {
			seriesCount++
			if math.Abs(*point.AvgFirstTokenMS-float64(*detail.FirstTokenMS)) > 0.001 {
				t.Fatalf("hourly avg first token = %v, want %d", *point.AvgFirstTokenMS, *detail.FirstTokenMS)
			}
		}
	}
	if seriesCount != 1 {
		t.Fatalf("expected one hourly bucket with avg first token, got %d", seriesCount)
	}
}
