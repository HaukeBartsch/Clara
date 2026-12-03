package db

import (
	"errors"

	"github.com/go-sql-driver/mysql"
	sqlite "modernc.org/sqlite"
)

// Extended result codes of a SQLite unique or primary-key violation
// (SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY), and MariaDB's
// ER_DUP_ENTRY.
const (
	sqliteConstraintUnique     = 2067
	sqliteConstraintPrimaryKey = 1555
	mariadbDupEntry            = 1062
)

// IsUniqueViolation reports whether err is a write refused by a unique index on
// either engine. A check-then-insert can lose a race to a concurrent writer; on
// MariaDB the loser's REPEATABLE READ snapshot cannot see the winner's row, so the
// refused write is the only evidence of the collision.
func IsUniqueViolation(err error) bool {
	var my *mysql.MySQLError
	if errors.As(err, &my) {
		return my.Number == mariadbDupEntry
	}
	var lite *sqlite.Error
	if errors.As(err, &lite) {
		return lite.Code() == sqliteConstraintUnique || lite.Code() == sqliteConstraintPrimaryKey
	}
	return false
}
