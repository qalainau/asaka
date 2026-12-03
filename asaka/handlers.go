package asaka

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

type ResourceSchema struct {
	Slug            string         `json:"slug"`
	Label           string         `json:"label"`
	SingularLabel   string         `json:"singular_label"`
	Icon            string         `json:"icon"`
	Group           string         `json:"group"`
	Cluster         string         `json:"cluster,omitempty"`
	PageMode        string         `json:"page_mode,omitempty"`
	HasViewPage     bool           `json:"has_view_page,omitempty"`
	SoftDeletes     bool           `json:"soft_deletes,omitempty"`
	ReorderColumn   string         `json:"reorder_column,omitempty"`
	TableLayout     string         `json:"table_layout,omitempty"`
	PollIntervalSec int            `json:"poll_interval_sec,omitempty"`
	Columns         []Column       `json:"columns"`
	Filters         []Filter       `json:"filters"`
	Tabs            []TableTab     `json:"tabs,omitempty"`
	Groups          []TableGroup   `json:"groups,omitempty"`
	Fields          []Field        `json:"fields"`
	FormSchema      []SchemaNode   `json:"form_schema,omitempty"`
	InfolistSchema  []InfolistNode `json:"infolist_schema,omitempty"`
	HeaderActions   []Action       `json:"header_actions,omitempty"`
	RowActions      []Action       `json:"row_actions,omitempty"`
	BulkActions     []Action       `json:"bulk_actions,omitempty"`
	Relations       []RelationTab  `json:"relations,omitempty"`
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

func buildJoinSQL(joins []relationJoin) string {
	if len(joins) == 0 {
		return ""
	}
	parts := make([]string, 0, len(joins))
	for _, j := range joins {
		parts = append(parts, fmt.Sprintf(`LEFT JOIN "%s" AS %s ON base."%s" = %s."id"`, j.table, j.alias, j.fkCol, j.alias))
	}
	return " " + strings.Join(parts, " ")
}

func (p *Panel) handleIndex(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	started := time.Now()
	search := strings.TrimSpace(r.URL.Query().Get("search"))
	sortCol := r.URL.Query().Get("sort")
	sortDir := strings.ToLower(r.URL.Query().Get("dir"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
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
	joinSQL := buildJoinSQL(joins)

	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1

	// Multi-tenant scoping
	whereParts, args, argIdx = p.appendTenantWhere(r, res, "base", whereParts, args, argIdx)

	// Whitelist filters (select, date_range, number_range, ternary, custom, trashed)
	activeFilters, whereParts, args, argIdx := buildFilterWhere(res, r.URL.Query(), whereParts, args, argIdx)

	// Active List Page Tab
	activeTab := strings.TrimSpace(r.URL.Query().Get("tab"))
	if activeTab != "" {
		for _, tab := range res.Tabs {
			if tab.Key == activeTab && strings.TrimSpace(tab.WhereSQL) != "" {
				rebased := rebaseSQLPlaceholders(tab.WhereSQL, argIdx)
				whereParts = append(whereParts, "("+rebased+")")
				args = append(args, tab.WhereArgs...)
				argIdx += len(tab.WhereArgs)
				break
			}
		}
	}

	// Active Table Grouping
	activeGroup := strings.TrimSpace(r.URL.Query().Get("group"))
	validGroup := ""
	for _, g := range res.Groups {
		if g.Column == activeGroup {
			validGroup = g.Column
			break
		}
	}

	// Search across searchable columns (PostgreSQL ILIKE)
	if search != "" {
		var searchCols []string
		for _, c := range res.Columns {
			if c.Searchable {
				if rj, ok := joinMap[c.Name]; ok {
					searchCols = append(searchCols, fmt.Sprintf(`CAST(%s."%s" AS TEXT) ILIKE $%d`, rj.alias, rj.labelCol, argIdx))
				} else {
					searchCols = append(searchCols, fmt.Sprintf(`CAST(base."%s" AS TEXT) ILIKE $%d`, c.Name, argIdx))
				}
			}
		}
		if len(searchCols) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchCols, " OR ")+")")
			args = append(args, "%"+search+"%")
			argIdx++
		}
	}

	whereSQL := strings.Join(whereParts, " AND ")
	conn := db.From(r)
	qctx, cancel := p.queryCtx(r)
	defer cancel()

	var total int64
	countJoinSQL := ""
	if search != "" {
		countJoinSQL = joinSQL
	}
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" AS base%s WHERE %s`, res.Table, countJoinSQL, whereSQL)
	if err := conn.QueryRowContext(qctx, countSQL, args...).Scan(&total); err != nil {
		return web.Fail(err)
	}

	// Compute filtered column summaries (SUM / AVG / COUNT / RANGE) in PostgreSQL
	summaries := make(map[string]any)
	var sumExprs []string
	type sumTarget struct {
		col  string
		kind string
	}
	var sumTargets []sumTarget
	for _, c := range res.Columns {
		switch strings.ToLower(c.Summarize) {
		case "sum":
			sumExprs = append(sumExprs, fmt.Sprintf(`COALESCE(SUM(base."%s"), 0)::float8`, c.Name))
			sumTargets = append(sumTargets, sumTarget{col: c.Name, kind: "float"})
		case "avg":
			sumExprs = append(sumExprs, fmt.Sprintf(`COALESCE(AVG(base."%s"), 0)::float8`, c.Name))
			sumTargets = append(sumTargets, sumTarget{col: c.Name, kind: "float"})
		case "count":
			sumExprs = append(sumExprs, fmt.Sprintf(`COUNT(base."%s")::float8`, c.Name))
			sumTargets = append(sumTargets, sumTarget{col: c.Name, kind: "float"})
		case "range":
			sumExprs = append(sumExprs, fmt.Sprintf(`COALESCE(MIN(base."%s"), 0)::float8`, c.Name))
			sumTargets = append(sumTargets, sumTarget{col: c.Name + "__min", kind: "range_min"})
			sumExprs = append(sumExprs, fmt.Sprintf(`COALESCE(MAX(base."%s"), 0)::float8`, c.Name))
			sumTargets = append(sumTargets, sumTarget{col: c.Name + "__max", kind: "range_max"})
		}
	}
	if len(sumExprs) > 0 {
		sumSQL := fmt.Sprintf(`SELECT %s FROM "%s" AS base%s WHERE %s`, strings.Join(sumExprs, ", "), res.Table, countJoinSQL, whereSQL)
		vals := make([]float64, len(sumTargets))
		ptrs := make([]any, len(sumTargets))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := conn.QueryRowContext(qctx, sumSQL, args...).Scan(ptrs...); err == nil {
			rangeMins := map[string]float64{}
			for i, t := range sumTargets {
				switch t.kind {
				case "range_min":
					colName := strings.TrimSuffix(t.col, "__min")
					rangeMins[colName] = vals[i]
				case "range_max":
					colName := strings.TrimSuffix(t.col, "__max")
					summaries[colName] = fmt.Sprintf("%.0f – %.0f", rangeMins[colName], vals[i])
				default:
					summaries[t.col] = vals[i]
				}
			}
		}
	}

	selectCols := res.selectColumnsAliased(joins)
	orderExpr := fmt.Sprintf(`base."%s" %s, base."id" DESC`, validSort, strings.ToUpper(sortDir))
	if rj, ok := joinMap[validSort]; ok {
		orderExpr = fmt.Sprintf(`%s."%s" %s NULLS LAST, base."id" DESC`, rj.alias, rj.labelCol, strings.ToUpper(sortDir))
	}
	if validGroup != "" {
		orderExpr = fmt.Sprintf(`base."%s" ASC NULLS LAST, %s`, validGroup, orderExpr)
	}

	offset := (page - 1) * perPage
	querySQL := fmt.Sprintf(
		`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY %s LIMIT $%d OFFSET $%d`,
		strings.Join(selectCols, ", "), res.Table, joinSQL, whereSQL, orderExpr, argIdx, argIdx+1,
	)
	queryArgs := append(append([]any{}, args...), perPage, offset)

	rows, err := queryRowsAsMaps(qctx, conn, querySQL, queryArgs...)
	if err != nil {
		return web.Fail(err)
	}

	// Evaluate per-record policy and row action visibility/URLs
	recordMeta := make(map[string]any, len(rows))
	for _, row := range rows {
		if idVal, ok := row["id"]; ok {
			recordMeta[fmt.Sprint(idVal)] = res.evaluateRecordMeta(r, row)
		}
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

	lastPage := int((total + int64(perPage) - 1) / int64(perPage))
	if lastPage < 1 {
		lastPage = 1
	}

	nav := p.navigation(r)
	serverMs := float64(time.Since(started).Microseconds()) / 1000.0
	schema := res.toSchema()
	if len(resolvedTabs) > 0 {
		schema.Tabs = resolvedTabs
	}

	return inertia.Render("Admin/ResourceIndex", inertia.Props{
		"panelTitle": p.Title,
		"prefix":     p.Prefix,
		"panel":      p.panelMeta(r),
		"navigation": nav,
		"permissions": map[string]bool{
			"create": res.Policy.AllowsCreate(r),
			"update": res.Policy.AllowsUpdate(r),
			"delete": res.Policy.AllowsDelete(r),
		},
		"schema":          schema,
		"relationOptions": relationOptions,
		"stats":           stats,
		"headerWidgets":   resolveWidgets(r, res.HeaderWidgets, activeFilters),
		"footerWidgets":   resolveWidgets(r, res.FooterWidgets, activeFilters),
		"summaries":       summaries,
		"records":         rows,
		"recordMeta":      recordMeta,
		"serverMs":        serverMs,
		"meta": map[string]any{
			"total":        total,
			"per_page":     perPage,
			"current_page": page,
			"last_page":    lastPage,
		},
		"query": map[string]any{
			"search":   search,
			"sort":     validSort,
			"dir":      sortDir,
			"per_page": perPage,
			"tab":      activeTab,
			"group":    validGroup,
			"filters":  activeFilters,
		},
		"flash":         r.Session().Get("flash"),
		"notifications": p.popSessionNotifications(r),
	})
}

func (p *Panel) handleStore(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	if res.Hooks.BeforeCreate != nil {
		payload, err = res.Hooks.BeforeCreate(r, payload)
		if err != nil {
			return web.Fail(err)
		}
	}

	cols, placeholders, vals, fieldErrs := extractFieldValuesForOp(res, payload, "create")
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	conn := db.From(r)
	if uniqueErrs, err := p.checkUniqueFields(r, conn, res, cols, vals, 0); err != nil {
		return web.Fail(err)
	} else if len(uniqueErrs) > 0 {
		return web.JSON(map[string]any{"errors": uniqueErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	// Inject tenant column on INSERT when scoped
	if tCol, tVal, ok := p.tenantScope(r, res); ok {
		quotedTenant := fmt.Sprintf(`"%s"`, tCol)
		hasTenantCol := false
		for _, c := range cols {
			if c == quotedTenant {
				hasTenantCol = true
				break
			}
		}
		if !hasTenantCol {
			cols = append(cols, quotedTenant)
			vals = append(vals, tVal)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
		}
	}

	now := time.Now()
	cols = append(cols, `"created_at"`, `"updated_at"`)
	placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)+1), fmt.Sprintf("$%d", len(vals)+2))
	vals = append(vals, now, now)

	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s) RETURNING "id"`,
		res.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	var insertedID int64
	if err := conn.QueryRowContext(r, sqlStr, vals...).Scan(&insertedID); err != nil {
		return web.Fail(err)
	}

	if res.Hooks.AfterCreate != nil {
		_ = res.Hooks.AfterCreate(r, insertedID, payload)
	}

	if insertedID > 0 {
		idCopy := insertedID
		p.recordActivity(r, res.Slug, &idCopy, "created", fmt.Sprintf("Created %s #%d", res.SingularLabel, insertedID))
	} else {
		p.recordActivity(r, res.Slug, nil, "created", fmt.Sprintf("Created %s", res.SingularLabel))
	}

	msg := fmt.Sprintf("Created %s successfully.", res.SingularLabel)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleUpdate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	if res.Policy.CanUpdateRecord != nil {
		existing, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
		if err != nil {
			return web.Fail(err)
		}
		if existing == nil {
			return web.Abort(http.StatusNotFound)
		}
		if !res.Policy.AllowsUpdateRecord(r, existing) {
			return web.Abort(http.StatusForbidden)
		}
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	if res.Hooks.BeforeUpdate != nil {
		payload, err = res.Hooks.BeforeUpdate(r, id, payload)
		if err != nil {
			return web.Fail(err)
		}
	}

	cols, _, vals, fieldErrs := extractFieldValuesForOp(res, payload, "edit")
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	conn := db.From(r)
	if uniqueErrs, err := p.checkUniqueFields(r, conn, res, cols, vals, id); err != nil {
		return web.Fail(err)
	} else if len(uniqueErrs) > 0 {
		return web.JSON(map[string]any{"errors": uniqueErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	setParts := make([]string, 0, len(cols)+1)
	for i, col := range cols {
		setParts = append(setParts, fmt.Sprintf("%s = $%d", col, i+1))
	}
	setParts = append(setParts, fmt.Sprintf(`"updated_at" = $%d`, len(vals)+1))
	vals = append(vals, time.Now(), id)

	whereParts := []string{fmt.Sprintf(`"id" = $%d`, len(vals))}
	whereParts, vals, _ = p.appendTenantWhere(r, res, "", whereParts, vals, len(vals)+1)

	sqlStr := fmt.Sprintf(
		`UPDATE "%s" SET %s WHERE %s`,
		res.Table, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "),
	)
	if _, err := conn.ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
	}

	if res.Hooks.AfterUpdate != nil {
		_ = res.Hooks.AfterUpdate(r, id, payload)
	}

	p.recordActivity(r, res.Slug, &id, "updated", fmt.Sprintf("Updated %s #%d", res.SingularLabel, id))

	msg := fmt.Sprintf("Updated %s #%d.", res.SingularLabel, id)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleInlineUpdate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	started := time.Now()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	if res.Policy.CanUpdateRecord != nil {
		existing, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
		if err != nil {
			return web.Fail(err)
		}
		if existing == nil {
			return web.Abort(http.StatusNotFound)
		}
		if !res.Policy.AllowsUpdateRecord(r, existing) {
			return web.Abort(http.StatusForbidden)
		}
	}

	var body struct {
		Field string `json:"field"`
		Value any    `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return web.Abort(http.StatusBadRequest)
	}

	// Whitelist editable field
	fields := res.EffectiveFields()
	var targetField *Field
	for i := range fields {
		if fields[i].Name == body.Field {
			targetField = &fields[i]
			break
		}
	}
	if targetField == nil {
		return web.Abort(http.StatusUnprocessableEntity)
	}

	payload := map[string]any{body.Field: body.Value}
	if res.Hooks.BeforeUpdate != nil {
		payload, err = res.Hooks.BeforeUpdate(r, id, payload)
		if err != nil {
			return web.Fail(err)
		}
	}

	dbVal, errMsg := validateFieldValue(*targetField, payload[body.Field])
	if errMsg != "" {
		return web.JSON(map[string]any{"error": errMsg}).WithStatus(http.StatusUnprocessableEntity)
	}

	conn := db.From(r)
	if targetField.Unique {
		dup, err := p.checkUnique(r, conn, res, targetField.Name, dbVal, id)
		if err != nil {
			return web.Fail(err)
		}
		if dup {
			return web.JSON(map[string]any{
				"error": fmt.Sprintf("%s has already been taken.", targetField.Label),
			}).WithStatus(http.StatusUnprocessableEntity)
		}
	}

	whereParts := []string{`"id" = $3`}
	args := []any{dbVal, time.Now(), id}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 4)

	sqlStr := fmt.Sprintf(`UPDATE %s SET %s = $1, "updated_at" = $2 WHERE %s`, quoteIdent(res.Table), quoteIdent(body.Field), strings.Join(whereParts, " AND "))
	if _, err := conn.ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}

	if res.Hooks.AfterUpdate != nil {
		_ = res.Hooks.AfterUpdate(r, id, payload)
	}

	p.recordActivity(r, res.Slug, &id, "inline_updated", fmt.Sprintf("Inline updated %s #%d (%s)", res.SingularLabel, id, body.Field))

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{"ok": true, "server_ms": ms})
}

func (p *Panel) handleDestroy(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsDelete(r) {
		return web.Abort(http.StatusForbidden)
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	if res.Policy.CanDeleteRecord != nil {
		existing, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
		if err != nil {
			return web.Fail(err)
		}
		if existing == nil {
			return web.Abort(http.StatusNotFound)
		}
		if !res.Policy.AllowsDeleteRecord(r, existing) {
			return web.Abort(http.StatusForbidden)
		}
	}

	if res.Hooks.BeforeDelete != nil {
		if err := res.Hooks.BeforeDelete(r, id); err != nil {
			return web.Fail(err)
		}
	}

	if res.SoftDeletes {
		whereParts := []string{`"id" = $2`}
		args := []any{time.Now(), id}
		whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 3)
		if _, err := db.From(r).ExecContext(r, fmt.Sprintf(`UPDATE "%s" SET "deleted_at" = $1, "updated_at" = $1 WHERE %s`, res.Table, strings.Join(whereParts, " AND ")), args...); err != nil {
			return web.Fail(err)
		}
	} else {
		whereParts := []string{`"id" = $1`}
		args := []any{id}
		whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 2)
		if _, err := db.From(r).ExecContext(r, fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, res.Table, strings.Join(whereParts, " AND ")), args...); err != nil {
			return web.Fail(err)
		}
	}

	if res.Hooks.AfterDelete != nil {
		_ = res.Hooks.AfterDelete(r, id)
	}

	p.recordActivity(r, res.Slug, &id, "deleted", fmt.Sprintf("Deleted %s #%d", res.SingularLabel, id))

	msg := fmt.Sprintf("Deleted %s #%d.", res.SingularLabel, id)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleBulkDelete(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsDelete(r) {
		return web.Abort(http.StatusForbidden)
	}

	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 {
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	if len(body.IDs) > 50 {
		r.Session().Flash("flash", "Demo guard: bulk delete is limited to 50 rows at once.")
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	targetIDs := body.IDs
	if res.Policy.CanDeleteRecord != nil {
		allowedIDs := make([]int64, 0, len(targetIDs))
		for _, id := range targetIDs {
			existing, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
			if err != nil {
				return web.Fail(err)
			}
			if existing == nil {
				continue
			}
			if !res.Policy.AllowsDeleteRecord(r, existing) {
				return web.Abort(http.StatusForbidden)
			}
			allowedIDs = append(allowedIDs, id)
		}
		targetIDs = allowedIDs
		if len(targetIDs) == 0 {
			return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
		}
	}

	if res.Hooks.BeforeDelete != nil {
		for _, id := range targetIDs {
			if err := res.Hooks.BeforeDelete(r, id); err != nil {
				return web.Fail(err)
			}
		}
	}

	ph := make([]string, len(targetIDs))
	args := make([]any, len(targetIDs))
	for i, id := range targetIDs {
		ph[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	whereParts := []string{fmt.Sprintf(`"id" IN (%s)`, strings.Join(ph, ", "))}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, len(args)+1)

	var sqlStr string
	if res.SoftDeletes {
		args = append(args, time.Now())
		sqlStr = fmt.Sprintf(`UPDATE %s SET "deleted_at" = $%d, "updated_at" = $%d WHERE %s`, quoteIdent(res.Table), len(args), len(args), strings.Join(whereParts, " AND "))
	} else {
		sqlStr = fmt.Sprintf(`DELETE FROM %s WHERE %s`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
	}
	if _, err := db.From(r).ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}

	if res.Hooks.AfterDelete != nil {
		for _, id := range targetIDs {
			_ = res.Hooks.AfterDelete(r, id)
		}
	}

	p.recordActivity(r, res.Slug, nil, "bulk_deleted", fmt.Sprintf("Bulk deleted %d %s(s)", len(targetIDs), res.SingularLabel))

	r.Session().Flash("flash", fmt.Sprintf("Deleted %d %s(s).", len(targetIDs), res.SingularLabel))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func findAction(res *Resource, name string) (*Action, bool) {
	for i := range res.HeaderActions {
		if res.HeaderActions[i].Name == name {
			return &res.HeaderActions[i], true
		}
	}
	for i := range res.RowActions {
		if res.RowActions[i].Name == name {
			return &res.RowActions[i], false
		}
	}
	for i := range res.BulkActions {
		if res.BulkActions[i].Name == name {
			return &res.BulkActions[i], false
		}
	}
	return nil, false
}

func (p *Panel) handleAction(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	actionName := r.PathValue("action")
	action, isHeader := findAction(res, actionName)
	if action == nil || (action.Run == nil && action.RunWithForm == nil) {
		return web.Abort(http.StatusNotFound)
	}

	var body struct {
		IDs  []int64        `json:"ids"`
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		if !isHeader {
			return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
		}
	}
	if !isHeader && len(body.IDs) == 0 {
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	if len(body.IDs) > 100 {
		r.Session().Flash("flash", "Demo guard: custom actions are limited to 100 rows at once.")
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	formData := body.Data
	if formData == nil {
		formData = map[string]any{}
	}
	if len(action.Form) > 0 {
		var formFields []Field
		collectSchemaFields(action.Form, &formFields)
		cleaned, errs := extractFieldsFromList(formFields, formData)
		if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		formData = cleaned
	}

	ids := body.IDs
	if _, _, scoped := p.tenantScope(r, res); scoped && len(ids) > 0 {
		ph := make([]string, len(ids))
		args := make([]any, len(ids))
		for i, id := range ids {
			ph[i] = fmt.Sprintf("$%d", i+1)
			args[i] = id
		}
		whereParts := []string{fmt.Sprintf(`"id" IN (%s)`, strings.Join(ph, ", "))}
		if res.SoftDeletes {
			whereParts = append(whereParts, `"deleted_at" IS NULL`)
		}
		whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, len(args)+1)
		q := fmt.Sprintf(`SELECT "id" FROM %s WHERE %s`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
		sqlRows, err := db.From(r).QueryContext(r, q, args...)
		if err != nil {
			return web.Fail(err)
		}
		allowed := make(map[int64]bool, len(ids))
		for sqlRows.Next() {
			var allowedID int64
			if err := sqlRows.Scan(&allowedID); err == nil {
				allowed[allowedID] = true
			}
		}
		_ = sqlRows.Close()

		filtered := make([]int64, 0, len(allowed))
		for _, id := range ids {
			if allowed[id] {
				filtered = append(filtered, id)
			}
		}
		ids = filtered
		if !isHeader && len(ids) == 0 {
			return web.Abort(http.StatusForbidden)
		}
	}

	var (
		msg string
		err error
	)
	if action.RunWithForm != nil {
		msg, err = action.RunWithForm(r, ids, formData)
	} else {
		msg, err = action.Run(r, ids)
	}
	if err != nil {
		return web.Fail(err)
	}
	if strings.TrimSpace(msg) == "" {
		if isHeader {
			msg = fmt.Sprintf("Executed %s.", action.Label)
		} else {
			msg = fmt.Sprintf("Executed %s on %d %s(s).", action.Label, len(ids), res.SingularLabel)
		}
	}

	var recID *int64
	if len(ids) == 1 {
		idCopy := ids[0]
		recID = &idCopy
	}
	p.recordActivity(r, res.Slug, recID, "action:"+action.Name, msg)

	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleImportCSV(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}

	var reader io.Reader
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		var body struct {
			CSV string `json:"csv"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			r.Session().Flash("flash", "Import failed: invalid JSON payload.")
			return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
		}
		reader = strings.NewReader(body.CSV)
	} else {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			r.Session().Flash("flash", "Import failed: unable to read uploaded file.")
			return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			if csvText := r.FormValue("csv"); strings.TrimSpace(csvText) != "" {
				reader = strings.NewReader(csvText)
			} else {
				r.Session().Flash("flash", "Import failed: please provide a CSV file or CSV text.")
				return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
			}
		} else {
			defer file.Close()
			reader = file
		}
	}

	const maxImportRows = 200
	parsedRows, parseSkipped, err := parseCSVRows(res, reader, maxImportRows)
	if err != nil {
		r.Session().Flash("flash", fmt.Sprintf("Import failed: %s", err.Error()))
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	conn := db.From(r)
	imported := 0
	skipped := parseSkipped

	if len(parsedRows) > 0 {
		tx, err := conn.Begin(r)
		if err != nil {
			return web.Fail(err)
		}
		committed := false
		defer func() {
			if !committed {
				_ = tx.Rollback(r)
			}
		}()

		for _, payload := range parsedRows {
			cols, placeholders, vals, fieldErrs := extractFieldValues(res, payload)
			if len(fieldErrs) > 0 {
				skipped++
				continue
			}

			if uniqueErrs, err := p.checkUniqueFields(r, tx, res, cols, vals, 0); err != nil || len(uniqueErrs) > 0 {
				skipped++
				continue
			}

			if tCol, tVal, ok := p.tenantScope(r, res); ok {
				quotedTenant := fmt.Sprintf(`"%s"`, tCol)
				hasTenantCol := false
				for _, c := range cols {
					if c == quotedTenant {
						hasTenantCol = true
						break
					}
				}
				if !hasTenantCol {
					cols = append(cols, quotedTenant)
					vals = append(vals, tVal)
					placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
				}
			}

			now := time.Now()
			cols = append(cols, `"created_at"`, `"updated_at"`)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)+1), fmt.Sprintf("$%d", len(vals)+2))
			vals = append(vals, now, now)

			sqlStr := fmt.Sprintf(
				`INSERT INTO "%s" (%s) VALUES (%s)`,
				res.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
			)
			sp, err := tx.Begin(r)
			if err != nil {
				return web.Fail(err)
			}
			if _, err := sp.ExecContext(r, sqlStr, vals...); err != nil {
				_ = sp.Rollback(r)
				skipped++
				continue
			}
			if err := sp.Commit(r); err != nil {
				return web.Fail(err)
			}
			imported++
		}

		if err := tx.Commit(r); err != nil {
			return web.Fail(err)
		}
		committed = true
	}

	msg := fmt.Sprintf("Imported %d rows (%d skipped)", imported, skipped)
	p.recordActivity(r, res.Slug, nil, "import_csv", msg)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

// buildFilterWhere constructs parameterized SQL predicates for select, date_range, number_range, ternary, custom, trashed, and query_builder filters.
func buildFilterWhere(
	res *Resource,
	q url.Values,
	whereParts []string,
	args []any,
	argIdx int,
) (map[string]string, []string, []any, int) {
	activeFilters := make(map[string]string)
	hasTrashedFilter := false
	for _, f := range res.EffectiveFilters() {
		switch f.Type {
		case "query_builder":
			raw := strings.TrimSpace(q.Get("filter_" + f.Name))
			if raw != "" {
				clause, qbArgs, nextIdx := buildQueryBuilderClause(f, raw, argIdx)
				if clause != "" {
					activeFilters[f.Name] = raw
					whereParts = append(whereParts, clause)
					args = append(args, qbArgs...)
					argIdx = nextIdx
				}
			}
		case "trashed":
			hasTrashedFilter = true
			val := strings.TrimSpace(q.Get("filter_" + f.Name))
			switch val {
			case "only":
				activeFilters[f.Name] = "only"
				whereParts = append(whereParts, `base."deleted_at" IS NOT NULL`)
			case "with":
				activeFilters[f.Name] = "with"
			default:
				whereParts = append(whereParts, `base."deleted_at" IS NULL`)
			}
		case "ternary":
			val := strings.TrimSpace(q.Get("filter_" + f.Name))
			if val == "true" || val == "1" {
				activeFilters[f.Name] = "true"
				whereParts = append(whereParts, fmt.Sprintf(`base."%s" = TRUE`, f.Name))
			} else if val == "false" || val == "0" {
				activeFilters[f.Name] = "false"
				whereParts = append(whereParts, fmt.Sprintf(`base."%s" = FALSE`, f.Name))
			}
		case "custom":
			val := strings.TrimSpace(q.Get("filter_" + f.Name))
			if val == "1" || val == "true" {
				if strings.TrimSpace(f.WhereSQL) != "" {
					activeFilters[f.Name] = "1"
					rebased := rebaseSQLPlaceholders(f.WhereSQL, argIdx)
					whereParts = append(whereParts, "("+rebased+")")
					args = append(args, f.WhereArgs...)
					argIdx += len(f.WhereArgs)
				}
			}
		case "date_range":
			from := strings.TrimSpace(q.Get("filter_" + f.Name + "_from"))
			to := strings.TrimSpace(q.Get("filter_" + f.Name + "_to"))
			if from != "" {
				activeFilters[f.Name+"_from"] = from
				whereParts = append(whereParts, fmt.Sprintf(`base."%s" >= $%d`, f.Name, argIdx))
				args = append(args, from)
				argIdx++
			}
			if to != "" {
				activeFilters[f.Name+"_to"] = to
				whereParts = append(whereParts, fmt.Sprintf(`base."%s" <= $%d`, f.Name, argIdx))
				args = append(args, to)
				argIdx++
			}
		case "number_range":
			minStr := strings.TrimSpace(q.Get("filter_" + f.Name + "_min"))
			maxStr := strings.TrimSpace(q.Get("filter_" + f.Name + "_max"))
			if minStr != "" {
				if minVal, err := strconv.ParseFloat(minStr, 64); err == nil {
					activeFilters[f.Name+"_min"] = minStr
					whereParts = append(whereParts, fmt.Sprintf(`base."%s" >= $%d`, f.Name, argIdx))
					args = append(args, minVal)
					argIdx++
				}
			}
			if maxStr != "" {
				if maxVal, err := strconv.ParseFloat(maxStr, 64); err == nil {
					activeFilters[f.Name+"_max"] = maxStr
					whereParts = append(whereParts, fmt.Sprintf(`base."%s" <= $%d`, f.Name, argIdx))
					args = append(args, maxVal)
					argIdx++
				}
			}
		default:
			val := strings.TrimSpace(q.Get("filter_" + f.Name))
			if val != "" {
				activeFilters[f.Name] = val
				whereParts = append(whereParts, fmt.Sprintf(`base."%s" = $%d`, f.Name, argIdx))
				args = append(args, val)
				argIdx++
			}
		}
	}
	if res.SoftDeletes && !hasTrashedFilter {
		whereParts = append(whereParts, `base."deleted_at" IS NULL`)
	}
	return activeFilters, whereParts, args, argIdx
}

// parseCSVRows reads CSV content matching headers to resource field names or labels.
// Returns parsed payload maps (capped at maxRows), count of skipped rows (malformed/excess), and any header error.
func parseCSVRows(res *Resource, reader io.Reader, maxRows int) ([]map[string]any, int, error) {
	cr := csv.NewReader(reader)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	headers, err := cr.Read()
	if err != nil {
		return nil, 0, fmt.Errorf("empty or unreadable CSV")
	}
	if len(headers) == 0 {
		return nil, 0, fmt.Errorf("missing CSV header row")
	}
	// Strip UTF-8 BOM from first header cell if present
	headers[0] = strings.TrimPrefix(headers[0], "\xEF\xBB\xBF")

	fields := res.EffectiveFields()
	fieldLookup := make(map[string]Field, len(fields)*2)
	for _, f := range fields {
		fieldLookup[strings.ToLower(strings.TrimSpace(f.Name))] = f
		fieldLookup[strings.ToLower(strings.TrimSpace(f.Label))] = f
	}

	colIndexToField := make(map[int]string)
	for idx, h := range headers {
		key := strings.ToLower(strings.TrimSpace(h))
		if f, ok := fieldLookup[key]; ok {
			colIndexToField[idx] = f.Name
		}
	}
	if len(colIndexToField) == 0 {
		return nil, 0, fmt.Errorf("no CSV headers matched resource fields")
	}

	var rows []map[string]any
	skipped := 0
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			skipped++
			continue
		}
		// Skip completely blank lines
		allBlank := true
		for _, cell := range rec {
			if strings.TrimSpace(cell) != "" {
				allBlank = false
				break
			}
		}
		if allBlank {
			continue
		}
		if maxRows > 0 && len(rows) >= maxRows {
			skipped++
			continue
		}

		m := make(map[string]any, len(fields))
		for _, f := range fields {
			if f.Default != nil {
				m[f.Name] = f.Default
			}
		}
		for idx, fieldName := range colIndexToField {
			if idx < len(rec) {
				cell := strings.TrimSpace(rec[idx])
				if cell != "" {
					m[fieldName] = cell
				}
			}
		}
		rows = append(rows, m)
	}

	return rows, skipped, nil
}

// recordActivity inserts an entry into activity_logs when EnableActivityLog is true.
// Best-effort and non-blocking so missing tables in isolated unit tests never break handlers.
func (p *Panel) recordActivity(ctx context.Context, resourceSlug string, recordID *int64, action, summary string) {
	if !p.EnableActivityLog || ctx == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	conn := db.From(ctx)
	if conn == nil {
		return
	}
	var recVal any
	if recordID != nil {
		recVal = *recordID
	}
	_, _ = conn.ExecContext(
		ctx,
		`INSERT INTO "activity_logs" ("resource_slug", "record_id", "action", "summary", "created_at") VALUES ($1, $2, $3, $4, $5)`,
		resourceSlug, recVal, action, summary, time.Now(),
	)
}

func (p *Panel) handleExportCSV(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	joins, joinMap := res.relationJoins()
	joinSQL := buildJoinSQL(joins)
	selectCols := res.selectColumnsAliased(joins)

	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1

	whereParts, args, argIdx = p.appendTenantWhere(r, res, "base", whereParts, args, argIdx)
	_, whereParts, args, argIdx = buildFilterWhere(res, r.URL.Query(), whereParts, args, argIdx)

	search := strings.TrimSpace(r.URL.Query().Get("search"))
	if search != "" {
		var searchCols []string
		for _, c := range res.Columns {
			if c.Searchable {
				if rj, ok := joinMap[c.Name]; ok {
					searchCols = append(searchCols, fmt.Sprintf(`CAST(%s.%s AS TEXT) ILIKE $%d`, rj.alias, quoteIdent(rj.labelCol), argIdx))
				} else {
					searchCols = append(searchCols, fmt.Sprintf(`CAST(base.%s AS TEXT) ILIKE $%d`, quoteIdent(c.Name), argIdx))
				}
			}
		}
		if len(searchCols) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchCols, " OR ")+")")
			args = append(args, "%"+search+"%")
			argIdx++
		}
	}

	whereClause := " WHERE " + strings.Join(whereParts, " AND ")
	sqlStr := fmt.Sprintf(`SELECT %s FROM %s AS base%s%s ORDER BY base."id" DESC LIMIT 5000`, strings.Join(selectCols, ", "), quoteIdent(res.Table), joinSQL, whereClause)
	qctx, cancel := p.queryCtx(r)
	defer cancel()
	rows, err := queryRowsAsMaps(qctx, db.From(r), sqlStr, args...)
	if err != nil {
		return web.Fail(err)
	}

	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF") // UTF-8 BOM for Excel
	w := csv.NewWriter(&buf)

	headers := make([]string, 0, len(res.Columns)+1)
	headers = append(headers, "ID")
	for _, c := range res.Columns {
		headers = append(headers, neutralizeCSVCell(c.Label))
	}
	_ = w.Write(headers)

	for _, row := range rows {
		line := make([]string, 0, len(res.Columns)+1)
		line = append(line, neutralizeCSVCell(fmt.Sprint(row["id"])))
		for _, c := range res.Columns {
			var v any
			if c.RelationTable != "" {
				v = row[c.Name+"__label"]
			} else {
				v = row[c.Name]
			}
			if v == nil {
				line = append(line, "")
			} else {
				line = append(line, neutralizeCSVCell(fmt.Sprint(v)))
			}
		}
		_ = w.Write(line)
	}
	w.Flush()

	return web.Attachment(fmt.Sprintf("%s.csv", res.Slug), bytes.NewReader(buf.Bytes())).
		WithHeader("Content-Type", "text/csv; charset=utf-8")
}

func (res *Resource) selectColumnsAliased(joins []relationJoin) []string {
	seen := map[string]bool{"id": true}
	cols := []string{`base."id"`}
	for _, c := range res.Columns {
		if !seen[c.Name] {
			seen[c.Name] = true
			cols = append(cols, fmt.Sprintf(`base."%s"`, c.Name))
		}
	}
	for _, f := range res.EffectiveFields() {
		if !seen[f.Name] {
			seen[f.Name] = true
			cols = append(cols, fmt.Sprintf(`base."%s"`, f.Name))
		}
	}
	for _, j := range joins {
		cols = append(cols, fmt.Sprintf(`COALESCE(%s."%s", '') AS "%s__label"`, j.alias, j.labelCol, j.fkCol))
	}
	return cols
}

func (p *Panel) loadRelationOptions(r *web.Request, conn *db.DB, res *Resource) map[string][]Option {
	out := make(map[string][]Option)
	qctx, cancel := p.queryCtx(r)
	defer cancel()
	for _, f := range res.EffectiveFields() {
		if f.RelationTable == "" || f.RelationLabelCol == "" || f.AsyncSearch {
			continue
		}
		whereParts, args, _ := p.appendTenantWhere(r, res, "", nil, nil, 1)
		whereClause := ""
		if len(whereParts) > 0 {
			whereClause = " WHERE " + strings.Join(whereParts, " AND ")
		}
		q := fmt.Sprintf(`SELECT "id", %s FROM %s%s ORDER BY %s ASC LIMIT 500`, quoteIdent(f.RelationLabelCol), quoteIdent(f.RelationTable), whereClause, quoteIdent(f.RelationLabelCol))
		sqlRows, err := conn.QueryContext(qctx, q, args...)
		if err != nil {
			continue
		}
		var opts []Option
		for sqlRows.Next() {
			var id int64
			var label string
			if err := sqlRows.Scan(&id, &label); err == nil {
				opts = append(opts, Option{
					Value: strconv.FormatInt(id, 10),
					Label: label,
				})
			}
		}
		_ = sqlRows.Close()
		out[f.Name] = opts
	}
	return out
}

func parseNumericValue(raw any) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
		if fl, err := v.Float64(); err == nil {
			return int64(fl), true
		}
		return 0, false
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		if fl, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(fl), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func readJSONBody(r *web.Request) (map[string]any, error) {
	var data map[string]any
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func parseBoolValue(raw any) (bool, bool) {
	switch v := raw.(type) {
	case nil:
		return false, true
	case bool:
		return v, true
	case float64:
		return v != 0, true
	case int64:
		return v != 0, true
	case int:
		return v != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes", "on":
			return true, true
		case "", "false", "0", "no", "off":
			return false, true
		default:
			return false, false
		}
	default:
		return false, false
	}
}

func isStringArrayField(f Field) bool {
	if f.Type == "checkbox_list" || f.Type == "tags" {
		return true
	}
	if f.Multiple && (f.Type == "select" || f.Type == "toggle_buttons" || f.Type == "file_upload") {
		return true
	}
	return false
}

// validateFieldValue parses and validates a single field value according to its schema rules.
func validateFieldValue(f Field, raw any) (any, string) {
	switch {
	case f.Type == "repeater":
		return validateRepeaterValue(f, raw)
	case f.Type == "builder":
		return validateBuilderValue(f, raw)
	case f.Type == "key_value":
		return validateKeyValue(f, raw)
	case isStringArrayField(f):
		return validateStringArrayValue(f, raw)
	case f.Type == "checkbox" || f.Type == "toggle":
		b, ok := parseBoolValue(raw)
		if !ok {
			return nil, fmt.Sprintf("%s must be a valid boolean.", f.Label)
		}
		if f.Required && !b {
			return nil, fmt.Sprintf("%s is required.", f.Label)
		}
		if f.Validator != nil {
			if msg := f.Validator(b); msg != "" {
				return nil, msg
			}
		}
		return b, ""
	}

	strVal := ""
	if raw != nil {
		strVal = strings.TrimSpace(fmt.Sprint(raw))
	}

	if f.Required && strVal == "" {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	var val any = strVal
	switch f.Type {
	case "number", "slider":
		if strVal == "" {
			val = int64(0)
		} else if n, ok := parseNumericValue(raw); ok {
			if f.Min != nil && n < *f.Min {
				return nil, fmt.Sprintf("%s must be at least %d.", f.Label, *f.Min)
			}
			if f.Max != nil && n > *f.Max {
				return nil, fmt.Sprintf("%s must be at most %d.", f.Label, *f.Max)
			}
			val = n
		} else {
			return nil, fmt.Sprintf("%s must be a valid number.", f.Label)
		}
	case "belongs_to":
		if strVal == "" {
			val = nil
		} else if n, ok := parseNumericValue(raw); ok {
			val = n
		} else {
			return nil, fmt.Sprintf("%s must be a valid selection.", f.Label)
		}
	case "custom":
		switch v := raw.(type) {
		case float64:
			if v == float64(int64(v)) {
				val = int64(v)
			} else {
				val = v
			}
		case int64:
			val = v
		case int:
			val = int64(v)
		case bool:
			val = v
		default:
			val = strVal
		}
	default:
		if strVal != "" {
			runeLen := int64(utf8.RuneCountInString(strVal))
			if f.Min != nil && runeLen < *f.Min {
				return nil, fmt.Sprintf("%s must be at least %d characters.", f.Label, *f.Min)
			}
			if f.Max != nil && runeLen > *f.Max {
				return nil, fmt.Sprintf("%s must be at most %d characters.", f.Label, *f.Max)
			}
		}
	}

	if f.Validator != nil {
		if msg := f.Validator(val); msg != "" {
			return nil, msg
		}
	}

	return val, ""
}

func validateStringArrayValue(f Field, raw any) (any, string) {
	var items []string
	switch v := raw.(type) {
	case nil:
		items = []string{}
	case []string:
		for _, s := range v {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				items = append(items, trimmed)
			}
		}
	case []any:
		for _, el := range v {
			if el == nil {
				continue
			}
			if trimmed := strings.TrimSpace(fmt.Sprint(el)); trimmed != "" {
				items = append(items, trimmed)
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			items = []string{}
		} else if strings.HasPrefix(trimmed, "[") {
			var decoded []any
			if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
				return nil, fmt.Sprintf("%s must be a valid JSON array.", f.Label)
			}
			for _, el := range decoded {
				if el == nil {
					continue
				}
				if s := strings.TrimSpace(fmt.Sprint(el)); s != "" {
					items = append(items, s)
				}
			}
		} else {
			for _, part := range strings.Split(trimmed, ",") {
				if s := strings.TrimSpace(part); s != "" {
					items = append(items, s)
				}
			}
		}
	default:
		return nil, fmt.Sprintf("%s must be a valid list.", f.Label)
	}

	if items == nil {
		items = []string{}
	}
	if f.Required && len(items) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	encoded, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func validateKeyValue(f Field, raw any) (any, string) {
	obj := make(map[string]string)
	switch v := raw.(type) {
	case nil:
	case map[string]string:
		for k, val := range v {
			if tk := strings.TrimSpace(k); tk != "" {
				obj[tk] = strings.TrimSpace(val)
			}
		}
	case map[string]any:
		for k, val := range v {
			if tk := strings.TrimSpace(k); tk != "" {
				if val == nil {
					obj[tk] = ""
				} else {
					obj[tk] = strings.TrimSpace(fmt.Sprint(val))
				}
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
				return nil, fmt.Sprintf("%s must be a valid JSON object.", f.Label)
			}
			for k, val := range decoded {
				if tk := strings.TrimSpace(k); tk != "" {
					if val == nil {
						obj[tk] = ""
					} else {
						obj[tk] = strings.TrimSpace(fmt.Sprint(val))
					}
				}
			}
		}
	default:
		return nil, fmt.Sprintf("%s must be a valid key-value object.", f.Label)
	}

	if f.Required && len(obj) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	encoded, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func validateBuilderValue(f Field, raw any) (any, string) {
	var items []any
	switch v := raw.(type) {
	case nil:
		items = []any{}
	case []any:
		items = v
	case []map[string]any:
		items = make([]any, len(v))
		for i, m := range v {
			items[i] = m
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			items = []any{}
		} else if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid JSON array.", f.Label)
		}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of blocks.", f.Label)
		}
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of blocks.", f.Label)
		}
	}

	if items == nil {
		items = []any{}
	}
	if f.Required && len(items) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	blockByType := make(map[string]BuilderBlock, len(f.Blocks))
	for _, blk := range f.Blocks {
		blockByType[blk.Type] = blk
	}

	normalized := make([]map[string]any, 0, len(items))
	for idx, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("%s block #%d must be an object.", f.Label, idx+1)
		}
		bType := strings.TrimSpace(fmt.Sprint(m["type"]))
		if bType == "" {
			return nil, fmt.Sprintf("%s block #%d is missing a block type.", f.Label, idx+1)
		}
		dataMap, _ := m["data"].(map[string]any)
		if dataMap == nil {
			dataMap = map[string]any{}
		}

		if blkDef, known := blockByType[bType]; known && len(blkDef.Fields) > 0 {
			cleanData := make(map[string]any, len(blkDef.Fields))
			for _, bf := range blkDef.Fields {
				bv, bErr := validateFieldValue(bf, dataMap[bf.Name])
				if bErr != "" {
					return nil, fmt.Sprintf("%s block #%d (%s): %s", f.Label, idx+1, blkDef.Label, bErr)
				}
				cleanData[bf.Name] = bv
			}
			normalized = append(normalized, map[string]any{
				"type": bType,
				"data": cleanData,
			})
		} else {
			normalized = append(normalized, map[string]any{
				"type": bType,
				"data": dataMap,
			})
		}
	}

	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func validateRepeaterValue(f Field, raw any) (any, string) {
	var items []any
	switch v := raw.(type) {
	case nil:
		items = []any{}
	case []any:
		items = v
	case []map[string]any:
		items = make([]any, len(v))
		for i, m := range v {
			items[i] = m
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			items = []any{}
		} else if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid JSON array.", f.Label)
		}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of items.", f.Label)
		}
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of items.", f.Label)
		}
	}

	if items == nil {
		items = []any{}
	}

	if f.Required && len(items) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	normalized := make([]map[string]any, 0, len(items))
	for idx, item := range items {
		rowMap, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("%s #%d must be an object.", f.Label, idx+1)
		}
		if len(f.SubFields) == 0 {
			normalized = append(normalized, rowMap)
			continue
		}
		cleanRow := make(map[string]any, len(f.SubFields))
		for _, sf := range f.SubFields {
			subVal, subErr := validateFieldValue(sf, rowMap[sf.Name])
			if subErr != "" {
				return nil, fmt.Sprintf("%s #%d: %s", f.Label, idx+1, subErr)
			}
			cleanRow[sf.Name] = subVal
		}
		normalized = append(normalized, cleanRow)
	}

	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func extractFieldValues(res *Resource, payload map[string]any) ([]string, []string, []any, map[string]string) {
	return extractFieldValuesForOp(res, payload, "")
}

func extractFieldValuesForOp(res *Resource, payload map[string]any, op string) ([]string, []string, []any, map[string]string) {
	fields := res.EffectiveFields()
	cols := make([]string, 0, len(fields))
	placeholders := make([]string, 0, len(fields))
	vals := make([]any, 0, len(fields))
	errs := make(map[string]string)

	for _, f := range fields {
		if f.SkipSave || (op != "" && f.HiddenOn == op) {
			continue
		}
		val, errMsg := validateFieldValue(f, payload[f.Name])
		if errMsg != "" {
			errs[f.Name] = errMsg
			continue
		}

		cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
		vals = append(vals, val)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
	}
	return cols, placeholders, vals, errs
}

func (p *Panel) buildCheckUniqueQuery(ctx context.Context, res *Resource, col string, val any, excludeID int64) (string, []any) {
	whereParts := []string{fmt.Sprintf(`%s = $1`, quoteIdent(col))}
	args := []any{val}
	argIdx := 2
	if excludeID > 0 {
		whereParts = append(whereParts, fmt.Sprintf(`"id" != $%d`, argIdx))
		args = append(args, excludeID)
		argIdx++
	}
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendTenantWhere(ctx, res, "", whereParts, args, argIdx)

	q := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE %s)`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
	return q, args
}

func (p *Panel) checkUnique(ctx context.Context, conn *db.DB, res *Resource, col string, val any, excludeID int64) (bool, error) {
	if val == nil || strings.TrimSpace(fmt.Sprint(val)) == "" {
		return false, nil
	}
	q, args := p.buildCheckUniqueQuery(ctx, res, col, val, excludeID)
	var exists bool
	if err := conn.QueryRowContext(ctx, q, args...).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

func (p *Panel) checkUniqueFields(ctx context.Context, conn *db.DB, res *Resource, cols []string, vals []any, excludeID int64) (map[string]string, error) {
	fields := res.EffectiveFields()
	fieldByQuotedCol := make(map[string]Field, len(fields))
	for _, f := range fields {
		if f.Unique {
			fieldByQuotedCol[fmt.Sprintf(`"%s"`, f.Name)] = f
		}
	}
	if len(fieldByQuotedCol) == 0 {
		return nil, nil
	}

	errs := make(map[string]string)
	for i, col := range cols {
		f, ok := fieldByQuotedCol[col]
		if !ok {
			continue
		}
		dup, err := p.checkUnique(ctx, conn, res, f.Name, vals[i], excludeID)
		if err != nil {
			return nil, err
		}
		if dup {
			errs[f.Name] = fmt.Sprintf("%s has already been taken.", f.Label)
		}
	}
	return errs, nil
}

func queryRowsAsMaps(ctx context.Context, conn *db.DB, query string, args ...any) ([]map[string]any, error) {
	sqlRows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer sqlRows.Close()

	colNames, err := sqlRows.Columns()
	if err != nil {
		return nil, err
	}

	out := make([]map[string]any, 0)
	for sqlRows.Next() {
		rawVals := make([]any, len(colNames))
		ptrs := make([]any, len(colNames))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		if err := sqlRows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(colNames))
		for i, name := range colNames {
			switch v := rawVals[i].(type) {
			case []byte:
				trimmed := bytes.TrimSpace(v)
				if len(trimmed) > 0 && trimmed[0] == '[' {
					var decoded []any
					if err := json.Unmarshal(trimmed, &decoded); err == nil {
						m[name] = decoded
						continue
					}
				}
				if len(trimmed) > 0 && trimmed[0] == '{' {
					var decoded map[string]any
					if err := json.Unmarshal(trimmed, &decoded); err == nil {
						m[name] = decoded
						continue
					}
				}
				m[name] = string(v)
			case time.Time:
				if v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 {
					m[name] = v.Format("2006-01-02")
				} else {
					m[name] = v.Format("2006-01-02 15:04:05")
				}
			default:
				m[name] = v
			}
		}
		out = append(out, m)
	}
	return out, sqlRows.Err()
}

type SearchItem struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	URL      string `json:"url"`
}

type SearchGroup struct {
	Slug  string       `json:"slug"`
	Label string       `json:"label"`
	Icon  string       `json:"icon"`
	Items []SearchItem `json:"items"`
}

type StatusBreakdownItem struct {
	Status string `json:"status"`
	Label  string `json:"label"`
	Color  string `json:"color"`
	Count  int64  `json:"count"`
	Amount int64  `json:"amount"`
}

type TopCustomerItem struct {
	ID          int64  `json:"id"`
	CompanyName string `json:"company_name"`
	OrderCount  int64  `json:"order_count"`
	Revenue     int64  `json:"revenue"`
}

type RecentOrderItem struct {
	ID           int64  `json:"id"`
	OrderNumber  string `json:"order_number"`
	CustomerName string `json:"customer_name"`
	ItemSummary  string `json:"item_summary"`
	Status       string `json:"status"`
	Amount       int64  `json:"amount"`
	DueDate      string `json:"due_date"`
}

func (p *Panel) handleGlobalSearch(r *web.Request) *web.Response {
	started := time.Now()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	groups := make([]SearchGroup, 0)

	if q != "" {
		conn := db.From(r)
		qctx, cancel := p.queryCtx(r)
		defer cancel()
		pattern := "%" + q + "%"

		for _, res := range p.Resources {
			if !res.Policy.AllowsView(r) {
				continue
			}

			joins, joinMap := res.relationJoins()
			joinSQL := buildJoinSQL(joins)

			var searchCols []string
			for _, c := range res.Columns {
				if c.Searchable {
					if rj, ok := joinMap[c.Name]; ok {
						searchCols = append(searchCols, fmt.Sprintf(`CAST(%s."%s" AS TEXT) ILIKE $1`, rj.alias, rj.labelCol))
					} else {
						searchCols = append(searchCols, fmt.Sprintf(`CAST(base."%s" AS TEXT) ILIKE $1`, c.Name))
					}
				}
			}
			if len(searchCols) == 0 {
				continue
			}

			whereParts := []string{"(" + strings.Join(searchCols, " OR ") + ")"}
			args := []any{pattern}
			if res.SoftDeletes {
				whereParts = append(whereParts, `base."deleted_at" IS NULL`)
			}
			whereParts, args, _ = p.appendTenantWhere(r, res, "base", whereParts, args, 2)

			selectCols := res.selectColumnsAliased(joins)
			querySQL := fmt.Sprintf(
				`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY base."id" DESC LIMIT 5`,
				strings.Join(selectCols, ", "), res.Table, joinSQL, strings.Join(whereParts, " AND "),
			)
			rows, err := queryRowsAsMaps(qctx, conn, querySQL, args...)
			if err != nil || len(rows) == 0 {
				continue
			}

			items := make([]SearchItem, 0, len(rows))
			for _, row := range rows {
				id, _ := parseNumericValue(row["id"])
				title := ""
				if len(res.Columns) > 0 {
					title = formatSearchColValue(res.Columns[0], row)
				}
				if title == "" {
					title = fmt.Sprintf("#%d", id)
				}

				subParts := make([]string, 0, 2)
				for i := 1; i < len(res.Columns) && len(subParts) < 2; i++ {
					v := formatSearchColValue(res.Columns[i], row)
					if v != "" {
						subParts = append(subParts, v)
					}
				}

				items = append(items, SearchItem{
					ID:       id,
					Title:    title,
					Subtitle: strings.Join(subParts, " · "),
					URL:      fmt.Sprintf("%s/%s?search=%s", p.Prefix, res.Slug, url.QueryEscape(title)),
				})
			}

			if len(items) > 0 {
				groups = append(groups, SearchGroup{
					Slug:  res.Slug,
					Label: res.Label,
					Icon:  res.Icon,
					Items: items,
				})
			}
		}
	}

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{
		"query":     q,
		"server_ms": ms,
		"groups":    groups,
	})
}

func formatSearchColValue(c Column, row map[string]any) string {
	var raw any
	if c.RelationTable != "" {
		raw = row[c.Name+"__label"]
	} else {
		raw = row[c.Name]
	}
	if raw == nil {
		return ""
	}
	switch c.Type {
	case "money":
		if n, ok := parseNumericValue(raw); ok {
			return formatUSD(n)
		}
	case "badge":
		key := strings.TrimSpace(fmt.Sprint(raw))
		if lbl, ok := c.Labels[key]; ok && lbl != "" {
			return lbl
		}
		return key
	}
	return strings.TrimSpace(fmt.Sprint(raw))
}

func (p *Panel) handleDashboard(r *web.Request) *web.Response {
	started := time.Now()
	conn := db.From(r)
	nav := p.navigation(r)
	qctx, cancel := p.queryCtx(r)
	defer cancel()

	var hasDemoTables bool
	if conn != nil {
		_ = conn.QueryRowContext(
			qctx,
			`SELECT to_regclass('public.orders') IS NOT NULL AND to_regclass('public.customers') IS NOT NULL`,
		).Scan(&hasDemoTables)
	}

	var kpis []StatCard
	statusBreakdown := make([]StatusBreakdownItem, 0)
	topCustomers := make([]TopCustomerItem, 0)
	recentOrders := make([]RecentOrderItem, 0)

	if hasDemoTables {
		// 1. KPI aggregates
		var activeOrders, totalPipeline, enterpriseCustomers int64
		_ = conn.QueryRowContext(qctx, `SELECT COUNT(*), COALESCE(SUM("amount"), 0) FROM "orders" WHERE "status" != 'cancelled'`).Scan(&activeOrders, &totalPipeline)
		_ = conn.QueryRowContext(qctx, `SELECT COUNT(*) FROM "customers" WHERE "rank" = 'vip'`).Scan(&enterpriseCustomers)

		var avgOrderValue int64
		if activeOrders > 0 {
			avgOrderValue = totalPipeline / activeOrders
		}

		kpis = []StatCard{
			{
				Label:       "Total Pipeline Value",
				Value:       formatUSD(totalPipeline),
				Description: "Excluding cancelled",
				Tone:        "emerald",
			},
			{
				Label:       "Active Orders",
				Value:       formatCommas(activeOrders),
				Description: "Live PostgreSQL aggregate",
				Tone:        "default",
			},
			{
				Label:       "Enterprise Customers",
				Value:       formatCommas(enterpriseCustomers),
				Description: "Priority SLA tier",
				Tone:        "sky",
			},
			{
				Label:       "Avg Order Value",
				Value:       formatUSD(avgOrderValue),
				Description: "Across active orders",
				Tone:        "amber",
			},
		}

		// 2. Order status breakdown
		statusMeta := map[string]struct {
			Label string
			Color string
		}{
			"pending":    {Label: "Pending", Color: "amber"},
			"processing": {Label: "Processing", Color: "sky"},
			"shipped":    {Label: "Shipped", Color: "indigo"},
			"completed":  {Label: "Completed", Color: "emerald"},
			"cancelled":  {Label: "Cancelled", Color: "rose"},
		}
		statusOrder := []string{"pending", "processing", "shipped", "completed", "cancelled"}
		statusCounts := make(map[string]StatusBreakdownItem)

		if sbRows, err := conn.QueryContext(qctx, `SELECT "status", COUNT(*), COALESCE(SUM("amount"), 0) FROM "orders" GROUP BY "status"`); err == nil {
			for sbRows.Next() {
				var st string
				var cnt, amt int64
				if err := sbRows.Scan(&st, &cnt, &amt); err == nil {
					meta, ok := statusMeta[st]
					lbl := st
					col := "default"
					if ok {
						lbl = meta.Label
						col = meta.Color
					}
					statusCounts[st] = StatusBreakdownItem{
						Status: st,
						Label:  lbl,
						Color:  col,
						Count:  cnt,
						Amount: amt,
					}
				}
			}
			_ = sbRows.Close()
		}

		statusBreakdown = make([]StatusBreakdownItem, 0, len(statusOrder))
		seenStatus := make(map[string]bool)
		for _, st := range statusOrder {
			seenStatus[st] = true
			if item, ok := statusCounts[st]; ok {
				statusBreakdown = append(statusBreakdown, item)
			} else {
				meta := statusMeta[st]
				statusBreakdown = append(statusBreakdown, StatusBreakdownItem{
					Status: st,
					Label:  meta.Label,
					Color:  meta.Color,
					Count:  0,
					Amount: 0,
				})
			}
		}
		for st, item := range statusCounts {
			if !seenStatus[st] {
				statusBreakdown = append(statusBreakdown, item)
			}
		}

		// 3. Top 6 customers by order revenue
		topCustomers = make([]TopCustomerItem, 0, 6)
		topSQL := `
			SELECT c."id", c."company_name", COUNT(o."id") AS order_count, COALESCE(SUM(o."amount"), 0) AS revenue
			FROM "customers" c
			LEFT JOIN "orders" o ON o."customer_id" = c."id" AND o."status" != 'cancelled'
			GROUP BY c."id", c."company_name"
			ORDER BY revenue DESC, c."id" ASC
			LIMIT 6
		`
		if tcRows, err := conn.QueryContext(qctx, topSQL); err == nil {
			for tcRows.Next() {
				var item TopCustomerItem
				if err := tcRows.Scan(&item.ID, &item.CompanyName, &item.OrderCount, &item.Revenue); err == nil {
					topCustomers = append(topCustomers, item)
				}
			}
			_ = tcRows.Close()
		}

		// 4. Recent 8 orders joined with customers.company_name
		recentOrders = make([]RecentOrderItem, 0, 8)
		recentSQL := `
			SELECT o."id", o."order_number", COALESCE(c."company_name", o."customer_name", '') AS customer_name,
			       o."item_summary", o."status", o."amount", o."due_date"
			FROM "orders" o
			LEFT JOIN "customers" c ON o."customer_id" = c."id"
			ORDER BY o."id" DESC
			LIMIT 8
		`
		if roRows, err := conn.QueryContext(qctx, recentSQL); err == nil {
			for roRows.Next() {
				var item RecentOrderItem
				if err := roRows.Scan(&item.ID, &item.OrderNumber, &item.CustomerName, &item.ItemSummary, &item.Status, &item.Amount, &item.DueDate); err == nil {
					recentOrders = append(recentOrders, item)
				}
			}
			_ = roRows.Close()
		}
	} else {
		tones := []string{"emerald", "default", "sky", "amber"}
		navCounts := make(map[string]int64, len(nav))
		for _, item := range nav {
			if item.Kind == "" || item.Kind == "resource" {
				navCounts[item.Slug] = item.Count
			}
		}
		limit := len(p.Resources)
		if limit > 4 {
			limit = 4
		}
		kpis = make([]StatCard, 0, limit)
		for i := 0; i < limit; i++ {
			res := p.Resources[i]
			desc := res.Group
			if desc == "" {
				desc = "Total records"
			}
			kpis = append(kpis, StatCard{
				Label:       res.Label,
				Value:       formatCommas(navCounts[res.Slug]),
				Description: desc,
				Tone:        tones[i%len(tones)],
			})
		}
	}

	serverMs := float64(time.Since(started).Microseconds()) / 1000.0

	dashFilters := make(map[string]string)
	for _, f := range p.DashboardFilters {
		if v := strings.TrimSpace(r.URL.Query().Get("filter_" + f.Name)); v != "" {
			dashFilters[f.Name] = v
		}
	}

	return inertia.Render("Admin/Dashboard", inertia.Props{
		"panelTitle":       p.Title,
		"prefix":           p.Prefix,
		"panel":            p.panelMeta(r),
		"navigation":       nav,
		"serverMs":         serverMs,
		"kpis":             kpis,
		"statusBreakdown":  statusBreakdown,
		"topCustomers":     topCustomers,
		"recentOrders":     recentOrders,
		"widgets":          resolveWidgets(r, p.Widgets, dashFilters),
		"dashboardFilters": p.DashboardFilters,
		"activeFilters":    dashFilters,
		"pollIntervalSec":  p.DashboardPollSec,
		"flash":            r.Session().Get("flash"),
		"notifications":    p.popSessionNotifications(r),
	})
}

func formatUSD(n int64) string {
	return "$" + formatCommas(n)
}

func formatCommas(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}
