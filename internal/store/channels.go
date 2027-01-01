package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrChannelInUse = errors.New("channel still has model routes")

type Channel struct {
	ID                int64
	Name              string
	BaseURL           string
	APIKeyEnc         string
	APIKeyHint        string
	Enabled           bool
	InjectStreamUsage bool
	PricingProvider   string
	CreatedAt         int64
	UpdatedAt         int64
	RouteCount        int
}

const channelCols = `c.id, c.name, c.base_url, c.api_key_enc, c.api_key_hint, c.enabled, c.inject_stream_usage,
	c.pricing_provider, c.created_at, c.updated_at, (SELECT COUNT(*) FROM model_routes r WHERE r.channel_id = c.id)`

func scanChannel(row Scanner, withRouteCount bool) (*Channel, error) {
	var c Channel
	var enabled, inject int
	dest := []any{&c.ID, &c.Name, &c.BaseURL, &c.APIKeyEnc, &c.APIKeyHint, &enabled, &inject, &c.PricingProvider, &c.CreatedAt, &c.UpdatedAt}
	if withRouteCount {
		dest = append(dest, &c.RouteCount)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	c.Enabled = enabled != 0
	c.InjectStreamUsage = inject != 0
	return &c, nil
}

func (s *Store) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelCols+` FROM channels c ORDER BY c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		c, err := scanChannel(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(ctx context.Context, id int64) (*Channel, error) {
	return scanChannel(s.db.QueryRowContext(ctx, `SELECT `+channelCols+` FROM channels c WHERE c.id = ?`, id), true)
}

func (s *Store) CreateChannel(ctx context.Context, name, baseURL, encryptedKey, keyHint, pricingProvider string, enabled, injectStreamUsage bool) (*Channel, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO channels(name, base_url, api_key_enc, api_key_hint, pricing_provider, enabled, inject_stream_usage, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`, name, baseURL, encryptedKey, keyHint, pricingProvider, boolInt(enabled), boolInt(injectStreamUsage), now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Channel{ID: id, Name: name, BaseURL: baseURL, APIKeyEnc: encryptedKey, APIKeyHint: keyHint,
		PricingProvider: pricingProvider, Enabled: enabled, InjectStreamUsage: injectStreamUsage, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) UpdateChannel(ctx context.Context, id int64, name, baseURL, encryptedKey, keyHint, pricingProvider string, enabled, injectStreamUsage bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE channels SET name = ?, base_url = ?, api_key_enc = ?, api_key_hint = ?,
		pricing_provider = ?, enabled = ?, inject_stream_usage = ?, updated_at = ? WHERE id = ?`,
		name, baseURL, encryptedKey, keyHint, pricingProvider, boolInt(enabled), boolInt(injectStreamUsage), time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteChannel(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM model_routes WHERE channel_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return ErrChannelInUse
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}
