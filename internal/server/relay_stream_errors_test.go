package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"llm-gateway/internal/store"
)

func TestStreamFailureFromSSELine(t *testing.T) {
	cases := []struct {
		name         string
		line         string
		wantCode     string
		wantContains string
		wantAbsent   string
	}{
		{
			name:         "finish reason error",
			line:         `data: {"id":"x","choices":[{"index":0,"delta":{"reasoning_content":"SECRET_REASONING_TEXT"},"finish_reason":"error"}]}`,
			wantCode:     "upstream_stream_finish_error",
			wantContains: "finish_reason: error",
			wantAbsent:   "SECRET_REASONING_TEXT",
		},
		{
			name:         "finish reason network error",
			line:         `data: {"choices":[{"finish_reason":"network_error"}]}`,
			wantCode:     "upstream_stream_finish_error",
			wantContains: "network_error",
		},
		{
			name:         "finish reason content filter",
			line:         `data: {"choices":[{"finish_reason":"content_filter"}]}`,
			wantCode:     "upstream_content_filter",
			wantContains: "content_filter",
		},
		{
			name:         "unknown finish reason",
			line:         `data: {"choices":[{"finish_reason":"insufficient_system_resource"}]}`,
			wantCode:     "upstream_stream_finish_error",
			wantContains: "insufficient_system_resource",
		},
		{
			name:         "error event keeps safe code only",
			line:         `data: {"error":{"message":"SECRET_UPSTREAM_PROMPT_ECHO","type":"server_error","code":"rate_limit_exceeded"}}`,
			wantCode:     "upstream_error_event",
			wantContains: "rate_limit_exceeded",
			wantAbsent:   "SECRET_UPSTREAM_PROMPT_ECHO",
		},
		{
			name:       "error event without safe code",
			line:       `data: {"error":{"message":"SECRET_UPSTREAM_PROMPT_ECHO"}}`,
			wantCode:   "upstream_error_event",
			wantAbsent: "SECRET_UPSTREAM_PROMPT_ECHO",
		},
		{
			name:         "numeric provider code",
			line:         `data: {"error":{"message":"SECRET_UPSTREAM_PROMPT_ECHO","code":6004}}`,
			wantCode:     "upstream_error_event",
			wantContains: "6004",
			wantAbsent:   "SECRET_UPSTREAM_PROMPT_ECHO",
		},
		{
			name:       "unsafe provider code is omitted",
			line:       `data: {"error":{"code":"bad code SECRET_ECHO"}}`,
			wantCode:   "upstream_error_event",
			wantAbsent: "SECRET_ECHO",
		},
		{name: "multiple choices includes success and error", line: `data: {"choices":[{"finish_reason":"stop"},{"finish_reason":"error"}]}`, wantCode: "upstream_stream_finish_error", wantContains: "finish_reason: error"},
		{name: "finish reason null", line: `data: {"choices":[{"delta":{"content":"hi"},"finish_reason":null}]}`},
		{name: "finish reason stop", line: `data: {"choices":[{"finish_reason":"stop"}]}`},
		{name: "finish reason end", line: `data: {"choices":[{"finish_reason":"end"}]}`},
		{name: "finish reason length", line: `data: {"choices":[{"finish_reason":"length"}]}`},
		{name: "finish reason tool calls", line: `data: {"choices":[{"finish_reason":"tool_calls"}]}`},
		{name: "finish reason function call", line: `data: {"choices":[{"finish_reason":"function_call"}]}`},
		{name: "empty finish reason", line: `data: {"choices":[{"finish_reason":""}]}`},
		{name: "null error with normal finish", line: `data: {"error":null,"choices":[{"finish_reason":"stop"}]}`},
		{name: "usage only", line: `data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2}}`},
		{name: "done marker", line: `data: [DONE]`},
		{name: "comment line", line: `: keepalive`},
		{name: "malformed JSON", line: `data: {not-json`},
		{name: "no space after data colon", line: `data:{"choices":[{"finish_reason":"error"}]}`, wantCode: "upstream_stream_finish_error", wantContains: "finish_reason: error"},
		{name: "CRLF line ending", line: "data: {\"choices\":[{\"finish_reason\":\"error\"}]}\r\n", wantCode: "upstream_stream_finish_error", wantContains: "finish_reason: error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failure := streamFailureFromSSELine([]byte(tc.line))
			if tc.wantCode == "" {
				if failure != nil {
					t.Fatalf("unexpected failure: %+v", failure)
				}
				return
			}
			if failure == nil {
				t.Fatalf("expected failure code %s", tc.wantCode)
			}
			if failure.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q", failure.Code, tc.wantCode)
			}
			if tc.wantContains != "" && !strings.Contains(failure.Message, tc.wantContains) {
				t.Fatalf("message %q does not contain %q", failure.Message, tc.wantContains)
			}
			if tc.wantAbsent != "" && strings.Contains(failure.Message, tc.wantAbsent) {
				t.Fatalf("message leaked forbidden text: %q", failure.Message)
			}
		})
	}
}

func TestStreamingTerminalErrorsAreLogged(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()
	key := f.createAPIKey("stream-errors")
	const (
		promptMarker       = "SECRET_STREAM_PROMPT_MARKER"
		outputMarker       = "SECRET_STREAM_OUTPUT_MARKER"
		upstreamSecretEcho = "SECRET_UPSTREAM_ERROR_ECHO"
	)

	up := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		var request struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &request)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(frame string) {
			_, _ = io.WriteString(w, frame)
			if flusher != nil {
				flusher.Flush()
			}
		}
		switch request.Model {
		case "upstream-finish-error":
			write(`data: {"id":"u1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"reasoning_content":"` + outputMarker + `"},"finish_reason":null}]}` + "\n\n")
			write(`data: {"id":"u1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"error"}]}` + "\n\n")
			write(`data: {"id":"u1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}` + "\n\n")
			write("data: [DONE]\n\n")
		case "upstream-error-event":
			write(`data: {"id":"u2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"` + outputMarker + `"},"finish_reason":null}]}` + "\n\n")
			write(`data: {"error":{"message":"` + upstreamSecretEcho + `","type":"server_error","code":"rate_limit_exceeded"}}` + "\n\n")
			write("data: [DONE]\n\n")
		case "upstream-normal":
			write(`data: {"id":"u3","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"` + outputMarker + `"},"finish_reason":"stop"}]}` + "\n\n")
			write("data: [DONE]\n\n")
		default:
			http.Error(w, "unexpected upstream model", http.StatusBadRequest)
		}
	})
	channel := f.createChannel("stream-error-upstream", up.server.URL, "sk-upstream", true, true)
	f.createRoute("stream-finish-error", store.CapabilityChat, "upstream-finish-error", channel.ID, 100)
	f.createRoute("stream-error-event", store.CapabilityChat, "upstream-error-event", channel.ID, 100)
	f.createRoute("stream-normal", store.CapabilityChat, "upstream-normal", channel.ID, 100)
	auth := map[string]string{"Authorization": "Bearer " + key.Secret}

	cases := []struct {
		alias          string
		wantStatus     string
		wantCode       string
		wantMessage    string
		wantBodyPart   string
		wantTotalToken int64
	}{
		{
			alias:          "stream-finish-error",
			wantStatus:     "error",
			wantCode:       "upstream_stream_finish_error",
			wantMessage:    "finish_reason: error",
			wantBodyPart:   `"finish_reason":"error"`,
			wantTotalToken: 15,
		},
		{
			alias:        "stream-error-event",
			wantStatus:   "error",
			wantCode:     "upstream_error_event",
			wantMessage:  "rate_limit_exceeded",
			wantBodyPart: `"code":"rate_limit_exceeded"`,
		},
		{
			alias:        "stream-normal",
			wantStatus:   "success",
			wantBodyPart: `"finish_reason":"stop"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.alias, func(t *testing.T) {
			requestBody, _ := json.Marshal(map[string]any{
				"model":    tc.alias,
				"stream":   true,
				"messages": []map[string]string{{"role": "user", "content": promptMarker}},
			})
			status, data, headers := f.do(http.MethodPost, "/v1/chat/completions", requestBody, "application/json", auth)
			if status != http.StatusOK {
				t.Fatalf("downstream status = %d, body = %s", status, data)
			}
			if !strings.Contains(string(data), outputMarker) || !strings.Contains(string(data), tc.wantBodyPart) ||
				!strings.Contains(string(data), "[DONE]") {
				t.Fatalf("downstream stream was altered or incomplete: %s", data)
			}
			summary, detail := f.waitForRequestLog(headers.Get("X-Request-Id"))
			if summary.Status != tc.wantStatus || !summary.IsStream || summary.StatusCode != http.StatusOK {
				t.Fatalf("unexpected request summary: %+v", summary)
			}
			if summary.ErrorCode != tc.wantCode {
				t.Fatalf("request error code = %q, want %q", summary.ErrorCode, tc.wantCode)
			}
			if tc.wantMessage != "" && !strings.Contains(summary.ErrorMessage, tc.wantMessage) {
				t.Fatalf("request error message = %q, want substring %q", summary.ErrorMessage, tc.wantMessage)
			}
			if tc.wantTotalToken != 0 && (summary.TotalTokens == nil || *summary.TotalTokens != tc.wantTotalToken) {
				t.Fatalf("usage was not retained on terminal stream error: %+v", summary)
			}
			if len(detail.Attempts) != 1 {
				t.Fatalf("unexpected attempts: %+v", detail.Attempts)
			}
			outcome := "success"
			if tc.wantStatus == "error" {
				outcome = "error"
			}
			if detail.Attempts[0].Outcome != outcome || detail.Attempts[0].ErrorCode != tc.wantCode {
				t.Fatalf("unexpected attempt outcome: %+v", detail.Attempts[0])
			}
			status, raw, _ := f.do(http.MethodGet, "/api/logs/"+strconvInt64(summary.ID), nil, "", nil)
			if status != http.StatusOK {
				t.Fatalf("log detail status %d: %s", status, raw)
			}
			if strings.Contains(string(raw), promptMarker) || strings.Contains(string(raw), outputMarker) ||
				strings.Contains(string(raw), upstreamSecretEcho) {
				t.Fatal("request log leaked prompt, output, or upstream error body")
			}
		})
	}
}
