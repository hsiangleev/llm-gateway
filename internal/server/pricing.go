package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"llm-gateway/internal/store"
)

const (
	defaultPricingURL   = "https://models.dev/api.json"
	defaultPricingFXURL = "https://api.frankfurter.dev/v1/latest?from=USD&to=CNY"
	pricingSource       = "models.dev"
	pricingMaxBody      = 64 << 20
	pricingMaxAge       = 24 * time.Hour
	pricingSyncEvery    = 6 * time.Hour
)

var defaultPricingProviders = []string{
	"opencode-go", "deepseek", "openai", "anthropic", "google", "alibaba",
	"zhipuai", "moonshotai", "volcengine", "openrouter", "opencode",
}

type modelsDevProvider struct {
	ID     string                    `json:"id"`
	Name   string                    `json:"name"`
	Models map[string]modelsDevModel `json:"models"`
}

type modelsDevModel struct {
	ID   string         `json:"id"`
	Name string         `json:"name"`
	Cost *modelsDevCost `json:"cost"`
}

type modelsDevCost struct {
	Input      *float64 `json:"input"`
	Output     *float64 `json:"output"`
	CacheRead  *float64 `json:"cache_read"`
	CacheWrite *float64 `json:"cache_write"`
}

// StartPricingSync refreshes the models.dev reference price snapshot in the
// background. Failures keep the previous snapshot and are visible in the
// settings status.
func (s *Server) StartPricingSync(ctx context.Context) {
	go func() {
		s.syncPricingIfStale(ctx, pricingMaxAge)
		ticker := time.NewTicker(pricingSyncEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.syncPricingIfStale(ctx, pricingMaxAge)
			}
		}
	}()
}

func (s *Server) syncPricingIfStale(ctx context.Context, maxAge time.Duration) {
	meta, err := s.store.GetPricingMeta(ctx)
	if err != nil {
		slog.Warn("read pricing status failed", "error", err)
		return
	}
	if meta != nil && meta.SyncedAt > 0 && meta.USDCNYRate > 0 && time.Since(time.UnixMilli(meta.SyncedAt)) < maxAge {
		return
	}
	syncCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.SyncPricing(syncCtx); err != nil {
		slog.Warn("sync model pricing failed", "error", err)
	}
}

func (s *Server) SyncPricing(ctx context.Context) error {
	s.pricingMu.Lock()
	defer s.pricingMu.Unlock()
	entries, providers, err := s.fetchModelsDevPrices(ctx)
	if err != nil {
		s.recordPricingError(err)
		return err
	}
	channels, err := s.store.ListChannels(ctx)
	if err != nil {
		s.recordPricingError(err)
		return err
	}
	resolved := resolveModelPrices(entries, pricingProviderOrder(providers, channels))
	if len(resolved) == 0 {
		err = errors.New("models.dev 没有返回可用的价格数据")
		s.recordPricingError(err)
		return err
	}
	existing, err := s.store.GetPricingMeta(ctx)
	if err != nil {
		s.recordPricingError(err)
		return err
	}
	fxRate, fxSource, fxSyncedAt, fxError := 0.0, "", int64(0), ""
	if existing != nil {
		fxRate, fxSource, fxSyncedAt, fxError = existing.USDCNYRate, existing.FXSource, existing.FXSyncedAt, existing.FXError
	}
	if rate, source, fxErr := s.fetchUSDFXRate(ctx); fxErr != nil {
		slog.Warn("fetch USD/CNY exchange rate failed", "error", fxErr)
		fxError = fxErr.Error()
	} else {
		fxRate, fxSource, fxSyncedAt, fxError = rate, source, time.Now().UnixMilli(), ""
	}
	now := time.Now().UnixMilli()
	meta := store.PricingMeta{
		Source: pricingSource, SourceURL: s.pricingURL, SyncedAt: now,
		ProviderCount: len(providers), ModelCount: len(resolved), Status: "ok",
		USDCNYRate: fxRate, FXSource: fxSource, FXSyncedAt: fxSyncedAt, FXError: fxError,
	}
	if err := s.store.ReplacePricing(ctx, entries, resolved, meta); err != nil {
		s.recordPricingError(err)
		return err
	}
	slog.Info("model pricing synced", "source", pricingSource, "providers", len(providers),
		"models", len(resolved), "entries", len(entries), "usd_cny_rate", fxRate)
	return nil
}

func (s *Server) fetchUSDFXRate(ctx context.Context) (float64, string, error) {
	fxCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	target := s.pricingFXURL
	var resp *http.Response
	for redirects := 0; redirects <= 3; redirects++ {
		req, err := http.NewRequestWithContext(fxCtx, http.MethodGet, target, nil)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("User-Agent", "llm-gateway/"+Version)
		req.Header.Set("Accept", "application/json")
		resp, err = s.client.Do(req)
		if err != nil {
			return 0, "", err
		}
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			break
		}
		location := strings.TrimSpace(resp.Header.Get("Location"))
		_ = resp.Body.Close()
		resp = nil
		if location == "" {
			return 0, "", fmt.Errorf("汇率接口返回 HTTP 3xx 且缺少跳转地址")
		}
		base, err := url.Parse(target)
		if err != nil {
			return 0, "", err
		}
		next, err := base.Parse(location)
		if err != nil {
			return 0, "", err
		}
		if next.Scheme != "http" && next.Scheme != "https" {
			return 0, "", errors.New("汇率接口跳转地址无效")
		}
		target = next.String()
	}
	if resp == nil {
		return 0, "", errors.New("汇率接口跳转次数过多")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("汇率接口返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, "", err
	}
	var payload struct {
		Date  string             `json:"date"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, "", fmt.Errorf("解析汇率数据失败: %w", err)
	}
	rate := payload.Rates["CNY"]
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 || rate > 100 {
		return 0, "", errors.New("汇率数据缺少有效的 USD/CNY 报价")
	}
	source := "frankfurter.app (ECB)"
	if strings.TrimSpace(payload.Date) != "" {
		source += ", " + strings.TrimSpace(payload.Date)
	}
	return rate, source, nil
}

func (s *Server) recordPricingError(err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if saveErr := s.store.SetPricingError(ctx, err.Error()); saveErr != nil {
		slog.Warn("record pricing error failed", "error", saveErr)
	}
}

func (s *Server) fetchModelsDevPrices(ctx context.Context) ([]store.ModelPrice, []string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.pricingURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "llm-gateway/"+Version)
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("models.dev 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, pricingMaxBody+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > pricingMaxBody {
		return nil, nil, errors.New("models.dev 返回内容过大")
	}
	var payload map[string]modelsDevProvider
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析 models.dev 数据失败: %w", err)
	}
	entries := make([]store.ModelPrice, 0)
	providerSet := make(map[string]struct{})
	for providerKey, provider := range payload {
		key := strings.ToLower(strings.TrimSpace(providerKey))
		if key == "" {
			continue
		}
		for modelKey, model := range provider.Models {
			if model.Cost == nil || model.Cost.Input == nil || model.Cost.Output == nil {
				continue
			}
			input, output := *model.Cost.Input, *model.Cost.Output
			if !validPrice(input) || !validPrice(output) {
				continue
			}
			name := strings.TrimSpace(model.ID)
			if name == "" {
				name = strings.TrimSpace(modelKey)
			}
			if name == "" {
				continue
			}
			display := strings.TrimSpace(model.Name)
			if display == "" {
				display = name
			}
			entry := store.ModelPrice{
				Provider: key, Model: name, DisplayName: display,
				InputPerMillion: input, OutputPerMillion: output, Currency: "USD",
			}
			if model.Cost.CacheRead != nil && validPrice(*model.Cost.CacheRead) {
				v := *model.Cost.CacheRead
				entry.CacheReadPerMillion = &v
			}
			if model.Cost.CacheWrite != nil && validPrice(*model.Cost.CacheWrite) {
				v := *model.Cost.CacheWrite
				entry.CacheWritePerMillion = &v
			}
			entries = append(entries, entry)
			providerSet[key] = struct{}{}
		}
	}
	providers := make([]string, 0, len(providerSet))
	for provider := range providerSet {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	if len(entries) == 0 {
		return nil, nil, errors.New("models.dev 没有返回可用的价格数据")
	}
	return entries, providers, nil
}

func validPrice(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1_000_000
}

func pricingProviderOrder(providers []string, channels []store.Channel) []string {
	known := make(map[string]bool, len(providers))
	for _, provider := range providers {
		known[provider] = true
	}
	order := make([]string, 0, len(providers))
	seen := make(map[string]bool, len(providers))
	add := func(provider string) {
		if known[provider] && !seen[provider] {
			seen[provider] = true
			order = append(order, provider)
		}
	}
	for _, channel := range channels {
		add(strings.ToLower(strings.TrimSpace(channel.PricingProvider)))
	}
	for _, channel := range channels {
		if strings.TrimSpace(channel.PricingProvider) != "" {
			continue
		}
		haystack := strings.ToLower(channel.Name + " " + channel.BaseURL)
		for _, provider := range providers {
			if len(provider) >= 3 && strings.Contains(haystack, provider) {
				add(provider)
			}
		}
	}
	for _, provider := range defaultPricingProviders {
		add(provider)
	}
	for _, provider := range providers {
		add(provider)
	}
	return order
}

func resolveModelPrices(entries []store.ModelPrice, providerOrder []string) []store.ResolvedModelPrice {
	rank := make(map[string]int, len(providerOrder))
	for i, provider := range providerOrder {
		rank[provider] = i
	}
	byModel := make(map[string][]store.ModelPrice)
	for _, entry := range entries {
		byModel[entry.Model] = append(byModel[entry.Model], entry)
	}
	models := make([]string, 0, len(byModel))
	for model := range byModel {
		models = append(models, model)
	}
	sort.Strings(models)
	resolved := make([]store.ResolvedModelPrice, 0, len(models))
	for _, model := range models {
		candidates := byModel[model]
		sort.SliceStable(candidates, func(i, j int) bool {
			ri, iok := rank[candidates[i].Provider]
			rj, jok := rank[candidates[j].Provider]
			if iok && jok && ri != rj {
				return ri < rj
			}
			if iok != jok {
				return iok
			}
			return candidates[i].Provider < candidates[j].Provider
		})
		chosen := candidates[0]
		cacheRead := chosen.InputPerMillion
		if chosen.CacheReadPerMillion != nil {
			cacheRead = *chosen.CacheReadPerMillion
		}
		cacheWrite := 0.0
		if chosen.CacheWritePerMillion != nil {
			cacheWrite = *chosen.CacheWritePerMillion
		}
		resolved = append(resolved, store.ResolvedModelPrice{
			Model: model, Provider: chosen.Provider, DisplayName: chosen.DisplayName,
			InputPerMillion: chosen.InputPerMillion, OutputPerMillion: chosen.OutputPerMillion,
			CacheReadPerMillion: cacheRead, CacheWritePerMillion: cacheWrite, Currency: "USD",
		})
	}
	return resolved
}

type pricingStatusResponse struct {
	store.PricingMeta
	Currency       string   `json:"currency"`
	UnpricedModels []string `json:"unpriced_models"`
}

type pricingModelsResponse struct {
	Items     []store.ResolvedModelPrice `json:"items"`
	Total     int64                      `json:"total"`
	Page      int                        `json:"page"`
	PageSize  int                        `json:"page_size"`
	PageCount int                        `json:"page_count"`
}

func (s *Server) pricingStatus(ctx context.Context) (*pricingStatusResponse, error) {
	meta, err := s.store.GetPricingMeta(ctx)
	if err != nil {
		return nil, err
	}
	if meta == nil {
		meta = &store.PricingMeta{Source: pricingSource, SourceURL: s.pricingURL}
	}
	unpriced, err := s.store.ListUnpricedModels(ctx, 30)
	if err != nil {
		return nil, err
	}
	return &pricingStatusResponse{PricingMeta: *meta, Currency: "USD", UnpricedModels: unpriced}, nil
}

func (s *Server) handlePricingStatus(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	status, err := s.pricingStatus(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handlePricingModels(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	pageSize := queryInt(r, "page_size", 50)
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	items, total, err := s.store.ListResolvedModelPrices(r.Context(), r.URL.Query().Get("q"), pageSize, (page-1)*pageSize)
	if err != nil {
		writeServerError(w, err)
		return
	}
	pageCount := 0
	if total > 0 {
		pageCount = int((total + int64(pageSize) - 1) / int64(pageSize))
	}
	writeJSON(w, http.StatusOK, pricingModelsResponse{
		Items: items, Total: total, Page: page, PageSize: pageSize, PageCount: pageCount,
	})
}

func (s *Server) refreshResolvedPricing(ctx context.Context) {
	s.pricingMu.Lock()
	defer s.pricingMu.Unlock()
	entries, err := s.store.ListModelPrices(ctx)
	if err != nil {
		slog.Warn("list model prices failed", "error", err)
		return
	}
	if len(entries) == 0 {
		return
	}
	channels, err := s.store.ListChannels(ctx)
	if err != nil {
		slog.Warn("list channels for pricing failed", "error", err)
		return
	}
	providerSet := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		providerSet[entry.Provider] = struct{}{}
	}
	providers := make([]string, 0, len(providerSet))
	for provider := range providerSet {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	resolved := resolveModelPrices(entries, pricingProviderOrder(providers, channels))
	if len(resolved) == 0 {
		return
	}
	if err := s.store.ReplaceResolvedModelPrices(ctx, resolved); err != nil {
		slog.Warn("refresh resolved pricing failed", "error", err)
	}
}

func (s *Server) handlePricingProviders(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	providers, err := s.store.ListPricingProviders(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": providers})
}

func (s *Server) handlePricingSync(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := s.SyncPricing(ctx); err != nil {
		writeError(w, http.StatusBadGateway, "pricing_sync_failed", "同步模型价格失败："+err.Error())
		return
	}
	status, err := s.pricingStatus(ctx)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
