package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llm-gateway/internal/config"
	"llm-gateway/internal/store"
)

const (
	chatPromptMarker = "SECRET_PROMPT_MARKER_123"
	chatReplyMarker  = "SECRET_REPLY_MARKER_456"
	imagePayloadMark = "SECRET_IMAGE_PAYLOAD_789"
	imageFileMarker  = "ORIGINAL_IMAGE_BYTES_MARKER_321"
	upstreamKey      = "sk-upstream-secret-1234"
)

func TestAdminCRUDAndChatRelay(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()

	key := f.createAPIKey("laptop")
	if !strings.HasPrefix(key.Secret, "sk-gw-") || key.Key.ID == 0 {
		t.Fatalf("unexpected created key: %+v", key)
	}
	status, data, _ := f.do(http.MethodGet, "/api/keys", nil, "", nil)
	if status != http.StatusOK || strings.Contains(string(data), key.Secret) {
		t.Fatalf("key list status %d or leaked full secret: %s", status, data)
	}
	status, data, _ = f.do(http.MethodPost, fmt.Sprintf("/api/keys/%d/reveal", key.Key.ID), nil, "", nil)
	if status != http.StatusOK || decodeBody[struct {
		Secret string `json:"secret"`
	}](t, data).Secret != key.Secret {
		t.Fatalf("reveal failed: %d %s", status, data)
	}
	status, data = f.patchJSON(fmt.Sprintf("/api/keys/%d", key.Key.ID), map[string]any{"enabled": false})
	if status != http.StatusOK {
		t.Fatalf("disable key failed: %d %s", status, data)
	}
	if status, data = f.patchJSON(fmt.Sprintf("/api/keys/%d", key.Key.ID), map[string]any{"enabled": true}); status != http.StatusOK {
		t.Fatalf("re-enable key failed: %d %s", status, data)
	}

	calls := make(chan upstreamCall, 5)
	up := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		calls <- upstreamCallFrom(r, body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream-Test", "passed")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","model":"non-stream-real","choices":[{"index":0,"message":{"role":"assistant","content":"`+chatReplyMarker+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}}`)
	})
	channel := f.createChannel("openai-compatible", up.server.URL+"/v1", upstreamKey, true, true)
	if !channel.HasAPIKey || channel.APIKeyHint != "1234" {
		t.Fatalf("unexpected channel metadata: %+v", channel)
	}
	status, data, _ = f.do(http.MethodGet, "/api/channels", nil, "", nil)
	if status != http.StatusOK || strings.Contains(string(data), upstreamKey) {
		t.Fatalf("channel list status %d or leaked upstream key: %s", status, data)
	}
	route := f.createRoute("demo-chat", store.CapabilityChat, "real-model", channel.ID, 100)
	if route.ChannelName != "openai-compatible" {
		t.Fatalf("unexpected route: %+v", route)
	}
	status, data, _ = f.do(http.MethodDelete, fmt.Sprintf("/api/channels/%d", channel.ID), nil, "", nil)
	if status != http.StatusConflict || !strings.Contains(string(data), "channel_in_use") {
		t.Fatalf("deleting in-use channel: %d %s", status, data)
	}

	// Models endpoint is authenticated and lists only enabled local aliases.
	if status, _, _ := f.do(http.MethodGet, "/v1/models", nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("models without key: %d", status)
	}
	status, data, _ = f.do(http.MethodGet, "/v1/models", nil, "", map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusOK {
		t.Fatalf("models status %d: %s", status, data)
	}
	models := decodeBody[struct {
		Object string        `json:"object"`
		Data   []modelObject `json:"data"`
	}](t, data)
	if models.Object != "list" || len(models.Data) != 1 || models.Data[0].ID != "demo-chat" || len(models.Data[0].Capabilities) != 1 {
		t.Fatalf("unexpected models: %+v", models)
	}
	// The channel is disabled at this point, so its routes must be hidden.
	if status, data = f.patchJSON(fmt.Sprintf("/api/channels/%d", channel.ID), map[string]any{"enabled": false}); status != http.StatusOK {
		t.Fatalf("disable channel: %d %s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, "/v1/models", nil, "", map[string]string{"Authorization": "Bearer " + key.Secret})
	models = decodeBody[struct {
		Object string        `json:"object"`
		Data   []modelObject `json:"data"`
	}](t, data)
	if status != http.StatusOK || len(models.Data) != 0 {
		t.Fatalf("disabled channel model still listed: %d %s", status, data)
	}
	if status, data = f.patchJSON(fmt.Sprintf("/api/channels/%d", channel.ID), map[string]any{"enabled": true}); status != http.StatusOK {
		t.Fatalf("enable channel: %d %s", status, data)
	}

	// Disabled API keys are rejected before any upstream call.
	if status, data = f.patchJSON(fmt.Sprintf("/api/keys/%d", key.Key.ID), map[string]any{"enabled": false}); status != http.StatusOK {
		t.Fatalf("disable key failed: %d %s", status, data)
	}
	status, data, _ = f.do(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"demo-chat","messages":[]}`), "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusUnauthorized {
		t.Fatalf("disabled key request status %d: %s", status, data)
	}
	status, data = f.patchJSON(fmt.Sprintf("/api/keys/%d", key.Key.ID), map[string]any{"enabled": true})
	if status != http.StatusOK {
		t.Fatalf("enable key: %d %s", status, data)
	}

	chatBody := map[string]any{
		"model": "demo-chat", "stream": false, "temperature": 0.2,
		"messages":         []map[string]string{{"role": "user", "content": chatPromptMarker}},
		"custom_parameter": map[string]any{"keep": true},
	}
	bodyBytes, _ := json.Marshal(chatBody)
	status, data, headers := f.do(http.MethodPost, "/v1/chat/completions", bodyBytes, "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusOK || !strings.Contains(string(data), chatReplyMarker) {
		t.Fatalf("chat failed: %d %s", status, data)
	}
	requestID := headers.Get("X-Request-Id")
	if requestID == "" || headers.Get("X-Upstream-Test") != "passed" {
		t.Fatalf("missing passthrough/request headers: %v", headers)
	}
	var upstreamReq upstreamCall
	select {
	case upstreamReq = <-calls:
	case <-time.After(time.Second):
		t.Fatal("upstream was not called")
	}
	if upstreamReq.Path != "/v1/chat/completions" || upstreamReq.Method != http.MethodPost ||
		upstreamReq.Authorization != "Bearer "+upstreamKey {
		t.Fatalf("unexpected upstream request: %+v", upstreamReq)
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(upstreamReq.Body, &sent); err != nil {
		t.Fatal(err)
	}
	var sentModel string
	_ = json.Unmarshal(sent["model"], &sentModel)
	if sentModel != "real-model" {
		t.Fatalf("upstream model not rewritten: %s", upstreamReq.Body)
	}
	if !strings.Contains(string(upstreamReq.Body), chatPromptMarker) || !strings.Contains(string(upstreamReq.Body), "custom_parameter") {
		t.Fatal("request fields were not preserved")
	}
	if _, ok := sent["stream_options"]; ok {
		t.Fatal("non-stream request unexpectedly gained stream_options")
	}

	summary, detail := f.waitForRequestLog(requestID)
	assertSuccessfulChatLog(t, summary, channel.ID, "real-model", 11, 7, 18, 3)
	if len(detail.Attempts) != 1 || detail.Attempts[0].Outcome != "success" || detail.Attempts[0].ChannelID == nil || *detail.Attempts[0].ChannelID != channel.ID {
		t.Fatalf("unexpected attempts: %+v", detail.Attempts)
	}
	status, detailRaw, _ := f.do(http.MethodGet, fmt.Sprintf("/api/logs/%d", summary.ID), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("log detail: %d %s", status, detailRaw)
	}
	status, listRaw, _ := f.do(http.MethodGet, "/api/logs?request_id="+requestID+"&page_size=10", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("log list: %d %s", status, listRaw)
	}
	combined := string(listRaw) + string(detailRaw)
	if containsAny(combined, chatPromptMarker, chatReplyMarker, key.Secret, upstreamKey) {
		t.Fatal("log API leaked a secret or message body")
	}

	// Stats aggregate by key, model and endpoint using metadata only.
	status, data, _ = f.do(http.MethodGet, "/api/stats?days=7", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("stats: %d %s", status, data)
	}
	stats := decodeBody[store.StatsResult](t, data)
	if stats.Totals.TotalTokens != 18 || stats.Totals.CachedTokens != 3 || stats.Totals.Success < 1 {
		t.Fatalf("unexpected totals: %+v", stats.Totals)
	}
	foundKey := false
	for _, row := range stats.ByKey {
		if row.KeyName == "laptop" && row.TotalTokens == 18 {
			foundKey = true
		}
	}
	if !foundKey {
		t.Fatalf("stats missing key breakdown: %+v", stats.ByKey)
	}
	foundModel := false
	for _, row := range stats.ByModel {
		if row.Model == "demo-chat" && row.Endpoint == "chat.completions" {
			foundModel = true
		}
	}
	if !foundModel {
		t.Fatalf("stats missing model breakdown: %+v", stats.ByModel)
	}

	// Requests with an unknown capability/alias are rejected and recorded.
	status, data, headers = f.do(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"missing-model","messages":[]}`), "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusNotFound || !strings.Contains(string(data), "model_not_found") {
		t.Fatalf("missing model response: %d %s", status, data)
	}
	missingLog, _ := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if missingLog.Status != "error" || missingLog.ExternalModel != "missing-model" || missingLog.ErrorCode != "model_not_found" {
		t.Fatalf("missing model log: %+v", missingLog)
	}
}

func assertSuccessfulChatLog(t *testing.T, got store.RequestLog, channelID int64, upstreamModel string,
	prompt, completion, total, cached int64) {
	t.Helper()
	if got.Status != "success" || got.StatusCode != 200 || got.Endpoint != "chat.completions" ||
		got.ExternalModel != "demo-chat" || got.Capability != store.CapabilityChat ||
		got.SelectedChannelID == nil || *got.SelectedChannelID != channelID ||
		got.SelectedUpstreamModel != upstreamModel {
		t.Fatalf("unexpected request log metadata: %+v", got)
	}
	if got.PromptTokens == nil || *got.PromptTokens != prompt ||
		got.CompletionTokens == nil || *got.CompletionTokens != completion ||
		got.TotalTokens == nil || *got.TotalTokens != total ||
		got.CachedTokens == nil || *got.CachedTokens != cached {
		t.Fatalf("unexpected token usage: prompt=%v completion=%v total=%v cached=%v",
			got.PromptTokens, got.CompletionTokens, got.TotalTokens, got.CachedTokens)
	}
	if got.RequestBytes == 0 || got.ResponseBytes == 0 || got.LatencyMS < 0 || got.ClientIP == "" {
		t.Fatalf("missing byte/latency metadata: %+v", got)
	}
}

func TestImageEndpointsAndMultipart(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()
	key := f.createAPIKey("image-key")

	type editReceived struct {
		model       string
		prompt      string
		fileContent []byte
		fileName    string
		auth        string
		contentType string
	}
	genCalls := make(chan upstreamCall, 2)
	editCalls := make(chan editReceived, 2)
	up := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/images/generations":
			genCalls <- upstreamCallFrom(r, body)
			_, _ = io.WriteString(w, `{"created":1700000000,"data":[{"url":"https://example.test/1.png"},{"b64_json":"`+imagePayloadMark+`"}],"usage":{"input_tokens":5,"output_tokens":10,"total_tokens":15}}`)
		case "/images/edits":
			mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			rec := editReceived{auth: r.Header.Get("Authorization"), contentType: mediaType}
			if mediaType == "multipart/form-data" && params["boundary"] != "" {
				reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
				for {
					part, err := reader.NextPart()
					if err != nil {
						break
					}
					data, _ := io.ReadAll(part)
					switch part.FormName() {
					case "model":
						rec.model = strings.TrimSpace(string(data))
					case "prompt":
						rec.prompt = string(data)
					case "image":
						rec.fileContent = data
						rec.fileName = part.FileName()
					}
				}
			}
			editCalls <- rec
			_, _ = io.WriteString(w, `{"created":1700000001,"data":[{"b64_json":"`+imagePayloadMark+`"}],"usage":{"prompt_tokens":6,"completion_tokens":2,"total_tokens":8,"prompt_tokens_details":{"cached_tokens":1}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	channel := f.createChannel("image-up", up.server.URL, "sk-image-upstream", true, true)
	f.createRoute("demo-image", store.CapabilityImagesGenerate, "image-real", channel.ID, 10)
	f.createRoute("demo-edit", store.CapabilityImagesEdit, "edit-real", channel.ID, 10)

	auth := map[string]string{"Authorization": "Bearer " + key.Secret}
	status, data, headers := f.do(http.MethodPost, "/v1/images/generations",
		[]byte(`{"model":"demo-image","prompt":"draw `+imagePayloadMark+`","n":2,"size":"1024x1024"}`), "application/json", auth)
	if status != http.StatusOK || !strings.Contains(string(data), imagePayloadMark) {
		t.Fatalf("image generation: %d %s", status, data)
	}
	genCall := <-genCalls
	if genCall.Path != "/images/generations" || genCall.Authorization != "Bearer sk-image-upstream" {
		t.Fatalf("unexpected image upstream call: %+v", genCall)
	}
	var genBody map[string]any
	_ = json.Unmarshal(genCall.Body, &genBody)
	if genBody["model"] != "image-real" || genBody["n"].(float64) != 2 || genBody["prompt"] != "draw "+imagePayloadMark {
		t.Fatalf("image request not forwarded correctly: %s", genCall.Body)
	}
	genLog, _ := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if genLog.Status != "success" || genLog.Endpoint != "images.generations" || genLog.ExternalModel != "demo-image" ||
		genLog.ImageCount == nil || *genLog.ImageCount != 2 || genLog.PromptTokens == nil || *genLog.PromptTokens != 5 ||
		genLog.CompletionTokens == nil || *genLog.CompletionTokens != 10 || genLog.TotalTokens == nil || *genLog.TotalTokens != 15 {
		t.Fatalf("unexpected image generation log: %+v", genLog)
	}
	status, raw, _ := f.do(http.MethodGet, fmt.Sprintf("/api/logs/%d", genLog.ID), nil, "", nil)
	if status != http.StatusOK || strings.Contains(string(raw), imagePayloadMark) {
		t.Fatalf("image log leaked body: %d %s", status, raw)
	}

	var multipartBody bytes.Buffer
	writer := multipart.NewWriter(&multipartBody)
	if err := writer.WriteField("model", "demo-edit"); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("prompt", "edit prompt "+imagePayloadMark); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("size", "512x512"); err != nil {
		t.Fatal(err)
	}
	filePart, err := writer.CreateFormFile("image", "cat.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = filePart.Write([]byte(imageFileMarker))
	if err := writer.WriteField("mask", "mask-not-used-in-this-test"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	status, data, headers = f.do(http.MethodPost, "/v1/images/edits", multipartBody.Bytes(), writer.FormDataContentType(), auth)
	if status != http.StatusOK || !strings.Contains(string(data), imagePayloadMark) {
		t.Fatalf("image edit: %d %s", status, data)
	}
	editCall := <-editCalls
	if editCall.contentType != "multipart/form-data" || editCall.auth != "Bearer sk-image-upstream" {
		t.Fatalf("unexpected edit call metadata: %+v", editCall)
	}
	if editCall.model != "edit-real" || editCall.prompt != "edit prompt "+imagePayloadMark ||
		string(editCall.fileContent) != imageFileMarker || editCall.fileName != "cat.png" {
		t.Fatalf("multipart fields were not preserved/rewritten: %+v", editCall)
	}
	editLog, _ := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if editLog.Status != "success" || editLog.Endpoint != "images.edits" || editLog.ExternalModel != "demo-edit" ||
		editLog.Capability != store.CapabilityImagesEdit || editLog.ImageCount == nil || *editLog.ImageCount != 1 ||
		editLog.PromptTokens == nil || *editLog.PromptTokens != 6 || editLog.CachedTokens == nil || *editLog.CachedTokens != 1 {
		t.Fatalf("unexpected image edit log: %+v", editLog)
	}
	status, raw, _ = f.do(http.MethodGet, fmt.Sprintf("/api/logs/%d", editLog.ID), nil, "", nil)
	if status != http.StatusOK || containsAny(string(raw), imagePayloadMark, imageFileMarker, key.Secret, "sk-image-upstream") {
		t.Fatalf("edit log leaked body/secret: %d %s", status, raw)
	}

	// Wrong content type is rejected before any upstream call.
	status, data, headers = f.do(http.MethodPost, "/v1/images/edits", []byte(`{"model":"demo-edit"}`), "application/json", auth)
	if status != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong image edit content type: %d %s", status, data)
	}
	select {
	case <-editCalls:
		t.Fatal("upstream was called for an invalid multipart request")
	default:
	}
	badLog, _ := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if badLog.Status != "error" || badLog.ErrorCode != "unsupported_media_type" {
		t.Fatalf("invalid edit log: %+v", badLog)
	}
}

func TestStreamingAndFailover(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()
	key := f.createAPIKey("stream-key")

	streamCalls := make(chan upstreamCall, 5)
	streamUp := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		streamCalls <- upstreamCallFrom(r, body)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, `data: {"id":"chunk-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"SECRET_STREAM_CONTENT"},"finish_reason":null}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = io.WriteString(w, `data: {"id":"chunk-2","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13,"prompt_tokens_details":{"cached_tokens":2}}}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	streamChannel := f.createChannel("stream-up", streamUp.server.URL, "sk-stream", true, true)
	f.createRoute("stream-chat", store.CapabilityChat, "stream-real", streamChannel.ID, 10)
	noInjectChannel := f.createChannel("stream-no-inject", streamUp.server.URL, "sk-stream", true, false)
	f.createRoute("stream-no-inject", store.CapabilityChat, "no-inject-real", noInjectChannel.ID, 10)

	auth := map[string]string{"Authorization": "Bearer " + key.Secret}
	streamBody := []byte(`{"model":"stream-chat","stream":true,"stream_options":{"include_usage":false},"messages":[{"role":"user","content":"hello"}]}`)
	status, data, headers := f.do(http.MethodPost, "/v1/chat/completions", streamBody, "application/json", auth)
	if status != http.StatusOK || !strings.Contains(string(data), "SECRET_STREAM_CONTENT") || !strings.Contains(string(data), "[DONE]") {
		t.Fatalf("stream request failed: %d %s", status, data)
	}
	streamCall := <-streamCalls
	var sent map[string]json.RawMessage
	_ = json.Unmarshal(streamCall.Body, &sent)
	var options map[string]any
	_ = json.Unmarshal(sent["stream_options"], &options)
	if options["include_usage"] != true {
		t.Fatalf("stream usage was not forced for injection-enabled channel: %s", streamCall.Body)
	}
	streamLog, _ := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if streamLog.Status != "success" || !streamLog.IsStream || streamLog.TotalTokens == nil || *streamLog.TotalTokens != 13 ||
		streamLog.CachedTokens == nil || *streamLog.CachedTokens != 2 || streamLog.PromptTokens == nil || *streamLog.PromptTokens != 9 {
		t.Fatalf("unexpected streaming log: %+v", streamLog)
	}

	// A channel with injection disabled must preserve the caller's stream_options.
	noInjectBody := []byte(`{"model":"stream-no-inject","stream":true,"stream_options":{"include_usage":false},"messages":[{"role":"user","content":"hello"}]}`)
	status, data, _ = f.do(http.MethodPost, "/v1/chat/completions", noInjectBody, "application/json", auth)
	if status != http.StatusOK || !strings.Contains(string(data), "[DONE]") {
		t.Fatalf("no-inject stream failed: %d %s", status, data)
	}
	noInjectCall := <-streamCalls
	sent = nil
	options = nil
	_ = json.Unmarshal(noInjectCall.Body, &sent)
	_ = json.Unmarshal(sent["stream_options"], &options)
	if options["include_usage"] != false {
		t.Fatalf("disabled injection helper changed stream_options: %s", noInjectCall.Body)
	}

	// Priority failover: a retryable upstream HTTP failure reaches the backup.
	primaryCalls := make(chan upstreamCall, 3)
	backupCalls := make(chan upstreamCall, 3)
	primary := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		primaryCalls <- upstreamCallFrom(r, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"PRIMARY_SECRET_ERROR_BODY"}}`)
	})
	backup := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		backupCalls <- upstreamCallFrom(r, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"backup reply"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`)
	})
	pChannel := f.createChannel("failover-primary", primary.server.URL, "sk-primary", true, false)
	bChannel := f.createChannel("failover-backup", backup.server.URL, "sk-backup", true, false)
	f.createRoute("failover-chat", store.CapabilityChat, "primary-model", pChannel.ID, 100)
	f.createRoute("failover-chat", store.CapabilityChat, "backup-model", bChannel.ID, 10)

	status, data, headers = f.do(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"failover-chat","messages":[]}`), "application/json", auth)
	if status != http.StatusOK || !strings.Contains(string(data), "backup reply") {
		t.Fatalf("failover request failed: %d %s", status, data)
	}
	<-primaryCalls
	<-backupCalls
	failoverLog, detail := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if failoverLog.Status != "success" || len(detail.Attempts) != 2 ||
		detail.Attempts[0].Outcome != "error" || detail.Attempts[0].StatusCode != 500 ||
		detail.Attempts[0].ErrorCode != "upstream_server_error" ||
		detail.Attempts[1].Outcome != "success" || detail.Attempts[1].ChannelName != "failover-backup" {
		t.Fatalf("unexpected failover attempts: %+v log=%+v", detail.Attempts, failoverLog)
	}
	if failoverLog.SelectedChannelName != "failover-backup" || failoverLog.SelectedUpstreamModel != "backup-model" {
		t.Fatalf("final selected route not recorded: %+v", failoverLog)
	}
	_, raw, _ := f.do(http.MethodGet, fmt.Sprintf("/api/logs/%d", failoverLog.ID), nil, "", nil)
	if strings.Contains(string(raw), "PRIMARY_SECRET_ERROR_BODY") {
		t.Fatal("upstream error body was stored in logs")
	}

	// A non-retryable request error must not hit the backup, and its error body
	// is passed through to the client (but not stored).
	badCalls := make(chan upstreamCall, 2)
	neverCalls := atomic.Int32{}
	bad := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		badCalls <- upstreamCallFrom(r, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"BAD_REQUEST_DETAIL"}}`)
	})
	never := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		neverCalls.Add(1)
		_, _ = io.WriteString(w, `{}`)
	})
	badChannel := f.createChannel("bad-primary", bad.server.URL, "sk-bad", true, false)
	neverChannel := f.createChannel("bad-backup", never.server.URL, "sk-never", true, false)
	f.createRoute("bad-chat", store.CapabilityChat, "bad-model", badChannel.ID, 100)
	f.createRoute("bad-chat", store.CapabilityChat, "never-model", neverChannel.ID, 10)

	status, data, headers = f.do(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"bad-chat","messages":[]}`), "application/json", auth)
	if status != http.StatusBadRequest || !strings.Contains(string(data), "BAD_REQUEST_DETAIL") {
		t.Fatalf("non-retryable error not passed through: %d %s", status, data)
	}
	<-badCalls
	if neverCalls.Load() != 0 {
		t.Fatal("backup was called for a non-retryable 400 error")
	}
	badLog, badDetail := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if badLog.Status != "error" || badLog.ErrorCode != "upstream_http_error" || len(badDetail.Attempts) != 1 {
		t.Fatalf("unexpected bad-request log: %+v %+v", badLog, badDetail.Attempts)
	}

	// Upstream credential failures are retried, but if all fail the client gets
	// a normalized 502 instead of a misleading gateway-401.
	authCallsA := make(chan upstreamCall, 2)
	authCallsB := make(chan upstreamCall, 2)
	authA := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		authCallsA <- upstreamCallFrom(r, body)
		w.WriteHeader(http.StatusUnauthorized)
	})
	authB := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		authCallsB <- upstreamCallFrom(r, body)
		w.WriteHeader(http.StatusUnauthorized)
	})
	authChannelA := f.createChannel("auth-primary", authA.server.URL, "sk-a", true, false)
	authChannelB := f.createChannel("auth-backup", authB.server.URL, "sk-b", true, false)
	f.createRoute("auth-chat", store.CapabilityChat, "auth-model", authChannelA.ID, 100)
	f.createRoute("auth-chat", store.CapabilityChat, "auth-model", authChannelB.ID, 10)
	status, data, headers = f.do(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"auth-chat","messages":[]}`), "application/json", auth)
	if status != http.StatusBadGateway || !strings.Contains(string(data), "upstream_auth_error") {
		t.Fatalf("upstream auth failure not normalized: %d %s", status, data)
	}
	<-authCallsA
	<-authCallsB
	authLog, authDetail := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if authLog.Status != "error" || authLog.StatusCode != http.StatusBadGateway || len(authDetail.Attempts) != 2 ||
		authDetail.Attempts[0].ErrorCode != "upstream_auth_error" || authDetail.Attempts[1].ErrorCode != "upstream_auth_error" {
		t.Fatalf("unexpected auth failure log: %+v %+v", authLog, authDetail.Attempts)
	}
}

func TestTimeoutDoesNotFailover(t *testing.T) {
	f := newTestFixture(t, func(cfg *config.Config) {
		cfg.UpstreamResponseHeaderTTL = 250 * time.Millisecond
	})
	_ = f.initialAdminSetup()
	key := f.createAPIKey("timeout-key")

	slowCalls := atomic.Int32{}
	backupCalls := atomic.Int32{}
	slow := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		slowCalls.Add(1)
		select {
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"late"}`)
		}
	})
	backup := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		backupCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"should-not-run"}`)
	})
	slowChannel := f.createChannel("timeout-primary", slow.server.URL, "sk-slow", true, false)
	backupChannel := f.createChannel("timeout-backup", backup.server.URL, "sk-backup", true, false)
	f.createRoute("timeout-chat", store.CapabilityChat, "slow-model", slowChannel.ID, 100)
	f.createRoute("timeout-chat", store.CapabilityChat, "backup-model", backupChannel.ID, 10)

	started := time.Now()
	status, data, headers := f.do(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"timeout-chat","messages":[]}`), "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	elapsed := time.Since(started)
	if status != http.StatusGatewayTimeout || !strings.Contains(string(data), "upstream_timeout") {
		t.Fatalf("timeout response: %d %s", status, data)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout handling took too long: %v", elapsed)
	}
	time.Sleep(50 * time.Millisecond)
	if backupCalls.Load() != 0 {
		t.Fatalf("backup was called after an upstream timeout (%d calls)", backupCalls.Load())
	}
	if slowCalls.Load() != 1 {
		t.Fatalf("slow primary call count = %d", slowCalls.Load())
	}
	log, detail := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if log.Status != "error" || log.StatusCode != http.StatusGatewayTimeout || log.ErrorCode != "upstream_timeout" ||
		len(detail.Attempts) != 1 || detail.Attempts[0].Outcome != "timeout" || detail.Attempts[0].ErrorCode != "upstream_timeout" {
		t.Fatalf("unexpected timeout log: %+v %+v", log, detail.Attempts)
	}
}
