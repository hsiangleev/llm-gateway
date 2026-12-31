package server

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"llm-gateway/internal/store"
)

// bufferedParser extracts usage and, for image endpoints, the number of
// returned images from a complete non-stream JSON response.
type bufferedParser func([]byte) (*usageInfo, *int64)

func chatBufferedParser(data []byte) (*usageInfo, *int64) {
	return usageFromJSON(data), nil
}

func imageBufferedParser(data []byte) (*usageInfo, *int64) {
	images, usage := imageUsageFromJSON(data)
	return usage, images
}

func (s *Server) relayBufferedSuccess(w http.ResponseWriter, r *http.Request, tr *relayTrace,
	route *store.RelayRoute, started time.Time, resp *http.Response, parser bufferedParser) {
	buf, complete, err := readUpstreamUpTo(resp.Body, s.cfg.MaxUpstreamResponseBytes)
	_ = resp.Body.Close()
	if err != nil {
		if r.Context().Err() != nil {
			s.recordAttempt(tr, route, started, 0, "canceled", "client_canceled", "client canceled request")
			tr.fail(499, "canceled", "client_canceled", "client canceled request")
			return
		}
		slog.Warn("read upstream response failed", "error", err, "channel_id", route.ChannelID, "request_id", tr.log.RequestID)
		s.recordAttempt(tr, route, started, 0, "error", "upstream_response_error", "failed to read upstream response")
		tr.fail(http.StatusBadGateway, "error", "upstream_response_error", "failed to read upstream response")
		writeAPIError(w, http.StatusBadGateway, "upstream_response_error", "failed to read upstream response")
		return
	}
	var usage *usageInfo
	var images *int64
	if complete && parser != nil {
		usage, images = parser(buf)
	}
	tr.applyUsage(usage)
	if images != nil {
		tr.log.ImageCount = images
	}
	n, writeErr := writeBufferedSuccess(w, resp, buf, complete)
	tr.log.ResponseBytes = n
	if writeErr != nil {
		tr.fail(resp.StatusCode, "canceled", "client_canceled", "client disconnected while receiving response")
		s.recordAttempt(tr, route, started, resp.StatusCode, "canceled", "client_canceled", "client disconnected")
		return
	}
	tr.log.Status = "success"
	tr.log.StatusCode = resp.StatusCode
	s.recordAttempt(tr, route, started, resp.StatusCode, "success", "", "")
}

func (s *Server) relayStreamSuccess(w http.ResponseWriter, r *http.Request, tr *relayTrace,
	route *store.RelayRoute, started time.Time, resp *http.Response) {
	written, usage, err, writeFailed := proxySSE(w, resp)
	_ = resp.Body.Close()
	tr.applyUsage(usage)
	tr.log.ResponseBytes = written
	if err == nil {
		tr.log.Status = "success"
		tr.log.StatusCode = resp.StatusCode
		s.recordAttempt(tr, route, started, resp.StatusCode, "success", "", "")
		return
	}
	if writeFailed || r.Context().Err() != nil {
		tr.fail(resp.StatusCode, "canceled", "client_canceled", "client disconnected during streaming")
		s.recordAttempt(tr, route, started, resp.StatusCode, "canceled", "client_canceled", "client disconnected during streaming")
		return
	}
	slog.Warn("stream read failed", "error", err, "channel_id", route.ChannelID, "request_id", tr.log.RequestID)
	tr.fail(resp.StatusCode, "error", "stream_interrupted", "upstream stream ended unexpectedly")
	s.recordAttempt(tr, route, started, resp.StatusCode, "error", "stream_interrupted", "upstream stream ended unexpectedly")
}

// proxySSE relays every byte line-by-line while extracting usage from data:
// events. Headers must not have been written yet.
func proxySSE(w http.ResponseWriter, resp *http.Response) (written int64, usage *usageInfo, err error, writeFailed bool) {
	copyResponseHeaders(w.Header(), resp.Header, true)
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	reader := bufio.NewReader(resp.Body)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if u := usageFromSSELine(line); u != nil {
				usage = u
			}
			n, writeErr := w.Write(line)
			written += int64(n)
			if writeErr != nil {
				return written, usage, writeErr, true
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return written, usage, nil, false
			}
			return written, usage, readErr, false
		}
	}
}

// relayUpstreamFailure handles any non-2xx upstream response. It returns true
// only when the caller should continue with the next lower-priority route.
func (s *Server) relayUpstreamFailure(w http.ResponseWriter, r *http.Request, tr *relayTrace,
	route *store.RelayRoute, started time.Time, resp *http.Response, hasMore bool) bool {
	failure := classifyUpstreamStatus(resp.StatusCode)
	outcome := "error"
	if failure.Code == "upstream_timeout" {
		outcome = "timeout"
	}
	if failure.NormalizeOnly {
		drainAndClose(resp.Body)
		s.recordAttempt(tr, route, started, resp.StatusCode, outcome, failure.Code, failure.Message)
		if failure.Retryable && hasMore {
			return true
		}
		tr.fail(http.StatusBadGateway, "error", failure.Code, failure.Message)
		writeAPIError(w, http.StatusBadGateway, failure.Code, failure.Message)
		return false
	}
	if failure.Retryable && hasMore {
		drainAndClose(resp.Body)
		s.recordAttempt(tr, route, started, resp.StatusCode, outcome, failure.Code, failure.Message)
		return true
	}
	body := readUpstreamErrorBody(resp)
	_ = resp.Body.Close()
	s.recordAttempt(tr, route, started, resp.StatusCode, outcome, failure.Code, failure.Message)
	tr.fail(resp.StatusCode, "error", failure.Code, failure.Message)
	relayUpstreamError(w, resp, body)
	return false
}

// waitForContext is useful to make cancellation checks explicit before starting
// an upstream attempt.
func contextCanceled(ctx context.Context) bool {
	return ctx.Err() != nil
}
