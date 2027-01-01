package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

type ModelPrice struct {
	Provider             string
	Model                string
	DisplayName          string
	InputPerMillion      float64
	OutputPerMillion     float64
	CacheReadPerMillion  *float64
	CacheWritePerMillion *float64
	Currency             string
	SyncedAt             int64
}

type ResolvedModelPrice struct {
	Model                string  `json:"model"`
	Provider             string  `json:"provider"`
	DisplayName          string  `json:"display_name"`
	InputPerMillion      float64 `json:"input_per_million"`
	OutputPerMillion     float64 `json:"output_per_million"`
	CacheReadPerMillion  float64 `json:"cache_read_per_million"`
	CacheWritePerMillion float64 `json:"cache_write_per_million"`
	Currency             string  `json:"currency"`
	SyncedAt             int64   `json:"synced_at"`
}

type PricingMeta struct {
	Source        string  `json:"source"`
	SourceURL     string  `json:"source_url"`
	SyncedAt      int64   `json:"synced_at"`
	ProviderCount int     `json:"provider_count"`
	ModelCount    int     `json:"model_count"`
	Status        string  `json:"status"`
	Error         string  `json:"error"`
	USDCNYRate    float64 `json:"usd_cny_rate"`
	FXSource      string  `json:"fx_source"`
	FXSyncedAt    int64   `json:"fx_synced_at"`
	FXError       string  `json:"fx_error"`
}

func (s *Store) GetPricingMeta(ctx context.Context) (*PricingMeta, error) {
	var meta PricingMeta
	err := s.db.QueryRowContext(ctx, `SELECT source, source_url, synced_at, provider_count, model_count, status, error,
		usd_cny_rate, fx_source, fx_synced_at, fx_error FROM pricing_meta WHERE id = 1`).Scan(&meta.Source,
		&meta.SourceURL, &meta.SyncedAt, &meta.ProviderCount, &meta.ModelCount, &meta.Status, &meta.Error,
		&meta.USDCNYRate, &meta.FXSource, &meta.FXSyncedAt, &meta.FXError)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return &meta, nil
}

func (s *Store) SetPricingError(ctx context.Context, message string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE pricing_meta SET status = 'error', error = ? WHERE id = 1`, truncate(message, 500))
	return err
}

func (s *Store) ReplacePricing(ctx context.Context, entries []ModelPrice, resolved []ResolvedModelPrice, meta PricingMeta) error {
	if meta.SyncedAt == 0 {
		meta.SyncedAt = time.Now().UnixMilli()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM model_prices`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM resolved_model_prices`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO model_prices(provider, model, display_name, input_per_million,
		output_per_million, cache_read_per_million, cache_write_per_million, currency, synced_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range entries {
		if _, err := stmt.ExecContext(ctx, truncate(e.Provider, 128), truncate(e.Model, 256), truncate(e.DisplayName, 256),
			e.InputPerMillion, e.OutputPerMillion, nullableFloat(e.CacheReadPerMillion), nullableFloat(e.CacheWritePerMillion),
			"USD", meta.SyncedAt); err != nil {
			return err
		}
	}
	stmt.Close()
	resolvedStmt, err := tx.PrepareContext(ctx, `INSERT INTO resolved_model_prices(model, provider, display_name,
		input_per_million, output_per_million, cache_read_per_million, cache_write_per_million, currency, synced_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer resolvedStmt.Close()
	for _, e := range resolved {
		if _, err := resolvedStmt.ExecContext(ctx, truncate(e.Model, 256), truncate(e.Provider, 128), truncate(e.DisplayName, 256),
			e.InputPerMillion, e.OutputPerMillion, e.CacheReadPerMillion, e.CacheWritePerMillion, "USD", meta.SyncedAt); err != nil {
			return err
		}
	}
	resolvedStmt.Close()
	if _, err := tx.ExecContext(ctx, `INSERT INTO pricing_meta(id, source, source_url, synced_at, provider_count, model_count, status, error,
		usd_cny_rate, fx_source, fx_synced_at, fx_error)
		VALUES(1, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET source = excluded.source, source_url = excluded.source_url,
		synced_at = excluded.synced_at, provider_count = excluded.provider_count,
		model_count = excluded.model_count, status = excluded.status, error = '',
		usd_cny_rate = excluded.usd_cny_rate, fx_source = excluded.fx_source,
		fx_synced_at = excluded.fx_synced_at, fx_error = excluded.fx_error`,
		meta.Source, meta.SourceURL, meta.SyncedAt, meta.ProviderCount, meta.ModelCount, "ok",
		meta.USDCNYRate, meta.FXSource, meta.FXSyncedAt, meta.FXError); err != nil {
		return err
	}
	return tx.Commit()
}

func nullableFloat(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func (s *Store) ListResolvedModelPrices(ctx context.Context, query string, limit, offset int) ([]ResolvedModelPrice, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	query = strings.TrimSpace(strings.ToLower(query))
	where := ""
	args := []any{}
	if query != "" {
		like := "%" + escapeLike(query) + "%"
		where = `WHERE lower(model) LIKE ? ESCAPE '\' OR lower(display_name) LIKE ? ESCAPE '\' OR lower(provider) LIKE ? ESCAPE '\'`
		args = append(args, like, like, like)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM resolved_model_prices `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	pageArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `SELECT model, provider, display_name, input_per_million, output_per_million,
		cache_read_per_million, cache_write_per_million, currency, synced_at FROM resolved_model_prices `+where+`
		ORDER BY model ASC, provider ASC LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ResolvedModelPrice{}
	for rows.Next() {
		var item ResolvedModelPrice
		if err := rows.Scan(&item.Model, &item.Provider, &item.DisplayName, &item.InputPerMillion, &item.OutputPerMillion,
			&item.CacheReadPerMillion, &item.CacheWritePerMillion, &item.Currency, &item.SyncedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return value
}

func (s *Store) ListModelPrices(ctx context.Context) ([]ModelPrice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, model, display_name, input_per_million, output_per_million,
		cache_read_per_million, cache_write_per_million, currency, synced_at FROM model_prices ORDER BY provider ASC, model ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelPrice{}
	for rows.Next() {
		var item ModelPrice
		var cacheRead, cacheWrite sql.NullFloat64
		if err := rows.Scan(&item.Provider, &item.Model, &item.DisplayName, &item.InputPerMillion,
			&item.OutputPerMillion, &cacheRead, &cacheWrite, &item.Currency, &item.SyncedAt); err != nil {
			return nil, err
		}
		if cacheRead.Valid {
			v := cacheRead.Float64
			item.CacheReadPerMillion = &v
		}
		if cacheWrite.Valid {
			v := cacheWrite.Float64
			item.CacheWritePerMillion = &v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceResolvedModelPrices(ctx context.Context, resolved []ResolvedModelPrice) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM resolved_model_prices`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO resolved_model_prices(model, provider, display_name,
		input_per_million, output_per_million, cache_read_per_million, cache_write_per_million, currency, synced_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().UnixMilli()
	for _, e := range resolved {
		if _, err := stmt.ExecContext(ctx, truncate(e.Model, 256), truncate(e.Provider, 128), truncate(e.DisplayName, 256),
			e.InputPerMillion, e.OutputPerMillion, e.CacheReadPerMillion, e.CacheWritePerMillion, "USD", now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pricing_meta SET model_count = ? WHERE id = 1`, len(resolved)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListPricingProviders(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT provider FROM model_prices ORDER BY provider ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var provider string
		if err := rows.Scan(&provider); err != nil {
			return nil, err
		}
		out = append(out, provider)
	}
	return out, rows.Err()
}

func (s *Store) ListUnpricedModels(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT t.model FROM (
		SELECT external_model AS model FROM requests WHERE external_model <> ''
		UNION
		SELECT model FROM usage_import_hourly WHERE model <> ''
	) t LEFT JOIN resolved_model_prices p ON p.model = t.model
	WHERE p.model IS NULL ORDER BY t.model LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var model string
		if err := rows.Scan(&model); err != nil {
			return nil, err
		}
		out = append(out, model)
	}
	return out, rows.Err()
}
