package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

var errNoImportDays = errors.New("导入数据缺少日期")

type UsageImport struct {
	ID               int64  `json:"id"`
	Format           string `json:"format"`
	Filename         string `json:"filename"`
	Device           string `json:"device"`
	Label            string `json:"label"`
	InstanceID       string `json:"instance_id"`
	GeneratedAt      int64  `json:"generated_at"`
	RowsCount        int64  `json:"rows_count"`
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	CachedTokens     int64  `json:"cached_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	StartDay         string `json:"start_day"`
	EndDay           string `json:"end_day"`
	SourceHash       string `json:"-"`
	ImportedAt       int64  `json:"imported_at"`
	BucketsCount     int64  `json:"buckets_count"`
}

type UsageImportBucket struct {
	BucketMS         int64
	Day              string
	Endpoint         string
	Model            string
	Requests         int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CachedTokens     int64
	CacheWriteTokens int64
}

func (s *Store) GetUsageImport(ctx context.Context, id int64) (*UsageImport, error) {
	var item UsageImport
	var buckets int64
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.format, u.filename, u.device, u.label, u.instance_id, u.generated_at,
		u.rows_count, u.requests_count, u.prompt_tokens, u.completion_tokens, u.total_tokens, u.cached_tokens,
		u.cache_write_tokens, u.start_day, u.end_day, u.source_hash, u.imported_at,
		(SELECT COUNT(*) FROM usage_import_hourly h WHERE h.batch_id = u.id)
		FROM usage_imports u WHERE u.id = ?`, id).Scan(
		&item.ID, &item.Format, &item.Filename, &item.Device, &item.Label, &item.InstanceID, &item.GeneratedAt,
		&item.RowsCount, &item.Requests, &item.PromptTokens, &item.CompletionTokens, &item.TotalTokens,
		&item.CachedTokens, &item.CacheWriteTokens, &item.StartDay, &item.EndDay, &item.SourceHash,
		&item.ImportedAt, &buckets)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	item.BucketsCount = buckets
	return &item, nil
}

func (s *Store) ListUsageImports(ctx context.Context) ([]UsageImport, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.format, u.filename, u.device, u.label, u.instance_id, u.generated_at,
		u.rows_count, u.requests_count, u.prompt_tokens, u.completion_tokens, u.total_tokens, u.cached_tokens,
		u.cache_write_tokens, u.start_day, u.end_day, u.source_hash, u.imported_at,
		(SELECT COUNT(*) FROM usage_import_hourly h WHERE h.batch_id = u.id) AS buckets
		FROM usage_imports u ORDER BY u.imported_at DESC, u.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageImport{}
	for rows.Next() {
		var item UsageImport
		if err := rows.Scan(&item.ID, &item.Format, &item.Filename, &item.Device, &item.Label, &item.InstanceID,
			&item.GeneratedAt, &item.RowsCount, &item.Requests, &item.PromptTokens, &item.CompletionTokens,
			&item.TotalTokens, &item.CachedTokens, &item.CacheWriteTokens, &item.StartDay, &item.EndDay,
			&item.SourceHash, &item.ImportedAt, &item.BucketsCount); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// CreateUsageImport stores an imported batch, replacing any previously
// imported rows on the same calendar days so overlapping exports do not add up.
func (s *Store) CreateUsageImport(ctx context.Context, item UsageImport, buckets []UsageImportBucket, dayRows map[string]int64) (*UsageImport, error) {
	if item.ImportedAt == 0 {
		item.ImportedAt = time.Now().UnixMilli()
	}
	if len(dayRows) == 0 {
		return nil, errNoImportDays
	}
	days := make([]string, 0, len(dayRows))
	for day := range dayRows {
		days = append(days, day)
	}
	sort.Strings(days)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(days)), ",")
	args := make([]any, 0, len(days))
	for _, day := range days {
		args = append(args, day)
	}
	affected := make(map[int64]struct{})
	collectIDs := func(query string) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			affected[id] = struct{}{}
		}
		return rows.Err()
	}
	if err := collectIDs(`SELECT DISTINCT batch_id FROM usage_import_hourly WHERE day IN (` + placeholders + `)`); err != nil {
		return nil, err
	}
	if err := collectIDs(`SELECT DISTINCT batch_id FROM usage_import_days WHERE day IN (` + placeholders + `)`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_import_hourly WHERE day IN (`+placeholders+`)`, args...); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_import_days WHERE day IN (`+placeholders+`)`, args...); err != nil {
		return nil, err
	}
	for id := range affected {
		var dayCount, rowsCount int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(rows_count), 0) FROM usage_import_days WHERE batch_id = ?`, id).Scan(&dayCount, &rowsCount); err != nil {
			return nil, err
		}
		if dayCount == 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM usage_imports WHERE id = ?`, id); err != nil {
				return nil, err
			}
			continue
		}
		var requests, prompt, completion, total, cached, cacheWrite int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(requests), 0), COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0), COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(cached_tokens), 0), COALESCE(SUM(cache_write_tokens), 0)
			FROM usage_import_hourly WHERE batch_id = ?`, id).Scan(&requests, &prompt, &completion, &total, &cached, &cacheWrite); err != nil {
			return nil, err
		}
		var startDay, endDay string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(day), ''), COALESCE(MAX(day), '') FROM usage_import_days WHERE batch_id = ?`, id).Scan(&startDay, &endDay); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_imports SET rows_count = ?, requests_count = ?, prompt_tokens = ?,
			completion_tokens = ?, total_tokens = ?, cached_tokens = ?, cache_write_tokens = ?, start_day = ?, end_day = ?
			WHERE id = ?`, rowsCount, requests, prompt, completion, total, cached, cacheWrite, startDay, endDay, id); err != nil {
			return nil, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO usage_imports(format, filename, device, label, instance_id, generated_at,
		rows_count, requests_count, prompt_tokens, completion_tokens, total_tokens, cached_tokens, cache_write_tokens,
		start_day, end_day, source_hash, imported_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.Format, truncate(item.Filename, 200), truncate(item.Device, 200), truncate(item.Label, 200),
		truncate(item.InstanceID, 200), item.GeneratedAt, item.RowsCount, item.Requests, item.PromptTokens,
		item.CompletionTokens, item.TotalTokens, item.CachedTokens, item.CacheWriteTokens,
		truncate(item.StartDay, 32), truncate(item.EndDay, 32), item.SourceHash, item.ImportedAt)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO usage_import_hourly(batch_id, bucket_ms, day, endpoint, model,
		requests, prompt_tokens, completion_tokens, total_tokens, cached_tokens, cache_write_tokens, local_minute_of_week, local_day)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	for _, bucket := range buckets {
		mid := bucket.BucketMS + 30*60*1000
		if _, err := stmt.ExecContext(ctx, id, bucket.BucketMS, bucket.Day, bucket.Endpoint, truncate(bucket.Model, 256),
			bucket.Requests, bucket.PromptTokens, bucket.CompletionTokens, bucket.TotalTokens, bucket.CachedTokens,
			bucket.CacheWriteTokens, localMinuteOfWeek(mid, s.loc), localDay(mid, s.loc)); err != nil {
			return nil, err
		}
	}
	dayStmt, err := tx.PrepareContext(ctx, `INSERT INTO usage_import_days(batch_id, day, rows_count) VALUES(?, ?, ?)`)
	if err != nil {
		return nil, err
	}
	defer dayStmt.Close()
	for _, day := range days {
		if _, err := dayStmt.ExecContext(ctx, id, day, dayRows[day]); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	item.ID = id
	item.BucketsCount = int64(len(buckets))
	return &item, nil
}

func (s *Store) DeleteUsageImport(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM usage_imports WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
