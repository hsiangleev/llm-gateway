package server

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"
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
	loc := s.cfg.Timezone
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	rangeMode := strings.TrimSpace(r.URL.Query().Get("range"))
	if rangeMode == "" {
		rangeMode = "year"
	}
	if rangeMode != "year" && rangeMode != "recent" {
		writeError(w, http.StatusBadRequest, "invalid_range", "统计范围无效")
		return
	}
	days := queryInt(r, "days", 1)
	if rangeMode == "year" && (days < 1 || days > 365) {
		writeError(w, http.StatusBadRequest, "invalid_days", "统计天数必须在 1 到 365 之间")
		return
	}
	var from, to time.Time
	granularity := store.StatsGranularityDay
	year := 0
	var keys []string
	if rangeMode == "recent" {
		from = today.AddDate(0, 0, -364)
		to = now
		keys = make([]string, 0, 365)
		for i := 0; i < 365; i++ {
			keys = append(keys, from.AddDate(0, 0, i).Format("2006-01-02"))
		}
	} else {
		switch days {
		case 1:
			granularity = store.StatsGranularityHour
			from, to = today, now
			keys = make([]string, 0, 24)
			for hour := 0; hour < 24; hour++ {
				keys = append(keys, time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, loc).Format("2006-01-02T15:00"))
			}
		case 365:
			granularity = store.StatsGranularityMonth
			var ok bool
			year, ok = parseStatsYear(r, now.Year(), now.Year())
			if !ok {
				writeError(w, http.StatusBadRequest, "invalid_year", "统计年份无效")
				return
			}
			from = time.Date(year, time.January, 1, 0, 0, 0, 0, loc)
			to = time.Date(year+1, time.January, 1, 0, 0, 0, 0, loc).Add(-time.Millisecond)
			if year == now.Year() {
				to = now
			}
			keys = make([]string, 0, 12)
			for month := time.January; month <= time.December; month++ {
				keys = append(keys, time.Date(year, month, 1, 0, 0, 0, 0, loc).Format("2006-01"))
			}
		default:
			from = today.AddDate(0, 0, -(days - 1))
			to = now
			keys = make([]string, 0, days)
			for i := 0; i < days; i++ {
				keys = append(keys, from.AddDate(0, 0, i).Format("2006-01-02"))
			}
		}
	}
	stats, err := s.store.GetStatsSeries(r.Context(), from.UnixMilli(), to.UnixMilli(), keys, granularity)
	if err != nil {
		writeServerError(w, err)
		return
	}
	stats.Year = year
	writeJSON(w, http.StatusOK, stats)
}

func parseStatsYear(r *http.Request, fallback, maxYear int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("year"))
	if raw == "" {
		return fallback, true
	}
	year, err := strconv.Atoi(raw)
	if err != nil || year < 1970 || year > maxYear {
		return 0, false
	}
	return year, true
}

type calendarStatsResponse struct {
	Range          string             `json:"range"`
	Year           int                `json:"year"`
	Start          string             `json:"start"`
	End            string             `json:"end"`
	AvailableYears []int              `json:"available_years"`
	Series         []store.StatSeries `json:"series"`
}

func (s *Server) handleStatsCalendar(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	loc := s.cfg.Timezone
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	rangeMode := strings.TrimSpace(r.URL.Query().Get("range"))
	if rangeMode == "" {
		rangeMode = "year"
	}
	if rangeMode != "year" && rangeMode != "recent" {
		writeError(w, http.StatusBadRequest, "invalid_range", "统计范围无效")
		return
	}
	var year int
	var from, to time.Time
	if rangeMode == "recent" {
		year = now.Year()
		from = today.AddDate(0, 0, -364)
		to = now
	} else {
		var ok bool
		year, ok = parseStatsYear(r, now.Year(), now.Year())
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_year", "统计年份无效")
			return
		}
		from = time.Date(year, time.January, 1, 0, 0, 0, 0, loc)
		to = time.Date(year+1, time.January, 1, 0, 0, 0, 0, loc).Add(-time.Millisecond)
		if year == now.Year() {
			to = now
		}
	}
	days := make([]string, 0, 366)
	if rangeMode == "recent" {
		for day := from; !day.After(today); day = day.AddDate(0, 0, 1) {
			days = append(days, day.Format("2006-01-02"))
		}
	} else {
		for day := from; day.Year() == year; day = day.AddDate(0, 0, 1) {
			days = append(days, day.Format("2006-01-02"))
		}
	}
	series, err := s.store.GetCalendarSeries(r.Context(), from.UnixMilli(), to.UnixMilli(), days)
	if err != nil {
		writeServerError(w, err)
		return
	}
	years, err := s.store.ListStatsYears(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	hasYear := false
	hasCurrent := false
	for _, value := range years {
		if value == year {
			hasYear = true
		}
		if value == now.Year() {
			hasCurrent = true
		}
	}
	if !hasYear {
		years = append(years, year)
	}
	if !hasCurrent {
		years = append(years, now.Year())
	}
	sort.Sort(sort.Reverse(sort.IntSlice(years)))
	startKey, endKey := "", ""
	if len(days) > 0 {
		startKey = days[0]
		endKey = days[len(days)-1]
	}
	writeJSON(w, http.StatusOK, calendarStatsResponse{
		Range: rangeMode, Year: year, Start: startKey, End: endKey,
		AvailableYears: years, Series: series,
	})
}
