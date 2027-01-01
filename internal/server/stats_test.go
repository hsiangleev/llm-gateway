package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"llm-gateway/internal/store"
)

func TestStatsPeriodSelection(t *testing.T) {
	f := newTestFixture(t, nil)
	f.initialAdminSetup()
	now := time.Now().In(f.cfg.Timezone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, f.cfg.Timezone)
	todayLabel := today.Format("2006-01-02")

	status, data, _ := f.do(http.MethodGet, "/api/stats", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("default stats status %d: %s", status, data)
	}
	defaultStats := decodeBody[store.StatsResult](t, data)
	hourKeys := func(day time.Time) (string, string) {
		return day.Format("2006-01-02") + "T00:00", day.Format("2006-01-02") + "T23:00"
	}
	defaultFirst, defaultLast := hourKeys(today)
	if defaultStats.Granularity != store.StatsGranularityHour || len(defaultStats.Series) != 24 ||
		defaultStats.Series[0].Day != defaultFirst || defaultStats.Series[23].Day != defaultLast {
		t.Fatalf("default stats should cover today by hour: %+v", defaultStats)
	}

	for _, days := range []int{1, 7, 30, 90} {
		status, data, _ = f.do(http.MethodGet, "/api/stats?days="+strconvInt64(int64(days)), nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("days=%d status %d: %s", days, status, data)
		}
		stats := decodeBody[store.StatsResult](t, data)
		switch days {
		case 1:
			first, last := hourKeys(today)
			if stats.Granularity != store.StatsGranularityHour || len(stats.Series) != 24 ||
				stats.Series[0].Day != first || stats.Series[23].Day != last || stats.FromMS != today.UnixMilli() {
				t.Fatalf("today returned unexpected hourly series: %+v", stats)
			}
		default:
			if stats.Granularity != store.StatsGranularityDay || len(stats.Series) != days ||
				stats.Series[0].Day != today.AddDate(0, 0, -(days-1)).Format("2006-01-02") ||
				stats.Series[len(stats.Series)-1].Day != todayLabel ||
				stats.FromMS != today.AddDate(0, 0, -(days-1)).UnixMilli() || stats.ToMS < stats.FromMS {
				t.Fatalf("days=%d returned unexpected daily series: %+v", days, stats)
			}
		}
	}

	status, data, _ = f.do(http.MethodGet, "/api/stats?days=365", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("year stats status %d: %s", status, data)
	}
	yearStats := decodeBody[store.StatsResult](t, data)
	if yearStats.Granularity != store.StatsGranularityMonth || len(yearStats.Series) != 12 ||
		yearStats.Year != now.Year() || yearStats.Series[0].Day != fmt.Sprintf("%d-01", now.Year()) ||
		yearStats.Series[11].Day != fmt.Sprintf("%d-12", now.Year()) ||
		yearStats.FromMS != time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, f.cfg.Timezone).UnixMilli() {
		t.Fatalf("unexpected yearly monthly series: %+v", yearStats)
	}
	previousYear := now.Year() - 1
	status, data, _ = f.do(http.MethodGet, "/api/stats?range=recent", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("recent stats status %d: %s", status, data)
	}
	recentStats := decodeBody[store.StatsResult](t, data)
	if recentStats.Granularity != store.StatsGranularityDay || len(recentStats.Series) != 365 ||
		recentStats.Series[0].Day != today.AddDate(0, 0, -364).Format("2006-01-02") ||
		recentStats.Series[364].Day != todayLabel ||
		recentStats.FromMS != today.AddDate(0, 0, -364).UnixMilli() {
		t.Fatalf("unexpected recent-year daily series: %+v", recentStats)
	}
	if status, data, _ = f.do(http.MethodGet, "/api/stats?range=bogus", nil, "", nil); status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_range" {
		t.Fatalf("recent stats invalid range: status=%d body=%s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, fmt.Sprintf("/api/stats?days=365&year=%d", previousYear), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("previous year stats status %d: %s", status, data)
	}
	previousYearStats := decodeBody[store.StatsResult](t, data)
	if previousYearStats.Year != previousYear || len(previousYearStats.Series) != 12 ||
		previousYearStats.Series[0].Day != fmt.Sprintf("%d-01", previousYear) {
		t.Fatalf("unexpected previous-year series: %+v", previousYearStats)
	}

	for _, days := range []string{"0", "366", "-1"} {
		status, data, _ = f.do(http.MethodGet, "/api/stats?days="+days, nil, "", nil)
		if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_days" {
			t.Fatalf("days=%s: status=%d body=%s", days, status, data)
		}
	}
	for _, year := range []string{"abc", "1969", strconvInt64(int64(now.Year() + 1))} {
		status, data, _ = f.do(http.MethodGet, "/api/stats?days=365&year="+year, nil, "", nil)
		if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_year" {
			t.Fatalf("year=%s: status=%d body=%s", year, status, data)
		}
	}

	status, data, _ = f.do(http.MethodGet, "/api/stats/calendar", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("calendar stats status %d: %s", status, data)
	}
	calendar := decodeBody[calendarStatsResponse](t, data)
	expectedDays := 365
	if time.Date(now.Year(), time.December, 31, 0, 0, 0, 0, f.cfg.Timezone).YearDay() == 366 {
		expectedDays = 366
	}
	if calendar.Year != now.Year() || len(calendar.Series) != expectedDays ||
		calendar.Series[0].Day != fmt.Sprintf("%d-01-01", now.Year()) ||
		calendar.Series[len(calendar.Series)-1].Day != fmt.Sprintf("%d-12-31", now.Year()) {
		t.Fatalf("unexpected calendar series: year=%d points=%d", calendar.Year, len(calendar.Series))
	}
	hasCurrentYear := false
	for _, year := range calendar.AvailableYears {
		if year == now.Year() {
			hasCurrentYear = true
		}
	}
	if !hasCurrentYear {
		t.Fatalf("calendar available years missing current year: %+v", calendar.AvailableYears)
	}
	status, data, _ = f.do(http.MethodGet, fmt.Sprintf("/api/stats/calendar?year=%d", previousYear), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("previous calendar status %d: %s", status, data)
	}
	previousCalendar := decodeBody[calendarStatsResponse](t, data)
	if previousCalendar.Year != previousYear || previousCalendar.Series[0].Day != fmt.Sprintf("%d-01-01", previousYear) {
		t.Fatalf("unexpected previous calendar: %+v", previousCalendar)
	}
	for _, year := range []string{"abc", "1969", strconvInt64(int64(now.Year() + 1))} {
		status, data, _ = f.do(http.MethodGet, "/api/stats/calendar?year="+year, nil, "", nil)
		if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_year" {
			t.Fatalf("calendar year=%s: status=%d body=%s", year, status, data)
		}
	}
	if status, data, _ = f.do(http.MethodGet, "/api/stats/calendar?range=bogus", nil, "", nil); status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_range" {
		t.Fatalf("calendar range=bogus: status=%d body=%s", status, data)
	}

	status, data, _ = f.do(http.MethodGet, "/api/stats/calendar?range=recent", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("recent calendar status %d: %s", status, data)
	}
	recentCalendar := decodeBody[calendarStatsResponse](t, data)
	if recentCalendar.Range != "recent" || len(recentCalendar.Series) != 365 {
		t.Fatalf("unexpected recent calendar: range=%s points=%d", recentCalendar.Range, len(recentCalendar.Series))
	}
	if recentCalendar.Series[0].Day != recentCalendar.Start ||
		recentCalendar.Series[len(recentCalendar.Series)-1].Day != recentCalendar.End {
		t.Fatalf("recent calendar bounds mismatch: start=%s end=%s first=%s last=%s",
			recentCalendar.Start, recentCalendar.End, recentCalendar.Series[0].Day, recentCalendar.Series[len(recentCalendar.Series)-1].Day)
	}
	startDay, err := time.Parse("2006-01-02", recentCalendar.Start)
	if err != nil {
		t.Fatalf("recent calendar start %q: %v", recentCalendar.Start, err)
	}
	endDay, err := time.Parse("2006-01-02", recentCalendar.End)
	if err != nil {
		t.Fatalf("recent calendar end %q: %v", recentCalendar.End, err)
	}
	if endDay.Sub(startDay) != 364*24*time.Hour {
		t.Fatalf("recent calendar window is %v, want 364 days", endDay.Sub(startDay))
	}
}

func TestStatsGranularityAggregatesData(t *testing.T) {
	f := newTestFixture(t, nil)
	f.initialAdminSetup()
	key := f.createAPIKey("granularity-key")
	up := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"stats","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}}`)
	})
	channel := f.createChannel("stats-upstream", up.server.URL, "sk-stats", true, false)
	f.createRoute("stats-model", store.CapabilityChat, "stats-real", channel.ID, 100)
	body, _ := json.Marshal(map[string]any{"model": "stats-model", "messages": []map[string]string{{"role": "user", "content": "hi"}}})
	status, data, _ := f.do(http.MethodPost, "/v1/chat/completions", body, "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusOK {
		t.Fatalf("stats request status %d: %s", status, data)
	}
	now := time.Now().In(f.cfg.Timezone)

	checkSeriesSums := func(label string, stats store.StatsResult, wantPoints int) {
		t.Helper()
		if len(stats.Series) != wantPoints {
			t.Fatalf("%s: points=%d, want %d", label, len(stats.Series), wantPoints)
		}
		var totals store.StatValues
		for _, point := range stats.Series {
			totals.Requests += point.Requests
			totals.TotalTokens += point.TotalTokens
			totals.CachedTokens += point.CachedTokens
		}
		if totals.Requests != 1 || totals.TotalTokens != 18 || totals.CachedTokens != 3 ||
			stats.Totals.Requests != totals.Requests || stats.Totals.TotalTokens != totals.TotalTokens {
			t.Fatalf("%s: bucket sums=%+v totals=%+v", label, totals, stats.Totals)
		}
		found := false
		for _, point := range stats.Series {
			if point.TotalTokens == 18 && point.Requests == 1 && point.CachedTokens == 3 {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: request was not assigned to a bucket: %+v", label, stats.Series)
		}
	}

	status, data, _ = f.do(http.MethodGet, "/api/stats?days=1", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("hourly stats status %d: %s", status, data)
	}
	hourly := decodeBody[store.StatsResult](t, data)
	if hourly.Granularity != store.StatsGranularityHour {
		t.Fatalf("expected hourly granularity, got %q", hourly.Granularity)
	}
	checkSeriesSums("hourly", hourly, 24)
	currentHour := now.Format("2006-01-02T15:00")
	foundHour := false
	for _, point := range hourly.Series {
		if point.Day == currentHour && point.TotalTokens == 18 {
			foundHour = true
		}
	}
	if !foundHour {
		t.Fatalf("today's request missing from current hour %s: %+v", currentHour, hourly.Series)
	}

	status, data, _ = f.do(http.MethodGet, fmt.Sprintf("/api/stats?days=365&year=%d", now.Year()), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("monthly stats status %d: %s", status, data)
	}
	monthly := decodeBody[store.StatsResult](t, data)
	if monthly.Granularity != store.StatsGranularityMonth {
		t.Fatalf("expected monthly granularity, got %q", monthly.Granularity)
	}
	checkSeriesSums("monthly", monthly, 12)

	status, data, _ = f.do(http.MethodGet, "/api/stats/calendar", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("calendar stats status %d: %s", status, data)
	}
	calendar := decodeBody[calendarStatsResponse](t, data)
	series := &store.StatsResult{Series: calendar.Series, Totals: store.StatValues{}}
	for _, point := range calendar.Series {
		series.Totals.Requests += point.Requests
		series.Totals.TotalTokens += point.TotalTokens
		series.Totals.CachedTokens += point.CachedTokens
	}
	checkSeriesSums("calendar", *series, len(calendar.Series))
}
