// Command server is the Go API entry point: config → migrations → routes
// (Technology_Stack_Design.md §4/§5). The API owns all data access,
// validation, authorization and audit writes (REQ-TECH-003). It fails fast on invalid configuration
// (REQ-CFG-004) or an unreachable database (REQ-TECH-014), applies pending
// migrations at startup (REQ-DB-003), and serves the data API at /api/ plus
// the health endpoint (REQ-API-003). The administration surface (/api/v1/)
// and the documentation endpoints are added as their handlers land; nginx
// keeps them off the public network (REQ-TECH-018).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"csms/api/internal/admin"
	"csms/api/internal/audit"
	"csms/api/internal/config"
	"csms/api/internal/db"
	"csms/api/internal/httpapi"
	"csms/api/internal/metrics"
	"csms/api/internal/passhash"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "server:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err // names every missing/invalid variable (REQ-CFG-004)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: logLevel(cfg.LogLevelAPI),
	}))
	slog.SetDefault(logger)

	// Startup dump of the effective configuration with secrets masked
	// (REQ-CFG-021/022).
	for _, line := range cfg.Masked().Dump() {
		logger.Info("config", "value", line)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Performance metrics registry: always-on, in-process only
	// (REQ-API-163); one registry feeds the DB driver wrapper, the route
	// middleware and the /api/v1/system/metrics endpoint.
	reg := metrics.New()

	store, err := db.Open(cfg, reg) // fail fast on an unreachable database (REQ-TECH-014)
	if err != nil {
		return err
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		return fmt.Errorf("migrations: %w", err) // REQ-DB-003
	}
	version, err := store.SchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("schema version: %w", err)
	}

	if err := bootstrapAdmin(ctx, store, cfg); err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}

	// Audit year objects (partitions / per-year tables) before serving
	// (Audit_Logging_Design.md §6).
	aw := audit.NewWriter(store.DB, string(store.Dialect))
	if err := aw.EnsureYear(ctx); err != nil {
		return fmt.Errorf("audit rollover: %w", err)
	}

	mux, deleter := httpapi.NewMuxWithDeleter(store, cfg, aw, reg)

	// Project deletions complete in the background (REQ-EXP-055): pending ones
	// left by a stopped process resume now, new ones as they are requested. On
	// shutdown a batch in flight rolls back and resumes at the next start.
	deleterDone := make(chan struct{})
	go func() {
		defer close(deleterDone)
		deleter.Run(ctx)
	}()
	defer func() {
		stop() // ends Run on every way out, not only on a signal
		<-deleterDone
	}() // runs before store.Close, which an earlier defer runs

	srv := &http.Server{
		Addr:              cfg.APIAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		// Security finding F16: bound the whole exchange, not just headers —
		// a slow request body (up to the 32 MiB import cap) or a stalled
		// reader must not hold a connection open indefinitely. ReadTimeout
		// is generous enough for a full import on a slow uplink;
		// WriteTimeout stays generous for large exports.
		ReadTimeout:    5 * time.Minute,
		WriteTimeout:   10 * time.Minute,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.APIAddr, "env", cfg.AppEnv,
			"db", cfg.DBConnection, "schema_version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	// Graceful shutdown: stop accepting, drain in-flight requests.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	logger.Info("stopped")
	return nil
}

// bootstrapAdmin ensures the bootstrap administrator exists when configured
// (GD-4, GD-18, REQ-CFG-014/025). The plaintext password from
// ADMIN_BOOTSTRAP_PASSWORD is hashed with argon2id (internal/passhash) and never
// logged; an existing row keeps its current hash — password changes go
// through the administration API (REQ-AUTH-050).
func bootstrapAdmin(ctx context.Context, store *db.Store, cfg *config.Config) error {
	if cfg.AdminBootstrapEmail == "" || cfg.AdminBootstrapPassword == "" {
		return nil
	}
	// The password policy applies to the configured bootstrap password too
	// (security finding F12): fail fast at startup rather than minting an
	// admin account on a guessable credential.
	if err := admin.ValidatePasswordPolicy(cfg.AdminBootstrapPassword); err != nil {
		return fmt.Errorf("ADMIN_BOOTSTRAP_PASSWORD: %w", err)
	}
	hash, err := passhash.Hash(cfg.AdminBootstrapPassword)
	if err != nil {
		return err
	}
	u, err := store.UpsertBootstrap(ctx, cfg.AdminBootstrapEmail, "Administrator", hash)
	if err != nil {
		return err
	}
	slog.Info("bootstrap admin ready", "email", u.Email, "user_id", u.ID)
	return nil
}

// logLevel maps the validated LOG_LEVEL_API value to a slog level.
func logLevel(name string) slog.Level {
	switch name {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
