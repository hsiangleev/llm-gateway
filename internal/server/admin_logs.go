package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"llm-gateway/internal/store"
)

func queryInt64(r *http.Request, key string) (*int64, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return nil, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return nil, false
	}
	return &n, true
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func (s *Server) handleLogsList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	q := r.URL.Query()
	filter := store.LogFilter{
		Model:     strings.TrimSpace(q.Get("model")),
		Endpoint:  strings.TrimSpace(q.Get("endpoint")),
		Status:    strings.TrimSpace(q.Get("status")),
		RequestID: strings.TrimSpace(q.Get("request_id")),
		Page:      queryInt(r, "page", 1),
		PageSize:  queryInt(r, "page_size", 20),
	}
	if filter.PageSize > 100 {
		filter.PageSize = 100
	}
	if filter.PageSize < 1 {
		filter.PageSize = 20
	}
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.Endpoint != "" && filter.Endpoint != "chat.completions" && filter.Endpoint != "images.generations" &&
		filter.Endpoint != "images.edits" && filter.Endpoint != "models.list" {
		writeError(w, http.StatusBadRequest, "invalid_endpoint", "无效的接口类型")
		return
	}
	if filter.Status != "" && filter.Status != "pending" && filter.Status != "success" &&
		filter.Status != "error" && filter.Status != "canceled" {
		writeError(w, http.StatusBadRequest, "invalid_status", "无效的请求状态")
		return
	}
	keyID, ok := queryInt64(r, "key_id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_key_id", "无效的 Key ID")
		return
	}
	from, ok := queryInt64(r, "from")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_from", "无效的开始时间")
		return
	}
	to, ok := queryInt64(r, "to")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_to", "无效的结束时间")
		return
	}
	filter.APIKeyID, filter.FromMS, filter.ToMS = keyID, from, to
	items, total, err := s.store.ListRequests(r.Context(), filter)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "page": filter.Page, "page_size": filter.PageSize, "page_count": pageCount(total, filter.PageSize),
	})
}

func pageCount(total int64, pageSize int) int {
	if pageSize <= 0 {
		return 0
	}
	n := int((total + int64(pageSize) - 1) / int64(pageSize))
	if n < 1 {
		return 1
	}
	return n
}

func (s *Server) handleLogDetail(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	log, err := s.store.GetRequest(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "请求记录不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"log": log})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	days := queryInt(r, "days", 1)
	if days < 1 || days > 365 {
		writeError(w, http.StatusBadRequest, "invalid_days", "统计天数必须在 1 到 365 之间")
		return
	}
	loc := s.cfg.Timezone
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	from := today.AddDate(0, 0, -(days - 1))
	dayList := make([]string, 0, days)
	for i := 0; i < days; i++ {
		dayList = append(dayList, from.AddDate(0, 0, i).Format("2006-01-02"))
	}
	stats, err := s.store.GetStats(r.Context(), from.UnixMilli(), now.UnixMilli(), dayList)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
