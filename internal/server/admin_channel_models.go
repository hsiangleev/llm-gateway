package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"llm-gateway/internal/store"
)

const (
	upstreamModelListTimeout  = 12 * time.Second
	maxUpstreamModelListBytes = 4 << 20
	maxUpstreamModelCount     = 5000
	maxUpstreamModelIDLength  = 128
)

func decodeUpstreamModelList(body []byte) ([]string, error) {
	var envelope struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	if envelope.Data == nil {
		return nil, errors.New("upstream model list has no data array")
	}
	seen := make(map[string]struct{}, len(envelope.Data))
	models := make([]string, 0, len(envelope.Data))
	for _, raw := range envelope.Data {
		var id string
		if err := json.Unmarshal(raw, &id); err != nil {
			var item struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &item) != nil {
				continue
			}
			id = item.ID
		}
		id = strings.TrimSpace(id)
		if id == "" || len([]rune(id)) > maxUpstreamModelIDLength {
			continue
		}
		if strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		models = append(models, id)
		if len(models) >= maxUpstreamModelCount {
			break
		}
	}
	sort.Strings(models)
	return models, nil
}

func (s *Server) handleChannelModels(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	channel, err := s.store.GetChannel(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "上游不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	apiKey := ""
	if channel.APIKeyEnc != "" {
		plain, err := s.cipher.Decrypt(channel.APIKeyEnc)
		if err != nil {
			writeServerError(w, err)
			return
		}
		apiKey = plain
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamModelListTimeout)
	defer cancel()
	target := strings.TrimRight(channel.BaseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream_models_unavailable", "无法获取上游模型列表，可直接手动输入")
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "llm-gateway/"+Version)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "upstream_models_timeout", "获取上游模型列表超时，可直接手动输入")
			return
		}
		writeError(w, http.StatusBadGateway, "upstream_models_unavailable", "无法获取上游模型列表，可直接手动输入")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		writeError(w, http.StatusBadGateway, "upstream_models_unavailable",
			fmt.Sprintf("上游模型列表请求失败（HTTP %d），可直接手动输入", resp.StatusCode))
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamModelListBytes+1))
	if err != nil || len(body) > maxUpstreamModelListBytes {
		writeError(w, http.StatusBadGateway, "upstream_models_invalid", "上游返回的模型列表过大或读取失败，可直接手动输入")
		return
	}
	models, err := decodeUpstreamModelList(body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream_models_invalid", "上游返回的模型列表格式无法识别，可直接手动输入")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}
