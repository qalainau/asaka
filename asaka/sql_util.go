package asaka

import (
	"context"
	"strings"

	"go.laravel.com/db"
)

// quoteIdent safely quotes a PostgreSQL identifier by escaping any embedded
// double quotes (" -> "") and wrapping the result in double quotes.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// dialectOf maps a go.laravel.com connection to the Asaka SQL dialect it speaks.
func dialectOf(conn *db.DB) Dialect {
	switch conn.Dialect() {
	case db.MySQL, db.MariaDB:
		return DialectMySQL
	case db.SQLite:
		return DialectSQLite
	}
	return DialectPostgres
}

// insertReturningID runs an INSERT written for PostgreSQL ($n placeholders, no
// RETURNING clause) and returns the new row's id. PostgreSQL and SQLite use
// RETURNING "id"; MySQL has no RETURNING, so it reads LastInsertId instead.
func insertReturningID(ctx context.Context, conn *db.DB, d Dialect, insertSQL string, args ...any) (int64, error) {
	if !d.SupportsReturning() {
		q, a := d.RewriteSQLWithArgs(insertSQL, args...)
		res, err := conn.ExecContext(ctx, q, a...)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	q, a := d.RewriteSQLWithArgs(insertSQL+` RETURNING "id"`, args...)
	var id int64
	err := conn.QueryRowContext(ctx, q, a...).Scan(&id)
	return id, err
}

// neutralizeCSVCell prevents CSV formula injection by prefixing values that
// begin with spreadsheet formula trigger characters (even after leading spaces/newlines)
// with a single quote.
func neutralizeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + s
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if trimmed != "" {
		switch trimmed[0] {
		case '=', '+', '-', '@':
			return "'" + s
		}
	}
	return s
}
