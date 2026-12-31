package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func testAdmin(t *testing.T, s *Store) {
	t.Helper()
	if created, err := s.SeedAdmin(context.Background(), "admin", "hash"); err != nil || !created {
		t.Fatalf("seed admin: created=%v err=%v", created, err)
	}
}

func TestWebAuthnUserHandleIsStable(t *testing.T) {
	s := testStore(t)
	testAdmin(t, s)
	ctx := context.Background()

	handle, err := s.EnsureWebAuthnUserHandle(ctx, "candidate-one")
	if err != nil || handle != "candidate-one" {
		t.Fatalf("first handle = %q, err = %v", handle, err)
	}
	handle, err = s.EnsureWebAuthnUserHandle(ctx, "candidate-two")
	if err != nil || handle != "candidate-one" {
		t.Fatalf("second handle = %q, err = %v", handle, err)
	}
	admin, err := s.GetAdmin(ctx)
	if err != nil || admin.WebAuthnUserHandle != "candidate-one" {
		t.Fatalf("stored handle = %q, err = %v", admin.WebAuthnUserHandle, err)
	}
}

func TestWebAuthnCredentialCRUDAndLimit(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	created, err := s.CreateWebAuthnCredential(ctx, "credential-one", "Laptop", "encrypted-one", 2)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID <= 0 || created.CreatedAt <= 0 || created.LastUsedAt != nil {
		t.Fatalf("unexpected created credential: %+v", created)
	}
	if _, err := s.CreateWebAuthnCredential(ctx, "credential-one", "Duplicate", "encrypted", 2); err == nil {
		t.Fatal("duplicate credential ID was accepted")
	}
	if _, err := s.CreateWebAuthnCredential(ctx, "credential-two", "Phone", "encrypted-two", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWebAuthnCredential(ctx, "credential-three", "Third", "encrypted-three", 2); !errors.Is(err, ErrWebAuthnCredentialLimit) {
		t.Fatalf("limit error = %v", err)
	}
	if count, err := s.CountWebAuthnCredentials(ctx); err != nil || count != 2 {
		t.Fatalf("count = %d, err = %v", count, err)
	}

	updated, err := s.UpdateWebAuthnCredentialName(ctx, created.ID, "Work laptop")
	if err != nil || !updated {
		t.Fatalf("rename: updated=%v err=%v", updated, err)
	}
	updated, err = s.UpdateWebAuthnCredentialName(ctx, 99999, "Missing")
	if err != nil || updated {
		t.Fatalf("rename missing: updated=%v err=%v", updated, err)
	}
	used, err := s.UpdateWebAuthnCredentialUse(ctx, "credential-one", "encrypted-updated")
	if err != nil || !used {
		t.Fatalf("update use: updated=%v err=%v", used, err)
	}
	used, err = s.UpdateWebAuthnCredentialUse(ctx, "missing-credential", "encrypted")
	if err != nil || used {
		t.Fatalf("update missing use: updated=%v err=%v", used, err)
	}

	list, err := s.ListWebAuthnCredentials(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	if list[0].Name != "Work laptop" || list[0].CredentialEnc != "encrypted-updated" || list[0].LastUsedAt == nil {
		t.Fatalf("credential was not updated: %+v", list[0])
	}
}

func TestWebAuthnCeremonyBindingConsumptionAndExpiry(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now()
	sess, err := s.CreateSession(ctx, "session-one", StagePendingTOTP, now.Add(time.Hour).UnixMilli(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateSession(ctx, "session-two", StagePendingTOTP, now.Add(time.Hour).UnixMilli(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.CreateWebAuthnCeremony(ctx, "ceremony-one", sess.ID, WebAuthnPurposeLogin, "payload-one", now.Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// Starting another ceremony for the same session and purpose invalidates
	// the earlier one, as the HTTP handler does on every "begin" request.
	if err := s.CreateWebAuthnCeremony(ctx, "ceremony-two", sess.ID, WebAuthnPurposeLogin, "payload-two", now.Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-one", sess.ID, WebAuthnPurposeLogin); err != nil || ok {
		t.Fatalf("superseded ceremony: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-two", other.ID, WebAuthnPurposeLogin); err != nil || ok {
		t.Fatalf("cross-session ceremony: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-two", sess.ID, WebAuthnPurposeRegister); err != nil || ok {
		t.Fatalf("cross-purpose ceremony: ok=%v err=%v", ok, err)
	}
	payload, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-two", sess.ID, WebAuthnPurposeLogin)
	if err != nil || !ok || payload != "payload-two" {
		t.Fatalf("valid ceremony: payload=%q ok=%v err=%v", payload, ok, err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-two", sess.ID, WebAuthnPurposeLogin); err != nil || ok {
		t.Fatalf("ceremony replay: ok=%v err=%v", ok, err)
	}

	if err := s.CreateWebAuthnCeremony(ctx, "ceremony-expired", sess.ID, WebAuthnPurposeRegister, "expired", now.Add(-time.Second).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-expired", sess.ID, WebAuthnPurposeRegister); err != nil || ok {
		t.Fatalf("expired ceremony: ok=%v err=%v", ok, err)
	}

	if err := s.CreateWebAuthnCeremony(ctx, "ceremony-cleanup", other.ID, WebAuthnPurposeRegister, "cleanup", now.Add(-time.Second).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupExpired(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_ceremonies WHERE ceremony_id = ?`, "ceremony-cleanup").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expired ceremony was not cleaned up: count=%d", count)
	}

	if err := s.CreateWebAuthnCeremony(ctx, "ceremony-cascade", other.ID, WebAuthnPurposeLogin, "cascade", now.Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony-cascade", other.ID, WebAuthnPurposeLogin); err != nil || ok {
		t.Fatalf("ceremony survived session deletion: ok=%v err=%v", ok, err)
	}
}

func TestPasskeyDeletionAndAuthRevocationSemantics(t *testing.T) {
	s := testStore(t)
	testAdmin(t, s)
	ctx := context.Background()
	now := time.Now()

	first, err := s.CreateWebAuthnCredential(ctx, "credential-one", "Laptop", "encrypted-one", 10)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateWebAuthnCredential(ctx, "credential-two", "Phone", "encrypted-two", 10)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.CreateSession(ctx, "session", StageActive, now.Add(time.Hour).UnixMilli(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateTrustedDevice(ctx, "trust", now.Add(7*24*time.Hour).UnixMilli(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateWebAuthnCeremony(ctx, "ceremony", sess.ID, WebAuthnPurposeLogin, "payload", now.Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}

	deleted, err := s.DeleteWebAuthnCredential(ctx, first.ID)
	if err != nil || !deleted {
		t.Fatalf("delete: deleted=%v err=%v", deleted, err)
	}
	deleted, err = s.DeleteWebAuthnCredential(ctx, first.ID)
	if err != nil || deleted {
		t.Fatalf("delete missing: deleted=%v err=%v", deleted, err)
	}
	if _, err := s.GetSessionByTokenHash(ctx, "session"); err != nil {
		t.Fatalf("deleting a passkey removed the session: %v", err)
	}
	if _, err := s.GetTrustedDeviceByTokenHash(ctx, "trust"); err != nil {
		t.Fatalf("deleting a passkey removed device trust: %v", err)
	}
	if _, ok, err := s.ConsumeWebAuthnCeremony(ctx, "ceremony", sess.ID, WebAuthnPurposeLogin); err != nil || ok {
		t.Fatalf("ceremony survived credential deletion: ok=%v err=%v", ok, err)
	}
	list, err := s.ListWebAuthnCredentials(ctx)
	if err != nil || len(list) != 1 || list[0].ID != second.ID {
		t.Fatalf("other passkey was affected: %+v err=%v", list, err)
	}

	if err := s.UpdateAdminPassword(ctx, "new-hash"); err != nil {
		t.Fatal(err)
	}
	if list, err := s.ListWebAuthnCredentials(ctx); err != nil || len(list) != 1 {
		t.Fatalf("password change removed passkeys: %+v err=%v", list, err)
	}
	if _, err := s.GetSessionByTokenHash(ctx, "session"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("password change left session: %v", err)
	}
	if _, err := s.GetTrustedDeviceByTokenHash(ctx, "trust"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("password change left trust: %v", err)
	}

	if err := s.RevokeAllAuth(ctx); err != nil {
		t.Fatal(err)
	}
	if list, err := s.ListWebAuthnCredentials(ctx); err != nil || len(list) != 1 {
		t.Fatalf("revoke-all removed passkeys: %+v err=%v", list, err)
	}
}

func TestPasskeyMigrationUpgradesExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := migrationFS.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(string(initial)); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO admins(id, username, password_hash, created_at, updated_at)
		VALUES(1, 'legacy-admin', 'legacy-hash', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path, time.UTC)
	if err != nil {
		t.Fatalf("open upgraded database: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	admin, err := s.GetAdmin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if admin.Username != "legacy-admin" || admin.PasswordHash != "legacy-hash" || admin.WebAuthnUserHandle != "" {
		t.Fatalf("existing admin data or new column is wrong after upgrade: %+v", admin)
	}
	var versionTwo int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 2`).Scan(&versionTwo); err != nil {
		t.Fatal(err)
	}
	if versionTwo != 1 {
		t.Fatalf("passkey migration was not recorded: %d", versionTwo)
	}
	if _, err := s.CreateWebAuthnCredential(context.Background(), "after-upgrade", "Laptop", "encrypted", 10); err != nil {
		t.Fatalf("passkey table was not created by upgrade: %v", err)
	}
}
