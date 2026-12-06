package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
)

// emptyGroupKey names the group of rows that have no value (NULL or "") in the
// grouped column. The list page keys its groups the same way.
const emptyGroupKey = "__empty__"

// groupRawAlias names the grouped column as the database stores it, for the
// IN list of the group aggregates (the page shows a datetime as a date).
const groupRawAlias = "__graw"

// columnKind says what a column holds, as far as the group aggregates care.
type columnKind int

const (
	kindUnknown columnKind = iota
	kindNumber
	kindText
	kindOther
)

// unknownKindFor is how long a failed catalog lookup is remembered, so that a
// list does not query the catalog on every request for a column it cannot find.
const unknownKindFor = time.Minute

// columnKindEntry is a cached answer; until is zero for a column that was read.
type columnKindEntry struct {
	kind  columnKind
	until time.Time
}

// kindOfColumn reads the type of a column from the database catalog once and
// keeps the answer for the life of the panel. A catalog that cannot be read says
// kindUnknown, which is kept for a minute. A Table may name its schema
// ("tenant.orders"); a PostgreSQL table in another schema of the search_path is found too.
func (p *Panel) kindOfColumn(ctx context.Context, conn *db.DB, res *Resource, col string) columnKind {
	key := res.Table + "\x00" + col
	if v, ok := p.columnKinds.Load(key); ok {
		e := v.(columnKindEntry)
		if e.until.IsZero() || time.Now().Before(e.until) {
			return e.kind
		}
	}
	schema, table := "", res.Table
	if i := strings.Index(table, "."); i > 0 {
		schema, table = table[:i], table[i+1:]
	}
	var q string
	var args []any
	dialect := p.Dialect.Normalized()
	switch dialect {
	case DialectSQLite:
		q, args = `SELECT type FROM pragma_table_info($1) WHERE name = $2`, []any{res.Table, col}
	case DialectMySQL:
		q = `SELECT data_type FROM information_schema.columns WHERE table_schema = COALESCE(NULLIF($1, ''), DATABASE()) AND table_name = $2 AND column_name = $3`
		args = []any{schema, table, col}
	default:
		// to_regclass follows the search_path, as the list's own query does.
		reg := quoteIdent(res.Table)
		if schema != "" {
			reg = quoteIdent(schema) + "." + quoteIdent(table)
		}
		q = `SELECT c.data_type FROM information_schema.columns c
			JOIN pg_class r ON r.relname = c.table_name
			JOIN pg_namespace n ON n.oid = r.relnamespace AND n.nspname = c.table_schema
			WHERE r.oid = COALESCE(to_regclass($1::text), to_regclass($2::text)) AND c.column_name = $3`
		args = []any{reg, quoteIdent(res.Table), col}
	}
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	var typ string
	if err := conn.QueryRowContext(ctx, q, args...).Scan(&typ); err != nil {
		p.columnKinds.Store(key, columnKindEntry{kind: kindUnknown, until: time.Now().Add(unknownKindFor)})
		return kindUnknown
	}
	kind := classifyColumnType(dialect, typ)
	p.columnKinds.Store(key, columnKindEntry{kind: kind})
	return kind
}

func classifyColumnType(dialect Dialect, typ string) columnKind {
	t := strings.ToLower(strings.TrimSpace(typ))
	if dialect == DialectSQLite {
		// SQLite gives a column the affinity of its declared type: CHAR, CLOB and TEXT are text,
		// BLOB is no number, and anything else (INT, REAL, MONEY, NUMBER, BOOLEAN, no type) is NUMERIC or
		// INTEGER or REAL. DATE and TIME names are NUMERIC too, but what they hold is not a sum.
		switch {
		case strings.Contains(t, "char"), strings.Contains(t, "clob"), strings.Contains(t, "text"):
			return kindText
		case strings.Contains(t, "date"), strings.Contains(t, "time"), strings.Contains(t, "blob"):
			return kindOther
		}
		return kindNumber
	}
	switch t {
	case "smallint", "integer", "bigint", "int", "tinyint", "mediumint", "numeric", "decimal", "real", "float", "double", "double precision":
		return kindNumber
	case "text", "character varying", "character", "varchar", "char", "tinytext", "mediumtext", "longtext", "enum":
		return kindText
	}
	return kindOther
}

// groupKey is the key under which the page and group_summaries name a group:
// the text that the page makes of the value of its JSON.
func groupKey(v any) string {
	switch x := v.(type) {
	case nil:
		return emptyGroupKey
	case string:
		if x == "" {
			return emptyGroupKey
		}
		return x
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	if raw, err := json.Marshal(v); err == nil {
		return strings.Trim(string(raw), `"`)
	}
	return fmt.Sprint(v)
}

// numberOf reads a number that a driver returned as an int, a float, text or bytes.
func numberOf(v any) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		n, _ := strconv.ParseFloat(x, 64)
		return n
	case []byte:
		n, _ := strconv.ParseFloat(string(x), 64)
		return n
	}
	return 0
}

// groupSummaries counts and sums the groups that the page's rows belong to over
// every row that the list matches: the FROM, joins and WHERE are the ones of
// the list's count (tenant, Scope, label gates, search, filters, tab, trash),
// and the columns are the ones the user may see (res is the request's copy of
// the Resource). The result is keyed by groupKey:
//
//	{"1": {"count": 12, "values": {"amount": 300}, "ranges": {"qty": {"min": 1, "max": 9}}}}
func (p *Panel) groupSummaries(ctx context.Context, conn *db.DB, res *Resource, group string, pageRows []map[string]any, joinSQL, whereSQL string, whereArgs []any) (map[string]any, error) {
	out := map[string]any{}

	// The values of the group column on the page; an empty group is NULL and "" alike.
	args := append([]any{}, whereArgs...)
	var holders []string
	seen := map[string]bool{}
	hasEmpty := false
	for _, row := range pageRows {
		v, shown := row[group]
		if !shown {
			// The page cannot tell which group a row is in without the column.
			return out, nil
		}
		if s, ok := v.(string); v == nil || (ok && s == "") {
			hasEmpty = true
			continue
		}
		// What the database stores, when the page shows it in another form (a datetime as a date).
		if raw, ok := row[groupRawAlias].(string); ok {
			if _, isText := v.(string); isText {
				v = raw
			}
		}
		if seen[fmt.Sprint(v)] {
			continue
		}
		seen[fmt.Sprint(v)] = true
		args = append(args, v)
		holders = append(holders, fmt.Sprintf("$%d", len(args)))
	}
	var in []string
	if len(holders) > 0 {
		in = append(in, fmt.Sprintf(`base."%s" IN (%s)`, group, strings.Join(holders, ", ")))
	}
	if hasEmpty {
		empty := fmt.Sprintf(`base."%s" IS NULL`, group)
		// "" is compared only with a column of strings: a number or a date has no "".
		if p.kindOfColumn(ctx, conn, res, group) == kindText {
			empty = fmt.Sprintf(`(%s OR base."%s" = '')`, empty, group)
		}
		in = append(in, empty)
	}
	if len(in) == 0 {
		return out, nil
	}

	type target struct {
		col, kind string
	}
	exprs := []string{fmt.Sprintf(`base."%s" AS "__g"`, group), `COUNT(*) AS "__n"`}
	var targets []target
	add := func(expr, col, kind string) {
		alias := fmt.Sprintf("__a%d", len(targets))
		exprs = append(exprs, fmt.Sprintf(`%s AS "%s"`, expr, alias))
		targets = append(targets, target{col, kind})
	}
	for _, c := range res.Columns {
		col := fmt.Sprintf(`base."%s"`, c.Name)
		kind := strings.ToLower(c.Summarize)
		if kind == "sum" || kind == "avg" || kind == "range" {
			// A total or a range of text or dates is not a number; the catalog may not say, and then the query tries.
			if k := p.kindOfColumn(ctx, conn, res, c.Name); k == kindText || k == kindOther {
				continue
			}
		}
		switch kind {
		case "sum":
			add(fmt.Sprintf(`COALESCE(SUM(%s), 0)::float8`, col), c.Name, "sum")
		case "avg":
			// An average of two rows of one group (NULL and "" are one group) is told from sum and count.
			add(fmt.Sprintf(`COALESCE(SUM(%s), 0)::float8`, col), c.Name, "avg_sum")
			add(fmt.Sprintf(`COUNT(%s)::float8`, col), c.Name, "avg_n")
		case "count":
			add(fmt.Sprintf(`COUNT(%s)::float8`, col), c.Name, "count")
		case "range":
			// NULL when the group has no value, so that a merged group does not take 0 for a minimum.
			add(fmt.Sprintf(`MIN(%s)::float8`, col), c.Name, "min")
			add(fmt.Sprintf(`MAX(%s)::float8`, col), c.Name, "max")
		}
	}

	q, qArgs := p.Dialect.RewriteSQLWithArgs(
		fmt.Sprintf(`SELECT %s FROM "%s" AS base%s WHERE %s AND (%s) GROUP BY base."%s"`,
			strings.Join(exprs, ", "), res.Table, joinSQL, whereSQL, strings.Join(in, " OR "), group),
		args...,
	)
	rows, err := queryRowsAsMaps(ctx, conn, q, qArgs...)
	if err != nil {
		return nil, err
	}

	type acc struct {
		count    float64
		sums, ns map[string]float64
		min, max map[string]float64
		hasMin   map[string]bool
		hasMax   map[string]bool
		avgSums  map[string]float64
	}
	groups := map[string]*acc{}
	var order []string
	for _, row := range rows {
		key := groupKey(row["__g"])
		a := groups[key]
		if a == nil {
			a = &acc{sums: map[string]float64{}, ns: map[string]float64{}, min: map[string]float64{}, max: map[string]float64{}, hasMin: map[string]bool{}, hasMax: map[string]bool{}, avgSums: map[string]float64{}}
			groups[key] = a
			order = append(order, key)
		}
		a.count += numberOf(row["__n"])
		for i, t := range targets {
			cell := row[fmt.Sprintf("__a%d", i)]
			n := numberOf(cell)
			switch t.kind {
			case "sum", "count":
				a.sums[t.col] += n
			case "avg_sum":
				a.avgSums[t.col] += n
			case "avg_n":
				a.ns[t.col] += n
			case "min":
				if cell != nil && (!a.hasMin[t.col] || n < a.min[t.col]) {
					a.min[t.col], a.hasMin[t.col] = n, true
				}
			case "max":
				if cell != nil && (!a.hasMax[t.col] || n > a.max[t.col]) {
					a.max[t.col], a.hasMax[t.col] = n, true
				}
			}
		}
	}
	for _, key := range order {
		a := groups[key]
		values := map[string]float64{}
		ranges := map[string]map[string]float64{}
		for _, t := range targets {
			switch t.kind {
			case "sum", "count":
				values[t.col] = a.sums[t.col]
			case "avg_sum":
				if n := a.ns[t.col]; n > 0 {
					values[t.col] = a.avgSums[t.col] / n
				} else {
					values[t.col] = 0
				}
			case "max":
				if a.hasMin[t.col] && a.hasMax[t.col] {
					ranges[t.col] = map[string]float64{"min": a.min[t.col], "max": a.max[t.col]}
				}
			}
		}
		out[key] = map[string]any{"count": a.count, "values": values, "ranges": ranges}
	}
	return out, nil
}

// logGroupSummariesError keeps a failing aggregate from failing the list: the
// list is shown without the totals of its groups, as it is without its footer.
func logGroupSummariesError(ctx context.Context, res *Resource, err error) {
	slog.ErrorContext(ctx, "asaka: the group aggregates failed, so the list shows no totals for its groups", "resource", res.Slug, "error", err)
}
