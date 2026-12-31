package server

import (
	"database/sql"
	"errors"
	"net/http"

	"llm-gateway/internal/store"
)

type routeResponse struct {
	ID             int64  `json:"id"`
	Alias          string `json:"alias"`
	Capability     string `json:"capability"`
	UpstreamModel  string `json:"upstream_model"`
	ChannelID      int64  `json:"channel_id"`
	ChannelName    string `json:"channel_name"`
	ChannelEnabled bool   `json:"channel_enabled"`
	Priority       int    `json:"priority"`
	Enabled        bool   `json:"enabled"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

func routeResponseFrom(r *store.ModelRoute) routeResponse {
	return routeResponse{ID: r.ID, Alias: r.Alias, Capability: r.Capability, UpstreamModel: r.UpstreamModel,
		ChannelID: r.ChannelID, ChannelName: r.ChannelName, ChannelEnabled: r.ChannelEnabled,
		Priority: r.Priority, Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func (s *Server) handleRoutesList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	routes, err := s.store.ListRoutes(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	items := make([]routeResponse, 0, len(routes))
	for i := range routes {
		items = append(items, routeResponseFrom(&routes[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type routeWriteRequest struct {
	Alias         *string `json:"alias"`
	Capability    *string `json:"capability"`
	UpstreamModel *string `json:"upstream_model"`
	ChannelID     *int64  `json:"channel_id"`
	Priority      *int    `json:"priority"`
	Enabled       *bool   `json:"enabled"`
}

func validateRouteBody(req routeWriteRequest) (alias, capability, upstreamModel string, channelID int64, priority int, enabled bool, err error) {
	if req.Alias == nil || req.Capability == nil || req.UpstreamModel == nil || req.ChannelID == nil || req.Priority == nil {
		err = errors.New("缺少必要字段")
		return
	}
	alias, err = validateModelName(*req.Alias, "对外模型名")
	if err != nil {
		return
	}
	capability = *req.Capability
	if !validCapability(capability) {
		err = errors.New("不支持的接口类型")
		return
	}
	upstreamModel, err = validateModelName(*req.UpstreamModel, "上游模型名")
	if err != nil {
		return
	}
	channelID = *req.ChannelID
	if channelID <= 0 {
		err = errors.New("请选择上游")
		return
	}
	priority = *req.Priority
	if priority < -100000 || priority > 100000 {
		err = errors.New("优先级必须在 -100000 到 100000 之间")
		return
	}
	enabled = true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	return
}

func (s *Server) handleRoutesCreate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	var req routeWriteRequest
	if !readAdminJSON(w, r, &req) {
		return
	}
	alias, capability, upstreamModel, channelID, priority, enabled, err := validateRouteBody(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if _, err := s.store.GetChannel(r.Context(), channelID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusBadRequest, "invalid_channel", "所选上游不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	route, err := s.store.CreateRoute(r.Context(), alias, capability, upstreamModel, channelID, priority, enabled)
	if err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "duplicate_route", "该模型已在该上游配置过，请直接编辑原路由")
		} else {
			writeServerError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"route": routeResponseFrom(route)})
}

func (s *Server) handleRoutesUpdate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	current, err := s.store.GetRoute(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "模型路由不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	// Treat updates as full replacements from the dashboard. Missing optional
	// enabled keeps the existing state; core fields are required to make
	// accidental empty updates obvious.
	if current == nil {
		writeError(w, http.StatusNotFound, "not_found", "模型路由不存在")
		return
	}
	var req routeWriteRequest
	if !readAdminJSON(w, r, &req) {
		return
	}
	if req.Enabled == nil {
		v := current.Enabled
		req.Enabled = &v
	}
	alias, capability, upstreamModel, channelID, priority, enabled, err := validateRouteBody(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if _, err := s.store.GetChannel(r.Context(), channelID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusBadRequest, "invalid_channel", "所选上游不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	if err := s.store.UpdateRoute(r.Context(), id, alias, capability, upstreamModel, channelID, priority, enabled); err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "not_found", "模型路由不存在")
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, "duplicate_route", "该模型已在该上游配置过，请直接编辑原路由")
		default:
			writeServerError(w, err)
		}
		return
	}
	updated, err := s.store.GetRoute(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"route": routeResponseFrom(updated)})
}

func (s *Server) handleRoutesDelete(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	if err := s.store.DeleteRoute(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "模型路由不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
