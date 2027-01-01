package store

import (
	"context"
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
	Model                string
	Provider             string
	DisplayName          string
	InputPerMillion      float64
	OutputPerMillion     float64
	CacheReadPerMillion  float64
	CacheWritePerMillion float64
	Currency             string
	SyncedAt             int64
}

type PricingMeta struct {
	Source        string `json:"source"`
	SourceURL     string `json:"source_url"`
	SyncedAt      int64  `json:"synced_at"`
	ProviderCount int    `json:"provider_count"`
	ModelCount    int    `json:"model_count"`
	Status        string `json:"status"`
	Error         string `json:"error"`
}

func (s *Store) GetPricingMeta(ctx context.Context) (*PricingMeta, error) {
	var meta PricingMeta
	err := s.db.QueryRowContext(ctx, `SELECT source, source_url, synced_at, provider_count, model_count, status, error
		FROM pricing_meta WHERE id = 1`).Scan(&meta.Source, &meta.SourceURL, &meta.SyncedAt, &meta.ProviderCount,
		&meta.ModelCount, &meta.Status, &meta.Error)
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO pricing_meta(id, source, source_url, synced_at, provider_count, model_count, status, error)
		VALUES(1, ?, ?, ?, ?, ?, ?, '')
		ON CONFLICT(id) DO UPDATE SET source = excluded.source, source_url = excluded.source_url,
		synced_at = excluded.synced_at, provider_count = excluded.provider_count,
		model_count = excluded.model_count, status = excluded.status, error = ''`,
		meta.Source, meta.SourceURL, meta.SyncedAt, meta.ProviderCount, meta.ModelCount, "ok"); err != nil {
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
