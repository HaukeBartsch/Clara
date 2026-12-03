package db

import (
	"context"
	"strings"
	"testing"

	"csms/api/internal/migrations"
	"csms/api/internal/testdb"
)

// migrateUpTo applies every migration before the named file and returns the file's
// 1-based version, leaving the store in the state that migration starts from.
func migrateUpTo(t *testing.T, s *Store, file string) int {
	t.Helper()
	ctx := context.Background()
	files, err := migrations.For(string(s.Dialect))
	if err != nil {
		t.Fatal(err)
	}
	target := -1
	for i, name := range files {
		if name == file {
			target = i
		}
	}
	if target < 0 {
		t.Fatalf("%s is not in the migration list", file)
	}
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for i, name := range files[:target] {
		sqlBytes, err := migrations.Read(string(s.Dialect), name)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.applyMigration(ctx, i+1, string(sqlBytes), name); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	return target + 1
}

// TestMigrateUsername applies 0026 to accounts named only by address (REQ-DB-058):
// each gets its lower-cased local part as username, repeats are numbered in id order
// with the oldest keeping the bare name, a long local part is cut to fit its suffix,
// addresses stay as they were, and rows referencing an account survive the SQLite
// table rebuild with foreign keys still enforced afterwards.
func TestMigrateUsername(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	version := migrateUpTo(t, s, "0026_username.sql")

	long := strings.Repeat("x", 70)
	for _, email := range []string{
		"Ada@Example.org", "ada@other.org", "ADA@third.org", "bob@x.org",
		long + "@x.org", long + "@y.org",
	} {
		if _, err := s.DB.ExecContext(ctx,
			`INSERT INTO users (email, display_name, enabled, auth_source, created_at) VALUES (?, 'U', 1, 'local', ?)`,
			email, nowUTC()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO user_two_factor (user_id, method, recovery_codes) VALUES (1, 'totp', '[]')`); err != nil {
		t.Fatal(err)
	}

	sqlBytes, err := migrations.Read(string(s.Dialect), "0026_username.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.applyMigration(ctx, version, string(sqlBytes), "0026_username.sql"); err != nil {
		t.Fatalf("apply 0026: %v", err)
	}

	want := map[int64][2]string{
		1: {"ada", "Ada@Example.org"},
		2: {"ada-2", "ada@other.org"},
		3: {"ada-3", "ADA@third.org"},
		4: {"bob", "bob@x.org"},
		5: {strings.Repeat("x", 64), long + "@x.org"},
		6: {strings.Repeat("x", 62) + "-2", long + "@y.org"},
	}
	for id, w := range want {
		u, err := s.GetUser(ctx, id)
		if err != nil || u == nil {
			t.Fatalf("user %d: %v", id, err)
		}
		if u.Username != w[0] || u.Email != w[1] {
			t.Errorf("user %d = (%q, %q), want (%q, %q)", id, u.Username, u.Email, w[0], w[1])
		}
	}
	if u, _ := s.GetUserByEmail(ctx, "ada@EXAMPLE.org"); u == nil || u.ID != 1 {
		t.Errorf("address lookup by key after migration = %v, want user 1", u)
	}

	var method string
	if err := s.DB.QueryRowContext(ctx, `SELECT method FROM user_two_factor WHERE user_id = 1`).Scan(&method); err != nil || method != "totp" {
		t.Fatalf("user_two_factor row after the rebuild: %q, %v", method, err)
	}
	// Foreign keys are enforced again on the pool: a dangling reference is refused.
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO user_two_factor (user_id, method, recovery_codes) VALUES (999, 'off', '[]')`); err == nil {
		t.Error("a user_two_factor row for a missing account was accepted after the migration")
	}

	// The address is optional now, and each key is unique.
	if _, err := s.CreateUser(ctx, &User{Username: "noaddress", DisplayName: "N", Enabled: true, AuthSource: "local"}); err != nil {
		t.Errorf("account without an address: %v", err)
	}
	if _, err := s.CreateUser(ctx, &User{Username: "BOB", DisplayName: "B", Enabled: true, AuthSource: "local"}); err == nil {
		t.Error("a second account with username key bob was created")
	}
}

// TestCreateUserDerivedUsername covers the derived username of §2.15: the first free of
// base, base-2, … in the creating transaction.
func TestCreateUserDerivedUsername(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"kari", "kari-2", "kari-3"} {
		u := &User{Email: "kari@" + string(rune('a'+i)) + ".example.org", DisplayName: "K", Enabled: true, AuthSource: "ldap"}
		if _, err := s.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if u.Username != want {
			t.Errorf("account %d username = %q, want %q", i+1, u.Username, want)
		}
	}
}

// TestMigrateUsernameRerunsAfterCollision covers the recovery INSTALL.md §15.4 describes: a
// generated name that is already another account's local part stops 0026; once that address
// is changed, applying it again completes. On MariaDB each ALTER commits on its own, so the
// second run starts from the half-applied schema the first one left behind.
func TestMigrateUsernameRerunsAfterCollision(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	version := migrateUpTo(t, s, "0026_username.sql")
	for _, email := range []string{"kari@a.org", "kari@b.org", "kari-2@c.org"} {
		if _, err := s.DB.ExecContext(ctx,
			`INSERT INTO users (email, display_name, enabled, auth_source, created_at) VALUES (?, 'U', 1, 'local', ?)`,
			email, nowUTC()); err != nil {
			t.Fatal(err)
		}
	}
	sqlBytes, err := migrations.Read(string(s.Dialect), "0026_username.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.applyMigration(ctx, version, string(sqlBytes), "0026_username.sql"); err == nil {
		t.Fatal("0026 applied although kari@b.org's kari-2 is kari-2@c.org's local part")
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE users SET email = 'karl@c.org' WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if err := s.applyMigration(ctx, version, string(sqlBytes), "0026_username.sql"); err != nil {
		t.Fatalf("second run: %v", err)
	}
	for id, want := range map[int64]string{1: "kari", 2: "kari-2", 3: "karl"} {
		u, err := s.GetUser(ctx, id)
		if err != nil || u == nil || u.Username != want {
			t.Errorf("user %d = %+v (%v), want username %q", id, u, err, want)
		}
	}
	if _, err := s.CreateUser(ctx, &User{Username: "KARL", DisplayName: "K", Enabled: true, AuthSource: "local"}); err == nil {
		t.Error("a second account with username key karl was created after the rerun")
	}
}

// TestCreateUserDerivedUsernameLosesRace covers the race §2.15 retries on: another
// sign-in commits the same derived name after this transaction's snapshot was taken.
// On MariaDB the snapshot cannot see that row, so only the refused insert reveals the
// collision; the account must still be created, under the next suffix. SQLite
// serializes writers, so the race cannot occur there.
func TestCreateUserDerivedUsernameLosesRace(t *testing.T) {
	if testdb.Engine() == "sqlite" {
		t.Skip("SQLite serializes writers; the race needs MariaDB (CLARA_TEST_DB=mariadb)")
	}
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err) // takes this transaction's snapshot
	}
	if _, err := s.CreateUser(ctx, &User{Email: "kari@a.org", DisplayName: "K", Enabled: true, AuthSource: "ldap"}); err != nil {
		t.Fatal(err)
	}
	u := &User{Email: "kari@b.org", DisplayName: "K", Enabled: true, AuthSource: "ldap"}
	if _, err := s.CreateUserDerivedTx(ctx, tx, u, "kari"); err != nil {
		t.Fatalf("losing the race refused the account: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if u.Username != "kari-2" {
		t.Errorf("username = %q, want kari-2", u.Username)
	}

	// The same race on the address is the caller's error, not a reason to rename.
	tx2, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx2.Rollback()
	if err := tx2.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, &User{Username: "ola", Email: "ola@a.org", DisplayName: "O", Enabled: true, AuthSource: "local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUserDerivedTx(ctx, tx2, &User{Email: "OLA@a.org", DisplayName: "O", Enabled: true, AuthSource: "ldap"}, "olav"); !IsUniqueViolation(err) {
		t.Errorf("taken address = %v, want the unique violation", err)
	}
}
