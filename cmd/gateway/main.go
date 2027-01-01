package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"llm-gateway/internal/config"
	"llm-gateway/internal/secure"
	"llm-gateway/internal/server"
	"llm-gateway/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err := run(); err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	masterKey, generated, err := secure.LoadOrCreateMasterKey(cfg.DataDir, cfg.MasterKey)
	if err != nil {
		return err
	}
	if generated {
		slog.Warn("MASTER_KEY was not provided; generated a persistent key inside DATA_DIR. Back it up and pass MASTER_KEY via a Docker secret in production")
	}
	cipher, err := secure.NewCipher(masterKey)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath, cfg.Timezone)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := ensureAdmin(context.Background(), cfg, st); err != nil {
		return err
	}
	admin, err := st.GetAdmin(context.Background())
	if err != nil {
		return err
	}
	if admin.Username != cfg.AdminUsername {
		slog.Info("existing admin username is kept; ADMIN_USERNAME only seeds a new database", "stored_username", admin.Username)
	}

	srv, err := server.New(cfg, st, cipher)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv.StartPricingSync(ctx)
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				srv.Cleanup(context.Background())
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("LLM gateway starting", "addr", cfg.ListenAddr, "version", server.Version, "data_dir", cfg.DataDir)
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		err := <-errCh
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func ensureAdmin(ctx context.Context, cfg config.Config, st *store.Store) error {
	_, err := st.GetAdmin(ctx)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if cfg.AdminPassword == "" {
		return errors.New("ADMIN_PASSWORD is required for the first startup")
	}
	if strings.TrimSpace(cfg.AdminPassword) == "replace-with-a-long-admin-password" {
		return errors.New("ADMIN_PASSWORD is still the example placeholder; set a unique administrator password")
	}
	if err := secure.ValidatePassword(cfg.AdminPassword); err != nil {
		return fmt.Errorf("ADMIN_PASSWORD: %w", err)
	}
	hash, err := secure.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	created, err := st.SeedAdmin(ctx, cfg.AdminUsername, hash)
	if err != nil {
		return err
	}
	if created {
		slog.Info("initial administrator created", "username", cfg.AdminUsername)
	}
	return nil
}
