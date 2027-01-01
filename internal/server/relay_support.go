package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"llm-gateway/internal/secure"
	"llm-gateway/internal/store"
)

const upstreamErrorBodyLimit = 1 << 20

type relayTrace struct {
	log       *store.RequestLog
	start     time.Time
	attemptNo int
}

func (s *Server) beginTrace(w http.ResponseWriter, r *http.Request, key *store.APIKey, endpoint string) (*relayTrace, bool) {
	requestID, err := secure.RandomHex(12)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to create request id")
		return nil, false
	}
	requestID = "req_" + requestID
	start := time.Now()
	reqBytes := int64(0)
	if r.ContentLength > 0 {
		reqBytes = r.ContentLength
	}
	keyID := key.ID
	entry := &store.RequestLog{
		CreatedAt: start.UnixMilli(), RequestID: requestID, APIKeyID: &keyID, KeyName: key.Name,
		Endpoint: endpoint, Status: "pending", ClientIP: clientIP(r), RequestBytes: reqBytes,
	}
	if err := s.store.StartRequest(r.Context(), requestID, start, key, endpoint, reqBytes, clientIP(r)); err != nil {
		slog.Error("start request log failed", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to record request")
		return nil, false
	}
	w.Header().Set("X-Request-Id", requestID)
	return &relayTrace{log: entry, start: start}, true
}

func (t *relayTrace) finish(s *Server) {
	now := time.Now()
	if t.log.Status == "pending" || t.log.Status == "" {
		t.log.Status = "error"
		t.log.ErrorCode = "internal_error"
		t.log.ErrorMessage = "请求未正常完成"
	}
	if t.log.StatusCode == 0 {
		t.log.StatusCode = http.StatusInternalServerError
	}
	if t.log.CompletedAt == nil {
		v := now.UnixMilli()
		t.log.CompletedAt = &v
	}
	t.log.LatencyMS = *t.log.CompletedAt - t.log.CreatedAt
	if t.log.LatencyMS < 0 {
		t.log.LatencyMS = 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.store.FinishRequest(ctx, t.log); err != nil {
		slog.Error("finish request log failed", "error", err, "request_id", t.log.RequestID)
	}
}

func (t *relayTrace) fail(statusCode int, status, code, message string) {
	t.log.Status = status
	t.log.StatusCode = statusCode
	t.log.ErrorCode = code
	t.log.ErrorMessage = message
}

// markFirstToken records the time from the request start to the first
// generated token. It is only called for streaming responses.
func (t *relayTrace) markFirstToken() {
	if t.log.FirstTokenMS != nil {
		return
	}
	ms := time.Since(t.start).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	t.log.FirstTokenMS = &ms
}

func (t *relayTrace) selectRoute(route *store.RelayRoute) {
	t.log.SelectedChannelID = int64Ptr(route.ChannelID)
	t.log.SelectedChannelName = route.ChannelName
	t.log.SelectedUpstreamModel = route.UpstreamModel
}

func int64Ptr(v int64) *int64 {
	return &v
}

func (s *Server) recordAttempt(tr *relayTrace, route *store.RelayRoute, started time.Time, statusCode int, outcome, code, message string) {
	tr.attemptNo++
	now := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	attempt := store.AttemptLog{
		RequestID: tr.log.RequestID, AttemptNo: tr.attemptNo, ChannelID: int64Ptr(route.ChannelID),
		ChannelName: route.ChannelName, UpstreamModel: route.UpstreamModel, Priority: route.Priority,
		StartedAt: started.UnixMilli(), LatencyMS: max(0, now.Sub(started).Milliseconds()), StatusCode: statusCode,
		Outcome: outcome, ErrorCode: code, ErrorMessage: message,
	}
	if err := s.store.AddAttempt(ctx, attempt); err != nil {
		slog.Warn("record upstream attempt failed", "error", err, "request_id", tr.log.RequestID)
	}
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	errType := "invalid_request_error"
	switch {
	case status == http.StatusUnauthorized:
		errType = "authentication_error"
	case status == http.StatusTooManyRequests:
		errType = "rate_limit_error"
	case status >= 500:
		errType = "server_error"
	}
	writeJSON(w, status, errorBody{Error: errorDetail{Message: message, Type: errType, Code: code}})
}

func (s *Server) authenticateAPIKey(w http.ResponseWriter, r *http.Request) (*store.APIKey, bool) {
	token := ""
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		parts := strings.Fields(auth)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			token = strings.TrimSpace(parts[1])
		}
	}
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-API-Key"))
	}
	if token == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeAPIError(w, http.StatusUnauthorized, "invalid_api_key", "missing API key")
		return nil, false
	}
	key, err := s.store.LookupAPIKeyByHash(r.Context(), secure.SHA256Hex(token))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeAPIError(w, http.StatusUnauthorized, "invalid_api_key", "invalid API key")
			return nil, false
		}
		slog.Error("api key lookup failed", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return nil, false
	}
	if !key.Enabled {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeAPIError(w, http.StatusUnauthorized, "invalid_api_key", "API key is disabled")
		return nil, false
	}
	if err := s.store.TouchAPIKey(r.Context(), key.ID); err != nil {
		slog.Warn("touch API key failed", "error", err)
	}
	return key, true
}

func (s *Server) readRequestBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return io.ReadAll(r.Body)
}

func (s *Server) newUpstreamRequest(ctx context.Context, route *store.RelayRoute, urlPath, contentType, accept string, body []byte) (*http.Request, error) {
	apiKey := ""
	if route.APIKeyEnc != "" {
		decrypted, err := s.cipher.Decrypt(route.APIKeyEnc)
		if err != nil {
			return nil, err
		}
		apiKey = decrypted
	}
	target := strings.TrimRight(route.BaseURL, "/") + "/" + strings.TrimLeft(urlPath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, errors.New("upstream URL must use http or https")
	}
	if req.URL.Host == "" {
		return nil, errors.New("upstream URL host is empty")
	}
	req.Header.Set("Content-Type", contentType)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "llm-gateway/"+Version)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	return req, nil
}

type transportClassification struct {
	Outcome        string
	Code           string
	Message        string
	HTTPStatus     int
	Retryable      bool
	ClientCanceled bool
}

func classifyTransportError(ctx context.Context, err error) transportClassification {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return transportClassification{Outcome: "timeout", Code: "upstream_timeout", Message: "upstream request timed out",
				HTTPStatus: http.StatusGatewayTimeout, Retryable: false}
		}
		return transportClassification{Outcome: "canceled", Code: "client_canceled", Message: "client canceled request",
			HTTPStatus: 499, Retryable: false, ClientCanceled: true}
	}
	if errors.Is(err, context.Canceled) {
		return transportClassification{Outcome: "canceled", Code: "client_canceled", Message: "request was canceled",
			HTTPStatus: 499, Retryable: false, ClientCanceled: true}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() || errors.Is(err, context.DeadlineExceeded) {
		return transportClassification{Outcome: "timeout", Code: "upstream_timeout", Message: "upstream request timed out",
			HTTPStatus: http.StatusGatewayTimeout, Retryable: false}
	}
	return transportClassification{Outcome: "error", Code: "upstream_connection_error", Message: "upstream connection failed",
		HTTPStatus: http.StatusBadGateway, Retryable: true}
}

type upstreamFailure struct {
	Code          string
	Message       string
	Retryable     bool
	NormalizeOnly bool
}

func classifyUpstreamStatus(status int) upstreamFailure {
	switch {
	case status == http.StatusTooManyRequests:
		return upstreamFailure{Code: "upstream_rate_limited", Message: "upstream rate limited the request", Retryable: true}
	case status >= 500:
		return upstreamFailure{Code: "upstream_server_error", Message: "upstream returned a server error", Retryable: true}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return upstreamFailure{Code: "upstream_auth_error", Message: "upstream authentication failed", Retryable: true, NormalizeOnly: true}
	case status >= 300 && status < 400:
		return upstreamFailure{Code: "upstream_redirect", Message: "upstream returned an unexpected redirect", Retryable: false, NormalizeOnly: true}
	case status == http.StatusRequestTimeout:
		return upstreamFailure{Code: "upstream_timeout", Message: "upstream timed out", Retryable: false}
	default:
		return upstreamFailure{Code: "upstream_http_error", Message: "upstream returned an error", Retryable: false}
	}
}

func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}

func copyResponseHeaders(dst, src http.Header, omitContentLength bool) {
	connectionTokens := map[string]bool{}
	for _, v := range src.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			connectionTokens[strings.ToLower(strings.TrimSpace(token))] = true
		}
	}
	excluded := map[string]bool{
		"connection": true, "proxy-connection": true, "keep-alive": true,
		"proxy-authenticate": true, "proxy-authorization": true, "te": true, "trailer": true,
		"transfer-encoding": true, "upgrade": true, "set-cookie": true, "x-request-id": true,
		"www-authenticate": true, "server": true, "date": true,
	}
	for key, values := range src {
		lower := strings.ToLower(key)
		if excluded[lower] || connectionTokens[lower] {
			continue
		}
		if omitContentLength && lower == "content-length" {
			continue
		}
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

// readUpstreamUpTo buffers at most max+1 bytes. When complete is false, all
// returned bytes are a prefix that must still be sent to the client, followed
// by the unread remainder of body.
func readUpstreamUpTo(body io.Reader, max int64) (buf []byte, complete bool, err error) {
	buf, err = io.ReadAll(io.LimitReader(body, max+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(buf)) <= max {
		return buf, true, nil
	}
	return buf, false, nil
}

// writeBufferedSuccess relays a successful non-stream response. For an
// oversized response it forwards the buffered prefix and streams the rest,
// preserving the data even though token usage will be unknown.
func writeBufferedSuccess(w http.ResponseWriter, resp *http.Response, buf []byte, complete bool) (int64, error) {
	copyResponseHeaders(w.Header(), resp.Header, true)
	if complete {
		w.Header().Set("Content-Length", strconv.Itoa(len(buf)))
		w.WriteHeader(resp.StatusCode)
		n, err := w.Write(buf)
		return int64(n), err
	}
	w.WriteHeader(resp.StatusCode)
	written := 0
	for len(buf) > 0 {
		n, err := w.Write(buf[:min(len(buf), 32<<10)])
		written += n
		buf = buf[n:]
		if err != nil {
			return int64(written), err
		}
	}
	n, err := io.Copy(w, resp.Body)
	written += int(n)
	return int64(written), err
}

func readUpstreamErrorBody(resp *http.Response) []byte {
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, upstreamErrorBodyLimit))
	return buf
}

func relayUpstreamError(w http.ResponseWriter, resp *http.Response, body []byte) {
	copyResponseHeaders(w.Header(), resp.Header, true)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
