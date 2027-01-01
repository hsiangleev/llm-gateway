package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"llm-gateway/internal/store"
)

type channelResponse struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	BaseURL           string `json:"base_url"`
	APIKeyHint        string `json:"api_key_hint"`
	HasAPIKey         bool   `json:"has_api_key"`
	Enabled           bool   `json:"enabled"`
	InjectStreamUsage bool   `json:"inject_stream_usage"`
	PricingProvider   string `json:"pricing_provider"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
	RouteCount        int    `json:"route_count"`
}

func channelResponseFrom(c *store.Channel) channelResponse {
	return channelResponse{ID: c.ID, Name: c.Name, BaseURL: c.BaseURL, APIKeyHint: c.APIKeyHint,
		HasAPIKey: c.APIKeyEnc != "", Enabled: c.Enabled, InjectStreamUsage: c.InjectStreamUsage,
		PricingProvider: c.PricingProvider, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, RouteCount: c.RouteCount}
}

func (s *Server) handleChannelsList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	channels, err := s.store.ListChannels(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	items := make([]channelResponse, 0, len(channels))
	for i := range channels {
		items = append(items, channelResponseFrom(&channels[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleChannelsCreate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	var req struct {
		Name              string `json:"name"`
		BaseURL           string `json:"base_url"`
		APIKey            string `json:"api_key"`
		Enabled           *bool  `json:"enabled"`
		InjectStreamUsage *bool  `json:"inject_stream_usage"`
		PricingProvider   string `json:"pricing_provider"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	name, err := validateDisplayName(req.Name, 80)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_name", err.Error())
		return
	}
	baseURL, err := normalizeBaseURL(req.BaseURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_base_url", err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	inject := true
	if req.InjectStreamUsage != nil {
		inject = *req.InjectStreamUsage
	}
	apiKey := strings.TrimSpace(req.APIKey)
	encrypted, err := s.cipher.Encrypt(apiKey)
	if err != nil {
		writeServerError(w, err)
		return
	}
	hint := ""
	if apiKey != "" {
		hint = keyHint(apiKey)
	}
	pricingProvider, err := normalizePricingProvider(req.PricingProvider)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_pricing_provider", err.Error())
		return
	}
	channel, err := s.store.CreateChannel(r.Context(), name, baseURL, encrypted, hint, pricingProvider, enabled, inject)
	if err != nil {
		writeServerError(w, err)
		return
	}
	channel, err = s.store.GetChannel(r.Context(), channel.ID)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.refreshResolvedPricing(r.Context())
	writeJSON(w, http.StatusCreated, map[string]any{"channel": channelResponseFrom(channel)})
}

func (s *Server) handleChannelsUpdate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	var req struct {
		Name              *string `json:"name"`
		BaseURL           *string `json:"base_url"`
		APIKey            *string `json:"api_key"`
		ClearAPIKey       bool    `json:"clear_api_key"`
		Enabled           *bool   `json:"enabled"`
		InjectStreamUsage *bool   `json:"inject_stream_usage"`
		PricingProvider   *string `json:"pricing_provider"`
	}
	if !readAdminJSON(w, r, &req) {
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
	if req.Name != nil {
		name, err := validateDisplayName(*req.Name, 80)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_name", err.Error())
			return
		}
		channel.Name = name
	}
	if req.BaseURL != nil {
		baseURL, err := normalizeBaseURL(*req.BaseURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_base_url", err.Error())
			return
		}
		channel.BaseURL = baseURL
	}
	if req.ClearAPIKey {
		channel.APIKeyEnc = ""
		channel.APIKeyHint = ""
	} else if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" {
		apiKey := strings.TrimSpace(*req.APIKey)
		encrypted, err := s.cipher.Encrypt(apiKey)
		if err != nil {
			writeServerError(w, err)
			return
		}
		channel.APIKeyEnc = encrypted
		channel.APIKeyHint = keyHint(apiKey)
	}
	if req.Enabled != nil {
		channel.Enabled = *req.Enabled
	}
	if req.InjectStreamUsage != nil {
		channel.InjectStreamUsage = *req.InjectStreamUsage
	}
	if req.PricingProvider != nil {
		pricingProvider, err := normalizePricingProvider(*req.PricingProvider)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_pricing_provider", err.Error())
			return
		}
		channel.PricingProvider = pricingProvider
	}
	if err := s.store.UpdateChannel(r.Context(), id, channel.Name, channel.BaseURL, channel.APIKeyEnc,
		channel.APIKeyHint, channel.PricingProvider, channel.Enabled, channel.InjectStreamUsage); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "上游不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	updated, err := s.store.GetChannel(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.refreshResolvedPricing(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"channel": channelResponseFrom(updated)})
}

func (s *Server) handleChannelsDelete(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	if err := s.store.DeleteChannel(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "not_found", "上游不存在")
		case errors.Is(err, store.ErrChannelInUse):
			writeError(w, http.StatusConflict, "channel_in_use", "该上游仍被模型路由使用，请先删除或修改相关路由")
		default:
			writeServerError(w, err)
		}
		return
	}
	s.refreshResolvedPricing(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
