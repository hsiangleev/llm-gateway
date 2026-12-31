package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-gateway/internal/config"
	"llm-gateway/internal/store"
)

func TestEnsureAdminRejectsExamplePassword(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Config{AdminUsername: "admin", AdminPassword: "replace-with-a-long-admin-password"}
	if err := ensureAdmin(context.Background(), cfg, st); err == nil || !strings.Contains(err.Error(), "placeholder") {
		t.Fatalf("example placeholder password was accepted: %v", err)
	}
	cfg.AdminPassword = "a-unique-local-admin-password"
	if err := ensureAdmin(context.Background(), cfg, st); err != nil {
		t.Fatalf("valid initial password rejected: %v", err)
	}
	if _, err := st.GetAdmin(context.Background()); err != nil {
		t.Fatalf("administrator was not created: %v", err)
	}
}
