package store

import (
	"context"
	"database/sql"
	"time"
)

const (
	CapabilityChat           = "chat"
	CapabilityImagesGenerate = "images_generation"
	CapabilityImagesEdit     = "images_edits"
)

type ModelRoute struct {
	ID             int64
	Alias          string
	Capability     string
	UpstreamModel  string
	ChannelID      int64
	ChannelName    string
	ChannelEnabled bool
	Priority       int
	Enabled        bool
	CreatedAt      int64
	UpdatedAt      int64
}

type RelayRoute struct {
	RouteID           int64
	Alias             string
	Capability        string
	UpstreamModel     string
	Priority          int
	ChannelID         int64
	ChannelName       string
	BaseURL           string
	APIKeyEnc         string
	InjectStreamUsage bool
}

type ModelSummary struct {
	Alias        string
	Capabilities []string
	CreatedAt    int64
}

func (s *Store) ListRoutes(ctx context.Context) ([]ModelRoute, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.alias, r.capability, r.upstream_model, r.channel_id,
		c.name, c.enabled, r.priority, r.enabled, r.created_at, r.updated_at
		FROM model_routes r JOIN channels c ON c.id = r.channel_id
		ORDER BY r.alias, r.capability, r.priority DESC, r.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelRoute
	for rows.Next() {
		var r ModelRoute
		var channelEnabled, enabled int
		if err := rows.Scan(&r.ID, &r.Alias, &r.Capability, &r.UpstreamModel, &r.ChannelID, &r.ChannelName,
			&channelEnabled, &r.Priority, &enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.ChannelEnabled = channelEnabled != 0
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRoute(ctx context.Context, id int64) (*ModelRoute, error) {
	var r ModelRoute
	var channelEnabled, enabled int
	err := s.db.QueryRowContext(ctx, `SELECT r.id, r.alias, r.capability, r.upstream_model, r.channel_id,
		c.name, c.enabled, r.priority, r.enabled, r.created_at, r.updated_at
		FROM model_routes r JOIN channels c ON c.id = r.channel_id WHERE r.id = ?`, id).
		Scan(&r.ID, &r.Alias, &r.Capability, &r.UpstreamModel, &r.ChannelID, &r.ChannelName,
			&channelEnabled, &r.Priority, &enabled, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	r.ChannelEnabled = channelEnabled != 0
	r.Enabled = enabled != 0
	return &r, nil
}

func (s *Store) CreateRoute(ctx context.Context, alias, capability, upstreamModel string, channelID int64, priority int, enabled bool) (*ModelRoute, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO model_routes(alias, capability, upstream_model, channel_id, priority, enabled, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, alias, capability, upstreamModel, channelID, priority, boolInt(enabled), now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetRoute(ctx, id)
}

func (s *Store) UpdateRoute(ctx context.Context, id int64, alias, capability, upstreamModel string, channelID int64, priority int, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE model_routes SET alias = ?, capability = ?, upstream_model = ?, channel_id = ?,
		priority = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		alias, capability, upstreamModel, channelID, priority, boolInt(enabled), time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteRoute(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM model_routes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ActiveRelayRoutes(ctx context.Context, alias, capability string) ([]RelayRoute, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.alias, r.capability, r.upstream_model, r.priority,
		c.id, c.name, c.base_url, c.api_key_enc, c.inject_stream_usage
		FROM model_routes r JOIN channels c ON c.id = r.channel_id
		WHERE r.alias = ? AND r.capability = ? AND r.enabled = 1 AND c.enabled = 1
		ORDER BY r.priority DESC, r.id ASC`, alias, capability)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RelayRoute
	for rows.Next() {
		var r RelayRoute
		var inject int
		if err := rows.Scan(&r.RouteID, &r.Alias, &r.Capability, &r.UpstreamModel, &r.Priority,
			&r.ChannelID, &r.ChannelName, &r.BaseURL, &r.APIKeyEnc, &inject); err != nil {
			return nil, err
		}
		r.InjectStreamUsage = inject != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) EnabledModels(ctx context.Context) ([]ModelSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.alias, r.capability, MIN(r.created_at)
		FROM model_routes r JOIN channels c ON c.id = r.channel_id
		WHERE r.enabled = 1 AND c.enabled = 1
		GROUP BY r.alias, r.capability ORDER BY r.alias, r.capability`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelSummary
	byAlias := map[string]int{}
	for rows.Next() {
		var alias, capability string
		var created int64
		if err := rows.Scan(&alias, &capability, &created); err != nil {
			return nil, err
		}
		idx, ok := byAlias[alias]
		if !ok {
			byAlias[alias] = len(out)
			out = append(out, ModelSummary{Alias: alias, Capabilities: []string{capability}, CreatedAt: created})
			continue
		}
		out[idx].Capabilities = append(out[idx].Capabilities, capability)
		if created < out[idx].CreatedAt {
			out[idx].CreatedAt = created
		}
	}
	return out, rows.Err()
}
