package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"

	"csms/api/internal/migrations"
)

// Migrate applies any unapplied migrations for the store's dialect
// (REQ-DB-003) and is idempotent. Applied versions are recorded in the
// schema_version table.
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}

	applied, err := s.appliedVersions(ctx)
	if err != nil {
		return err
	}

	files, err := migrations.For(string(s.Dialect))
	if err != nil {
		return err
	}

	for i, name := range files {
		version := i + 1
		if applied[version] {
			continue
		}
		sqlBytes, err := migrations.Read(string(s.Dialect), name)
		if err != nil {
			return err
		}
		if err := s.applyMigration(ctx, version, string(sqlBytes), name); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) appliedVersions(ctx context.Context) (map[int]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT version FROM schema_version`)
	if err != nil {
		return nil, fmt.Errorf("read schema_version: %w", err)
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out[v] = true
	}
	return out, rows.Err()
}

// applyMigration runs a migration file in a transaction and records its
// version on success. A failure aborts the transaction and leaves the
// version unrecorded (REQ-DB-003 idempotency).
func (s *Store) applyMigration(ctx context.Context, version int, sqlText, name string) error {
	if s.Dialect == DialectSQLite && strings.HasPrefix(sqlText, sqliteForeignKeysOff) {
		return s.applyWithoutForeignKeys(ctx, version, sqlText, name)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	return s.runMigrationTx(ctx, tx, version, sqlText, name)
}

// sqliteForeignKeysOff marks a SQLite migration that rebuilds a table other tables
// reference (Database_Schema_Design.md §10). With foreign keys on, its DROP TABLE
// would cascade into every referencing table, and the pragma cannot be changed
// inside a transaction — so the runner sets it on one connection before BEGIN.
const sqliteForeignKeysOff = "-- clara:sqlite-foreign-keys-off"

// applyWithoutForeignKeys runs a marked SQLite migration on one pooled connection
// with foreign keys off, refuses to commit unless PRAGMA foreign_key_check finds
// nothing, and turns the pragma back on before the connection returns to the pool:
// every other connection keeps the DSN's foreign_keys(1), and so must this one.
func (s *Store) applyWithoutForeignKeys(ctx context.Context, version int, sqlText, name string) (err error) {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connection for migration %s: %w", name, err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("foreign keys off for migration %s: %w", name, err)
	}
	defer func() {
		if _, onErr := conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`); onErr != nil {
			// A connection left without enforcement must not serve another request.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			if err == nil {
				err = fmt.Errorf("foreign keys back on after migration %s: %w", name, onErr)
			}
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, sqlText); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply migration %s (v%d): %w", name, version, err)
	}
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("foreign key check for migration %s: %w", name, err)
	}
	violated := rows.Next()
	_ = rows.Close()
	if violated {
		_ = tx.Rollback()
		return fmt.Errorf("apply migration %s (v%d): foreign key check failed", name, version)
	}
	return s.runMigrationTx(ctx, tx, version, "", name)
}

// runMigrationTx executes sqlText (when not empty) in tx, records the version and
// commits; any failure rolls the transaction back.
func (s *Store) runMigrationTx(ctx context.Context, tx *sql.Tx, version int, sqlText, name string) error {
	if sqlText != "" {
		if _, err := tx.ExecContext(ctx, sqlText); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s (v%d): %w", name, version, err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_version (version, applied_at) VALUES (?, ?)`, version, nowUTC()); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("record migration %s (v%d): %w", name, version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s (v%d): %w", name, version, err)
	}
	return nil
}

// SchemaVersion returns the highest applied schema version (0 if none).
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v)
	return v, err
}
