package mysql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
)

// dbExecutor is satisfied by both *sql.DB and *sql.Tx.
type dbExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const mysqlErrDuplicateEntry = 1062

// IsDuplicateEntry reports whether err is MySQL error 1062 (Duplicate entry).
func IsDuplicateEntry(err error) bool {
	var me *mysqldriver.MySQLError
	return errors.As(err, &me) && me.Number == mysqlErrDuplicateEntry
}

// QueryUTCNow reads MySQL UTC_TIMESTAMP(3) in a dedicated statement (§9.1, §9.2).
func QueryUTCNow(ctx context.Context, exec dbExecutor) (time.Time, error) {
	var now time.Time
	if err := exec.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&now); err != nil {
		return time.Time{}, err
	}
	return now.UTC(), nil
}
