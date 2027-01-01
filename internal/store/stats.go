package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	StatsGranularityHour  = "hour"
	StatsGranularityDay   = "day"
	StatsGranularityMonth = "month"
)

type StatValues struct {
	Requests         int64    `json:"requests"`
	Success          int64    `json:"success"`
	Failed           int64    `json:"failed"`
	PromptTokens     int64    `json:"prompt_tokens"`
	CompletionTokens int64    `json:"completion_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CachedTokens     int64    `json:"cached_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	Images           int64    `json:"images"`
	EstimatedCostUSD float64  `json:"estimated_cost_usd"`
	AvgFirstTokenMS  *float64 `json:"avg_first_token_ms,omitempty"`
	firstTokenSum    int64
	firstTokenCount  int64
}

type StatSeries struct {
	Day string `json:"day"`
	StatValues
}

type StatByKey struct {
	KeyID   *int64 `json:"key_id,omitempty"`
	KeyName string `json:"key_name"`
	StatValues
}

type StatByModel struct {
	Model    string `json:"model"`
	Endpoint string `json:"endpoint"`
	StatValues
}

type StatByEndpoint struct {
	Endpoint string `json:"endpoint"`
	StatValues
}

type StatsResult struct {
	FromMS      int64            `json:"from_ms"`
	ToMS        int64            `json:"to_ms"`
	Granularity string           `json:"granularity"`
	Year        int              `json:"year,omitempty"`
	Totals      StatValues       `json:"totals"`
	Imported    StatValues       `json:"imported"`
	Series      []StatSeries     `json:"series"`
	ByKey       []StatByKey      `json:"by_key"`
	ByModel     []StatByModel    `json:"by_model"`
	ByEndpoint  []StatByEndpoint `json:"by_endpoint"`
}

func costExpression(alias string) string {
	return fmt.Sprintf(`COALESCE(SUM(
		(MAX(COALESCE(%[1]s.prompt_tokens, 0) - COALESCE(%[1]s.cached_tokens, 0), 0) * COALESCE(p.input_per_million, 0)
		+ COALESCE(%[1]s.cached_tokens, 0) * COALESCE(p.cache_read_per_million, 0)
		+ COALESCE(%[1]s.cache_write_tokens, 0) * COALESCE(p.cache_write_per_million, 0)
		+ COALESCE(%[1]s.completion_tokens, 0) * COALESCE(p.output_per_million, 0)) / 1000000.0), 0)`, alias)
}

func statValueSelect(alias string) string {
	return fmt.Sprintf(`COUNT(*),
	COALESCE(SUM(CASE WHEN %[1]s.status = 'success' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN %[1]s.status IN ('error', 'canceled') THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(COALESCE(%[1]s.prompt_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(%[1]s.completion_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(%[1]s.total_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(%[1]s.cached_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(%[1]s.cache_write_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(%[1]s.image_count, 0)), 0),
	COALESCE(SUM(COALESCE(%[1]s.first_token_ms, 0)), 0),
	COALESCE(SUM(CASE WHEN %[1]s.first_token_ms IS NOT NULL THEN 1 ELSE 0 END), 0),
	%[2]s`, alias, costExpression(alias))
}

func statScanDest(v *StatValues) []any {
	return []any{&v.Requests, &v.Success, &v.Failed, &v.PromptTokens, &v.CompletionTokens, &v.TotalTokens,
		&v.CachedTokens, &v.CacheWriteTokens, &v.Images, &v.firstTokenSum, &v.firstTokenCount, &v.EstimatedCostUSD}
}

func finalizeStatValues(v *StatValues) {
	if v.firstTokenCount > 0 {
		avg := float64(v.firstTokenSum) / float64(v.firstTokenCount)
		v.AvgFirstTokenMS = &avg
	} else {
		v.AvgFirstTokenMS = nil
	}
}

func finalizeStatsResult(res *StatsResult) {
	finalizeStatValues(&res.Totals)
	finalizeStatValues(&res.Imported)
	for i := range res.Series {
		finalizeStatValues(&res.Series[i].StatValues)
	}
	for i := range res.ByKey {
		finalizeStatValues(&res.ByKey[i].StatValues)
	}
	for i := range res.ByModel {
		finalizeStatValues(&res.ByModel[i].StatValues)
	}
	for i := range res.ByEndpoint {
		finalizeStatValues(&res.ByEndpoint[i].StatValues)
	}
}

func (s *Store) GetStats(ctx context.Context, fromMS, toMS int64, days []string) (*StatsResult, error) {
	return s.GetStatsSeries(ctx, fromMS, toMS, days, StatsGranularityDay)
}

// GetStatsSeries aggregates totals and breakdowns for the requested range and
// returns the series in hourly, daily, or monthly buckets. Hourly buckets are
// assigned in the configured gateway timezone so DST and non-UTC offsets stay
// consistent with usage_day.
func (s *Store) GetStatsSeries(ctx context.Context, fromMS, toMS int64, keys []string, granularity string) (*StatsResult, error) {
	series, err := s.buildStatSeries(ctx, fromMS, toMS, keys, granularity)
	if err != nil {
		return nil, err
	}
	res := &StatsResult{
		FromMS: fromMS, ToMS: toMS, Granularity: granularity,
		Series: series, ByKey: []StatByKey{}, ByModel: []StatByModel{}, ByEndpoint: []StatByEndpoint{},
	}
	baseWhere := `WHERE r.created_at >= ? AND r.created_at <= ? AND r.status <> 'pending'`
	if err := s.db.QueryRowContext(ctx, `SELECT `+statValueSelect("r")+` FROM requests r
		LEFT JOIN resolved_model_prices p ON p.model = r.external_model `+baseWhere, fromMS, toMS).Scan(
		statScanDest(&res.Totals)...); err != nil {
		return nil, err
	}
	imported, err := s.importedTotals(ctx, fromMS, toMS)
	if err != nil {
		return nil, err
	}
	res.Imported = imported
	addStatValues(&res.Totals, imported)
	if err := scanStatsGroup(ctx, s, `SELECT r.api_key_id, k.name, `+statValueSelect("r")+`
		FROM requests r JOIN api_keys k ON k.id = r.api_key_id
		LEFT JOIN resolved_model_prices p ON p.model = r.external_model `+baseWhere+`
		GROUP BY r.api_key_id, k.name ORDER BY COUNT(*) DESC, r.api_key_id ASC`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var keyID sql.NullInt64
			var keyName string
			var v StatValues
			dest := append([]any{&keyID, &keyName}, statScanDest(&v)...)
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			res.ByKey = append(res.ByKey, StatByKey{KeyID: nullableInt(keyID), KeyName: keyName, StatValues: v})
			return nil
		}); err != nil {
		return nil, err
	}
	if err := scanStatsGroup(ctx, s, `SELECT r.external_model, r.endpoint, `+statValueSelect("r")+`
		FROM requests r LEFT JOIN resolved_model_prices p ON p.model = r.external_model `+baseWhere+`
		AND r.external_model <> '' GROUP BY r.external_model, r.endpoint
		ORDER BY COUNT(*) DESC, r.external_model ASC`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var model, endpoint string
			var v StatValues
			dest := append([]any{&model, &endpoint}, statScanDest(&v)...)
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			res.ByModel = append(res.ByModel, StatByModel{Model: model, Endpoint: endpoint, StatValues: v})
			return nil
		}); err != nil {
		return nil, err
	}
	if importedModels, err := s.importedByModel(ctx, fromMS, toMS); err != nil {
		return nil, err
	} else {
		res.ByModel = mergeImportedByModel(res.ByModel, importedModels)
	}
	if err := scanStatsGroup(ctx, s, `SELECT r.endpoint, `+statValueSelect("r")+`
		FROM requests r LEFT JOIN resolved_model_prices p ON p.model = r.external_model `+baseWhere+`
		GROUP BY r.endpoint ORDER BY COUNT(*) DESC`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var endpoint string
			var v StatValues
			dest := append([]any{&endpoint}, statScanDest(&v)...)
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			res.ByEndpoint = append(res.ByEndpoint, StatByEndpoint{Endpoint: endpoint, StatValues: v})
			return nil
		}); err != nil {
		return nil, err
	}
	if importedEndpoints, err := s.importedByEndpoint(ctx, fromMS, toMS); err != nil {
		return nil, err
	} else {
		res.ByEndpoint = mergeImportedByEndpoint(res.ByEndpoint, importedEndpoints)
	}
	finalizeStatsResult(res)
	return res, nil
}

func (s *Store) buildStatSeries(ctx context.Context, fromMS, toMS int64, keys []string, granularity string) ([]StatSeries, error) {
	series := make([]StatSeries, 0, len(keys))
	index := make(map[string]int, len(keys))
	for _, key := range keys {
		if _, exists := index[key]; exists {
			continue
		}
		index[key] = len(series)
		series = append(series, StatSeries{Day: key})
	}
	switch granularity {
	case StatsGranularityHour:
		if err := s.scanHourlySeries(ctx, fromMS, toMS, index, series); err != nil {
			return nil, err
		}
	case StatsGranularityMonth:
		if err := s.scanGroupedSeries(ctx, fromMS, toMS, `substr(r.usage_day, 1, 7)`, index, series); err != nil {
			return nil, err
		}
	default:
		if err := s.scanGroupedSeries(ctx, fromMS, toMS, `r.usage_day`, index, series); err != nil {
			return nil, err
		}
	}
	if err := s.scanImportedSeries(ctx, fromMS, toMS, granularity, index, series); err != nil {
		return nil, err
	}
	for i := range series {
		finalizeStatValues(&series[i].StatValues)
	}
	return series, nil
}

func (s *Store) scanGroupedSeries(ctx context.Context, fromMS, toMS int64, groupExpr string,
	index map[string]int, series []StatSeries) error {
	baseWhere := `WHERE r.created_at >= ? AND r.created_at <= ? AND r.status <> 'pending'`
	return scanStatsGroup(ctx, s, `SELECT `+groupExpr+`, `+statValueSelect("r")+`
		FROM requests r LEFT JOIN resolved_model_prices p ON p.model = r.external_model `+baseWhere+` GROUP BY `+groupExpr,
		fromMS, toMS, func(rows *sql.Rows) error {
			var key string
			var v StatValues
			dest := append([]any{&key}, statScanDest(&v)...)
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			if idx, ok := index[key]; ok {
				series[idx].StatValues = v
			}
			return nil
		})
}

func (s *Store) scanHourlySeries(ctx context.Context, fromMS, toMS int64, index map[string]int, series []StatSeries) error {
	rows, err := s.db.QueryContext(ctx, `SELECT r.created_at, r.status, r.prompt_tokens, r.completion_tokens,
		r.total_tokens, r.cached_tokens, r.cache_write_tokens, r.image_count, r.first_token_ms,
		(MAX(COALESCE(r.prompt_tokens, 0) - COALESCE(r.cached_tokens, 0), 0) * COALESCE(p.input_per_million, 0)
		+ COALESCE(r.cached_tokens, 0) * COALESCE(p.cache_read_per_million, 0)
		+ COALESCE(r.cache_write_tokens, 0) * COALESCE(p.cache_write_per_million, 0)
		+ COALESCE(r.completion_tokens, 0) * COALESCE(p.output_per_million, 0)) / 1000000.0
		FROM requests r LEFT JOIN resolved_model_prices p ON p.model = r.external_model
		WHERE r.created_at >= ? AND r.created_at <= ? AND r.status <> 'pending'`, fromMS, toMS)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var createdAt int64
		var status string
		var prompt, completion, total, cached, cacheWrite, images, firstToken sql.NullInt64
		var cost float64
		if err := rows.Scan(&createdAt, &status, &prompt, &completion, &total, &cached, &cacheWrite, &images, &firstToken, &cost); err != nil {
			return err
		}
		key := time.UnixMilli(createdAt).In(s.loc).Format("2006-01-02T15:00")
		idx, ok := index[key]
		if !ok {
			continue
		}
		v := &series[idx].StatValues
		v.Requests++
		switch status {
		case "success":
			v.Success++
		case "error", "canceled":
			v.Failed++
		}
		addNullableStatValue(&v.PromptTokens, prompt)
		addNullableStatValue(&v.CompletionTokens, completion)
		addNullableStatValue(&v.TotalTokens, total)
		addNullableStatValue(&v.CachedTokens, cached)
		addNullableStatValue(&v.CacheWriteTokens, cacheWrite)
		addNullableStatValue(&v.Images, images)
		if firstToken.Valid {
			v.firstTokenSum += firstToken.Int64
			v.firstTokenCount++
		}
		v.EstimatedCostUSD += cost
	}
	return rows.Err()
}

func addNullableStatValue(dst *int64, value sql.NullInt64) {
	if value.Valid {
		*dst += value.Int64
	}
}

// GetCalendarSeries returns one bucket per supplied date key without computing
// totals and breakdowns that the yearly heatmap does not use.
func (s *Store) GetCalendarSeries(ctx context.Context, fromMS, toMS int64, days []string) ([]StatSeries, error) {
	return s.buildStatSeries(ctx, fromMS, toMS, days, StatsGranularityDay)
}

// ListStatsYears returns the calendar years that have completed requests or
// imported usage rows.
func (s *Store) ListStatsYears(ctx context.Context) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT year FROM (
		SELECT CAST(substr(usage_day, 1, 4) AS INTEGER) AS year
		FROM requests WHERE status <> 'pending' AND length(usage_day) = 10
		UNION
		SELECT CAST(substr(day, 1, 4) AS INTEGER) AS year
		FROM usage_import_hourly WHERE length(day) = 10
	) WHERE year >= 1970 ORDER BY year DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	years := make([]int, 0)
	for rows.Next() {
		var year int
		if err := rows.Scan(&year); err != nil {
			return nil, err
		}
		if year >= 1970 {
			years = append(years, year)
		}
	}
	return years, rows.Err()
}

func scanStatsGroup(ctx context.Context, s *Store, query string, fromMS, toMS int64, fn func(*sql.Rows) error) error {
	rows, err := s.db.QueryContext(ctx, query, fromMS, toMS)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
