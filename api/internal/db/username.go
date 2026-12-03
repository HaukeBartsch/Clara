package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Account identity keys (REQ-DB-058, Authentication_Authorization_Design.md §2.15).
// Usernames and addresses are stored as given; every comparison and uniqueness check
// runs on the key columns, which hold strings.ToLower of the value. The fold is done
// here, in Go, so SQLite and MariaDB agree regardless of collation.

// MaxUsernameLen is the longest username, in code points (REQ-AUTH-106).
const MaxUsernameLen = 64

// UsernameKey is the comparison key of a username.
func UsernameKey(username string) string { return strings.ToLower(strings.TrimSpace(username)) }

// EmailKey is the comparison key of an address; empty for no address.
func EmailKey(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// nullEmail turns "no address" into SQL NULL, for both email and email_key.
func nullEmail(email string) (any, any) {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, nil
	}
	return email, EmailKey(email)
}

// LocalPart is the part of an address before its first "@" (the whole value without one).
func LocalPart(email string) string {
	if i := strings.IndexByte(email, '@'); i >= 0 {
		return email[:i]
	}
	return email
}

// cutRunes shortens s to at most n code points.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// usernameCandidate is the n-th derived name for base: base itself for n = 1, else
// base-n, with base cut so the whole stays within MaxUsernameLen code points.
func usernameCandidate(base string, n int) string {
	if n <= 1 {
		return cutRunes(base, MaxUsernameLen)
	}
	suffix := fmt.Sprintf("-%d", n)
	return cutRunes(base, MaxUsernameLen-len(suffix)) + suffix
}

// maxUsernameSuffix bounds the search for a free derived name; reaching it means
// something other than ordinary collisions is going on.
const maxUsernameSuffix = 1000

// freeUsernameTx returns the first derived name for base — base, base-2, base-3, …
// — whose key no account holds, read inside tx (REQ-AUTH-107: the older account keeps
// the bare name, later ones get a suffix).
func freeUsernameTx(ctx context.Context, tx *sql.Tx, base string, from int) (string, int, error) {
	for n := from; n <= maxUsernameSuffix; n++ {
		name := usernameCandidate(base, n)
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE username_key = ?`, UsernameKey(name)).Scan(&one)
		if err == sql.ErrNoRows {
			return name, n, nil
		}
		if err != nil {
			return "", 0, err
		}
	}
	return "", 0, fmt.Errorf("no free username for %q", base)
}

// UsernameTakenTx reports whether an account other than exceptID holds the username's key.
func UsernameTakenTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, username string, exceptID int64) (bool, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM users WHERE username_key = ? AND id <> ?`,
		UsernameKey(username), exceptID).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// EmailTakenTx reports whether an account other than exceptID holds the address's key.
func EmailTakenTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, email string, exceptID int64) (bool, error) {
	if EmailKey(email) == "" {
		return false, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM users WHERE email_key = ? AND id <> ?`,
		EmailKey(email), exceptID).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// CreateUserDerivedTx inserts u under the first free username derived from base
// (an address's local part, Authentication_Authorization_Design.md §2.15). The
// check and the insert share tx; an insert that loses a race on the key — a
// concurrent sign-in took the same name between the two — retries with the next
// suffix. u.Username is set to the name used.
// emailRefused reports whether address is the key a refused insert collided on.
// SQLite serializes writers, so there a refused insert never lost a race on the
// username its own transaction found free: the address is what was taken. On
// MariaDB a locking read sees rows committed after this transaction's snapshot.
// Any doubt counts as yes: a new username cannot help with a taken address.
func (s *Store) emailRefused(ctx context.Context, tx *sql.Tx, address string) bool {
	if s.Dialect == DialectSQLite {
		return true
	}
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE email_key = ? FOR UPDATE`, EmailKey(address)).Scan(&one)
	return err != sql.ErrNoRows
}

func (s *Store) CreateUserDerivedTx(ctx context.Context, tx *sql.Tx, u *User, base string) (int64, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return 0, fmt.Errorf("derived username: empty base")
	}
	n := 1
	for attempt := 0; attempt < 5; attempt++ {
		name, at, err := freeUsernameTx(ctx, tx, base, n)
		if err != nil {
			return 0, err
		}
		u.Username = name
		id, err := s.CreateUserTx(ctx, tx, u)
		if err == nil {
			return id, nil
		}
		// The refused insert is the evidence: on MariaDB this transaction's snapshot
		// predates the concurrent row, so a SELECT here would not find it. An address
		// taken in the same race is the caller's to report, not a reason to rename.
		if !IsUniqueViolation(err) || u.Email != "" && s.emailRefused(ctx, tx, u.Email) {
			return 0, err
		}
		n = at + 1
	}
	return 0, fmt.Errorf("derived username for %q: too many concurrent collisions", base)
}
