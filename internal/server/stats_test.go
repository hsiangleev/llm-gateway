package server

import (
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
	if len(defaultStats.Series) != 1 || defaultStats.Series[0].Day != todayLabel {
		t.Fatalf("default stats should cover today only: %+v", defaultStats.Series)
	}

	for _, days := range []int{1, 7, 30, 90, 365} {
		status, data, _ = f.do(http.MethodGet, "/api/stats?days="+strconvInt64(int64(days)), nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("days=%d status %d: %s", days, status, data)
		}
		stats := decodeBody[store.StatsResult](t, data)
		if len(stats.Series) != days {
			t.Fatalf("days=%d returned %d series points", days, len(stats.Series))
		}
		if stats.Series[0].Day != today.AddDate(0, 0, -(days-1)).Format("2006-01-02") ||
			stats.Series[len(stats.Series)-1].Day != todayLabel {
			t.Fatalf("days=%d returned unexpected date range: first=%s last=%s",
				days, stats.Series[0].Day, stats.Series[len(stats.Series)-1].Day)
		}
		if stats.FromMS != today.AddDate(0, 0, -(days-1)).UnixMilli() || stats.ToMS < stats.FromMS {
			t.Fatalf("days=%d returned unexpected timestamp range: %+v", days, stats)
		}
	}

	for _, days := range []string{"0", "366", "-1"} {
		status, data, _ = f.do(http.MethodGet, "/api/stats?days="+days, nil, "", nil)
		if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_days" {
			t.Fatalf("days=%s: status=%d body=%s", days, status, data)
		}
	}
}
