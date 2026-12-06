package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
)

// emptyGroupKey names the group of rows that have no value (NULL or "") in the
// grouped column. The list page keys its groups the same way.
const emptyGroupKey = "__empty__"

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
	hasNull := false
	for _, row := range pageRows {
		v, shown := row[group]
		if !shown {
			// The page cannot tell which group a row is in without the column.
			return out, nil
		}
		if v == nil {
			hasNull = true
			continue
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
	if hasNull {
		in = append(in, fmt.Sprintf(`base."%s" IS NULL`, group))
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
		switch strings.ToLower(c.Summarize) {
		case "sum":
			add(fmt.Sprintf(`COALESCE(SUM(%s), 0)::float8`, col), c.Name, "sum")
		case "avg":
			// An average of two rows of one group (NULL and "" are one group) is told from sum and count.
			add(fmt.Sprintf(`COALESCE(SUM(%s), 0)::float8`, col), c.Name, "avg_sum")
			add(fmt.Sprintf(`COUNT(%s)::float8`, col), c.Name, "avg_n")
		case "count":
			add(fmt.Sprintf(`COUNT(%s)::float8`, col), c.Name, "count")
		case "range":
			add(fmt.Sprintf(`COALESCE(MIN(%s), 0)::float8`, col), c.Name, "min")
			add(fmt.Sprintf(`COALESCE(MAX(%s), 0)::float8`, col), c.Name, "max")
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
		hasRange map[string]bool
		avgSums  map[string]float64
	}
	groups := map[string]*acc{}
	var order []string
	for _, row := range rows {
		key := groupKey(row["__g"])
		a := groups[key]
		if a == nil {
			a = &acc{sums: map[string]float64{}, ns: map[string]float64{}, min: map[string]float64{}, max: map[string]float64{}, hasRange: map[string]bool{}, avgSums: map[string]float64{}}
			groups[key] = a
			order = append(order, key)
		}
		a.count += numberOf(row["__n"])
		for i, t := range targets {
			n := numberOf(row[fmt.Sprintf("__a%d", i)])
			switch t.kind {
			case "sum", "count":
				a.sums[t.col] += n
			case "avg_sum":
				a.avgSums[t.col] += n
			case "avg_n":
				a.ns[t.col] += n
			case "min":
				if !a.hasRange[t.col] || n < a.min[t.col] {
					a.min[t.col] = n
				}
			case "max":
				if !a.hasRange[t.col] || n > a.max[t.col] {
					a.max[t.col] = n
				}
				a.hasRange[t.col] = true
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
				ranges[t.col] = map[string]float64{"min": a.min[t.col], "max": a.max[t.col]}
			}
		}
		out[key] = map[string]any{"count": a.count, "values": values, "ranges": ranges}
	}
	return out, nil
}
