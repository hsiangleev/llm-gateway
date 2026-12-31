package server

import (
	"bytes"
	"encoding/json"
	"strings"
)

// upstreamStreamFailure is a failure carried inside an HTTP 200 SSE stream.
// The bytes have already been forwarded to the client, so this value is used
// only to record the request/attempt outcome accurately.
type upstreamStreamFailure struct {
	Code    string
	Message string
}

func safeStreamLabel(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return ""
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '-' || c == '.' {
			continue
		}
		return ""
	}
	return value
}

// streamErrorIdentity keeps only a short, safe error code/type. Provider error
// messages are deliberately not persisted because they can quote prompt text;
// the original error frame is still forwarded to the client unchanged.
func streamErrorIdentity(raw json.RawMessage) string {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return ""
	}
	for _, key := range []string{"code", "type"} {
		value, ok := object[key]
		if !ok {
			continue
		}
		var text string
		if json.Unmarshal(value, &text) == nil {
			if label := safeStreamLabel(text); label != "" {
				return label
			}
		}
		var number json.Number
		decoder := json.NewDecoder(bytes.NewReader(value))
		decoder.UseNumber()
		if decoder.Decode(&number) == nil {
			if label := safeStreamLabel(number.String()); label != "" {
				return label
			}
		}
	}
	return ""
}

func streamFailureFromSSELine(line []byte) *upstreamStreamFailure {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return nil
	}
	data := bytes.TrimSpace(line[len("data:"):])
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return nil
	}
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return nil
	}
	if raw := bytes.TrimSpace(envelope.Error); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		message := "upstream returned an in-stream error"
		if identity := streamErrorIdentity(raw); identity != "" {
			message += " (" + identity + ")"
		}
		return &upstreamStreamFailure{Code: "upstream_error_event", Message: message}
	}
	for _, choice := range envelope.Choices {
		if choice.FinishReason == nil {
			continue
		}
		reason := strings.TrimSpace(*choice.FinishReason)
		if reason == "" {
			continue
		}
		switch reason {
		case "stop", "end", "length", "tool_calls", "function_call":
			continue
		case "content_filter":
			return &upstreamStreamFailure{
				Code:    "upstream_content_filter",
				Message: "upstream stream finished with finish_reason: content_filter",
			}
		default:
			message := "upstream stream finished with an error finish_reason"
			if label := safeStreamLabel(reason); label != "" {
				message += ": " + label
			}
			return &upstreamStreamFailure{Code: "upstream_stream_finish_error", Message: message}
		}
	}
	return nil
}
