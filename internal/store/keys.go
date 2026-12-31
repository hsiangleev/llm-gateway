package store

import (
	"context"
	"database/sql"
	"time"
)

type APIKey struct {
	ID         int64
	Name       string
	KeyHash    string
	KeyEnc     string
	KeyPrefix  string
	Enabled    bool
	CreatedAt  int64
	UpdatedAt  int64
	LastUsedAt *int64
}

func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, key_hash, key_enc, key_prefix, enabled, created_at, updated_at, last_used_at
		FROM api_keys ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		var k APIKey
		var enabled int
		var last sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyEnc, &k.KeyPrefix, &enabled, &k.CreatedAt, &k.UpdatedAt, &last); err != nil {
			return nil, err
		}
		k.Enabled = enabled != 0
		k.LastUsedAt = nullableInt(last)
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) GetAPIKey(ctx context.Context, id int64) (*APIKey, error) {
	var k APIKey
	var enabled int
	var last sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, key_hash, key_enc, key_prefix, enabled, created_at, updated_at, last_used_at
		FROM api_keys WHERE id = ?`, id).Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyEnc, &k.KeyPrefix, &enabled, &k.CreatedAt, &k.UpdatedAt, &last)
	if err != nil {
		return nil, err
	}
	k.Enabled = enabled != 0
	k.LastUsedAt = nullableInt(last)
	return &k, nil
}

func (s *Store) LookupAPIKeyByHash(ctx context.Context, hash string) (*APIKey, error) {
	var k APIKey
	var enabled int
	var last sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, key_hash, key_enc, key_prefix, enabled, created_at, updated_at, last_used_at
		FROM api_keys WHERE key_hash = ?`, hash).Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyEnc, &k.KeyPrefix, &enabled, &k.CreatedAt, &k.UpdatedAt, &last)
	if err != nil {
		return nil, err
	}
	k.Enabled = enabled != 0
	k.LastUsedAt = nullableInt(last)
	return &k, nil
}

func (s *Store) CreateAPIKey(ctx context.Context, name, hash, encrypted, prefix string) (*APIKey, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO api_keys(name, key_hash, key_enc, key_prefix, enabled, created_at, updated_at)
		VALUES(?, ?, ?, ?, 1, ?, ?)`, name, hash, encrypted, prefix, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &APIKey{ID: id, Name: name, KeyHash: hash, KeyEnc: encrypted, KeyPrefix: prefix, Enabled: true, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) UpdateAPIKey(ctx context.Context, id int64, name string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE api_keys SET name = ?, enabled = ?, updated_at = ? WHERE id = ?`, name, boolInt(enabled), time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteAPIKey(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) TouchAPIKey(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	return err
}
