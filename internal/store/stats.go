package store

import (
	"context"
	"database/sql"
)

type StatValues struct {
	Requests         int64 `json:"requests"`
	Success          int64 `json:"success"`
	Failed           int64 `json:"failed"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	CachedTokens     int64 `json:"cached_tokens"`
	Images           int64 `json:"images"`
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
	FromMS     int64            `json:"from_ms"`
	ToMS       int64            `json:"to_ms"`
	Totals     StatValues       `json:"totals"`
	Series     []StatSeries     `json:"series"`
	ByKey      []StatByKey      `json:"by_key"`
	ByModel    []StatByModel    `json:"by_model"`
	ByEndpoint []StatByEndpoint `json:"by_endpoint"`
}

const statValueSelect = `COUNT(*),
	COALESCE(SUM(CASE WHEN status = 'success' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN status IN ('error', 'canceled') THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(COALESCE(prompt_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(completion_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(total_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(cached_tokens, 0)), 0),
	COALESCE(SUM(COALESCE(image_count, 0)), 0)`

func (s *Store) GetStats(ctx context.Context, fromMS, toMS int64, days []string) (*StatsResult, error) {
	res := &StatsResult{
		FromMS: fromMS, ToMS: toMS,
		Series: []StatSeries{}, ByKey: []StatByKey{}, ByModel: []StatByModel{}, ByEndpoint: []StatByEndpoint{},
	}
	seriesIdx := map[string]int{}
	for _, d := range days {
		seriesIdx[d] = len(res.Series)
		res.Series = append(res.Series, StatSeries{Day: d})
	}
	baseWhere := `WHERE created_at >= ? AND created_at <= ? AND status <> 'pending'`
	if err := s.db.QueryRowContext(ctx, `SELECT `+statValueSelect+` FROM requests `+baseWhere, fromMS, toMS).Scan(
		&res.Totals.Requests, &res.Totals.Success, &res.Totals.Failed, &res.Totals.PromptTokens, &res.Totals.CompletionTokens,
		&res.Totals.TotalTokens, &res.Totals.CachedTokens, &res.Totals.Images); err != nil {
		return nil, err
	}
	if err := scanStatsGroup(ctx, s, `SELECT usage_day, `+statValueSelect+` FROM requests `+baseWhere+` GROUP BY usage_day`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var day string
			var v StatValues
			if err := rows.Scan(&day, &v.Requests, &v.Success, &v.Failed, &v.PromptTokens, &v.CompletionTokens, &v.TotalTokens, &v.CachedTokens, &v.Images); err != nil {
				return err
			}
			if idx, ok := seriesIdx[day]; ok {
				res.Series[idx].StatValues = v
			}
			return nil
		}); err != nil {
		return nil, err
	}
	if err := scanStatsGroup(ctx, s, `SELECT r.api_key_id, COALESCE(MAX(k.name), MAX(r.key_name), ''), `+statValueSelect+`
		FROM requests r LEFT JOIN api_keys k ON k.id = r.api_key_id `+replaceRequestAlias(baseWhere, "r.")+`
		GROUP BY r.api_key_id ORDER BY COUNT(*) DESC, r.api_key_id ASC`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var keyID sql.NullInt64
			var keyName string
			var v StatValues
			if err := rows.Scan(&keyID, &keyName, &v.Requests, &v.Success, &v.Failed, &v.PromptTokens, &v.CompletionTokens, &v.TotalTokens, &v.CachedTokens, &v.Images); err != nil {
				return err
			}
			res.ByKey = append(res.ByKey, StatByKey{KeyID: nullableInt(keyID), KeyName: keyName, StatValues: v})
			return nil
		}); err != nil {
		return nil, err
	}
	if err := scanStatsGroup(ctx, s, `SELECT external_model, endpoint, `+statValueSelect+` FROM requests `+baseWhere+`
		AND external_model <> '' GROUP BY external_model, endpoint ORDER BY COUNT(*) DESC, external_model ASC`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var model, endpoint string
			var v StatValues
			if err := rows.Scan(&model, &endpoint, &v.Requests, &v.Success, &v.Failed, &v.PromptTokens, &v.CompletionTokens, &v.TotalTokens, &v.CachedTokens, &v.Images); err != nil {
				return err
			}
			res.ByModel = append(res.ByModel, StatByModel{Model: model, Endpoint: endpoint, StatValues: v})
			return nil
		}); err != nil {
		return nil, err
	}
	if err := scanStatsGroup(ctx, s, `SELECT endpoint, `+statValueSelect+` FROM requests `+baseWhere+` GROUP BY endpoint ORDER BY COUNT(*) DESC`, fromMS, toMS,
		func(rows *sql.Rows) error {
			var endpoint string
			var v StatValues
			if err := rows.Scan(&endpoint, &v.Requests, &v.Success, &v.Failed, &v.PromptTokens, &v.CompletionTokens, &v.TotalTokens, &v.CachedTokens, &v.Images); err != nil {
				return err
			}
			res.ByEndpoint = append(res.ByEndpoint, StatByEndpoint{Endpoint: endpoint, StatValues: v})
			return nil
		}); err != nil {
		return nil, err
	}
	return res, nil
}

func replaceRequestAlias(where, alias string) string {
	// All qualified columns used by the group query live in the requests table.
	return `WHERE r.created_at >= ? AND r.created_at <= ? AND r.status <> 'pending'`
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
