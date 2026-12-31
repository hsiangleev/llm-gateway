package secure

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCipherRoundTrip(t *testing.T) {
	key := make([]byte, MasterKeyBytes)
	for i := range key {
		key[i] = byte(i)
	}
	c, err := NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	plaintext := "sk-gw-secret-value"
	encoded, err := c.Encrypt(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if encoded == "" || strings.Contains(encoded, plaintext) {
		t.Fatal("ciphertext is empty or leaked plaintext")
	}
	got, err := c.Decrypt(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if got != plaintext {
		t.Fatalf("got %q want %q", got, plaintext)
	}
	otherKey := append([]byte(nil), key...)
	otherKey[0] ^= 0xff
	other, _ := NewCipher(otherKey)
	if _, err := other.Decrypt(encoded); err == nil {
		t.Fatal("decryption with another key unexpectedly succeeded")
	}
}

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyPassword(hash, "correct horse battery staple")
	if err != nil || !ok {
		t.Fatalf("correct password rejected: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password")
	if err != nil || ok {
		t.Fatalf("wrong password accepted: ok=%v err=%v", ok, err)
	}
}

func TestTOTPWindowAndURI(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	code, err := TOTPCode(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 6 {
		t.Fatalf("code length = %d", len(code))
	}
	if !ValidateTOTP(secret, code, at) {
		t.Fatal("current code rejected")
	}
	if !ValidateTOTP(secret, code, at.Add(TOTPPeriod*time.Second)) {
		t.Fatal("next step was not accepted within tolerance")
	}
	if ValidateTOTP(secret, code, at.Add(3*TOTPPeriod*time.Second)) {
		t.Fatal("code accepted far outside window")
	}
	uri := TOTPURI("My Issuer", "admin", secret)
	if !strings.HasPrefix(uri, "otpauth://totp/") || !strings.Contains(uri, "issuer=My+Issuer") {
		t.Fatalf("unexpected uri: %s", uri)
	}
	qr, err := TOTPQRDataURL(uri)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(qr, "data:image/png;base64,") {
		t.Fatalf("unexpected QR data prefix: %.40s", qr)
	}
}

func TestRecoveryCodeNormalization(t *testing.T) {
	codes, err := NewRecoveryCodes(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 10 {
		t.Fatalf("got %d codes", len(codes))
	}
	seen := map[string]bool{}
	for _, code := range codes {
		if seen[HashRecoveryCode(code)] {
			t.Fatal("duplicate recovery code")
		}
		seen[HashRecoveryCode(code)] = true
		if HashRecoveryCode(strings.ToLower(code)) != HashRecoveryCode(code) {
			t.Fatal("normalization is case-sensitive")
		}
		if HashRecoveryCode(strings.ReplaceAll(code, "-", " ")) != HashRecoveryCode(code) {
			t.Fatal("normalization did not ignore separators")
		}
	}
}

func TestMasterKeyFile(t *testing.T) {
	dir := t.TempDir()
	k1, generated, err := LoadOrCreateMasterKey(dir, "")
	if err != nil || !generated || len(k1) != MasterKeyBytes {
		t.Fatalf("generated key problem: len=%d generated=%v err=%v", len(k1), generated, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "master.key")); err != nil {
		t.Fatal(err)
	}
	k2, generated, err := LoadOrCreateMasterKey(dir, "")
	if err != nil || generated || string(k1) != string(k2) {
		t.Fatal("persisted key was not reused")
	}
	envKey := base64.StdEncoding.EncodeToString(k1)
	env, generated, err := LoadOrCreateMasterKey(dir, envKey)
	if err != nil || generated || string(env) != string(k1) {
		t.Fatal("environment key was not accepted")
	}
}
