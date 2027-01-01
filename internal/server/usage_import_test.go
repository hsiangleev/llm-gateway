package server

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"llm-gateway/internal/store"
)

type usageImportTestResponse struct {
	Import store.UsageImport `json:"import"`
}

func testHourlyBucket(input, cacheRead, output, requests int64) []usageBadgeHour {
	hourly := make([]usageBadgeHour, 24)
	hourly[0] = usageBadgeHour{Input: input, CacheRead: cacheRead, Output: output, Requests: requests}
	return hourly
}

func buildUsageBadgeZip(t *testing.T, day string, rows []usageBadgeRow) []byte {
	t.Helper()
	var ndjson bytes.Buffer
	_, _ = ndjson.WriteString(`{"v":1,"device":"test-device"}` + "\n")
	for _, row := range rows {
		line, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		ndjson.Write(line)
		ndjson.WriteByte('\n')
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	compressed := encoder.EncodeAll(ndjson.Bytes(), nil)
	encoder.Close()
	chunkKey := strings.ReplaceAll(day[:7], "-", "-")
	sum := sha256.Sum256(compressed)
	index := usageBadgeIndex{
		V:           1,
		Device:      "test-device",
		Label:       "tester",
		GeneratedAt: 1700000000000,
		InstanceID:  "test-instance",
		Chunks: map[string]usageBadgeChunk{
			chunkKey: {
				Key:    chunkKey,
				Path:   "usage-badge/company/" + chunkKey + ".ndjson.zst",
				From:   day,
				To:     day,
				Bytes:  int64(len(compressed)),
				SHA256: hex.EncodeToString(sum[:]),
				Rows:   len(rows),
			},
		},
	}
	indexRaw, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add("company/index.json", indexRaw)
	add("company/"+chunkKey+".ndjson.zst", compressed)
	// An interrupted upload temp file must be ignored.
	add("company/"+chunkKey+".ndjson.zst.upload-1-deadbeef", []byte("not a chunk"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUsageBadgeImportStatsAndDelete(t *testing.T) {
	f := newTestFixture(t, nil)
	f.initialAdminSetup()
	day := time.Now().In(f.cfg.Timezone).Format("2006-01-02")

	rows := []usageBadgeRow{
		{
			Date:      day,
			SessionID: "session-1",
			Routes: map[string]usageBadgeRoute{
				"p1|model-a": {Provider: "p1", Model: "model-a", Input: 100, CacheRead: 1000, Output: 50, Requests: 3,
					Hourly: testHourlyBucket(100, 1000, 50, 3)},
				"p2|model-a": {Provider: "p2", Model: "model-a", Input: 10, CacheRead: 100, Output: 5, Requests: 1,
					Hourly: testHourlyBucket(10, 100, 5, 1)},
				"p1|model-b": {Provider: "p1", Model: "model-b", Input: 20, CacheRead: 200, Output: 10, Requests: 2,
					Hourly: testHourlyBucket(20, 200, 10, 2)},
			},
		},
		{
			Date:      day,
			SessionID: "session-2",
			Routes: map[string]usageBadgeRoute{
				"p1|model-a": {Provider: "p1", Model: "model-a", Input: 30, CacheRead: 300, Output: 15, Requests: 1,
					Hourly: testHourlyBucket(30, 300, 15, 1)},
			},
		},
	}
	archive := buildUsageBadgeZip(t, day, rows)

	if status, data, _ := f.do(http.MethodPost, "/api/usage-imports/usage-badge?filename=bad.zip", []byte("not a zip"), "application/zip", nil); status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_usage_import" {
		t.Fatalf("invalid archive: status=%d body=%s", status, data)
	}
	status, data, _ := f.do(http.MethodPost, "/api/usage-imports/usage-badge?filename=test.zip", archive, "application/zip", nil)
	if status != http.StatusCreated {
		t.Fatalf("import status %d: %s", status, data)
	}
	imported := decodeBody[usageImportTestResponse](t, data).Import
	if imported.ID == 0 || imported.Filename != "test.zip" || imported.Device != "test-device" ||
		imported.RowsCount != 2 || imported.Requests != 7 || imported.BucketsCount != 2 ||
		imported.PromptTokens != 1760 || imported.CompletionTokens != 80 || imported.TotalTokens != 1840 ||
		imported.CachedTokens != 1600 || imported.CacheWriteTokens != 0 ||
		imported.StartDay != day || imported.EndDay != day || imported.GeneratedAt != 1700000000000 {
		t.Fatalf("unexpected import metadata: %+v", imported)
	}
	list := decodeBody[struct {
		Items []store.UsageImport `json:"items"`
	}](t, func() []byte {
		status, data, _ := f.do(http.MethodGet, "/api/usage-imports", nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("list imports status %d: %s", status, data)
		}
		return data
	}())
	if len(list.Items) != 1 || list.Items[0].ID != imported.ID {
		t.Fatalf("unexpected import list: %+v", list.Items)
	}

	readStats := func(path string) store.StatsResult {
		t.Helper()
		status, data, _ := f.do(http.MethodGet, path, nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("%s status %d: %s", path, status, data)
		}
		return decodeBody[store.StatsResult](t, data)
	}
	stats := readStats("/api/stats?days=7")
	if stats.Totals.Requests != 7 || stats.Totals.Success != 7 || stats.Totals.Failed != 0 ||
		stats.Totals.PromptTokens != 1760 || stats.Totals.CompletionTokens != 80 || stats.Totals.TotalTokens != 1840 ||
		stats.Totals.CachedTokens != 1600 || stats.Totals.CacheWriteTokens != 0 || stats.Totals.Images != 0 {
		t.Fatalf("unexpected imported totals: %+v", stats.Totals)
	}
	if len(stats.ByModel) != 2 || stats.ByModel[0].Model != "model-a" || stats.ByModel[0].Endpoint != "chat.completions" ||
		stats.ByModel[0].Requests != 5 || stats.ByModel[0].PromptTokens != 1540 || stats.ByModel[0].CompletionTokens != 70 ||
		stats.ByModel[0].TotalTokens != 1610 || stats.ByModel[0].CachedTokens != 1400 ||
		stats.ByModel[1].Model != "model-b" || stats.ByModel[1].Requests != 2 || stats.ByModel[1].TotalTokens != 230 {
		t.Fatalf("unexpected imported by-model: %+v", stats.ByModel)
	}
	if len(stats.ByEndpoint) != 1 || stats.ByEndpoint[0].Endpoint != "chat.completions" || stats.ByEndpoint[0].Requests != 7 {
		t.Fatalf("unexpected imported by-endpoint: %+v", stats.ByEndpoint)
	}
	if len(stats.ByKey) != 0 {
		t.Fatalf("imported usage must not create api key stats: %+v", stats.ByKey)
	}
	if len(stats.Series) != 7 || stats.Series[len(stats.Series)-1].TotalTokens != 1840 {
		t.Fatalf("unexpected daily series: %+v", stats.Series)
	}

	calendarStatus, calendarData, _ := f.do(http.MethodGet, fmt.Sprintf("/api/stats/calendar?year=%s", day[:4]), nil, "", nil)
	if calendarStatus != http.StatusOK {
		t.Fatalf("calendar status %d: %s", calendarStatus, calendarData)
	}
	calendar := decodeBody[calendarStatsResponse](t, calendarData)
	foundDay := false
	for _, point := range calendar.Series {
		if point.Day == day {
			foundDay = true
			if point.Requests != 7 || point.TotalTokens != 1840 || point.PromptTokens != 1760 {
				t.Fatalf("unexpected calendar day %s: %+v", day, point)
			}
		}
	}
	if !foundDay {
		t.Fatalf("calendar missing imported day %s", day)
	}
	hasYear := false
	for _, year := range calendar.AvailableYears {
		if fmt.Sprint(year) == day[:4] {
			hasYear = true
		}
	}
	if !hasYear {
		t.Fatalf("available years missing imported year: %+v", calendar.AvailableYears)
	}
	recentStatus, recentData, _ := f.do(http.MethodGet, "/api/stats/calendar?range=recent", nil, "", nil)
	if recentStatus != http.StatusOK {
		t.Fatalf("recent calendar status %d: %s", recentStatus, recentData)
	}
	recentCalendar := decodeBody[calendarStatsResponse](t, recentData)
	recentFound := false
	for _, point := range recentCalendar.Series {
		if point.Day == day {
			recentFound = true
			if point.Requests != 7 || point.TotalTokens != 1840 {
				t.Fatalf("unexpected recent calendar day %s: %+v", day, point)
			}
		}
	}
	if !recentFound {
		t.Fatalf("recent calendar missing imported day %s", day)
	}

	// A real gateway request in the same range must add to, not replace, imported stats.
	key := f.createAPIKey("import-test")
	up := newTestUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"stats","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}}`)
	})
	channel := f.createChannel("import-upstream", up.server.URL, "sk-import", true, false)
	f.createRoute("model-a", store.CapabilityChat, "real-model-a", channel.ID, 100)
	body, _ := json.Marshal(map[string]any{"model": "model-a", "messages": []map[string]string{{"role": "user", "content": "hi"}}})
	status, response, _ := f.do(http.MethodPost, "/v1/chat/completions", body, "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusOK {
		t.Fatalf("real request status %d: %s", status, response)
	}
	combined := readStats("/api/stats?days=7")
	if combined.Totals.Requests != 8 || combined.Totals.PromptTokens != 1771 || combined.Totals.CompletionTokens != 87 ||
		combined.Totals.TotalTokens != 1858 || combined.Totals.CachedTokens != 1603 {
		t.Fatalf("unexpected combined totals: %+v", combined.Totals)
	}
	if len(combined.ByModel) != 2 || combined.ByModel[0].Model != "model-a" || combined.ByModel[0].Requests != 6 ||
		combined.ByModel[0].PromptTokens != 1551 || combined.ByModel[0].TotalTokens != 1628 {
		t.Fatalf("unexpected combined by-model: %+v", combined.ByModel)
	}
	if len(combined.ByKey) != 1 || combined.ByKey[0].Requests != 1 || combined.ByKey[0].KeyName != "import-test" {
		t.Fatalf("unexpected combined by-key: %+v", combined.ByKey)
	}
	if combined.Series[len(combined.Series)-1].Requests != 8 || combined.Series[len(combined.Series)-1].TotalTokens != 1858 {
		t.Fatalf("unexpected combined series: %+v", combined.Series[len(combined.Series)-1])
	}

	status, data, _ = f.do(http.MethodDelete, fmt.Sprintf("/api/usage-imports/%d", imported.ID), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("delete import status %d: %s", status, data)
	}
	remaining := readStats("/api/stats?days=7")
	if remaining.Totals.Requests != 1 || remaining.Totals.TotalTokens != 18 ||
		len(remaining.ByModel) != 1 || remaining.ByModel[0].Requests != 1 || remaining.ByModel[0].TotalTokens != 18 {
		t.Fatalf("stats still contain deleted import: totals=%+v bymodel=%+v", remaining.Totals, remaining.ByModel)
	}
	status, _, _ = f.do(http.MethodDelete, fmt.Sprintf("/api/usage-imports/%d", imported.ID), nil, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("second delete status %d, want 404", status)
	}
}

func testSingleRouteRows(day, session string, requests, input, cacheRead, output int64) []usageBadgeRow {
	return []usageBadgeRow{{
		Date:      day,
		SessionID: session,
		Routes: map[string]usageBadgeRoute{
			"p1|model-x": {Provider: "p1", Model: "model-x", Input: input, CacheRead: cacheRead, Output: output,
				Requests: requests, Hourly: testHourlyBucket(input, cacheRead, output, requests)},
		},
	}}
}

func TestUsageBadgeImportOverwritesSameDays(t *testing.T) {
	f := newTestFixture(t, nil)
	f.initialAdminSetup()
	now := time.Now().In(f.cfg.Timezone)
	day1 := now.Format("2006-01-02")
	day2 := now.AddDate(0, 0, -1).Format("2006-01-02")

	upload := func(name string, body []byte) store.UsageImport {
		t.Helper()
		status, data, _ := f.do(http.MethodPost, "/api/usage-imports/usage-badge?filename="+name, body, "application/zip", nil)
		if status != http.StatusCreated {
			t.Fatalf("upload %s status %d: %s", name, status, data)
		}
		return decodeBody[usageImportTestResponse](t, data).Import
	}
	list := func() []store.UsageImport {
		t.Helper()
		status, data, _ := f.do(http.MethodGet, "/api/usage-imports", nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("list status %d: %s", status, data)
		}
		return decodeBody[struct {
			Items []store.UsageImport `json:"items"`
		}](t, data).Items
	}
	totals := func() store.StatValues {
		t.Helper()
		status, data, _ := f.do(http.MethodGet, "/api/stats?days=7", nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("stats status %d: %s", status, data)
		}
		return decodeBody[store.StatsResult](t, data).Totals
	}

	archive1 := buildUsageBadgeZip(t, day1, append(
		testSingleRouteRows(day1, "s1", 2, 100, 1000, 50),
		testSingleRouteRows(day2, "s2", 3, 200, 2000, 60)...,
	))
	first := upload("a1.zip", archive1)
	if first.RowsCount != 2 || first.Requests != 5 {
		t.Fatalf("unexpected first batch: %+v", first)
	}
	if got := totals(); got.Requests != 5 || got.TotalTokens != 3410 {
		t.Fatalf("unexpected totals after a1: %+v", got)
	}

	// A new archive covering only day1 replaces day1 and keeps day2 from a1.
	archive2 := buildUsageBadgeZip(t, day1, testSingleRouteRows(day1, "s3", 1, 10, 100, 5))
	second := upload("a2.zip", archive2)
	if second.RowsCount != 1 || second.Requests != 1 {
		t.Fatalf("unexpected second batch: %+v", second)
	}
	if got := totals(); got.Requests != 4 || got.TotalTokens != 2375 {
		t.Fatalf("unexpected totals after a2: %+v", got)
	}
	items := list()
	if len(items) != 2 {
		t.Fatalf("expected 2 batches after partial overwrite, got %+v", items)
	}
	var kept, replaced *store.UsageImport
	for i := range items {
		switch items[i].Filename {
		case "a1.zip":
			kept = &items[i]
		case "a2.zip":
			replaced = &items[i]
		}
	}
	if kept == nil || replaced == nil || kept.RowsCount != 1 || kept.Requests != 3 || kept.StartDay != day2 || kept.EndDay != day2 {
		t.Fatalf("partially overwritten batch metadata is wrong: %+v", items)
	}

	// Re-uploading the exact same archive must replace its own days, not double them.
	third := upload("a2.zip", archive2)
	if third.ID == second.ID {
		t.Fatalf("expected same-day batch to be replaced")
	}
	if got := totals(); got.Requests != 4 || got.TotalTokens != 2375 {
		t.Fatalf("unexpected totals after duplicate archive re-upload: %+v", got)
	}
	if items := list(); len(items) != 2 {
		t.Fatalf("expected 2 batches after same archive re-upload, got %+v", items)
	}

	// A third archive covering both days replaces both older batches entirely.
	archive3 := buildUsageBadgeZip(t, day1, append(
		testSingleRouteRows(day1, "s4", 1, 10, 100, 5),
		testSingleRouteRows(day2, "s5", 4, 400, 4000, 70)...,
	))
	upload("a3.zip", archive3)
	if got := totals(); got.Requests != 5 || got.TotalTokens != 4585 {
		t.Fatalf("unexpected totals after full overwrite: %+v", got)
	}
	items = list()
	if len(items) != 1 || items[0].Filename != "a3.zip" || items[0].RowsCount != 2 || items[0].Requests != 5 {
		t.Fatalf("expected only a3 batch after full overwrite, got %+v", items)
	}
}
