package store

import (
	"context"
	"sort"
	"time"
)

func addStatValues(dst *StatValues, src StatValues) {
	dst.Requests += src.Requests
	dst.Success += src.Success
	dst.Failed += src.Failed
	dst.PromptTokens += src.PromptTokens
	dst.CompletionTokens += src.CompletionTokens
	dst.TotalTokens += src.TotalTokens
	dst.CachedTokens += src.CachedTokens
	dst.CacheWriteTokens += src.CacheWriteTokens
	dst.Images += src.Images
	dst.EstimatedCostUSD += src.EstimatedCostUSD
	dst.firstTokenSum += src.firstTokenSum
	dst.firstTokenCount += src.firstTokenCount
}

func importedStatValues(requests, prompt, completion, total, cached, cacheWrite int64, cost float64) StatValues {
	return StatValues{
		Requests:         requests,
		Success:          requests,
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      total,
		CachedTokens:     cached,
		CacheWriteTokens: cacheWrite,
		EstimatedCostUSD: cost,
	}
}

func (s *Store) importedTotals(ctx context.Context, fromMS, toMS int64) (StatValues, error) {
	var requests, prompt, completion, total, cached, cacheWrite int64
	var cost float64
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(h.requests), 0), COALESCE(SUM(h.prompt_tokens), 0), COALESCE(SUM(h.completion_tokens), 0),
		COALESCE(SUM(h.total_tokens), 0), COALESCE(SUM(h.cached_tokens), 0), COALESCE(SUM(h.cache_write_tokens), 0),
		`+costExpression("h")+`
		FROM usage_import_hourly h LEFT JOIN resolved_model_prices p ON p.model = h.model
		WHERE h.bucket_ms >= ? AND h.bucket_ms <= ?`, fromMS, toMS).Scan(
		&requests, &prompt, &completion, &total, &cached, &cacheWrite, &cost)
	if err != nil {
		return StatValues{}, err
	}
	return importedStatValues(requests, prompt, completion, total, cached, cacheWrite, cost), nil
}

func (s *Store) scanImportedSeries(ctx context.Context, fromMS, toMS int64, granularity string,
	index map[string]int, series []StatSeries) error {
	add := func(key string, requests, prompt, completion, total, cached, cacheWrite int64, cost float64) {
		idx, ok := index[key]
		if !ok {
			return
		}
		v := &series[idx].StatValues
		v.Requests += requests
		v.Success += requests
		v.PromptTokens += prompt
		v.CompletionTokens += completion
		v.TotalTokens += total
		v.CachedTokens += cached
		v.CacheWriteTokens += cacheWrite
		v.EstimatedCostUSD += cost
	}
	if granularity == StatsGranularityHour {
		rows, err := s.db.QueryContext(ctx, `SELECT h.bucket_ms, h.requests, h.prompt_tokens, h.completion_tokens,
			h.total_tokens, h.cached_tokens, h.cache_write_tokens,
			(MAX(COALESCE(h.prompt_tokens, 0) - COALESCE(h.cached_tokens, 0), 0) * COALESCE(p.input_per_million, 0)
			+ COALESCE(h.cached_tokens, 0) * COALESCE(p.cache_read_per_million, 0)
			+ COALESCE(h.cache_write_tokens, 0) * COALESCE(p.cache_write_per_million, 0)
			+ COALESCE(h.completion_tokens, 0) * COALESCE(p.output_per_million, 0)) / 1000000.0
			FROM usage_import_hourly h LEFT JOIN resolved_model_prices p ON p.model = h.model
			WHERE h.bucket_ms >= ? AND h.bucket_ms <= ?`, fromMS, toMS)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var bucketMS, requests, prompt, completion, total, cached, cacheWrite int64
			var cost float64
			if err := rows.Scan(&bucketMS, &requests, &prompt, &completion, &total, &cached, &cacheWrite, &cost); err != nil {
				return err
			}
			key := time.UnixMilli(bucketMS).In(s.loc).Format("2006-01-02T15:00")
			add(key, requests, prompt, completion, total, cached, cacheWrite, cost)
		}
		return rows.Err()
	}
	groupExpr := "h.day"
	if granularity == StatsGranularityMonth {
		groupExpr = "substr(h.day, 1, 7)"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+groupExpr+`, SUM(h.requests), SUM(h.prompt_tokens),
		SUM(h.completion_tokens), SUM(h.total_tokens), SUM(h.cached_tokens), SUM(h.cache_write_tokens),
		`+costExpression("h")+`
		FROM usage_import_hourly h LEFT JOIN resolved_model_prices p ON p.model = h.model
		WHERE h.bucket_ms >= ? AND h.bucket_ms <= ? GROUP BY `+groupExpr, fromMS, toMS)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var requests, prompt, completion, total, cached, cacheWrite int64
		var cost float64
		if err := rows.Scan(&key, &requests, &prompt, &completion, &total, &cached, &cacheWrite, &cost); err != nil {
			return err
		}
		add(key, requests, prompt, completion, total, cached, cacheWrite, cost)
	}
	return rows.Err()
}

func (s *Store) importedByModel(ctx context.Context, fromMS, toMS int64) ([]StatByModel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT h.model, h.endpoint, SUM(h.requests), SUM(h.prompt_tokens),
		SUM(h.completion_tokens), SUM(h.total_tokens), SUM(h.cached_tokens), SUM(h.cache_write_tokens),
		`+costExpression("h")+`
		FROM usage_import_hourly h LEFT JOIN resolved_model_prices p ON p.model = h.model
		WHERE h.bucket_ms >= ? AND h.bucket_ms <= ? GROUP BY h.model, h.endpoint`, fromMS, toMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatByModel{}
	for rows.Next() {
		var model, endpoint string
		var v StatValues
		if err := rows.Scan(&model, &endpoint, &v.Requests, &v.PromptTokens, &v.CompletionTokens,
			&v.TotalTokens, &v.CachedTokens, &v.CacheWriteTokens, &v.EstimatedCostUSD); err != nil {
			return nil, err
		}
		v.Success = v.Requests
		out = append(out, StatByModel{Model: model, Endpoint: endpoint, StatValues: v})
	}
	return out, rows.Err()
}

func mergeImportedByModel(base []StatByModel, extra []StatByModel) []StatByModel {
	positions := make(map[string]int, len(base))
	for i, item := range base {
		positions[item.Endpoint+"\x00"+item.Model] = i
	}
	for _, item := range extra {
		key := item.Endpoint + "\x00" + item.Model
		if idx, ok := positions[key]; ok {
			addStatValues(&base[idx].StatValues, item.StatValues)
			continue
		}
		positions[key] = len(base)
		base = append(base, item)
	}
	sort.SliceStable(base, func(i, j int) bool {
		if base[i].Requests != base[j].Requests {
			return base[i].Requests > base[j].Requests
		}
		return base[i].Model < base[j].Model
	})
	return base
}

func (s *Store) importedByEndpoint(ctx context.Context, fromMS, toMS int64) ([]StatByEndpoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT h.endpoint, SUM(h.requests), SUM(h.prompt_tokens),
		SUM(h.completion_tokens), SUM(h.total_tokens), SUM(h.cached_tokens), SUM(h.cache_write_tokens),
		`+costExpression("h")+`
		FROM usage_import_hourly h LEFT JOIN resolved_model_prices p ON p.model = h.model
		WHERE h.bucket_ms >= ? AND h.bucket_ms <= ? GROUP BY h.endpoint`, fromMS, toMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatByEndpoint{}
	for rows.Next() {
		var endpoint string
		var v StatValues
		if err := rows.Scan(&endpoint, &v.Requests, &v.PromptTokens, &v.CompletionTokens,
			&v.TotalTokens, &v.CachedTokens, &v.CacheWriteTokens, &v.EstimatedCostUSD); err != nil {
			return nil, err
		}
		v.Success = v.Requests
		out = append(out, StatByEndpoint{Endpoint: endpoint, StatValues: v})
	}
	return out, rows.Err()
}

func mergeImportedByEndpoint(base []StatByEndpoint, extra []StatByEndpoint) []StatByEndpoint {
	positions := make(map[string]int, len(base))
	for i, item := range base {
		positions[item.Endpoint] = i
	}
	for _, item := range extra {
		if idx, ok := positions[item.Endpoint]; ok {
			addStatValues(&base[idx].StatValues, item.StatValues)
			continue
		}
		positions[item.Endpoint] = len(base)
		base = append(base, item)
	}
	sort.SliceStable(base, func(i, j int) bool {
		if base[i].Requests != base[j].Requests {
			return base[i].Requests > base[j].Requests
		}
		return base[i].Endpoint < base[j].Endpoint
	})
	return base
}
