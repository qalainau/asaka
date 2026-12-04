package asaka

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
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

	if val == nil {
		return fmt.Sprintf(`(%s IS NULL AND %s %s $%d)`, sortExpr, idExpr, tieOp, argIdx), []any{id}, argIdx + 1
	}

	clause := fmt.Sprintf(`(%s %s $%d OR (%s = $%d AND %s %s $%d))`,
		sortExpr, cmpOp, argIdx,
		sortExpr, argIdx+1,
		idExpr, tieOp, argIdx+2,
	)
	return clause, []any{val, val, id}, argIdx + 3
}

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
