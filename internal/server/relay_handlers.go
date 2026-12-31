package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"llm-gateway/internal/store"
)

type upstreamBodyBuilder func(route *store.RelayRoute) (body []byte, contentType string, err error)

// executeRoutes tries routes in priority order. It is the single place that
// implements the failover policy: connection failures, 429, 5xx and upstream
// credential failures may move to a lower priority route; timeouts, client
// cancellation, request-validation errors and any failure after streaming has
// started never do.
func (s *Server) executeRoutes(w http.ResponseWriter, r *http.Request, tr *relayTrace, routes []store.RelayRoute,
	urlPath, accept string, stream bool, build upstreamBodyBuilder, parser bufferedParser) {
	for i := range routes {
		route := &routes[i]
		if contextCanceled(r.Context()) {
			tr.fail(499, "canceled", "client_canceled", "client canceled request")
			return
		}
		tr.selectRoute(route)
		started := time.Now()
		body, contentType, err := build(route)
		if err != nil {
			slog.Warn("build upstream request body failed", "error", err, "channel_id", route.ChannelID, "request_id", tr.log.RequestID)
			tr.fail(http.StatusInternalServerError, "error", "internal_error", "failed to build upstream request")
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to build upstream request")
			return
		}
		req, err := s.newUpstreamRequest(r.Context(), route, urlPath, contentType, accept, body)
		if err != nil {
			slog.Warn("invalid upstream configuration", "error", err, "channel_id", route.ChannelID, "request_id", tr.log.RequestID)
			s.recordAttempt(tr, route, started, 0, "error", "upstream_configuration_error", "upstream configuration is invalid")
			if i < len(routes)-1 {
				continue
			}
			tr.fail(http.StatusBadGateway, "error", "upstream_configuration_error", "upstream configuration is invalid")
			writeAPIError(w, http.StatusBadGateway, "upstream_configuration_error", "upstream configuration is invalid")
			return
		}
		resp, err := s.client.Do(req)
		if err != nil {
			classification := classifyTransportError(r.Context(), err)
			s.recordAttempt(tr, route, started, 0, classification.Outcome, classification.Code, classification.Message)
			if classification.ClientCanceled {
				tr.fail(classification.HTTPStatus, "canceled", classification.Code, classification.Message)
				return
			}
			if classification.Retryable && i < len(routes)-1 {
				// A connection-level failure happened before any response bytes
				// were sent to the client. This is the only pre-response error
				// class (besides explicit HTTP failures below) that fails over.
				continue
			}
			tr.fail(classification.HTTPStatus, "error", classification.Code, classification.Message)
			writeAPIError(w, classification.HTTPStatus, classification.Code, classification.Message)
			return
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if stream {
				s.relayStreamSuccess(w, r, tr, route, started, resp)
			} else {
				s.relayBufferedSuccess(w, r, tr, route, started, resp, parser)
			}
			return
		}
		if s.relayUpstreamFailure(w, r, tr, route, started, resp, i < len(routes)-1) {
			continue
		}
		return
	}
	tr.fail(http.StatusBadGateway, "error", "no_available_upstream", "all configured upstreams failed")
	writeAPIError(w, http.StatusBadGateway, "no_available_upstream", "all configured upstreams failed")
}

func parseJSONRoot(body []byte) (map[string]json.RawMessage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, err
	}
	if root == nil {
		return nil, errors.New("request body must be a JSON object")
	}
	return root, nil
}

func readModel(root map[string]json.RawMessage) (string, error) {
	raw, ok := root["model"]
	if !ok {
		return "", errors.New("model is required")
	}
	var model string
	if err := json.Unmarshal(raw, &model); err != nil {
		return "", errors.New("model must be a string")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return "", errors.New("model is required")
	}
	return model, nil
}

func readStream(root map[string]json.RawMessage) (bool, error) {
	raw, ok := root["stream"]
	if !ok {
		return false, nil
	}
	var stream bool
	if err := json.Unmarshal(raw, &stream); err != nil {
		return false, errors.New("stream must be a boolean")
	}
	return stream, nil
}

// buildJSONBody copies the caller's JSON object, replaces only model and,
// optionally, enables stream_options.include_usage for channels that accept
// the OpenAI/DeepSeek extension.
func buildJSONBody(root map[string]json.RawMessage, upstreamModel string, stream, injectStreamUsage bool) ([]byte, error) {
	out := make(map[string]json.RawMessage, len(root)+1)
	for key, value := range root {
		out[key] = value
	}
	model, err := json.Marshal(upstreamModel)
	if err != nil {
		return nil, err
	}
	out["model"] = model
	if stream && injectStreamUsage {
		options := map[string]json.RawMessage{}
		if raw, ok := out["stream_options"]; ok {
			var existing map[string]json.RawMessage
			if json.Unmarshal(raw, &existing) == nil && existing != nil {
				options = existing
			}
		}
		options["include_usage"] = json.RawMessage("true")
		encoded, err := json.Marshal(options)
		if err != nil {
			return nil, err
		}
		out["stream_options"] = encoded
	}
	return json.Marshal(out)
}

func (s *Server) readRelayBody(w http.ResponseWriter, r *http.Request, tr *relayTrace) ([]byte, bool) {
	body, err := s.readRequestBody(w, r, s.cfg.MaxRequestBodyBytes)
	if err != nil {
		switch {
		case r.Context().Err() != nil:
			tr.fail(499, "canceled", "client_canceled", "client canceled request")
		case isBodyTooLarge(err):
			tr.fail(http.StatusRequestEntityTooLarge, "error", "request_too_large", "request body too large")
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body too large")
		default:
			tr.fail(http.StatusBadRequest, "error", "invalid_request", "failed to read request body")
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "failed to read request body")
		}
		return nil, false
	}
	tr.log.RequestBytes = int64(len(body))
	return body, true
}

func (s *Server) failInvalidJSON(w http.ResponseWriter, tr *relayTrace, err error) {
	slog.Debug("invalid relay JSON request", "error", err)
	tr.fail(http.StatusBadRequest, "error", "invalid_json", "request body must be a valid JSON object")
	writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be a valid JSON object")
}

func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	key, ok := s.authenticateAPIKey(w, r)
	if !ok {
		return
	}
	tr, ok := s.beginTrace(w, r, key, "chat.completions")
	if !ok {
		return
	}
	defer tr.finish(s)

	body, ok := s.readRelayBody(w, r, tr)
	if !ok {
		return
	}
	root, err := parseJSONRoot(body)
	if err != nil {
		s.failInvalidJSON(w, tr, err)
		return
	}
	model, err := readModel(root)
	if err != nil {
		tr.fail(http.StatusBadRequest, "error", "invalid_request", err.Error())
		writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	stream, err := readStream(root)
	if err != nil {
		tr.fail(http.StatusBadRequest, "error", "invalid_request", err.Error())
		writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	tr.log.ExternalModel = model
	tr.log.Capability = store.CapabilityChat
	tr.log.IsStream = stream

	routes, err := s.store.ActiveRelayRoutes(r.Context(), model, store.CapabilityChat)
	if err != nil {
		writeServerError(w, err)
		tr.fail(http.StatusInternalServerError, "error", "internal_error", "failed to resolve model")
		return
	}
	if len(routes) == 0 {
		tr.fail(http.StatusNotFound, "error", "model_not_found", "model not found or no available upstream for this endpoint")
		writeAPIError(w, http.StatusNotFound, "model_not_found", "model not found or no available upstream for this endpoint")
		return
	}
	parser := bufferedParser(chatBufferedParser)
	accept := "application/json"
	if stream {
		parser = nil
		accept = "text/event-stream"
	}
	s.executeRoutes(w, r, tr, routes, "/chat/completions", accept, stream, func(route *store.RelayRoute) ([]byte, string, error) {
		body, err := buildJSONBody(root, route.UpstreamModel, stream, route.InjectStreamUsage)
		return body, "application/json", err
	}, parser)
}

func (s *Server) handleImageGenerations(w http.ResponseWriter, r *http.Request) {
	key, ok := s.authenticateAPIKey(w, r)
	if !ok {
		return
	}
	tr, ok := s.beginTrace(w, r, key, "images.generations")
	if !ok {
		return
	}
	defer tr.finish(s)

	body, ok := s.readRelayBody(w, r, tr)
	if !ok {
		return
	}
	root, err := parseJSONRoot(body)
	if err != nil {
		s.failInvalidJSON(w, tr, err)
		return
	}
	model, err := readModel(root)
	if err != nil {
		tr.fail(http.StatusBadRequest, "error", "invalid_request", err.Error())
		writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	tr.log.ExternalModel = model
	tr.log.Capability = store.CapabilityImagesGenerate

	routes, err := s.store.ActiveRelayRoutes(r.Context(), model, store.CapabilityImagesGenerate)
	if err != nil {
		writeServerError(w, err)
		tr.fail(http.StatusInternalServerError, "error", "internal_error", "failed to resolve model")
		return
	}
	if len(routes) == 0 {
		tr.fail(http.StatusNotFound, "error", "model_not_found", "model not found or no available upstream for this endpoint")
		writeAPIError(w, http.StatusNotFound, "model_not_found", "model not found or no available upstream for this endpoint")
		return
	}
	s.executeRoutes(w, r, tr, routes, "/images/generations", "application/json", false, func(route *store.RelayRoute) ([]byte, string, error) {
		body, err := buildJSONBody(root, route.UpstreamModel, false, false)
		return body, "application/json", err
	}, imageBufferedParser)
}

func (s *Server) handleImageEdits(w http.ResponseWriter, r *http.Request) {
	key, ok := s.authenticateAPIKey(w, r)
	if !ok {
		return
	}
	tr, ok := s.beginTrace(w, r, key, "images.edits")
	if !ok {
		return
	}
	defer tr.finish(s)

	body, ok := s.readRelayBody(w, r, tr)
	if !ok {
		return
	}
	input, err := parseMultipartInput(body, r.Header.Get("Content-Type"))
	if err != nil {
		status := http.StatusBadRequest
		code := "invalid_multipart"
		if strings.Contains(err.Error(), "Content-Type must") {
			status = http.StatusUnsupportedMediaType
			code = "unsupported_media_type"
		}
		tr.fail(status, "error", code, err.Error())
		writeAPIError(w, status, code, err.Error())
		return
	}
	tr.log.ExternalModel = input.model
	tr.log.Capability = store.CapabilityImagesEdit

	routes, err := s.store.ActiveRelayRoutes(r.Context(), input.model, store.CapabilityImagesEdit)
	if err != nil {
		writeServerError(w, err)
		tr.fail(http.StatusInternalServerError, "error", "internal_error", "failed to resolve model")
		return
	}
	if len(routes) == 0 {
		tr.fail(http.StatusNotFound, "error", "model_not_found", "model not found or no available upstream for this endpoint")
		writeAPIError(w, http.StatusNotFound, "model_not_found", "model not found or no available upstream for this endpoint")
		return
	}
	s.executeRoutes(w, r, tr, routes, "/images/edits", "application/json", false, func(route *store.RelayRoute) ([]byte, string, error) {
		return buildMultipartBody(input, route.UpstreamModel)
	}, imageBufferedParser)
}

type modelObject struct {
	ID           string   `json:"id"`
	Object       string   `json:"object"`
	Created      int64    `json:"created"`
	OwnedBy      string   `json:"owned_by"`
	Capabilities []string `json:"capabilities,omitempty"`
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	key, ok := s.authenticateAPIKey(w, r)
	if !ok {
		return
	}
	tr, ok := s.beginTrace(w, r, key, "models.list")
	if !ok {
		return
	}
	defer tr.finish(s)

	models, err := s.store.EnabledModels(r.Context())
	if err != nil {
		tr.fail(http.StatusInternalServerError, "error", "internal_error", "failed to load models")
		writeServerError(w, err)
		return
	}
	data := make([]modelObject, 0, len(models))
	for _, m := range models {
		data = append(data, modelObject{ID: m.Alias, Object: "model", Created: m.CreatedAt / 1000,
			OwnedBy: "llm-gateway", Capabilities: m.Capabilities})
	}
	tr.log.Status = "success"
	tr.log.StatusCode = http.StatusOK
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}
