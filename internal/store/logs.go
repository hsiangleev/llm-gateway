package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

type RequestLog struct {
	ID                    int64        `json:"id"`
	CreatedAt             int64        `json:"created_at"`
	CompletedAt           *int64       `json:"completed_at,omitempty"`
	UsageDay              string       `json:"usage_day"`
	RequestID             string       `json:"request_id"`
	APIKeyID              *int64       `json:"api_key_id,omitempty"`
	KeyName               string       `json:"key_name"`
	Endpoint              string       `json:"endpoint"`
	ExternalModel         string       `json:"external_model"`
	Capability            string       `json:"capability"`
	Status                string       `json:"status"`
	StatusCode            int          `json:"status_code"`
	ErrorCode             string       `json:"error_code"`
	ErrorMessage          string       `json:"error_message"`
	LatencyMS             int64        `json:"latency_ms"`
	FirstTokenMS          *int64       `json:"first_token_ms,omitempty"`
	IsStream              bool         `json:"is_stream"`
	PromptTokens          *int64       `json:"prompt_tokens,omitempty"`
	CompletionTokens      *int64       `json:"completion_tokens,omitempty"`
	TotalTokens           *int64       `json:"total_tokens,omitempty"`
	CachedTokens          *int64       `json:"cached_tokens,omitempty"`
	CacheWriteTokens      *int64       `json:"cache_write_tokens,omitempty"`
	ImageCount            *int64       `json:"image_count,omitempty"`
	SelectedChannelID     *int64       `json:"selected_channel_id,omitempty"`
	SelectedChannelName   string       `json:"selected_channel_name"`
	SelectedUpstreamModel string       `json:"selected_upstream_model"`
	ClientIP              string       `json:"client_ip"`
	RequestBytes          int64        `json:"request_bytes"`
	ResponseBytes         int64        `json:"response_bytes"`
	EstimatedCostUSD      float64      `json:"estimated_cost_usd"`
	Attempts              []AttemptLog `json:"attempts,omitempty"`
}

type AttemptLog struct {
	ID            int64  `json:"id"`
	RequestID     string `json:"request_id"`
	AttemptNo     int    `json:"attempt_no"`
	ChannelID     *int64 `json:"channel_id,omitempty"`
	ChannelName   string `json:"channel_name"`
	UpstreamModel string `json:"upstream_model"`
	Priority      int    `json:"priority"`
	StartedAt     int64  `json:"started_at"`
	LatencyMS     int64  `json:"latency_ms"`
	StatusCode    int    `json:"status_code"`
	Outcome       string `json:"outcome"`
	ErrorCode     string `json:"error_code"`
	ErrorMessage  string `json:"error_message"`
}

func (s *Store) StartRequest(ctx context.Context, requestID string, created time.Time, key *APIKey, endpoint string, requestBytes int64, clientIP string) error {
	createdMS := created.UnixMilli()
	_, err := s.db.ExecContext(ctx, `INSERT INTO requests(created_at, usage_day, request_id, api_key_id, key_name, endpoint, status, client_ip, request_bytes, local_minute_of_week, local_day)
		VALUES(?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?)`,
		createdMS, s.usageDay(created), requestID, key.ID, key.Name, endpoint, clientIP, requestBytes,
		localMinuteOfWeek(createdMS, s.loc), localDay(createdMS, s.loc))
	return err
}

func (s *Store) FinishRequest(ctx context.Context, log *RequestLog) error {
	if log.CompletedAt == nil {
		v := time.Now().UnixMilli()
		log.CompletedAt = &v
	}
	_, err := s.db.ExecContext(ctx, `UPDATE requests SET
		completed_at = ?, external_model = ?, capability = ?, status = ?, status_code = ?, error_code = ?, error_message = ?,
		latency_ms = ?, first_token_ms = ?, is_stream = ?, prompt_tokens = ?, completion_tokens = ?, total_tokens = ?, cached_tokens = ?, cache_write_tokens = ?, image_count = ?,
		selected_channel_id = ?, selected_channel_name = ?, selected_upstream_model = ?, response_bytes = ?
		WHERE request_id = ?`,
		*log.CompletedAt, truncate(log.ExternalModel, 256), log.Capability, log.Status, log.StatusCode,
		truncate(log.ErrorCode, 100), truncate(log.ErrorMessage, 300), log.LatencyMS, nullableValue(log.FirstTokenMS), boolInt(log.IsStream),
		nullableValue(log.PromptTokens), nullableValue(log.CompletionTokens), nullableValue(log.TotalTokens),
		nullableValue(log.CachedTokens), nullableValue(log.CacheWriteTokens), nullableValue(log.ImageCount), nullableValue(log.SelectedChannelID),
		truncate(log.SelectedChannelName, 256), truncate(log.SelectedUpstreamModel, 256), log.ResponseBytes, log.RequestID)
	return err
}

func nullableValue(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func (s *Store) AddAttempt(ctx context.Context, a AttemptLog) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO request_attempts(request_id, attempt_no, channel_id, channel_name, upstream_model, priority,
		started_at, latency_ms, status_code, outcome, error_code, error_message)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.RequestID, a.AttemptNo, nullableValue(a.ChannelID), truncate(a.ChannelName, 256), truncate(a.UpstreamModel, 256),
		a.Priority, a.StartedAt, a.LatencyMS, a.StatusCode, a.Outcome, truncate(a.ErrorCode, 100), truncate(a.ErrorMessage, 300))
	return err
}

type LogFilter struct {
	APIKeyID  *int64
	Model     string
	Endpoint  string
	Status    string
	FromMS    *int64
	ToMS      *int64
	RequestID string
	Page      int
	PageSize  int
}

func (s *Store) ListRequests(ctx context.Context, f LogFilter) ([]RequestLog, int64, error) {
	where := []string{"1 = 1"}
	var args []any
	if f.APIKeyID != nil {
		where = append(where, "api_key_id = ?")
		args = append(args, *f.APIKeyID)
	}
	if f.Model != "" {
		where = append(where, "instr(lower(external_model), lower(?)) > 0")
		args = append(args, f.Model)
	}
	if f.Endpoint != "" {
		where = append(where, "endpoint = ?")
		args = append(args, f.Endpoint)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.FromMS != nil {
		where = append(where, "created_at >= ?")
		args = append(args, *f.FromMS)
	}
	if f.ToMS != nil {
		where = append(where, "created_at <= ?")
		args = append(args, *f.ToMS)
	}
	if f.RequestID != "" {
		where = append(where, "request_id = ?")
		args = append(args, f.RequestID)
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM requests WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}
	queryArgs := append(append([]any{}, args...), f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at, completed_at, usage_day, request_id, api_key_id, key_name, endpoint,
		external_model, capability, status, status_code, error_code, error_message, latency_ms, first_token_ms, is_stream,
		prompt_tokens, completion_tokens, total_tokens, cached_tokens, cache_write_tokens, image_count, selected_channel_id,
		selected_channel_name, selected_upstream_model, client_ip, request_bytes, response_bytes
		FROM requests WHERE `+cond+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []RequestLog{}
	for rows.Next() {
		item, err := scanRequest(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	_ = rows.Close()
	if len(out) > 0 {
		rules, err := s.ListEnabledPricingTimeRules(ctx)
		if err != nil {
			return nil, 0, err
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(out)), ",")
		costArgs := make([]any, len(out))
		for i := range out {
			costArgs[i] = out[i].ID
		}
		costRows, err := s.db.QueryContext(ctx, `SELECT r.id, `+costRowExpression("r", "r.external_model", rules)+`
			FROM requests r LEFT JOIN resolved_model_prices p ON p.model = r.external_model
			WHERE r.id IN (`+placeholders+`)`, costArgs...)
		if err != nil {
			return nil, 0, err
		}
		defer costRows.Close()
		costs := make(map[int64]float64, len(out))
		for costRows.Next() {
			var id int64
			var cost float64
			if err := costRows.Scan(&id, &cost); err != nil {
				return nil, 0, err
			}
			costs[id] = cost
		}
		if err := costRows.Err(); err != nil {
			return nil, 0, err
		}
		for i := range out {
			out[i].EstimatedCostUSD = costs[out[i].ID]
		}
	}
	return out, total, nil
}

func scanRequest(row Scanner) (*RequestLog, error) {
	var r RequestLog
	var completed, prompt, completion, total, cached, cacheWrite, images, channel, firstToken sql.NullInt64
	var stream int
	if err := row.Scan(&r.ID, &r.CreatedAt, &completed, &r.UsageDay, &r.RequestID, &r.APIKeyID, &r.KeyName, &r.Endpoint,
		&r.ExternalModel, &r.Capability, &r.Status, &r.StatusCode, &r.ErrorCode, &r.ErrorMessage, &r.LatencyMS, &firstToken, &stream,
		&prompt, &completion, &total, &cached, &cacheWrite, &images, &channel, &r.SelectedChannelName, &r.SelectedUpstreamModel,
		&r.ClientIP, &r.RequestBytes, &r.ResponseBytes); err != nil {
		return nil, err
	}
	r.CompletedAt = nullableInt(completed)
	r.FirstTokenMS = nullableInt(firstToken)
	r.IsStream = stream != 0
	r.PromptTokens = nullableInt(prompt)
	r.CompletionTokens = nullableInt(completion)
	r.TotalTokens = nullableInt(total)
	r.CachedTokens = nullableInt(cached)
	r.CacheWriteTokens = nullableInt(cacheWrite)
	r.ImageCount = nullableInt(images)
	r.SelectedChannelID = nullableInt(channel)
	return &r, nil
}

func (s *Store) GetRequest(ctx context.Context, id int64) (*RequestLog, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, created_at, completed_at, usage_day, request_id, api_key_id, key_name, endpoint,
		external_model, capability, status, status_code, error_code, error_message, latency_ms, first_token_ms, is_stream,
		prompt_tokens, completion_tokens, total_tokens, cached_tokens, cache_write_tokens, image_count, selected_channel_id,
		selected_channel_name, selected_upstream_model, client_ip, request_bytes, response_bytes
		FROM requests WHERE id = ?`, id)
	r, err := scanRequest(row)
	if err != nil {
		return nil, err
	}
	rules, err := s.ListEnabledPricingTimeRules(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT `+costRowExpression("r", "r.external_model", rules)+`
		FROM requests r LEFT JOIN resolved_model_prices p ON p.model = r.external_model
		WHERE r.id = ?`, id).Scan(&r.EstimatedCostUSD); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, request_id, attempt_no, channel_id, channel_name, upstream_model, priority,
		started_at, latency_ms, status_code, outcome, error_code, error_message
		FROM request_attempts WHERE request_id = ? ORDER BY attempt_no ASC`, r.RequestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	r.Attempts = []AttemptLog{}
	for rows.Next() {
		var a AttemptLog
		var channel sql.NullInt64
		if err := rows.Scan(&a.ID, &a.RequestID, &a.AttemptNo, &channel, &a.ChannelName, &a.UpstreamModel,
			&a.Priority, &a.StartedAt, &a.LatencyMS, &a.StatusCode, &a.Outcome, &a.ErrorCode, &a.ErrorMessage); err != nil {
			return nil, err
		}
		a.ChannelID = nullableInt(channel)
		r.Attempts = append(r.Attempts, a)
	}
	return r, rows.Err()
}
