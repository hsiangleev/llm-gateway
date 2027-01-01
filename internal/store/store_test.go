package store

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(t.TempDir(), "test.db"), loc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestAdminAndSecrets(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	created, err := s.SeedAdmin(ctx, "admin", "hash-a")
	if err != nil || !created {
		t.Fatalf("seed: created=%v err=%v", created, err)
	}
	created, err = s.SeedAdmin(ctx, "other", "hash-b")
	if err != nil || created {
		t.Fatalf("second seed must not overwrite: created=%v err=%v", created, err)
	}
	admin, err := s.GetAdmin(ctx)
	if err != nil || admin.Username != "admin" || admin.PasswordHash != "hash-a" {
		t.Fatalf("admin=%+v err=%v", admin, err)
	}
	if err := s.SetTOTPPendingSecret(ctx, "enc-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.PromoteTOTP(ctx); err != nil {
		t.Fatal(err)
	}
	admin, _ = s.GetAdmin(ctx)
	if !admin.TOTPEnabled || admin.TOTPSecretEnc != "enc-secret" || admin.TOTPPendingSecretEnc != "" {
		t.Fatalf("unexpected TOTP state: %+v", admin)
	}
	hashes := []string{"code-1", "code-2"}
	if err := s.PromoteTOTPAndReplaceRecoveryCodes(ctx, hashes); err == nil {
		t.Fatal("promotion without pending secret unexpectedly succeeded")
	}
	if err := s.SetTOTPPendingSecret(ctx, "enc-secret-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.PromoteTOTPAndReplaceRecoveryCodes(ctx, hashes); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountUnusedRecoveryCodes(ctx); n != 2 {
		t.Fatalf("unused codes = %d", n)
	}
	ok, err := s.ConsumeRecoveryCode(ctx, "code-1")
	if err != nil || !ok {
		t.Fatalf("consume: ok=%v err=%v", ok, err)
	}
	ok, _ = s.ConsumeRecoveryCode(ctx, "code-1")
	if ok {
		t.Fatal("recovery code reused")
	}
}

func TestSessionsAndTrustedDevices(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	sess, err := s.CreateSession(ctx, "session-hash", StageActive, now+3600000, false, "ua", "127.0.0.1")
	if err != nil || sess.ID == 0 {
		t.Fatal(err)
	}
	got, err := s.GetSessionByTokenHash(ctx, "session-hash")
	if err != nil || got.Stage != StageActive {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	device, err := s.CreateTrustedDevice(ctx, "trust-hash", now+7*24*3600*1000, "ua", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTrustedDevice(ctx, device.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateAdminPassword(ctx, "new-hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSessionByTokenHash(ctx, "session-hash"); err == nil {
		t.Fatal("session survived password update")
	}
	_ = s.UpdateAdminPassword
}

func TestKeysChannelsRoutes(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	key, err := s.CreateAPIKey(ctx, "laptop", "kh", "enc", "sk-gw-1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TouchAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	found, err := s.LookupAPIKeyByHash(ctx, "kh")
	if err != nil || found.ID != key.ID || found.LastUsedAt == nil {
		t.Fatalf("found=%+v err=%v", found, err)
	}
	if err := s.UpdateAPIKey(ctx, key.ID, "laptop 2", false); err != nil {
		t.Fatal(err)
	}
	found, _ = s.GetAPIKey(ctx, key.ID)
	if found.Name != "laptop 2" || found.Enabled {
		t.Fatalf("unexpected key: %+v", found)
	}

	ch1, err := s.CreateChannel(ctx, "deepseek-a", "https://api.deepseek.com", "enc", "1234", "", true, true)
	if err != nil {
		t.Fatal(err)
	}
	ch2, err := s.CreateChannel(ctx, "openai", "https://api.openai.com/v1", "", "", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRoute(ctx, "deepseek-chat", CapabilityChat, "deepseek-chat", ch1.ID, 100, true); err != nil {
		t.Fatal(err)
	}
	low, err := s.CreateRoute(ctx, "deepseek-chat", CapabilityChat, "deepseek-chat", ch2.ID, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRoute(ctx, "deepseek-chat", CapabilityChat, "again", ch2.ID, 10, true); err == nil {
		t.Fatal("duplicate route was accepted")
	}
	routes, err := s.ActiveRelayRoutes(ctx, "deepseek-chat", CapabilityChat)
	if err != nil || len(routes) != 2 || routes[0].ChannelID != ch1.ID || routes[1].ChannelID != ch2.ID {
		t.Fatalf("routes=%+v err=%v", routes, err)
	}
	if err := s.DeleteChannel(ctx, ch1.ID); !errors.Is(err, ErrChannelInUse) {
		t.Fatalf("expected ErrChannelInUse, got %v", err)
	}
	models, err := s.EnabledModels(ctx)
	if err != nil || len(models) != 1 || models[0].Alias != "deepseek-chat" || len(models[0].Capabilities) != 1 {
		t.Fatalf("models=%+v err=%v", models, err)
	}
	if err := s.DeleteRoute(ctx, low.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateChannel(ctx, ch1.ID, "deepseek", "https://api.deepseek.com", "enc2", "5678", "deepseek", false, false); err != nil {
		t.Fatal(err)
	}
	routes, _ = s.ActiveRelayRoutes(ctx, "deepseek-chat", CapabilityChat)
	if len(routes) != 0 {
		t.Fatalf("routes remain active for disabled channel: %+v", routes)
	}
}

func TestRequestLogsAndStats(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	key, err := s.CreateAPIKey(ctx, "test", "hash", "enc", "sk-test")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := s.StartRequest(ctx, "req_1", start, key, "chat.completions", 120, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	channelID := int64(7)
	attempt := AttemptLog{RequestID: "req_1", AttemptNo: 1, ChannelID: &channelID, ChannelName: "primary",
		UpstreamModel: "deepseek-chat", Priority: 100, StartedAt: start.UnixMilli(), LatencyMS: 100,
		StatusCode: 500, Outcome: "error", ErrorCode: "upstream_server_error", ErrorMessage: "server error"}
	if err := s.AddAttempt(ctx, attempt); err != nil {
		t.Fatal(err)
	}
	attempt.AttemptNo = 2
	attempt.ChannelName = "backup"
	attempt.StatusCode = 200
	attempt.Outcome = "success"
	attempt.ErrorCode = ""
	attempt.ErrorMessage = ""
	if err := s.AddAttempt(ctx, attempt); err != nil {
		t.Fatal(err)
	}
	prompt, completion, total, cached, cacheWrite, images := int64(100), int64(20), int64(120), int64(40), int64(7), int64(0)
	log := &RequestLog{RequestID: "req_1", ExternalModel: "deepseek-chat", Capability: CapabilityChat,
		Status: "success", StatusCode: 200, LatencyMS: 500, IsStream: false, PromptTokens: &prompt,
		CompletionTokens: &completion, TotalTokens: &total, CachedTokens: &cached, CacheWriteTokens: &cacheWrite, ImageCount: &images,
		SelectedChannelID: &channelID, SelectedChannelName: "backup", SelectedUpstreamModel: "deepseek-chat",
		ResponseBytes: 2048}
	completed := start.Add(time.Second).UnixMilli()
	log.CompletedAt = &completed
	if err := s.FinishRequest(ctx, log); err != nil {
		t.Fatal(err)
	}

	items, count, err := s.ListRequests(ctx, LogFilter{Page: 1, PageSize: 20})
	if err != nil || count != 1 || len(items) != 1 {
		t.Fatalf("count=%d items=%d err=%v", count, len(items), err)
	}
	if items[0].Status != "success" || items[0].TotalTokens == nil || *items[0].TotalTokens != 120 {
		t.Fatalf("unexpected item: %+v", items[0])
	}
	if items[0].CacheWriteTokens == nil || *items[0].CacheWriteTokens != cacheWrite {
		t.Fatalf("cache write tokens missing: %+v", items[0].CacheWriteTokens)
	}
	if items[0].APIKeyID == nil || *items[0].APIKeyID != key.ID {
		t.Fatalf("api key id missing: %+v", items[0].APIKeyID)
	}
	detail, err := s.GetRequest(ctx, items[0].ID)
	if err != nil || len(detail.Attempts) != 2 || detail.Attempts[1].Outcome != "success" {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	filtered, totalFiltered, err := s.ListRequests(ctx, LogFilter{Model: "DEEPSEEK", Endpoint: "chat.completions", Status: "success", Page: 1, PageSize: 20})
	if err != nil || totalFiltered != 1 || len(filtered) != 1 {
		t.Fatalf("filtered=%d total=%d err=%v", len(filtered), totalFiltered, err)
	}

	days := []string{start.In(s.loc).Format("2006-01-02")}
	stats, err := s.GetStats(ctx, start.Add(-time.Hour).UnixMilli(), start.Add(time.Hour).UnixMilli(), days)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Totals.Requests != 1 || stats.Totals.Success != 1 || stats.Totals.TotalTokens != 120 ||
		stats.Totals.CachedTokens != 40 || stats.Totals.CacheWriteTokens != 7 || len(stats.ByKey) != 1 || len(stats.ByModel) != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.ByKey[0].KeyName != "test" || stats.ByModel[0].Model != "deepseek-chat" {
		t.Fatalf("unexpected breakdown: %+v %+v", stats.ByKey, stats.ByModel)
	}
	if stats.ByKey[0].CachedTokens != 40 || stats.ByKey[0].CacheWriteTokens != 7 {
		t.Fatalf("unexpected cache breakdown: %+v", stats.ByKey[0])
	}
	if err := s.DeleteAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	stats, err = s.GetStats(ctx, start.Add(-time.Hour).UnixMilli(), start.Add(time.Hour).UnixMilli(), days)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.ByKey) != 0 || stats.Totals.Requests != 1 || stats.Totals.TotalTokens != 120 {
		t.Fatalf("deleted key should be excluded from by-key stats while totals remain: %+v", stats)
	}
}

func TestPricingTimeRuleCost(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAPIKey(ctx, "time-key", "time-hash", "enc", "sk-time")
	if err != nil {
		t.Fatal(err)
	}
	entries := []ModelPrice{
		{Provider: "deepseek", Model: "deepseek-chat", DisplayName: "DeepSeek", InputPerMillion: 1, OutputPerMillion: 2},
		{Provider: "deepseek", Model: "night-model", DisplayName: "Night", InputPerMillion: 1, OutputPerMillion: 2},
		{Provider: "deepseek", Model: "calendar-model", DisplayName: "Calendar", InputPerMillion: 1, OutputPerMillion: 2},
		{Provider: "deepseek", Model: "workday-model", DisplayName: "Workday", InputPerMillion: 1, OutputPerMillion: 2},
		{Provider: "deepseek", Model: "exclude-model", DisplayName: "Exclude", InputPerMillion: 1, OutputPerMillion: 2},
	}
	resolved := []ResolvedModelPrice{
		{Model: "deepseek-chat", Provider: "deepseek", DisplayName: "DeepSeek", InputPerMillion: 1, OutputPerMillion: 2, CacheReadPerMillion: 0.5, CacheWritePerMillion: 0.25, Currency: "USD"},
		{Model: "night-model", Provider: "deepseek", DisplayName: "Night", InputPerMillion: 1, OutputPerMillion: 2, CacheReadPerMillion: 0.5, CacheWritePerMillion: 0.25, Currency: "USD"},
		{Model: "calendar-model", Provider: "deepseek", DisplayName: "Calendar", InputPerMillion: 1, OutputPerMillion: 2, Currency: "USD"},
		{Model: "workday-model", Provider: "deepseek", DisplayName: "Workday", InputPerMillion: 1, OutputPerMillion: 2, Currency: "USD"},
		{Model: "exclude-model", Provider: "deepseek", DisplayName: "Exclude", InputPerMillion: 1, OutputPerMillion: 2, Currency: "USD"},
	}
	if err := s.ReplacePricing(ctx, entries, resolved, PricingMeta{Source: "models.dev", ProviderCount: 1, ModelCount: 2, Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePricingTimeRule(ctx, PricingTimeRule{
		Name: "闲时", Model: "deepseek-chat", Weekdays: 127, StartMinute: 30, EndMinute: 510, Multiplier: 0.5, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePricingTimeRule(ctx, PricingTimeRule{
		Name: "周一夜", Model: "night-model", Weekdays: 1 << 1, StartMinute: 23 * 60, EndMinute: 60, Multiplier: 0.25, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	addRequest := func(id string, start time.Time, model string, prompt, completion int64) {
		t.Helper()
		if err := s.StartRequest(ctx, id, start, key, "chat.completions", 0, "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
		zero := int64(0)
		log := &RequestLog{RequestID: id, ExternalModel: model, Capability: CapabilityChat, Status: "success", StatusCode: 200,
			PromptTokens: &prompt, CompletionTokens: &completion, CachedTokens: &zero, CacheWriteTokens: &zero, ImageCount: &zero}
		if err := s.FinishRequest(ctx, log); err != nil {
			t.Fatal(err)
		}
	}
	// 01:00 local is inside 00:30-08:30; tokens: 800*1 + 200*0.5 + 100*0.25 + 100*2 = 1125 -> 0.001125 * 0.5.
	offpeak := time.Date(2027, 1, 1, 1, 0, 0, 0, loc)
	if err := s.StartRequest(ctx, "req-off", offpeak, key, "chat.completions", 0, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	offPrompt, offCompletion, offCached, offWrite, zero := int64(1000), int64(100), int64(200), int64(100), int64(0)
	if err := s.FinishRequest(ctx, &RequestLog{RequestID: "req-off", ExternalModel: "deepseek-chat", Capability: CapabilityChat,
		Status: "success", StatusCode: 200, PromptTokens: &offPrompt, CompletionTokens: &offCompletion,
		CachedTokens: &offCached, CacheWriteTokens: &offWrite, ImageCount: &zero}); err != nil {
		t.Fatal(err)
	}
	// 12:00 local is outside the rule.
	peak := time.Date(2027, 1, 1, 12, 0, 0, 0, loc)
	if err := s.StartRequest(ctx, "req-peak", peak, key, "chat.completions", 0, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	peakPrompt, peakCompletion, peakCached, peakWrite := int64(1000), int64(100), int64(200), int64(100)
	if err := s.FinishRequest(ctx, &RequestLog{RequestID: "req-peak", ExternalModel: "deepseek-chat", Capability: CapabilityChat,
		Status: "success", StatusCode: 200, PromptTokens: &peakPrompt, CompletionTokens: &peakCompletion,
		CachedTokens: &peakCached, CacheWriteTokens: &peakWrite, ImageCount: &zero}); err != nil {
		t.Fatal(err)
	}
	// Monday 23:00-01:00 rule must cover Tuesday 00:30 (previous day is Monday).
	tuesdayEarly := time.Date(2027, 1, 5, 0, 30, 0, 0, loc)
	addRequest("req-night", tuesdayEarly, "night-model", 1000, 0)
	// A date-specific all-day rule overrides the recurring night rule on holidays.
	if _, err := s.CreatePricingTimeRule(ctx, PricingTimeRule{
		Name: "国庆闲时", Model: "deepseek-chat", Weekdays: 127, AllDay: true,
		StartDate: "2027-10-01", EndDate: "2027-10-07", Multiplier: 0.3, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	holidayNight := time.Date(2027, 10, 2, 1, 0, 0, 0, loc)
	addRequest("req-holiday-night", holidayNight, "deepseek-chat", 1000, 0)
	holidayDay := time.Date(2027, 10, 2, 12, 0, 0, 0, loc)
	addRequest("req-holiday-day", holidayDay, "deepseek-chat", 1000, 0)
	holidayStats, err := s.GetStats(ctx, holidayNight.Add(-time.Hour).UnixMilli(), holidayDay.Add(time.Hour).UnixMilli(), []string{"2027-10-02"})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(holidayStats.Totals.EstimatedCostUSD-0.0006) > 1e-9 {
		t.Fatalf("holiday all-day override cost = %.9f, want 0.0006", holidayStats.Totals.EstimatedCostUSD)
	}
	// Weekend all-day rule may overlap the daily night rule; the narrower weekday scope wins.
	if _, err := s.CreatePricingTimeRule(ctx, PricingTimeRule{
		Name: "周末闲时", Model: "deepseek-chat", Weekdays: 65, AllDay: true, Multiplier: 0.5, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	satNight := time.Date(2027, 1, 9, 1, 0, 0, 0, loc)
	addRequest("req-weekend-night", satNight, "deepseek-chat", 1000, 0)
	satDay := time.Date(2027, 1, 9, 12, 0, 0, 0, loc)
	addRequest("req-weekend-day", satDay, "deepseek-chat", 1000, 0)
	monNight := time.Date(2027, 1, 4, 1, 0, 0, 0, loc)
	addRequest("req-monday-night", monNight, "deepseek-chat", 1000, 0)
	monDay := time.Date(2027, 1, 4, 12, 0, 0, 0, loc)
	addRequest("req-monday-day", monDay, "deepseek-chat", 1000, 0)
	weekendStats, err := s.GetStats(ctx, satNight.Add(-time.Hour).UnixMilli(), satDay.Add(time.Hour).UnixMilli(), []string{"2027-01-09"})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(weekendStats.Totals.EstimatedCostUSD-0.001) > 1e-9 {
		t.Fatalf("weekend all-day cost = %.9f, want 0.001", weekendStats.Totals.EstimatedCostUSD)
	}
	mondayStats, err := s.GetStats(ctx, monNight.Add(-time.Hour).UnixMilli(), monDay.Add(time.Hour).UnixMilli(), []string{"2027-01-04"})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(mondayStats.Totals.EstimatedCostUSD-0.0015) > 1e-9 {
		t.Fatalf("monday night/day cost = %.9f, want 0.0015", mondayStats.Totals.EstimatedCostUSD)
	}

	stats, err := s.GetStats(ctx, offpeak.Add(-time.Hour).UnixMilli(), peak.Add(time.Hour).UnixMilli(), []string{"2027-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	want := 0.0005625 + 0.001125
	if math.Abs(stats.Totals.EstimatedCostUSD-want) > 1e-9 {
		t.Fatalf("request total cost = %.9f, want %.9f", stats.Totals.EstimatedCostUSD, want)
	}
	if len(stats.ByModel) != 1 || math.Abs(stats.ByModel[0].EstimatedCostUSD-want) > 1e-9 {
		t.Fatalf("request by-model cost = %+v, want %.9f", stats.ByModel, want)
	}
	nightStats, err := s.GetStats(ctx, tuesdayEarly.Add(-time.Hour).UnixMilli(), tuesdayEarly.Add(time.Hour).UnixMilli(), []string{"2027-01-05"})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(nightStats.Totals.EstimatedCostUSD-0.00025) > 1e-9 {
		t.Fatalf("overnight rule cost = %.9f, want 0.00025", nightStats.Totals.EstimatedCostUSD)
	}

	// Imported hourly buckets use the bucket midpoint (01:30) and the same rule.
	bucketMS := time.Date(2027, 1, 1, 1, 0, 0, 0, loc).UnixMilli()
	if _, err := s.CreateUsageImport(ctx, UsageImport{Format: "usage-badge", Filename: "time.zip", SourceHash: "time-import",
		ImportedAt: time.Now().UnixMilli(), StartDay: "2027-01-01", EndDay: "2027-01-01"},
		[]UsageImportBucket{{BucketMS: bucketMS, Day: "2027-01-01", Endpoint: "chat.completions", Model: "deepseek-chat",
			Requests: 1, PromptTokens: 1000, CompletionTokens: 100, TotalTokens: 1100, CachedTokens: 200, CacheWriteTokens: 100}},
		map[string]int64{"2027-01-01": 1}); err != nil {
		t.Fatal(err)
	}
	stats, err = s.GetStats(ctx, offpeak.Add(-time.Hour).UnixMilli(), peak.Add(time.Hour).UnixMilli(), []string{"2027-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(stats.Imported.EstimatedCostUSD-0.0005625) > 1e-9 {
		t.Fatalf("imported time-rule cost = %.9f, want 0.0005625", stats.Imported.EstimatedCostUSD)
	}
	if math.Abs(stats.Totals.EstimatedCostUSD-(want+0.0005625)) > 1e-9 {
		t.Fatalf("combined cost = %.9f, want %.9f", stats.Totals.EstimatedCostUSD, want+0.0005625)
	}
	logs, totalLogs, err := s.ListRequests(ctx, LogFilter{RequestID: "req-off"})
	if err != nil || totalLogs != 1 || len(logs) != 1 {
		t.Fatalf("list req-off logs=%+v total=%d err=%v", logs, totalLogs, err)
	}
	if math.Abs(logs[0].EstimatedCostUSD-0.0005625) > 1e-9 {
		t.Fatalf("request log cost = %.9f, want 0.0005625", logs[0].EstimatedCostUSD)
	}
	detail, err := s.GetRequest(ctx, logs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(detail.EstimatedCostUSD-0.0005625) > 1e-9 {
		t.Fatalf("request detail cost = %.9f, want 0.0005625", detail.EstimatedCostUSD)
	}

	// Statutory holiday rule and adjusted-workday handling.
	for _, rule := range []PricingTimeRule{
		{Name: "节假日", Model: "calendar-model", Weekdays: 127, Holiday: true, AllDay: true, Multiplier: 0.2, Enabled: true},
		{Name: "周末", Model: "calendar-model", Weekdays: 65, AllDay: true, Multiplier: 0.5, Enabled: true},
		{Name: "工作日", Model: "calendar-model", Weekdays: 62, AllDay: true, Multiplier: 0.8, Enabled: true},
	} {
		if _, err := s.CreatePricingTimeRule(ctx, rule); err != nil {
			t.Fatal(err)
		}
	}
	checkDayCost := func(name string, at time.Time, model string, want float64) {
		t.Helper()
		id := "req-cal-" + name
		addRequest(id, at, model, 1000, 0)
		got, err := s.GetStats(ctx, at.Add(-time.Hour).UnixMilli(), at.Add(time.Hour).UnixMilli(), []string{at.Format("2006-01-02")})
		if err != nil {
			t.Fatal(err)
		}
		var gotCost float64
		for _, item := range got.ByModel {
			if item.Model == model {
				gotCost = item.EstimatedCostUSD
				break
			}
		}
		if math.Abs(gotCost-want) > 1e-9 {
			t.Fatalf("%s cost = %.9f, want %.9f", name, gotCost, want)
		}
	}
	// 2027-05-08 is a Saturday adjusted to a workday -> workday rule, not weekend.
	checkDayCost("adjusted-saturday", time.Date(2027, 5, 8, 12, 0, 0, 0, loc), "calendar-model", 0.0008)
	checkDayCost("regular-sunday", time.Date(2027, 5, 9, 12, 0, 0, 0, loc), "calendar-model", 0.0005)
	// 2027-06-09 is a statutory holiday (Wednesday) -> holiday rule overrides workday.
	checkDayCost("holiday", time.Date(2027, 6, 9, 12, 0, 0, 0, loc), "calendar-model", 0.0002)
	checkDayCost("regular-workday", time.Date(2027, 6, 10, 12, 0, 0, 0, loc), "calendar-model", 0.0008)

	// Workday/weekend masks must exclude statutory holidays, while adjusted workdays count as workdays.
	for _, rule := range []PricingTimeRule{
		{Name: "工作日峰时", Model: "workday-model", Weekdays: 62, AllDay: true, Multiplier: 2, Enabled: true},
		{Name: "周末闲时", Model: "workday-model", Weekdays: 65, AllDay: true, Multiplier: 0.5, Enabled: true},
	} {
		if _, err := s.CreatePricingTimeRule(ctx, rule); err != nil {
			t.Fatal(err)
		}
	}
	// Wednesday statutory holiday is not a workday rule match -> base price.
	checkDayCost("workday-holiday", time.Date(2027, 6, 9, 12, 0, 0, 0, loc), "workday-model", 0.001)
	// Saturday adjusted to workday -> workday 2x.
	checkDayCost("workday-adjusted", time.Date(2027, 5, 8, 12, 0, 0, 0, loc), "workday-model", 0.002)
	checkDayCost("workday-normal", time.Date(2027, 6, 10, 12, 0, 0, 0, loc), "workday-model", 0.002)
	// Saturday statutory holiday is not a weekend rule match -> base price.
	checkDayCost("weekend-holiday", time.Date(2027, 10, 2, 12, 0, 0, 0, loc), "workday-model", 0.001)
	checkDayCost("weekend-normal", time.Date(2027, 5, 9, 12, 0, 0, 0, loc), "workday-model", 0.0005)

	// Excluding adjusted workdays: adjusted Saturday follows raw weekday -> weekend rule applies.
	for _, rule := range []PricingTimeRule{
		{Name: "工作日峰时", Model: "exclude-model", Weekdays: 62, AllDay: true, ExcludeAdjusted: true, Multiplier: 2, Enabled: true},
		{Name: "周末闲时", Model: "exclude-model", Weekdays: 65, AllDay: true, ExcludeAdjusted: true, Multiplier: 0.5, Enabled: true},
	} {
		if _, err := s.CreatePricingTimeRule(ctx, rule); err != nil {
			t.Fatal(err)
		}
	}
	checkDayCost("exclude-adjusted-sat", time.Date(2027, 5, 8, 12, 0, 0, 0, loc), "exclude-model", 0.0005)
	checkDayCost("exclude-normal-workday", time.Date(2027, 6, 10, 12, 0, 0, 0, loc), "exclude-model", 0.002)
	checkDayCost("exclude-holiday", time.Date(2027, 6, 9, 12, 0, 0, 0, loc), "exclude-model", 0.001)
}

func TestLocalMinuteBackfill(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path, loc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key, err := s.CreateAPIKey(ctx, "bf", "bf-hash", "enc", "sk-bf")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 1, 1, 1, 30, 0, 0, loc)
	if err := s.StartRequest(ctx, "req_bf", start, key, "chat.completions", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE requests SET local_minute_of_week = -1, local_day = '' WHERE request_id = 'req_bf'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, loc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var minute int
	var day string
	if err := s.db.QueryRowContext(ctx, `SELECT local_minute_of_week, local_day FROM requests WHERE request_id = 'req_bf'`).Scan(&minute, &day); err != nil {
		t.Fatal(err)
	}
	if want := localMinuteOfWeek(start.UnixMilli(), loc); minute != want {
		t.Fatalf("backfilled local_minute_of_week = %d, want %d", minute, want)
	}
	if day != "2027-01-01" {
		t.Fatalf("backfilled local_day = %q, want 2027-01-01", day)
	}
}

func TestPendingRecoveryOnOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	loc := time.UTC
	s, err := Open(path, loc)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := s.CreateAPIKey(context.Background(), "x", "h", "e", "p")
	if err := s.StartRequest(context.Background(), "req_x", time.Now(), key, "chat.completions", 0, ""); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(path, loc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	logs, _, err := s.ListRequests(context.Background(), LogFilter{Page: 1, PageSize: 10})
	if err != nil || len(logs) != 1 || logs[0].Status != "error" || logs[0].ErrorCode != "gateway_interrupted" {
		t.Fatalf("logs=%+v err=%v", logs, err)
	}
}
