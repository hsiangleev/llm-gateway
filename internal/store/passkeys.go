package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	WebAuthnPurposeLogin    = "login"
	WebAuthnPurposeRegister = "register"
)

var ErrWebAuthnCredentialLimit = errors.New("passkey limit reached")

type WebAuthnCredential struct {
	ID            int64
	CredentialID  string
	Name          string
	CredentialEnc string
	CreatedAt     int64
	LastUsedAt    *int64
}

// EnsureWebAuthnUserHandle stores candidate only when the administrator does
// not have a user handle yet, then returns the persisted value. The handle is
// stable for the lifetime of the account and across credential registrations.
func (s *Store) EnsureWebAuthnUserHandle(ctx context.Context, candidate string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE admins SET webauthn_user_handle = ?, updated_at = ?
		WHERE id = 1 AND webauthn_user_handle = ''`, candidate, nowMS()); err != nil {
		return "", err
	}
	var handle string
	if err := tx.QueryRowContext(ctx, `SELECT webauthn_user_handle FROM admins WHERE id = 1`).Scan(&handle); err != nil {
		return "", err
	}
	if handle == "" {
		return "", errors.New("administrator does not exist")
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return handle, nil
}

func (s *Store) ListWebAuthnCredentials(ctx context.Context) ([]WebAuthnCredential, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, credential_id, name, credential_enc, created_at, last_used_at
		FROM webauthn_credentials ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebAuthnCredential
	for rows.Next() {
		var c WebAuthnCredential
		var lastUsed sql.NullInt64
		if err := rows.Scan(&c.ID, &c.CredentialID, &c.Name, &c.CredentialEnc, &c.CreatedAt, &lastUsed); err != nil {
			return nil, err
		}
		c.LastUsedAt = nullableInt(lastUsed)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CountWebAuthnCredentials(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_credentials`).Scan(&count)
	return count, err
}

// CreateWebAuthnCredential enforces the per-administrator limit in the same
// transaction as the insert so concurrent registrations cannot exceed it.
func (s *Store) CreateWebAuthnCredential(ctx context.Context, credentialID, name, encrypted string, limit int) (*WebAuthnCredential, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if limit > 0 {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_credentials`).Scan(&count); err != nil {
			return nil, err
		}
		if count >= limit {
			return nil, ErrWebAuthnCredentialLimit
		}
	}
	now := nowMS()
	res, err := tx.ExecContext(ctx, `INSERT INTO webauthn_credentials(credential_id, name, credential_enc, created_at)
		VALUES(?, ?, ?, ?)`, credentialID, name, encrypted, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &WebAuthnCredential{ID: id, CredentialID: credentialID, Name: name, CredentialEnc: encrypted, CreatedAt: now}, nil
}

func (s *Store) UpdateWebAuthnCredentialName(ctx context.Context, id int64, name string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE webauthn_credentials SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UpdateWebAuthnCredentialUse persists the updated credential after a
// successful assertion, including its signature counter and backup flags.
func (s *Store) UpdateWebAuthnCredentialUse(ctx context.Context, credentialID, encrypted string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE webauthn_credentials SET credential_enc = ?, last_used_at = ?
		WHERE credential_id = ?`, encrypted, nowMS(), credentialID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// DeleteWebAuthnCredential removes a credential without touching sessions or
// trusted devices. Outstanding ceremonies are discarded because their allowed
// credential lists may mention the deleted key.
func (s *Store) DeleteWebAuthnCredential(ctx context.Context, id int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM webauthn_credentials WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM webauthn_ceremonies`); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) CreateWebAuthnCeremony(ctx context.Context, ceremonyID string, sessionID int64, purpose, encryptedPayload string, expiresAt int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM webauthn_ceremonies WHERE session_id = ? AND purpose = ?`, sessionID, purpose); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO webauthn_ceremonies(ceremony_id, session_id, purpose, payload_enc, created_at, expires_at)
		VALUES(?, ?, ?, ?, ?, ?)`, ceremonyID, sessionID, purpose, encryptedPayload, nowMS(), expiresAt); err != nil {
		return err
	}
	return tx.Commit()
}

// ConsumeWebAuthnCeremony atomically validates and deletes a ceremony. A
// ceremony belongs to exactly one session and purpose and can be used once.
func (s *Store) ConsumeWebAuthnCeremony(ctx context.Context, ceremonyID string, sessionID int64, purpose string) (string, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback() }()
	var encryptedPayload string
	var expiresAt int64
	err = tx.QueryRowContext(ctx, `SELECT payload_enc, expires_at FROM webauthn_ceremonies
		WHERE ceremony_id = ? AND session_id = ? AND purpose = ?`, ceremonyID, sessionID, purpose).Scan(&encryptedPayload, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM webauthn_ceremonies WHERE ceremony_id = ?`, ceremonyID)
	if err != nil {
		return "", false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	if n != 1 || expiresAt <= time.Now().UnixMilli() {
		return "", false, nil
	}
	return encryptedPayload, true, nil
}
