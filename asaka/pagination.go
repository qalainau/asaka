package asaka

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"go.laravel.com/db"
)

// PaginationMode controls how resource index tables paginate records.
type PaginationMode string

const (
	// PaginationOffset uses classic LIMIT/OFFSET with a total COUNT(*) query (default).
	PaginationOffset PaginationMode = "offset"
	// PaginationSimple skips COUNT(*) and fetches LIMIT+1 rows for Next/Prev navigation.
	PaginationSimple PaginationMode = "simple"
	// PaginationCursor uses O(log N) keyset/cursor pagination without COUNT(*) or OFFSET.
	PaginationCursor PaginationMode = "cursor"
)

// Normalized returns the canonical PaginationMode, defaulting to PaginationOffset.
func (m PaginationMode) Normalized() PaginationMode {
	switch strings.ToLower(strings.TrimSpace(string(m))) {
	case string(PaginationSimple):
		return PaginationSimple
	case string(PaginationCursor):
		return PaginationCursor
	default:
		return PaginationOffset
	}
}

type cursorToken struct {
	Sort  string `json:"s"`
	Dir   string `json:"d"`
	Value any    `json:"v"`
	ID    any    `json:"i"`
	Back  bool   `json:"b,omitempty"`
}

func encodeCursor(tok cursorToken) string {
	b, err := json.Marshal(tok)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(raw string) (cursorToken, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return cursorToken{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursorToken{}, false
	}
	var tok cursorToken
	if err := json.Unmarshal(b, &tok); err != nil {
		return cursorToken{}, false
	}
	if tok.Sort == "" || tok.ID == nil {
		return cursorToken{}, false
	}
	return tok, true
}

// buildCursorCondition constructs a portable keyset WHERE clause for (sortExpr, idExpr)
// that works identically on PostgreSQL, SQLite, and MySQL.
func buildCursorCondition(sortCol, sortExpr, idExpr, dir string, back bool, val, id any, argIdx int) (string, []any, int) {
	return buildCursorConditionFor(true, sortCol, sortExpr, idExpr, dir, back, val, id, argIdx)
}

// buildCursorConditionFor is buildCursorCondition for a sort expression that
// may be NULL (nullable) or never is: the second has no IS NULL in it, so an
// index on the column can serve the page.
func buildCursorConditionFor(nullable bool, sortCol, sortExpr, idExpr, dir string, back bool, val, id any, argIdx int) (string, []any, int) {
	isDesc := strings.EqualFold(dir, "desc")
	// Going backwards inverts the comparison direction for both sort and tie-breaker.
	cmpOp := ">"
	if isDesc {
		cmpOp = "<"
	}
	tieOp := "<"
	if back {
		if cmpOp == "<" {
			cmpOp = ">"
		} else {
			cmpOp = "<"
		}
		tieOp = ">"
	}

	if sortCol == "id" {
		return fmt.Sprintf(`%s %s $%d`, idExpr, cmpOp, argIdx), []any{id}, argIdx + 1
	}

	// The pages put the NULLs last on every dialect (see nullsLast), so a NULL key
	// is after every value going forward and before them going back.
	if val == nil {
		if back {
			return fmt.Sprintf(`(%s IS NOT NULL OR (%s IS NULL AND %s %s $%d))`, sortExpr, sortExpr, idExpr, tieOp, argIdx), []any{id}, argIdx + 1
		}
		return fmt.Sprintf(`(%s IS NULL AND %s %s $%d)`, sortExpr, idExpr, tieOp, argIdx), []any{id}, argIdx + 1
	}

	clause := fmt.Sprintf(`(%s %s $%d OR (%s = $%d AND %s %s $%d)`,
		sortExpr, cmpOp, argIdx,
		sortExpr, argIdx+1,
		idExpr, tieOp, argIdx+2,
	)
	if !back && nullable {
		clause += fmt.Sprintf(` OR %s IS NULL`, sortExpr)
	}
	clause += ")"
	if !nullable {
		// The same bound, without the OR: the planner can start an index scan at the value.
		clause = fmt.Sprintf(`(%s %s= $%d AND %s)`, sortExpr, cmpOp, argIdx, clause)
	}
	return clause, []any{val, val, id}, argIdx + 3
}

// nullsLast is the ORDER BY term that puts the NULLs of expr last, whatever
// the dialect's own order is (MySQL puts them first).
func nullsLast(expr string) string { return "(" + expr + " IS NULL), " }

func invertSortDir(dir string) string {
	if strings.EqualFold(dir, "asc") {
		return "DESC"
	}
	return "ASC"
}

func reverseRows(rows []map[string]any) {
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
}

// sortColumnNullable says whether the column of a cursor sort can hold NULL. A
// Model says it by the type of the Go field; otherwise the database catalog is
// read once and kept for the life of the panel. A catalog that cannot be read
// (or has no such column) says nullable, which only costs the index, and that
// answer is kept too.
func (p *Panel) sortColumnNullable(ctx context.Context, conn *db.DB, res *Resource, col string) bool {
	if res.Model != nil && res.Model.hasColumn(col) {
		return res.Model.nullable(col)
	}
	key := res.Table + "\x00" + col
	if v, ok := p.nullableColumns.Load(key); ok {
		return v.(bool)
	}
	var q string
	switch p.Dialect.Normalized() {
	case DialectSQLite:
		q = `SELECT CASE WHEN "notnull" = 0 THEN 1 ELSE 0 END FROM pragma_table_info($1) WHERE name = $2`
	case DialectMySQL:
		q = `SELECT CASE WHEN is_nullable = 'YES' THEN 1 ELSE 0 END FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = $1 AND column_name = $2`
	default:
		q = `SELECT CASE WHEN is_nullable = 'YES' THEN 1 ELSE 0 END FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`
	}
	q, args := p.Dialect.RewriteSQLWithArgs(q, res.Table, col)
	var nullable int
	if err := conn.QueryRowContext(ctx, q, args...).Scan(&nullable); err != nil {
		// No row, or no catalog to read: nullable, and kept, so the catalog is not asked again.
		p.nullableColumns.Store(key, true)
		return true
	}
	p.nullableColumns.Store(key, nullable != 0)
	return nullable != 0
}
