package server

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"llm-gateway/internal/store"
)

func TestExplicitPricingProviderOverride(t *testing.T) {
	order := pricingProviderOrder([]string{"deepseek", "opencode-go"}, []store.Channel{
		{Name: "company relay", BaseURL: "https://relay.example/v1", PricingProvider: "DeepSeek"},
		{Name: "opencode-go", BaseURL: "https://opencode.example/v1"},
	})
	if len(order) < 2 || order[0] != "deepseek" || order[1] != "opencode-go" {
		t.Fatalf("explicit pricing provider should rank first, got %+v", order)
	}
	fallback := pricingProviderOrder([]string{"deepseek", "opencode-go"}, []store.Channel{
		{Name: "company relay", BaseURL: "https://relay.example/v1", PricingProvider: "unknown"},
		{Name: "opencode-go", BaseURL: "https://opencode.example/v1"},
	})
	if len(fallback) < 2 || fallback[0] != "opencode-go" {
		t.Fatalf("unknown explicit provider should be ignored and fall back to name matching, got %+v", fallback)
	}

	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()
	channel := f.createChannel("company relay", "https://relay.example/v1", upstreamKey, true, true, "DeepSeek")
	if channel.PricingProvider != "deepseek" {
		t.Fatalf("channel pricing_provider = %q, want deepseek", channel.PricingProvider)
	}
	status, data, _ := f.do(http.MethodPatch, fmt.Sprintf("/api/channels/%d", channel.ID), []byte(`{"pricing_provider":""}`), "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("update channel status %d: %s", status, data)
	}
	updated := decodeBody[struct {
		Channel channelResponse `json:"channel"`
	}](t, data)
	if updated.Channel.PricingProvider != "" {
		t.Fatalf("cleared pricing_provider = %q, want empty", updated.Channel.PricingProvider)
	}
}

func TestPricingTimeRuleAPI(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()

	status, data, _ := f.do(http.MethodGet, "/api/pricing/time-rules", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("list time rules status %d: %s", status, data)
	}
	listed := decodeBody[struct {
		Items    []store.PricingTimeRule `json:"items"`
		Timezone string                  `json:"timezone"`
	}](t, data)
	if len(listed.Items) != 0 || listed.Timezone != "Asia/Shanghai" {
		t.Fatalf("unexpected initial time rules: %+v", listed)
	}

	createRule := func(payload map[string]any) (int, []byte) {
		body, _ := json.Marshal(payload)
		status, data, _ := f.do(http.MethodPost, "/api/pricing/time-rules", body, "application/json", nil)
		return status, data
	}
	base := map[string]any{
		"name": "周一夜", "model": "night-model", "weekdays": 1 << 1,
		"start_minute": 23 * 60, "end_minute": 60, "multiplier": 0.25, "enabled": true,
	}
	status, data = createRule(base)
	if status != http.StatusCreated {
		t.Fatalf("create time rule status %d: %s", status, data)
	}
	created := decodeBody[struct {
		Rule store.PricingTimeRule `json:"rule"`
	}](t, data).Rule
	if created.ID == 0 || created.Name != "周一夜" || created.Model != "night-model" || created.StartMinute != 1380 || created.EndMinute != 60 || created.Multiplier != 0.25 {
		t.Fatalf("unexpected created rule: %+v", created)
	}

	invalid := map[string]any{
		"name": "无效", "model": "deepseek-chat", "weekdays": 127,
		"start_minute": 600, "end_minute": 600, "multiplier": 0.5, "enabled": true,
	}
	status, data = createRule(invalid)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_time_rule" {
		t.Fatalf("same start/end status=%d body=%s", status, data)
	}
	overlap := map[string]any{
		"name": "重叠", "model": "night-model", "weekdays": 1 << 1,
		"start_minute": 23*60 + 30, "end_minute": 30, "multiplier": 0.5, "enabled": true,
	}
	status, data = createRule(overlap)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "time_rule_overlap" {
		t.Fatalf("overlap status=%d body=%s", status, data)
	}
	nextDay := map[string]any{
		"name": "周二上午", "model": "night-model", "weekdays": 1 << 2,
		"start_minute": 9 * 60, "end_minute": 10 * 60, "multiplier": 0.5, "enabled": true,
	}
	status, data = createRule(nextDay)
	if status != http.StatusCreated {
		t.Fatalf("non-overlapping rule status %d: %s", status, data)
	}

	holiday := map[string]any{
		"name": "国庆全天", "model": "deepseek-chat", "weekdays": 127,
		"all_day": true, "start_date": "2027-10-01", "end_date": "2027-10-07",
		"multiplier": 0.3, "enabled": true,
	}
	status, data = createRule(holiday)
	if status != http.StatusCreated {
		t.Fatalf("holiday rule status %d: %s", status, data)
	}
	holidayRule := decodeBody[struct {
		Rule store.PricingTimeRule `json:"rule"`
	}](t, data).Rule
	if !holidayRule.AllDay || holidayRule.StartDate != "2027-10-01" || holidayRule.EndDate != "2027-10-07" {
		t.Fatalf("unexpected holiday rule: %+v", holidayRule)
	}
	statutory := map[string]any{
		"name": "法定节假日", "model": "deepseek-chat", "weekdays": 127,
		"all_day": true, "holiday": true, "multiplier": 0.2, "enabled": true,
	}
	status, data = createRule(statutory)
	if status != http.StatusCreated {
		t.Fatalf("statutory holiday rule status %d: %s", status, data)
	}
	statutoryRule := decodeBody[struct {
		Rule store.PricingTimeRule `json:"rule"`
	}](t, data).Rule
	if !statutoryRule.Holiday || statutoryRule.Weekdays != 127 || statutoryRule.StartDate != "" {
		t.Fatalf("unexpected statutory holiday rule: %+v", statutoryRule)
	}
	statutoryDup := map[string]any{
		"name": "法定节假日2", "model": "deepseek-chat", "weekdays": 127,
		"all_day": true, "holiday": true, "multiplier": 0.3, "enabled": true,
	}
	status, data = createRule(statutoryDup)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "time_rule_overlap" {
		t.Fatalf("duplicate statutory holiday status=%d body=%s", status, data)
	}
	statutoryDated := map[string]any{
		"name": "节假日带日期", "model": "deepseek-chat", "weekdays": 127,
		"all_day": true, "holiday": true, "start_date": "2027-10-01", "end_date": "2027-10-02",
		"multiplier": 0.2, "enabled": true,
	}
	status, data = createRule(statutoryDated)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_time_rule" {
		t.Fatalf("statutory holiday with dates status=%d body=%s", status, data)
	}
	nightly := map[string]any{
		"name": "每天夜间", "model": "deepseek-chat", "weekdays": 127,
		"start_minute": 30, "end_minute": 510, "multiplier": 0.5, "enabled": true,
	}
	status, data = createRule(nightly)
	if status != http.StatusCreated {
		t.Fatalf("nightly rule overlapping holiday should be allowed, status %d: %s", status, data)
	}
	weekend := map[string]any{
		"name": "周末全天", "model": "deepseek-chat", "weekdays": 65,
		"all_day": true, "multiplier": 0.5, "enabled": true,
	}
	status, data = createRule(weekend)
	if status != http.StatusCreated {
		t.Fatalf("weekend rule overlapping nightly should be allowed, status %d: %s", status, data)
	}
	excludeAdjusted := map[string]any{
		"name": "工作日排除调休", "model": "exclude-model", "weekdays": 62,
		"all_day": true, "exclude_adjusted": true, "multiplier": 2, "enabled": true,
	}
	status, data = createRule(excludeAdjusted)
	if status != http.StatusCreated {
		t.Fatalf("exclude adjusted rule status %d: %s", status, data)
	}
	excludeRule := decodeBody[struct {
		Rule store.PricingTimeRule `json:"rule"`
	}](t, data).Rule
	if !excludeRule.ExcludeAdjusted {
		t.Fatalf("exclude_adjusted not persisted: %+v", excludeRule)
	}
	weekendNight := map[string]any{
		"name": "周末夜间", "model": "deepseek-chat", "weekdays": 65,
		"start_minute": 30, "end_minute": 510, "multiplier": 0.4, "enabled": true,
	}
	status, data = createRule(weekendNight)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "time_rule_overlap" {
		t.Fatalf("same-weekday overlap status=%d body=%s", status, data)
	}
	holidayOverlap := map[string]any{
		"name": "国庆重叠", "model": "deepseek-chat", "weekdays": 127,
		"start_minute": 0, "end_minute": 60, "start_date": "2027-10-02", "end_date": "2027-10-03",
		"multiplier": 0.4, "enabled": true,
	}
	status, data = createRule(holidayOverlap)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "time_rule_overlap" {
		t.Fatalf("date-specific overlap status=%d body=%s", status, data)
	}
	badDate := map[string]any{
		"name": "日期错误", "model": "deepseek-chat", "weekdays": 127,
		"start_minute": 30, "end_minute": 60, "start_date": "2027-10-07", "end_date": "2027-10-01",
		"multiplier": 0.5, "enabled": true,
	}
	status, data = createRule(badDate)
	if status != http.StatusBadRequest || testErrorCode(t, data) != "invalid_time_rule" {
		t.Fatalf("bad date range status=%d body=%s", status, data)
	}

	updateBody, _ := json.Marshal(map[string]any{
		"name": "周一夜 5 折", "model": "night-model", "weekdays": 1 << 1,
		"start_minute": 23 * 60, "end_minute": 60, "multiplier": 0.5, "enabled": false,
	})
	status, data, _ = f.do(http.MethodPatch, fmt.Sprintf("/api/pricing/time-rules/%d", created.ID), updateBody, "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("update time rule status %d: %s", status, data)
	}
	updated := decodeBody[struct {
		Rule store.PricingTimeRule `json:"rule"`
	}](t, data).Rule
	if updated.Name != "周一夜 5 折" || updated.Multiplier != 0.5 || updated.Enabled {
		t.Fatalf("unexpected updated rule: %+v", updated)
	}
	status, _, _ = f.do(http.MethodDelete, fmt.Sprintf("/api/pricing/time-rules/%d", created.ID), nil, "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("delete time rule status %d", status)
	}
	status, _, _ = f.do(http.MethodDelete, fmt.Sprintf("/api/pricing/time-rules/%d", created.ID), nil, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("second delete status %d", status)
	}
}

func TestModelPricingSyncAndCostEstimate(t *testing.T) {
	f := newTestFixture(t, nil)
	_ = f.initialAdminSetup()

	pricingBody := map[string]any{
		"deepseek": map[string]any{
			"id": "deepseek",
			"models": map[string]any{
				"deepseek-v4-flash": map[string]any{
					"id": "deepseek-v4-flash", "name": "DeepSeek V4 Flash",
					"cost": map[string]any{"input": 0.15, "output": 0.6, "cache_read": 0.003},
				},
			},
		},
		"opencode-go": map[string]any{
			"id": "opencode-go",
			"models": map[string]any{
				"deepseek-v4-flash": map[string]any{
					"id": "deepseek-v4-flash", "name": "DeepSeek V4 Flash via OpenCode Go",
					"cost": map[string]any{"input": 1.0, "output": 4.0, "cache_read": 0.02, "cache_write": 0.0},
				},
			},
		},
	}
	fxFinalUpstream := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"base":"USD","date":"2026-12-31","rates":{"CNY":7.2}}`)
	})
	fxUpstream := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		// Mimic api.frankfurter.app redirecting to api.frankfurter.dev/v1.
		http.Redirect(w, r, fxFinalUpstream.server.URL, http.StatusMovedPermanently)
	})
	pricingUpstream := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(pricingBody)
	})

	chatUpstream := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-cost","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":100,"total_tokens":1100,"prompt_tokens_details":{"cached_tokens":400}}}`)
	})
	channel := f.createChannel("opencode-go", chatUpstream.server.URL+"/v1", upstreamKey, true, true)
	f.createRoute("deepseek-v4-flash", store.CapabilityChat, "deepseek-v4-flash", channel.ID, 100)
	key := f.createAPIKey("cost-key")

	f.server.pricingURL = pricingUpstream.server.URL
	f.server.pricingFXURL = fxUpstream.server.URL
	status, data, _ := f.do(http.MethodPost, "/api/pricing/sync", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("pricing sync status %d: %s", status, data)
	}
	pricing := decodeBody[pricingStatusResponse](t, data)
	if pricing.Source != "models.dev" || pricing.ProviderCount != 2 || pricing.ModelCount != 1 || pricing.Currency != "USD" || pricing.SyncedAt == 0 || pricing.Status != "ok" {
		t.Fatalf("unexpected pricing status: %+v", pricing)
	}
	if math.Abs(pricing.USDCNYRate-7.2) > 1e-9 || !strings.Contains(pricing.FXSource, "frankfurter") || pricing.FXSyncedAt == 0 {
		t.Fatalf("unexpected FX metadata: %+v", pricing.PricingMeta)
	}
	if len(pricing.UnpricedModels) != 0 {
		t.Fatalf("expected no unpriced models before requests, got %+v", pricing.UnpricedModels)
	}
	status, data, _ = f.do(http.MethodGet, "/api/pricing/models?q=deepseek&page_size=10", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("pricing models status %d: %s", status, data)
	}
	models := decodeBody[pricingModelsResponse](t, data)
	if models.Total != 1 || len(models.Items) != 1 || models.PageCount != 1 {
		t.Fatalf("unexpected pricing models response: %+v", models)
	}
	price := models.Items[0]
	if price.Model != "deepseek-v4-flash" || price.Provider != "opencode-go" || math.Abs(price.InputPerMillion-1.0) > 1e-9 ||
		math.Abs(price.OutputPerMillion-4.0) > 1e-9 || math.Abs(price.CacheReadPerMillion-0.02) > 1e-9 ||
		price.CacheWritePerMillion != 0 || price.Currency != "USD" {
		t.Fatalf("unexpected resolved model price: %+v", price)
	}
	status, data, _ = f.do(http.MethodGet, "/api/pricing/providers", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("pricing providers status %d: %s", status, data)
	}
	providerList := decodeBody[struct {
		Items []string `json:"items"`
	}](t, data)
	if len(providerList.Items) != 2 || providerList.Items[0] != "deepseek" || providerList.Items[1] != "opencode-go" {
		t.Fatalf("unexpected pricing providers: %+v", providerList.Items)
	}

	// Real gateway request: prompt 1000 (cached 400), completion 100.
	// opencode-go is selected because the channel name matches that provider:
	// 600*1 + 400*0.02 + 100*4 = 1008 / 1e6 = 0.001008 USD.
	reqBody := []byte(`{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}]}`)
	status, data, headers := f.do(http.MethodPost, "/v1/chat/completions", reqBody, "application/json",
		map[string]string{"Authorization": "Bearer " + key.Secret})
	if status != http.StatusOK {
		t.Fatalf("chat request status %d: %s", status, data)
	}
	_, detail := f.waitForRequestLog(headers.Get("X-Request-Id"))
	if detail.FirstTokenMS != nil {
		t.Fatalf("non-stream request should not have first_token_ms: %+v", detail)
	}
	checkStatsCost := func(path string, want float64) store.StatsResult {
		t.Helper()
		status, data, _ := f.do(http.MethodGet, path, nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("stats %s status %d: %s", path, status, data)
		}
		stats := decodeBody[store.StatsResult](t, data)
		if math.Abs(stats.Totals.EstimatedCostUSD-want) > 1e-9 {
			t.Fatalf("stats %s total cost = %.9f, want %.9f (%+v)", path, stats.Totals.EstimatedCostUSD, want, stats.Totals)
		}
		if len(stats.ByModel) != 1 || math.Abs(stats.ByModel[0].EstimatedCostUSD-want) > 1e-9 {
			t.Fatalf("stats %s by-model cost = %+v, want %.9f", path, stats.ByModel, want)
		}
		return stats
	}
	stats := checkStatsCost("/api/stats?days=7", 0.001008)
	var seriesCost float64
	for _, point := range stats.Series {
		seriesCost += point.EstimatedCostUSD
	}
	if math.Abs(seriesCost-0.001008) > 1e-9 {
		t.Fatalf("series cost sum = %.9f, want 0.001008", seriesCost)
	}

	// Imported history uses the same resolved model price.
	today := time.Now().In(f.cfg.Timezone).Format("2006-01-02")
	archive := buildUsageBadgeZip(t, today, []usageBadgeRow{{
		Date: today, SessionID: "import-cost",
		Routes: map[string]usageBadgeRoute{
			"company|deepseek-v4-flash": {
				Provider: "company", Model: "deepseek-v4-flash", Input: 600, CacheRead: 400, Output: 100,
				Requests: 1, Hourly: testHourlyBucket(600, 400, 100, 1),
			},
		},
	}})
	status, data, _ = f.do(http.MethodPost, "/api/usage-imports/usage-badge?filename=cost.zip", archive, "application/zip", nil)
	if status != http.StatusCreated {
		t.Fatalf("import status %d: %s", status, data)
	}
	combined := checkStatsCost("/api/stats?days=7", 0.002016)
	if math.Abs(combined.Imported.EstimatedCostUSD-0.001008) > 1e-9 {
		t.Fatalf("imported cost = %.9f, want 0.001008", combined.Imported.EstimatedCostUSD)
	}

	// A failed sync keeps the existing snapshot and records the error.
	broken := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		http.Error(w, "upstream down", http.StatusInternalServerError)
	})
	f.server.pricingURL = broken.server.URL
	status, data, _ = f.do(http.MethodPost, "/api/pricing/sync", nil, "", nil)
	if status != http.StatusBadGateway || testErrorCode(t, data) != "pricing_sync_failed" {
		t.Fatalf("failed sync status=%d body=%s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, "/api/pricing", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("pricing status after failed sync %d: %s", status, data)
	}
	after := decodeBody[pricingStatusResponse](t, data)
	if after.SyncedAt != pricing.SyncedAt || after.Error == "" || after.Status != "error" {
		t.Fatalf("failed sync should preserve snapshot and record error: before=%+v after=%+v", pricing, after)
	}
	checkStatsCost("/api/stats?days=7", 0.002016)

	// An FX failure must not wipe the last exchange rate when prices sync succeeds.
	f.server.pricingURL = pricingUpstream.server.URL
	f.server.pricingFXURL = broken.server.URL
	status, data, _ = f.do(http.MethodPost, "/api/pricing/sync", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("pricing sync with broken FX status %d: %s", status, data)
	}
	after = decodeBody[pricingStatusResponse](t, data)
	if math.Abs(after.USDCNYRate-7.2) > 1e-9 || after.FXError == "" || after.Status != "ok" {
		t.Fatalf("FX failure should preserve rate and record fx_error: %+v", after)
	}

	// Unmatched models are reported without guessing a price.
	unmatched := buildUsageBadgeZip(t, today, testSingleRouteRows(today, "unknown", 1, 100, 0, 10))
	status, data, _ = f.do(http.MethodPost, "/api/usage-imports/usage-badge?filename=unmatched.zip", unmatched, "application/zip", nil)
	if status != http.StatusCreated {
		t.Fatalf("unmatched import status %d: %s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, "/api/pricing", nil, "", nil)
	after = decodeBody[pricingStatusResponse](t, data)
	if len(after.UnpricedModels) != 1 || after.UnpricedModels[0] != "model-x" {
		t.Fatalf("expected model-x in unpriced list, got %+v", after.UnpricedModels)
	}

	// Changing a channel's explicit pricing provider immediately re-resolves prices.
	status, data, _ = f.do(http.MethodPatch, fmt.Sprintf("/api/channels/%d", channel.ID),
		[]byte(`{"pricing_provider":"deepseek"}`), "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("set channel pricing provider status %d: %s", status, data)
	}
	status, data, _ = f.do(http.MethodGet, "/api/pricing/models?q=deepseek&page_size=10", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("pricing models after provider override status %d: %s", status, data)
	}
	models = decodeBody[pricingModelsResponse](t, data)
	if len(models.Items) != 1 || models.Items[0].Provider != "deepseek" || math.Abs(models.Items[0].InputPerMillion-0.15) > 1e-9 {
		t.Fatalf("explicit pricing provider did not refresh resolved price: %+v", models.Items)
	}
}
