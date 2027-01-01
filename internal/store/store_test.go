package store

import (
	"context"
	"errors"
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
