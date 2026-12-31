package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestChannelModelsEndpoint(t *testing.T) {
	f := newTestFixture(t, nil)
	f.initialAdminSetup()

	var listCalls atomic.Int32
	up := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		listCalls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.Error(w, "unexpected model list request", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-list-key" || r.Header.Get("Accept") != "application/json" {
			http.Error(w, "missing upstream authentication", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[
			{"id":"z-model"},
			{"id":"a-model"},
			"deepseek-flash",
			{"id":"a-model"},
			{"id":"  spaced-model  "},
			{"id":"bad model"},
			{"id":""},
			{"id":123},
			{"id":"`+strings.Repeat("x", 300)+`"}
		]}`)
	})
	channel := f.createChannel("list-upstream", up.server.URL+"/v1", "sk-list-key", true, false)
	status, data, _ := f.do(http.MethodGet, fmt.Sprintf("/api/channels/%d/models", channel.ID), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("model list status %d: %s", status, data)
	}
	body := decodeBody[struct {
		Models []string `json:"models"`
	}](t, data)
	want := []string{"a-model", "deepseek-flash", "spaced-model", "z-model"}
	if strings.Join(body.Models, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %#v, want %#v", body.Models, want)
	}
	if listCalls.Load() != 1 {
		t.Fatalf("upstream model list calls = %d", listCalls.Load())
	}

	emptyUp := newTestUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
	})
	emptyChannel := f.createChannel("empty-list-upstream", emptyUp.server.URL, "", true, false)
	status, data, _ = f.do(http.MethodGet, fmt.Sprintf("/api/channels/%d/models", emptyChannel.ID), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("empty model list status %d: %s", status, data)
	}
	emptyBody := decodeBody[struct {
		Models []string `json:"models"`
	}](t, data)
	if emptyBody.Models == nil || len(emptyBody.Models) != 0 {
		t.Fatalf("empty model list should be an empty array: %s", data)
	}

	invalidUp := newTestUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"unexpected":true}`)
	})
	invalidChannel := f.createChannel("invalid-list-upstream", invalidUp.server.URL, "", true, false)
	status, data, _ = f.do(http.MethodGet, fmt.Sprintf("/api/channels/%d/models", invalidChannel.ID), nil, "", nil)
	if status != http.StatusBadGateway || testErrorCode(t, data) != "upstream_models_invalid" {
		t.Fatalf("invalid model list: status=%d body=%s", status, data)
	}

	errorUp := newTestUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		http.Error(w, "upstream failure body", http.StatusInternalServerError)
	})
	errorChannel := f.createChannel("error-list-upstream", errorUp.server.URL, "", true, false)
	status, data, _ = f.do(http.MethodGet, fmt.Sprintf("/api/channels/%d/models", errorChannel.ID), nil, "", nil)
	if status != http.StatusBadGateway || testErrorCode(t, data) != "upstream_models_unavailable" ||
		!strings.Contains(string(data), "HTTP 500") || strings.Contains(string(data), "upstream failure body") {
		t.Fatalf("upstream error model list: status=%d body=%s", status, data)
	}

	status, data, _ = f.do(http.MethodGet, "/api/channels/99999/models", nil, "", nil)
	if status != http.StatusNotFound || testErrorCode(t, data) != "not_found" {
		t.Fatalf("missing channel model list: status=%d body=%s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, "/api/channels/not-a-number/models", nil, "", nil)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_id" {
		t.Fatalf("invalid channel ID model list: status=%d body=%s", status, data)
	}
}

func TestDecodeUpstreamModelListRejectsMalformedEnvelope(t *testing.T) {
	for _, input := range []string{`not-json`, `{}`, `{"data":null}`, `[]`} {
		if models, err := decodeUpstreamModelList([]byte(input)); err == nil {
			t.Fatalf("decode %q unexpectedly succeeded: %#v", input, models)
		}
	}
	models, err := decodeUpstreamModelList([]byte(`{"data":[{"id":"b"},{"id":"a"}]}`))
	if err != nil || len(models) != 2 || models[0] != "a" || models[1] != "b" {
		t.Fatalf("valid model list decode: models=%#v err=%v", models, err)
	}
}
