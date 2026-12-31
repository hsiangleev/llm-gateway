package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	StagePendingTOTP  = "pending_totp"
	StagePendingSetup = "pending_setup"
	StageActive       = "active"
)

type Admin struct {
	ID                   int64
	Username             string
	PasswordHash         string
	TOTPSecretEnc        string
	TOTPPendingSecretEnc string
	TOTPEnabled          bool
	WebAuthnUserHandle   string
	CreatedAt            int64
	UpdatedAt            int64
}

type Session struct {
	ID            int64
	TokenHash     string
	Stage         string
	CreatedAt     int64
	ExpiresAt     int64
	Failures      int
	RecoveryLogin bool
	UserAgent     string
	IP            string
}

type TrustedDevice struct {
	ID         int64
	TokenHash  string
	CreatedAt  int64
	ExpiresAt  int64
	LastUsedAt int64
	UserAgent  string
	IP         string
}

func (s *Store) SeedAdmin(ctx context.Context, username, passwordHash string) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admins`).Scan(&count); err != nil {
		return false, err
	}
	if count > 0 {
		return false, nil
	}
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx, `INSERT INTO admins(id, username, password_hash, created_at, updated_at)
		VALUES(1, ?, ?, ?, ?)`, username, passwordHash, now, now)
	return err == nil, err
}

func (s *Store) GetAdmin(ctx context.Context) (*Admin, error) {
	var a Admin
	var enabled int
	err := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash, totp_secret_enc,
		totp_pending_secret_enc, totp_enabled, webauthn_user_handle, created_at, updated_at FROM admins WHERE id = 1`).
		Scan(&a.ID, &a.Username, &a.PasswordHash, &a.TOTPSecretEnc, &a.TOTPPendingSecretEnc,
			&enabled, &a.WebAuthnUserHandle, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, err
	}
	a.TOTPEnabled = enabled != 0
	return &a, nil
}

func (s *Store) UpdateAdminPassword(ctx context.Context, hash string) error {
	now := time.Now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE admins SET password_hash = ?, updated_at = ? WHERE id = 1`, hash, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM trusted_devices`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetTOTPPendingSecret(ctx context.Context, encrypted string) error {
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx, `UPDATE admins SET totp_pending_secret_enc = ?, updated_at = ? WHERE id = 1`, encrypted, now)
	return err
}

func (s *Store) PromoteTOTP(ctx context.Context) error {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `UPDATE admins
		SET totp_secret_enc = totp_pending_secret_enc, totp_pending_secret_enc = '', totp_enabled = 1, updated_at = ?
		WHERE id = 1 AND totp_pending_secret_enc <> ''`, now)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("没有待确认的 TOTP 密钥")
	}
	return nil
}

func (s *Store) ReplaceRecoveryCodes(ctx context.Context, hashes []string) error {
	now := time.Now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM recovery_codes`); err != nil {
		return err
	}
	for _, hash := range hashes {
		if _, err = tx.ExecContext(ctx, `INSERT INTO recovery_codes(code_hash, created_at) VALUES(?, ?)`, hash, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PromoteTOTPAndReplaceRecoveryCodes atomically activates the pending TOTP
// secret and swaps the one-time recovery-code set.
func (s *Store) PromoteTOTPAndReplaceRecoveryCodes(ctx context.Context, hashes []string) error {
	now := time.Now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE admins
		SET totp_secret_enc = totp_pending_secret_enc, totp_pending_secret_enc = '', totp_enabled = 1, updated_at = ?
		WHERE id = 1 AND totp_pending_secret_enc <> ''`, now)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("没有待确认的 TOTP 密钥")
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM recovery_codes`); err != nil {
		return err
	}
	for _, hash := range hashes {
		if _, err = tx.ExecContext(ctx, `INSERT INTO recovery_codes(code_hash, created_at) VALUES(?, ?)`, hash, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) CountUnusedRecoveryCodes(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE used_at IS NULL`).Scan(&n)
	return n, err
}

func (s *Store) ConsumeRecoveryCode(ctx context.Context, hash string) (bool, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL`, now, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) CreateSession(ctx context.Context, tokenHash, stage string, expiresAt int64, recoveryLogin bool, userAgent, ip string) (*Session, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO sessions(token_hash, stage, created_at, expires_at, recovery_login, user_agent, ip)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, tokenHash, stage, now, expiresAt, boolInt(recoveryLogin), userAgent, ip)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Session{ID: id, TokenHash: tokenHash, Stage: stage, CreatedAt: now, ExpiresAt: expiresAt,
		RecoveryLogin: recoveryLogin, UserAgent: userAgent, IP: ip}, nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*Session, error) {
	var sess Session
	var recovery int
	err := s.db.QueryRowContext(ctx, `SELECT id, token_hash, stage, created_at, expires_at, failures, recovery_login, user_agent, ip
		FROM sessions WHERE token_hash = ?`, tokenHash).Scan(
		&sess.ID, &sess.TokenHash, &sess.Stage, &sess.CreatedAt, &sess.ExpiresAt, &sess.Failures,
		&recovery, &sess.UserAgent, &sess.IP)
	if err != nil {
		return nil, err
	}
	sess.RecoveryLogin = recovery != 0
	return &sess, nil
}

func (s *Store) SetSessionFailures(ctx context.Context, id int64, failures int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET failures = ? WHERE id = ?`, failures, id)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteAllSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions`)
	return err
}

func (s *Store) DeleteOtherSessions(ctx context.Context, keepID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id <> ?`, keepID)
	return err
}

func (s *Store) CreateTrustedDevice(ctx context.Context, tokenHash string, expiresAt int64, userAgent, ip string) (*TrustedDevice, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO trusted_devices(token_hash, created_at, expires_at, last_used_at, user_agent, ip)
		VALUES(?, ?, ?, ?, ?, ?)`, tokenHash, now, expiresAt, now, userAgent, ip)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &TrustedDevice{ID: id, TokenHash: tokenHash, CreatedAt: now, ExpiresAt: expiresAt, LastUsedAt: now,
		UserAgent: userAgent, IP: ip}, nil
}

func (s *Store) GetTrustedDeviceByTokenHash(ctx context.Context, tokenHash string) (*TrustedDevice, error) {
	var d TrustedDevice
	err := s.db.QueryRowContext(ctx, `SELECT id, token_hash, created_at, expires_at, last_used_at, user_agent, ip
		FROM trusted_devices WHERE token_hash = ?`, tokenHash).Scan(
		&d.ID, &d.TokenHash, &d.CreatedAt, &d.ExpiresAt, &d.LastUsedAt, &d.UserAgent, &d.IP)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *Store) TouchTrustedDevice(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE trusted_devices SET last_used_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	return err
}

func (s *Store) DeleteTrustedDevice(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteTrustedDeviceByTokenHash(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) DeleteAllTrustedDevices(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices`)
	return err
}

func (s *Store) ListTrustedDevices(ctx context.Context) ([]TrustedDevice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, token_hash, created_at, expires_at, last_used_at, user_agent, ip
		FROM trusted_devices ORDER BY last_used_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrustedDevice
	for rows.Next() {
		var d TrustedDevice
		if err := rows.Scan(&d.ID, &d.TokenHash, &d.CreatedAt, &d.ExpiresAt, &d.LastUsedAt, &d.UserAgent, &d.IP); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) RevokeAllAuth(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM trusted_devices`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CleanupExpired(ctx context.Context) error {
	now := time.Now().UnixMilli()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM webauthn_ceremonies WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM recovery_codes WHERE used_at IS NOT NULL AND used_at < ?`, now-30*24*3600*1000)
	return nil
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
