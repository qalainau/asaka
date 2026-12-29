package asaka

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

type ResourceSchema struct {
	LiveValidation    bool           `json:"live_validation"`
	Slug              string         `json:"slug"`
	Label             string         `json:"label"`
	SingularLabel     string         `json:"singular_label"`
	Icon              string         `json:"icon"`
	Group             string         `json:"group"`
	Cluster           string         `json:"cluster,omitempty"`
	PaginationMode    string         `json:"pagination_mode,omitempty"`
	PageMode          string         `json:"page_mode,omitempty"`
	HasViewPage       bool           `json:"has_view_page,omitempty"`
	HasApproval       bool           `json:"has_approval,omitempty"`
	SoftDeletes       bool           `json:"soft_deletes,omitempty"`
	ReorderColumn     string         `json:"reorder_column,omitempty"`
	TableLayout       string         `json:"table_layout,omitempty"`
	PollIntervalSec   int            `json:"poll_interval_sec,omitempty"`
	Columns           []Column       `json:"columns"`
	Filters           []Filter       `json:"filters"`
	Tabs              []TableTab     `json:"tabs,omitempty"`
	Groups            []TableGroup   `json:"groups,omitempty"`
	Fields            []Field        `json:"fields"`
	FormSchema        []SchemaNode   `json:"form_schema,omitempty"`
	InfolistSchema    []InfolistNode `json:"infolist_schema,omitempty"`
	HeaderActions     []Action       `json:"header_actions,omitempty"`
	RowActions        []Action       `json:"row_actions,omitempty"`
	BulkActions       []Action       `json:"bulk_actions,omitempty"`
	Relations         []RelationTab  `json:"relations,omitempty"`
	DisablePresence   bool           `json:"disable_presence,omitempty"`
	DisableComments   bool           `json:"disable_comments,omitempty"`
	DisableLiveFields bool           `json:"disable_live_fields,omitempty"`
}

type relationJoin struct {
	alias    string
	table    string
	labelCol string
	fkCol    string
}

func (res *Resource) relationJoins() ([]relationJoin, map[string]relationJoin) {
	var joins []relationJoin
	byCol := make(map[string]relationJoin)
	for _, c := range res.Columns {
		if c.RelationTable != "" && c.RelationLabelCol != "" {
			if _, exists := byCol[c.Name]; exists {
				continue
			}
			rj := relationJoin{
				alias:    fmt.Sprintf("rel_%d", len(joins)),
				table:    c.RelationTable,
				labelCol: c.RelationLabelCol,
				fkCol:    c.Name,
			}
			joins = append(joins, rj)
			byCol[c.Name] = rj
		}
	}
	return joins, byCol
}

// buildJoinSQL joins the target tables of the relation columns. The gate of a
// column goes into its ON, so a label the user may not read is NULL. The
// arguments of the gates are the first of the query ($1...): the caller starts
// the WHERE after them, so the placeholders are in the order of the text.
func buildJoinSQL(d Dialect, joins []relationJoin, gates []labelGate) (string, []any) {
	if len(joins) == 0 {
		return "", nil
	}
	var args []any
	parts := make([]string, 0, len(joins))
	for _, j := range joins {
		on := fmt.Sprintf(`base."%s" = %s."id"`, j.fkCol, j.alias)
		for _, g := range gates {
			if g.FKCol == j.fkCol && g.SQL != "" {
				cond := strings.ReplaceAll(g.SQL, gateAlias+".", j.alias+".")
				on += " AND (" + rebaseSQLFor(d, cond, len(args)+1) + ")"
				args = append(args, g.Args...)
			}
		}
		parts = append(parts, fmt.Sprintf(`LEFT JOIN "%s" AS %s ON %s`, j.table, j.alias, on))
	}
	return " " + strings.Join(parts, " "), args
}

// listFilter is the WHERE of a list: the panel's tenant, the Resource's soft
// delete rule, its filters, the active tab and the search. handleIndex and a
// bulk "select all matching" build it the same way, so a bulk run reaches
// exactly the rows the list shows.
type listFilter struct {
	whereParts    []string
	args          []any
	argIdx        int
	search        string
	activeFilters map[string]string
	activeTab     string
}

// buildListFilter reads search, filter_*, and tab from q. Nothing in q can
// remove the tenant or the soft delete rule.
// joinArgs are the arguments of the join the query has (buildJoinSQL): they come first.
func (p *Panel) buildListFilter(ctx context.Context, res *Resource, q url.Values, joinMap map[string]relationJoin, joinArgs []any) listFilter {
	search := strings.TrimSpace(q.Get("search"))
	whereParts := []string{"1=1"}
	args := append([]any{}, joinArgs...)
	argIdx := len(args) + 1

	// Multi-tenant scoping
	whereParts, args, argIdx = p.appendReadWhere(ctx, res, "base", whereParts, args, argIdx)

	// Whitelist filters (select, date_range, number_range, ternary, custom, trashed)
	activeFilters, whereParts, args, argIdx := buildFilterWhereFor(p.Dialect, res, q, whereParts, args, argIdx)

	// Active List Page Tab
	activeTab := strings.TrimSpace(q.Get("tab"))
	if activeTab != "" {
		for _, tab := range res.Tabs {
			if tab.Key == activeTab && strings.TrimSpace(tab.WhereSQL) != "" {
				rebased := rebaseSQLFor(p.Dialect, tab.WhereSQL, argIdx)
				whereParts = append(whereParts, "("+rebased+")")
				args = append(args, tab.WhereArgs...)
				argIdx += len(tab.WhereArgs)
				break
			}
		}
	}

	// Search across searchable columns (PostgreSQL ILIKE)
	if search != "" {
		var searchCols []string
		for _, c := range res.Columns {
			if c.Searchable {
				if rj, ok := joinMap[c.Name]; ok {
					searchCols = append(searchCols, p.Dialect.ILIKE(fmt.Sprintf("%s.%s", rj.alias, quoteIdent(rj.labelCol)), fmt.Sprintf("$%d", argIdx)))
				} else {
					searchCols = append(searchCols, p.Dialect.ILIKE("base."+quoteIdent(c.Name), fmt.Sprintf("$%d", argIdx)))
				}
			}
		}
		if len(searchCols) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchCols, " OR ")+")")
			args = append(args, "%"+escapeLike(search)+"%")
			argIdx++
		}
	}
	return listFilter{whereParts: whereParts, args: args, argIdx: argIdx, search: search, activeFilters: activeFilters, activeTab: activeTab}
}

func (p *Panel) handleIndex(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	var views []savedView
	var activeView *savedView
	if p.savedViews.Enabled && !isAPI(r) {
		// The list still opens when the views cannot be read; the menu is empty.
		views, _ = p.listSavedViews(r, res)
		for i := range views {
			v := &views[i]
			if !isAPI(r) && r.Method == http.MethodGet && r.URL.RawQuery == "" && v.Mine && v.IsDefault {
				return web.Redirect(v.URL).WithStatus(http.StatusFound)
			}
			if strconv.FormatInt(v.ID, 10) == r.URL.Query().Get("view") {
				activeView = v
			}
		}
	}

	started := time.Now()
	sortCol := r.URL.Query().Get("sort")
	sortDir := strings.ToLower(r.URL.Query().Get("dir"))
	page, pageErr := strconv.Atoi(r.URL.Query().Get("page"))
	if pageErr != nil && r.URL.Query().Get("page") != "" {
		if isAPI(r) {
			message := "Page must be a number."
			if errors.Is(pageErr, strconv.ErrRange) {
				message = "Page must be at most 1000000."
			}
			return web.JSON(map[string]any{"errors": map[string]string{"page": message}}).WithStatus(422)
		}
		page = 1
	}
	if page > 1_000_000 {
		if isAPI(r) {
			return web.JSON(map[string]any{"errors": map[string]string{"page": "Page must be at most 1000000."}}).WithStatus(422)
		}
		page = 1_000_000
	}
	if page < 1 {
		if isAPI(r) && r.URL.Query().Get("page") != "" {
			return web.JSON(map[string]any{"errors": map[string]string{"page": "Page must be at least 1."}}).WithStatus(422)
		}
		page = 1
	}
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	switch perPage {
	case 25, 100, 500, 1000:
	default:
		perPage = res.PerPage
		if perPage <= 0 {
			perPage = 25
		}
	}

	if isAPI(r) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if n <= 0 {
			n, _ = strconv.Atoi(r.URL.Query().Get("per_page"))
		}
		if n <= 0 {
			n = res.PerPage
		}
		if n <= 0 {
			n = 25
		}
		perPage = min(n, 100)
	}
	// Whitelist sort column
	validSort := res.DefaultSort
	if sortCol == "id" {
		validSort = "id"
	} else {
		for _, c := range res.Columns {
			if c.Sortable && c.Name == sortCol {
				validSort = c.Name
				break
			}
		}
	}
	if sortDir != "asc" && sortDir != "desc" {
		sortDir = res.DefaultDir
	}

	joins, joinMap := res.relationJoins()
	joinSQL, joinArgs := p.joinSQLFor(r, res, joins)

	// The filters of the list are the ones a bulk "select all matching" reads again.
	lf := p.buildListFilter(r, res, r.URL.Query(), joinMap, joinArgs)
	search, activeFilters, activeTab := lf.search, lf.activeFilters, lf.activeTab
	whereParts, args, argIdx := lf.whereParts, lf.args, lf.argIdx

	// Active Table Grouping
	activeGroup := strings.TrimSpace(r.URL.Query().Get("group"))
	validGroup := ""
	for _, g := range res.Groups {
		if g.Column == activeGroup {
			validGroup = g.Column
			break
		}
	}

	whereSQL := strings.Join(whereParts, " AND ")
	conn := db.From(r)
	qctx, cancel := p.queryCtx(r)
	defer cancel()

	pagMode := res.PaginationMode.Normalized()
	// The count and the summaries join the targets of the relations only when the search reads their labels.
	countJoinSQL, countWhereSQL, countBaseArgs := joinSQL, whereSQL, args
	if search == "" {
		plain := p.buildListFilter(r, res, r.URL.Query(), joinMap, nil)
		countJoinSQL, countWhereSQL, countBaseArgs = "", strings.Join(plain.whereParts, " AND "), plain.args
	}

	var total int64 = -1
	if pagMode == PaginationOffset {
		countSQL, countArgs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(`SELECT COUNT(*) FROM "%s" AS base%s WHERE %s`, res.Table, countJoinSQL, countWhereSQL),
			countBaseArgs...,
		)
		if err := conn.QueryRowContext(qctx, countSQL, countArgs...).Scan(&total); err != nil {
			return web.Fail(err)
		}
	}

	// Compute filtered column summaries (SUM / AVG / COUNT / RANGE) in PostgreSQL
	summaries := make(map[string]any)
	// summaryDetails gives a range as numbers, for a page that writes it in its language.
	summaryDetails := make(map[string]map[string]float64)
	var sumExprs []string
	type sumTarget struct {
		col  string
		kind string
	}
	var sumTargets []sumTarget
	for _, c := range res.Columns {
		switch strings.ToLower(c.Summarize) {
		case "sum":
			sumExprs = append(sumExprs, p.Dialect.CastFloat(fmt.Sprintf(`COALESCE(SUM(base."%s"), 0)`, c.Name)))
			sumTargets = append(sumTargets, sumTarget{col: c.Name, kind: "float"})
		case "avg":
			sumExprs = append(sumExprs, p.Dialect.CastFloat(fmt.Sprintf(`COALESCE(AVG(base."%s"), 0)`, c.Name)))
			sumTargets = append(sumTargets, sumTarget{col: c.Name, kind: "float"})
		case "count":
			sumExprs = append(sumExprs, p.Dialect.CastFloat(fmt.Sprintf(`COUNT(base."%s")`, c.Name)))
			sumTargets = append(sumTargets, sumTarget{col: c.Name, kind: "float"})
		case "range":
			sumExprs = append(sumExprs, p.Dialect.CastFloat(fmt.Sprintf(`COALESCE(MIN(base."%s"), 0)`, c.Name)))
			sumTargets = append(sumTargets, sumTarget{col: c.Name + "__min", kind: "range_min"})
			sumExprs = append(sumExprs, p.Dialect.CastFloat(fmt.Sprintf(`COALESCE(MAX(base."%s"), 0)`, c.Name)))
			sumTargets = append(sumTargets, sumTarget{col: c.Name + "__max", kind: "range_max"})
		}
	}
	if len(sumExprs) > 0 {
		sumSQL, sumArgs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(`SELECT %s FROM "%s" AS base%s WHERE %s`, strings.Join(sumExprs, ", "), res.Table, countJoinSQL, countWhereSQL),
			countBaseArgs...,
		)
		vals := make([]float64, len(sumTargets))
		ptrs := make([]any, len(sumTargets))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := conn.QueryRowContext(qctx, sumSQL, sumArgs...).Scan(ptrs...); err == nil {
			rangeMins := map[string]float64{}
			for i, t := range sumTargets {
				switch t.kind {
				case "range_min":
					colName := strings.TrimSuffix(t.col, "__min")
					rangeMins[colName] = vals[i]
				case "range_max":
					colName := strings.TrimSuffix(t.col, "__max")
					summaries[colName] = fmt.Sprintf("%.0f – %.0f", rangeMins[colName], vals[i])
					summaryDetails[colName] = map[string]float64{"min": rangeMins[colName], "max": vals[i]}
				default:
					summaries[t.col] = vals[i]
				}
			}
		}
	}

	selectCols := res.selectColumnsForPolicy(joins)
	if isAPI(r) {
		var err error
		selectCols, err = p.apiSelectColumns(r, res, selectCols)
		if err != nil {
			return web.Fail(err)
		}
	}
	if validGroup != "" && pagMode != PaginationCursor && p.Dialect.Normalized() == DialectSQLite {
		// SQLite hands a datetime back as a time, and the page shows it as a date: the IN list of the group aggregates needs the stored text.
		selectCols = append(selectCols, fmt.Sprintf(`CAST(base."%s" AS TEXT) AS "%s"`, validGroup, groupRawAlias))
	}
	sortExpr := fmt.Sprintf(`base."%s"`, validSort)
	orderExpr := fmt.Sprintf(`base."%s" %s, base."id" DESC`, validSort, strings.ToUpper(sortDir))
	if rj, ok := joinMap[validSort]; ok {
		sortExpr = fmt.Sprintf(`%s."%s"`, rj.alias, rj.labelCol)
		orderExpr = p.Dialect.OrderNullsLast(sortExpr, strings.ToUpper(sortDir)) + `, base."id" DESC`
	}
	if validGroup != "" {
		orderExpr = p.Dialect.OrderNullsLast("base."+quoteIdent(validGroup), "ASC") + ", " + orderExpr
	}

	var (
		rows        []map[string]any
		err         error
		hasNext     bool
		hasPrev     bool
		nextCursor  string
		prevCursor  string
		executedSQL string
		queryMs     float64
		cursorRaw   = strings.TrimSpace(r.URL.Query().Get("cursor"))
	)

	switch pagMode {
	case PaginationCursor:
		sortNullable := false
		// A row with no label sorts as '' on every dialect, in the ORDER BY and in the cursor alike.
		if rj, ok := joinMap[validSort]; ok {
			sortExpr = fmt.Sprintf(`COALESCE(%s."%s", '')`, rj.alias, rj.labelCol)
			orderExpr = fmt.Sprintf(`%s %s, base."id" DESC`, sortExpr, strings.ToUpper(sortDir))
			if validGroup != "" {
				orderExpr = p.Dialect.OrderNullsLast("base."+quoteIdent(validGroup), "ASC") + ", " + orderExpr
			}
		} else if validSort != "id" && p.sortColumnNullable(qctx, conn, res, validSort) {
			// The NULLs come last on every dialect, as the cursor of the next page expects.
			// A column that cannot hold NULL has no such term, so an index can serve the page.
			sortNullable = true
			orderExpr = fmt.Sprintf(`%sbase."%s" %s, base."id" DESC`, nullsLast(sortExpr), validSort, strings.ToUpper(sortDir))
			if validGroup != "" {
				orderExpr = p.Dialect.OrderNullsLast("base."+quoteIdent(validGroup), "ASC") + ", " + orderExpr
			}
		}
		if isAPI(r) {
			// Preserve database precision for cursor boundaries without changing the
			// record values supplied to application callbacks.
			selectCols = append(selectCols, p.Dialect.CastText(sortExpr)+` AS "__asaka_cursor_value"`)
		}
		queryWhereParts := append([]string{}, whereParts...)
		queryArgs := append([]any{}, args...)
		queryArgIdx := argIdx
		cursorOrder := orderExpr
		goingBack := false
		usedCursor := false

		if tok, ok := decodeCursor(cursorRaw); ok && tok.Sort == validSort && strings.EqualFold(tok.Dir, sortDir) && validGroup == "" {
			clause, cArgs, nextIdx := buildCursorConditionFor(sortNullable, validSort, sortExpr, `base."id"`, sortDir, tok.Back, tok.Value, tok.ID, queryArgIdx)
			queryWhereParts = append(queryWhereParts, clause)
			queryArgs = append(queryArgs, cArgs...)
			queryArgIdx = nextIdx
			goingBack = tok.Back
			usedCursor = true
			if goingBack {
				invDir := invertSortDir(sortDir)
				if _, ok := joinMap[validSort]; ok {
					cursorOrder = fmt.Sprintf(`%s %s, base."id" ASC`, sortExpr, invDir)
				} else if sortNullable {
					cursorOrder = fmt.Sprintf(`(%s IS NULL) DESC, base."%s" %s, base."id" ASC`, sortExpr, validSort, invDir)
				} else {
					cursorOrder = fmt.Sprintf(`base."%s" %s, base."id" ASC`, validSort, invDir)
				}
			}
		}

		queryArgs = append(queryArgs, perPage+1)
		querySQL, finalArgs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(
				`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY %s LIMIT $%d`,
				strings.Join(selectCols, ", "), res.Table, joinSQL, strings.Join(queryWhereParts, " AND "), cursorOrder, queryArgIdx,
			),
			queryArgs...,
		)
		executedSQL = querySQL
		qStart := time.Now()
		rows, err = queryRowsAsMaps(qctx, conn, querySQL, finalArgs...)
		queryMs = float64(time.Since(qStart).Microseconds()) / 1000.0
		if err != nil {
			return web.Fail(err)
		}
		hasMore := len(rows) > perPage
		if hasMore {
			rows = rows[:perPage]
		}
		if goingBack {
			reverseRows(rows)
			hasPrev = hasMore
			hasNext = len(rows) > 0
		} else {
			hasNext = hasMore
			hasPrev = usedCursor
		}
		sortRowKey := validSort
		if _, ok := joinMap[validSort]; ok {
			sortRowKey = validSort + "__label"
		}
		if isAPI(r) {
			sortRowKey = "__asaka_cursor_value"
		}
		if hasNext && len(rows) > 0 {
			last := rows[len(rows)-1]
			nextCursor = encodeCursor(cursorToken{
				Sort:  validSort,
				Dir:   sortDir,
				Value: last[sortRowKey],
				ID:    last["id"],
				Back:  false,
			})
		}
		if hasPrev && len(rows) > 0 {
			first := rows[0]
			prevCursor = encodeCursor(cursorToken{
				Sort:  validSort,
				Dir:   sortDir,
				Value: first[sortRowKey],
				ID:    first["id"],
				Back:  true,
			})
		}

	case PaginationSimple:
		offset := (page - 1) * perPage
		queryArgs := append(append([]any{}, args...), perPage+1, offset)
		querySQL, finalArgs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(
				`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY %s LIMIT $%d OFFSET $%d`,
				strings.Join(selectCols, ", "), res.Table, joinSQL, whereSQL, orderExpr, argIdx, argIdx+1,
			),
			queryArgs...,
		)
		executedSQL = querySQL
		qStart := time.Now()
		rows, err = queryRowsAsMaps(qctx, conn, querySQL, finalArgs...)
		queryMs = float64(time.Since(qStart).Microseconds()) / 1000.0
		if err != nil {
			return web.Fail(err)
		}
		if len(rows) > perPage {
			hasNext = true
			rows = rows[:perPage]
		}
		hasPrev = page > 1

	default:
		offset := (page - 1) * perPage
		queryArgs := append(append([]any{}, args...), perPage, offset)
		querySQL, finalArgs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(
				`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY %s LIMIT $%d OFFSET $%d`,
				strings.Join(selectCols, ", "), res.Table, joinSQL, whereSQL, orderExpr, argIdx, argIdx+1,
			),
			queryArgs...,
		)
		executedSQL = querySQL
		qStart := time.Now()
		rows, err = queryRowsAsMaps(qctx, conn, querySQL, finalArgs...)
		queryMs = float64(time.Since(qStart).Microseconds()) / 1000.0
		if err != nil {
			return web.Fail(err)
		}
	}

	if isAPI(r) {
		data := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			delete(row, "__asaka_cursor_value")
			if res.Policy.AllowsViewRecord(r, row) {
				data = append(data, apiRecord(r, res, row))
			}
		}
		return web.JSON(map[string]any{"data": data, "meta": map[string]any{"page": page, "per_page": perPage, "total": total, "has_next": hasNext || (pagMode == PaginationOffset && int64(page*perPage) < total), "has_prev": hasPrev || page > 1, "next_cursor": nextCursor, "prev_cursor": prevCursor}})
	}
	// The groups on this page are counted and summed over every row that matches.
	groupSummaries := map[string]any{}
	if validGroup != "" && pagMode != PaginationCursor && len(rows) > 0 {
		gs, err := p.groupSummaries(qctx, conn, res, validGroup, rows, countJoinSQL, countWhereSQL, countBaseArgs)
		if err != nil {
			logGroupSummariesError(qctx, res, err)
			gs = map[string]any{}
		}
		groupSummaries = gs
	}
	for _, row := range rows {
		delete(row, groupRawAlias)
	}
	p.hydrateRecordsSharedTags(r, res, rows)
	p.hydrateRecordsMedia(r, res, rows)

	// Evaluate per-record policy and row action visibility/URLs
	recordMeta := make(map[string]any, len(rows))
	for _, row := range rows {
		if idVal, ok := row["id"]; ok {
			meta := res.evaluateRecordMeta(r, row)
			p.addReplicateURLs(res, meta, row)
			recordMeta[fmt.Sprint(idVal)] = meta
		}
		res.stripPolicyColumns(row)
	}

	var relationOptions map[string][]Option
	if res.PageMode == "page" {
		relationOptions = make(map[string][]Option)
	} else {
		relationOptions = p.loadRelationOptions(r, conn, res)
	}
	resolvedTabs := p.resolveTableTabs(r, conn, res)

	var stats []StatCard
	if res.Stats != nil {
		if s, err := res.Stats(r); err == nil {
			stats = s
		}
	}

	lastPage := 1
	if pagMode == PaginationOffset {
		lastPage = int((total + int64(perPage) - 1) / int64(perPage))
		if lastPage < 1 {
			lastPage = 1
		}
		hasPrev = page > 1
		hasNext = page < lastPage
	} else {
		total = 0
		if hasNext {
			lastPage = page + 1
		} else {
			lastPage = page
		}
	}

	nav := p.navigation(r)
	serverMs := float64(time.Since(started).Microseconds()) / 1000.0
	schema := res.toSchemaFor(r, p)
	if len(resolvedTabs) > 0 {
		schema.Tabs = resolvedTabs
	}

	metaProps := map[string]any{
		"total":           total,
		"per_page":        perPage,
		"current_page":    page,
		"last_page":       lastPage,
		"pagination_mode": string(pagMode),
		"has_next":        hasNext,
		"has_prev":        hasPrev,
		"next_cursor":     nextCursor,
		"prev_cursor":     prevCursor,
	}
	if p.ExposeQuerySQL {
		metaProps["query_sql"] = executedSQL
		metaProps["query_ms"] = queryMs
		metaProps["ran_count_query"] = pagMode == PaginationOffset
	}

	viewProps := inertia.Props{}
	if p.savedViews.Enabled {
		viewProps["saved_views"], viewProps["active_view"] = views, activeView
	}
	return inertia.Render("Admin/ResourceIndex", inertia.Props{
		"panel_title": p.Title,
		"prefix":      p.Prefix,
		"panel":       p.panelMeta(r),
		"navigation":  nav,
		"permissions": map[string]bool{
			"create": res.Policy.AllowsCreate(r),
			"update": res.Policy.AllowsUpdate(r),
			"delete": res.Policy.AllowsDelete(r),
		},
		"schema":           schema,
		"relation_options": relationOptions,
		"stats":            stats,
		"header_widgets":   resolveWidgets(r, res.HeaderWidgets, activeFilters),
		"footer_widgets":   resolveWidgets(r, res.FooterWidgets, activeFilters),
		"summaries":        summaries,
		"summary_details":  summaryDetails,
		"group_summaries":  groupSummaries,
		"records":          rows,
		"record_meta":      recordMeta,
		"server_ms":        serverMs,
		"meta":             metaProps,
		"query": map[string]any{
			"search":   search,
			"sort":     validSort,
			"dir":      sortDir,
			"per_page": perPage,
			"tab":      activeTab,
			"group":    validGroup,
			"cursor":   cursorRaw,
			"filters":  activeFilters,
		},
		"flash":         r.Session().Get("flash"),
		"bulk_result":   p.bulkResultProp(r),
		"notifications": p.popSessionNotifications(r),
	}, p.assistantPageProps(r), viewProps)
}
