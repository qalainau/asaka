package asaka

import (
	"fmt"
	"regexp"
	"strings"
)

// Dialect identifies the SQL database dialect used by an Asaka panel.
type Dialect string

const (
	// DialectPostgres targets PostgreSQL (the default production dialect).
	DialectPostgres Dialect = "postgres"
	// DialectSQLite targets SQLite for zero-setup local development and testing.
	DialectSQLite Dialect = "sqlite"
	// DialectMySQL targets MySQL 8+ and MariaDB.
	DialectMySQL Dialect = "mysql"
)

// Normalized returns the canonical Dialect value, defaulting to DialectPostgres.
func (d Dialect) Normalized() Dialect {
	switch strings.ToLower(strings.TrimSpace(string(d))) {
	case string(DialectSQLite), "sqlite3":
		return DialectSQLite
	case string(DialectMySQL), "mariadb":
		return DialectMySQL
	default:
		return DialectPostgres
	}
}

// IsSQLite reports whether the dialect resolves to SQLite.
func (d Dialect) IsSQLite() bool {
	return d.Normalized() == DialectSQLite
}

// IsMySQL reports whether the dialect resolves to MySQL / MariaDB.
func (d Dialect) IsMySQL() bool {
	return d.Normalized() == DialectMySQL
}

// QuoteIdent quotes a SQL identifier using backticks for MySQL and double quotes otherwise.
func (d Dialect) QuoteIdent(ident string) string {
	if d.IsMySQL() {
		return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

// Placeholder returns a positional parameter placeholder ($n for Postgres/SQLite, ? for MySQL).
func (d Dialect) Placeholder(index int) string {
	if d.IsMySQL() {
		return "?"
	}
	return fmt.Sprintf("$%d", index)
}

// escapeLike makes user input literal inside a LIKE pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// ILIKE returns a dialect-appropriate case-insensitive pattern match expression.
func (d Dialect) ILIKE(expr, placeholder string) string {
	switch d.Normalized() {
	case DialectSQLite:
		return fmt.Sprintf("LOWER(CAST(%s AS TEXT)) LIKE LOWER(%s) ESCAPE '\\'", expr, placeholder)
	case DialectMySQL:
		return fmt.Sprintf("LOWER(CAST(%s AS CHAR)) LIKE LOWER(%s) ESCAPE '\\\\'", expr, placeholder)
	default:
		return fmt.Sprintf("CAST(%s AS TEXT) ILIKE %s ESCAPE '\\'", expr, placeholder)
	}
}

// OrderNullsLast sorts a nullable expression with NULL values after all others.
func (d Dialect) OrderNullsLast(expr, dir string) string {
	if d.IsMySQL() {
		return nullsLast(expr) + expr + " " + dir
	}
	return expr + " " + dir + " NULLS LAST"
}

// CastFloat casts expr to a 64-bit floating-point value for the dialect.
func (d Dialect) CastFloat(expr string) string {
	switch d.Normalized() {
	case DialectSQLite:
		return fmt.Sprintf("CAST(%s AS REAL)", expr)
	case DialectMySQL:
		return fmt.Sprintf("CAST(%s AS DOUBLE)", expr)
	default:
		return fmt.Sprintf("(%s)::float8", expr)
	}
}

// CastText casts expr to a text value for the dialect.
func (d Dialect) CastText(expr string) string {
	switch d.Normalized() {
	case DialectSQLite:
		return fmt.Sprintf("CAST(%s AS TEXT)", expr)
	case DialectMySQL:
		return fmt.Sprintf("CAST(%s AS CHAR)", expr)
	default:
		return fmt.Sprintf("(%s)::text", expr)
	}
}

// NowExpr returns the current-timestamp SQL expression for the dialect.
func (d Dialect) NowExpr() string {
	if d.IsSQLite() {
		return "CURRENT_TIMESTAMP"
	}
	return "NOW()"
}

// SupportsUnnest reports whether the dialect supports PostgreSQL's unnest().
func (d Dialect) SupportsUnnest() bool {
	return d.Normalized() == DialectPostgres
}

// SupportsToRegclass reports whether the dialect supports PostgreSQL's to_regclass().
func (d Dialect) SupportsToRegclass() bool {
	return d.Normalized() == DialectPostgres
}

// SupportsReturning reports whether INSERT ... RETURNING id is supported.
func (d Dialect) SupportsReturning() bool {
	return !d.IsMySQL()
}

var (
	reBigSerialPK = regexp.MustCompile(`(?i)\bBIGSERIAL\s+PRIMARY\s+KEY\b`)
	reNowCall     = regexp.MustCompile(`(?i)\bNOW\s*\(\s*\)`)
	reTimestamptz = regexp.MustCompile(`(?i)\bTIMESTAMPTZ\b`)
	reJSONB       = regexp.MustCompile(`(?i)\bJSONB\b`)
	reILIKE       = regexp.MustCompile(`(?i)\bILIKE\b`)
	reAsText      = regexp.MustCompile(`(?i)\bAS\s+TEXT\b`)
	reNullsOrder  = regexp.MustCompile(`(?i)\s+NULLS\s+(?:LAST|FIRST)\b`)
)

// RewriteSQL translates common PostgreSQL DDL/DML/query constructs to the
// target dialect (SQLite or MySQL). For DialectPostgres it returns pgSQL
// unchanged with zero overhead.
func (d Dialect) RewriteSQL(pgSQL string) string {
	if pgSQL == "" {
		return pgSQL
	}
	switch d.Normalized() {
	case DialectSQLite:
		// Pass 1: rewrite ::jsonb, ::text, and ::float8 casts outside quoted literals.
		out := rewriteCasts(pgSQL, "TEXT", "REAL", false)
		// Pass 2: rewrite PostgreSQL keywords/functions outside single- and double-quoted segments.
		return rewriteUnquotedSegments(out, false, func(seg string) string {
			seg = reBigSerialPK.ReplaceAllString(seg, "INTEGER PRIMARY KEY AUTOINCREMENT")
			seg = reNowCall.ReplaceAllString(seg, "CURRENT_TIMESTAMP")
			seg = reTimestamptz.ReplaceAllString(seg, "DATETIME")
			seg = reJSONB.ReplaceAllString(seg, "TEXT")
			seg = reILIKE.ReplaceAllString(seg, "LIKE")
			return seg
		})
	case DialectMySQL:
		out, _ := d.RewriteSQLWithArgs(pgSQL)
		return out
	default:
		return pgSQL
	}
}

// RewriteSQLWithArgs translates PostgreSQL SQL and positional ($1, $2, ...)
// arguments into dialect-compatible SQL and argument slices. For DialectMySQL,
// double-quoted identifiers become backticks and $N placeholders become ? with
// arguments reordered/duplicated to match each placeholder occurrence.
func (d Dialect) RewriteSQLWithArgs(pgSQL string, args ...any) (string, []any) {
	if pgSQL == "" || d.Normalized() == DialectPostgres {
		return pgSQL, args
	}
	if d.IsSQLite() {
		return d.RewriteSQL(pgSQL), args
	}

	// DialectMySQL:
	// Pass 1: rewrite ::jsonb, ::text, and ::float8 casts.
	out := rewriteCasts(pgSQL, "CHAR", "DOUBLE", true)
	// Pass 2: rewrite PostgreSQL keywords/types/NULLS LAST outside quoted literals.
	out = rewriteUnquotedSegments(out, true, func(seg string) string {
		seg = reBigSerialPK.ReplaceAllString(seg, "BIGINT AUTO_INCREMENT PRIMARY KEY")
		seg = reTimestamptz.ReplaceAllString(seg, "DATETIME(6)")
		seg = reJSONB.ReplaceAllString(seg, "JSON")
		seg = reAsText.ReplaceAllString(seg, "AS CHAR")
		seg = reILIKE.ReplaceAllString(seg, "LIKE")
		seg = reNullsOrder.ReplaceAllString(seg, "")
		return seg
	})
	// Pass 3: convert double-quoted identifiers to backticks and $N placeholders to ?.
	return rewriteMySQLQuotesAndParams(out, args)
}

func rewriteMySQLQuotesAndParams(sql string, args []any) (string, []any) {
	var b strings.Builder
	b.Grow(len(sql))

	var outArgs []any
	hasArgs := len(args) > 0
	inSingle := false
	inDouble := false

	for i := 0; i < len(sql); {
		ch := sql[i]

		if inSingle {
			b.WriteByte(ch)
			i++
			if ch == '\\' && i < len(sql) {
				// MySQL takes a backslash as the escape of the next character.
				b.WriteByte(sql[i])
				i++
				continue
			}
			if ch == '\'' {
				if i < len(sql) && sql[i] == '\'' {
					b.WriteByte(sql[i])
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}

		if inDouble {
			if ch == '"' {
				if i+1 < len(sql) && sql[i+1] == '"' {
					b.WriteByte('"')
					i += 2
					continue
				}
				b.WriteByte('`')
				inDouble = false
				i++
				continue
			}
			if ch == '`' {
				b.WriteString("``")
			} else {
				b.WriteByte(ch)
			}
			i++
			continue
		}

		if ch == '\'' {
			inSingle = true
			b.WriteByte(ch)
			i++
			continue
		}
		if ch == '"' {
			inDouble = true
			b.WriteByte('`')
			i++
			continue
		}
		if ch == '$' && i+1 < len(sql) && sql[i+1] >= '1' && sql[i+1] <= '9' {
			j := i + 1
			n := 0
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				n = n*10 + int(sql[j]-'0')
				j++
			}
			b.WriteByte('?')
			if hasArgs && n >= 1 && n <= len(args) {
				outArgs = append(outArgs, args[n-1])
			}
			i = j
			continue
		}

		b.WriteByte(ch)
		i++
	}

	if !hasArgs {
		return b.String(), args
	}
	return b.String(), outArgs
}

// rewriteCasts rewrites PostgreSQL ::jsonb, ::text, and ::float8 casts
// that appear outside single-quoted string literals and double-quoted identifiers.
func rewriteCasts(sql, textType, floatType string, backslash bool) string {
	var b strings.Builder
	b.Grow(len(sql))

	inSingle := false
	inDouble := false

	for i := 0; i < len(sql); {
		ch := sql[i]

		if inSingle {
			b.WriteByte(ch)
			i++
			if backslash && ch == '\\' && i < len(sql) {
				b.WriteByte(sql[i])
				i++
				continue
			}
			if ch == '\'' {
				if i < len(sql) && sql[i] == '\'' {
					b.WriteByte(sql[i])
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}

		if inDouble {
			b.WriteByte(ch)
			i++
			if ch == '"' {
				if i < len(sql) && sql[i] == '"' {
					b.WriteByte(sql[i])
					i++
				} else {
					inDouble = false
				}
			}
			continue
		}

		if ch == '\'' {
			inSingle = true
			b.WriteByte(ch)
			i++
			continue
		}
		if ch == '"' {
			inDouble = true
			b.WriteByte(ch)
			i++
			continue
		}

		if ch == ':' && i+1 < len(sql) && sql[i+1] == ':' {
			castType, endIdx := matchCastType(sql, i+2)
			switch castType {
			case "jsonb":
				// SQLite stores JSON as TEXT; strip ::jsonb (keeps DEFAULT '[]' valid).
				i = endIdx
				continue
			case "text":
				if rewritePrecedingExpr(&b, textType) {
					i = endIdx
					continue
				}
			case "float8":
				if rewritePrecedingExpr(&b, floatType) {
					i = endIdx
					continue
				}
			}
		}

		b.WriteByte(ch)
		i++
	}

	return b.String()
}

// matchCastType checks whether sql[start:] begins with a supported PostgreSQL
// cast type name (terminated by a non-identifier character) and returns the
// lowercased type name along with the index immediately following it.
func matchCastType(sql string, start int) (string, int) {
	end := start
	for end < len(sql) && isIdentChar(sql[end]) {
		end++
	}
	if end == start {
		return "", start
	}
	name := strings.ToLower(sql[start:end])
	switch name {
	case "jsonb", "text", "float8":
		return name, end
	default:
		return "", start
	}
}

// rewritePrecedingExpr wraps the SQL expression immediately at the end of b
// in CAST(<expr> AS <targetType>).
func rewritePrecedingExpr(b *strings.Builder, targetType string) bool {
	s := b.String()
	exprStart := findPrecedingExprStart(s)
	if exprStart < 0 || exprStart >= len(s) {
		return false
	}
	prefix := s[:exprStart]
	expr := strings.TrimSpace(s[exprStart:])
	if expr == "" {
		return false
	}
	b.Reset()
	b.WriteString(prefix)
	b.WriteString("CAST(")
	b.WriteString(expr)
	b.WriteString(" AS ")
	b.WriteString(targetType)
	b.WriteByte(')')
	return true
}

// findPrecedingExprStart finds the starting byte index of the SQL expression
// immediately preceding the end of s (e.g., an identifier, qualified column,
// quoted literal, parameter placeholder, or parenthesized/function call).
func findPrecedingExprStart(s string) int {
	i := len(s) - 1
	for i >= 0 && (s[i] == ' ' || s[i] == '\t') {
		i--
	}
	if i < 0 {
		return -1
	}

	switch s[i] {
	case ')':
		depth := 0
		inSingle := false
		inDouble := false
		for i >= 0 {
			ch := s[i]
			if inSingle {
				if ch == '\'' {
					if i > 0 && s[i-1] == '\'' {
						i -= 2
						continue
					}
					inSingle = false
				}
				i--
				continue
			}
			if inDouble {
				if ch == '"' {
					if i > 0 && s[i-1] == '"' {
						i -= 2
						continue
					}
					inDouble = false
				}
				i--
				continue
			}
			switch ch {
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case ')':
				depth++
			case '(':
				depth--
				if depth == 0 {
					// Include any function name immediately preceding '('.
					j := i - 1
					for j >= 0 && (isIdentChar(s[j]) || s[j] == '.') {
						j--
					}
					return j + 1
				}
			}
			i--
		}
		return -1

	case '\'':
		i--
		for i >= 0 {
			if s[i] == '\'' {
				if i > 0 && s[i-1] == '\'' {
					i -= 2
					continue
				}
				return i
			}
			i--
		}
		return -1

	default:
		// Qualified identifier (e.g., base."col", "col", $1, col).
		return scanQualifiedIdentBackwards(s, i)
	}
}

func scanQualifiedIdentBackwards(s string, i int) int {
	for i >= 0 {
		if s[i] == '"' {
			i--
			for i >= 0 {
				if s[i] == '"' {
					if i > 0 && s[i-1] == '"' {
						i -= 2
						continue
					}
					break
				}
				i--
			}
			if i < 0 {
				return -1
			}
			// Check for a preceding qualifier separated by '.'.
			if i > 0 && s[i-1] == '.' {
				i -= 2
				continue
			}
			return i
		}
		if isIdentChar(s[i]) || s[i] == '$' {
			for i >= 0 && (isIdentChar(s[i]) || s[i] == '$') {
				i--
			}
			if i >= 0 && s[i] == '.' {
				i--
				continue
			}
			return i + 1
		}
		return i + 1
	}
	return 0
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '_'
}

// rewriteUnquotedSegments applies fn only to SQL text outside single-quoted
// string literals and double-quoted identifiers.
func rewriteUnquotedSegments(sql string, backslash bool, fn func(string) string) string {
	var b strings.Builder
	b.Grow(len(sql))

	segStart := 0
	inSingle := false
	inDouble := false

	for i := 0; i < len(sql); {
		ch := sql[i]

		if inSingle {
			i++
			if backslash && ch == '\\' && i < len(sql) {
				i++
				continue
			}
			if ch == '\'' {
				if i < len(sql) && sql[i] == '\'' {
					i++
				} else {
					inSingle = false
					b.WriteString(sql[segStart:i])
					segStart = i
				}
			}
			continue
		}

		if inDouble {
			i++
			if ch == '"' {
				if i < len(sql) && sql[i] == '"' {
					i++
				} else {
					inDouble = false
					b.WriteString(sql[segStart:i])
					segStart = i
				}
			}
			continue
		}

		if ch == '\'' || ch == '"' {
			if i > segStart {
				b.WriteString(fn(sql[segStart:i]))
			}
			segStart = i
			if ch == '\'' {
				inSingle = true
			} else {
				inDouble = true
			}
			i++
			continue
		}

		i++
	}

	if segStart < len(sql) {
		if inSingle || inDouble {
			b.WriteString(sql[segStart:])
		} else {
			b.WriteString(fn(sql[segStart:]))
		}
	}

	return b.String()
}
