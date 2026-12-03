package panel

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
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
	Slug          string        `json:"slug"`
	Label         string        `json:"label"`
	SingularLabel string        `json:"singular_label"`
	Icon          string        `json:"icon"`
	Group         string        `json:"group"`
	Columns       []Column      `json:"columns"`
	Filters       []Filter      `json:"filters"`
	Fields        []Field       `json:"fields"`
	Relations     []RelationTab `json:"relations,omitempty"`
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

	activeFilters := make(map[string]string)
	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1

	// Whitelist filters
	for _, f := range res.Filters {
		val := strings.TrimSpace(r.URL.Query().Get("filter_" + f.Name))
		if val != "" {
			activeFilters[f.Name] = val
			whereParts = append(whereParts, fmt.Sprintf(`base."%s" = $%d`, f.Name, argIdx))
			args = append(args, val)
			argIdx++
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

	var total int64
	countJoinSQL := ""
	if search != "" {
		countJoinSQL = joinSQL
	}
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" AS base%s WHERE %s`, res.Table, countJoinSQL, whereSQL)
	if err := conn.QueryRowContext(r, countSQL, args...).Scan(&total); err != nil {
		return web.Fail(err)
	}

	selectCols := res.selectColumnsAliased(joins)
	orderExpr := fmt.Sprintf(`base."%s" %s, base."id" DESC`, validSort, strings.ToUpper(sortDir))
	if rj, ok := joinMap[validSort]; ok {
		orderExpr = fmt.Sprintf(`%s."%s" %s NULLS LAST, base."id" DESC`, rj.alias, rj.labelCol, strings.ToUpper(sortDir))
	}

	offset := (page - 1) * perPage
	querySQL := fmt.Sprintf(
		`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY %s LIMIT $%d OFFSET $%d`,
		strings.Join(selectCols, ", "), res.Table, joinSQL, whereSQL, orderExpr, argIdx, argIdx+1,
	)
	queryArgs := append(append([]any{}, args...), perPage, offset)

	rows, err := queryRowsAsMaps(r, conn, querySQL, queryArgs...)
	if err != nil {
		return web.Fail(err)
	}

	relationOptions := loadRelationOptions(r, conn, res)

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

	return inertia.Render("Admin/ResourceIndex", inertia.Props{
		"panelTitle": p.Title,
		"prefix":     p.Prefix,
		"navigation": nav,
		"schema": ResourceSchema{
			Slug:          res.Slug,
			Label:         res.Label,
			SingularLabel: res.SingularLabel,
			Icon:          res.Icon,
			Group:         res.Group,
			Columns:       res.Columns,
			Filters:       res.Filters,
			Fields:        res.Fields,
			Relations:     res.Relations,
		},
		"relationOptions": relationOptions,
		"stats":           stats,
		"records":         rows,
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
			"filters":  activeFilters,
		},
		"flash": r.Session().Get("flash"),
	})
}

func (p *Panel) handleStore(r *web.Request, res *Resource) *web.Response {
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	cols, placeholders, vals, fieldErrs := extractFieldValues(res, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	now := time.Now()
	cols = append(cols, `"created_at"`, `"updated_at"`)
	placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)+1), fmt.Sprintf("$%d", len(vals)+2))
	vals = append(vals, now, now)

	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s)`,
		res.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	if _, err := db.From(r).ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
	}

	r.Session().Flash("flash", fmt.Sprintf("Created %s successfully.", res.SingularLabel))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleUpdate(r *web.Request, res *Resource) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	cols, _, vals, fieldErrs := extractFieldValues(res, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	setParts := make([]string, 0, len(cols)+1)
	for i, col := range cols {
		setParts = append(setParts, fmt.Sprintf("%s = $%d", col, i+1))
	}
	setParts = append(setParts, fmt.Sprintf(`"updated_at" = $%d`, len(vals)+1))
	vals = append(vals, time.Now(), id)

	sqlStr := fmt.Sprintf(
		`UPDATE "%s" SET %s WHERE "id" = $%d`,
		res.Table, strings.Join(setParts, ", "), len(vals),
	)
	if _, err := db.From(r).ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
	}

	r.Session().Flash("flash", fmt.Sprintf("Updated %s #%d.", res.SingularLabel, id))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleInlineUpdate(r *web.Request, res *Resource) *web.Response {
	started := time.Now()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	var body struct {
		Field string `json:"field"`
		Value any    `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return web.Abort(http.StatusBadRequest)
	}

	// Whitelist editable field
	var targetField *Field
	for i := range res.Fields {
		if res.Fields[i].Name == body.Field {
			targetField = &res.Fields[i]
			break
		}
	}
	if targetField == nil {
		return web.Abort(http.StatusUnprocessableEntity)
	}

	var dbVal any
	switch targetField.Type {
	case "number":
		n, ok := parseNumericValue(body.Value)
		if !ok {
			return web.JSON(map[string]any{"error": fmt.Sprintf("%s must be a valid number.", targetField.Label)}).WithStatus(http.StatusUnprocessableEntity)
		}
		dbVal = n
	case "belongs_to":
		if body.Value == nil || strings.TrimSpace(fmt.Sprint(body.Value)) == "" {
			if targetField.Required {
				return web.JSON(map[string]any{"error": fmt.Sprintf("%s is required.", targetField.Label)}).WithStatus(http.StatusUnprocessableEntity)
			}
			dbVal = nil
		} else {
			n, ok := parseNumericValue(body.Value)
			if !ok {
				return web.JSON(map[string]any{"error": fmt.Sprintf("%s must be a valid selection.", targetField.Label)}).WithStatus(http.StatusUnprocessableEntity)
			}
			dbVal = n
		}
	default:
		strVal := ""
		if body.Value != nil {
			strVal = strings.TrimSpace(fmt.Sprint(body.Value))
		}
		if targetField.Required && strVal == "" {
			return web.JSON(map[string]any{"error": fmt.Sprintf("%s is required.", targetField.Label)}).WithStatus(http.StatusUnprocessableEntity)
		}
		dbVal = strVal
	}

	sqlStr := fmt.Sprintf(`UPDATE "%s" SET "%s" = $1, "updated_at" = $2 WHERE "id" = $3`, res.Table, body.Field)
	if _, err := db.From(r).ExecContext(r, sqlStr, dbVal, time.Now(), id); err != nil {
		return web.Fail(err)
	}

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{"ok": true, "server_ms": ms})
}

func (p *Panel) handleRelated(r *web.Request, res *Resource) *web.Response {
	started := time.Now()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	relSlug := r.PathValue("relSlug")
	var rel *RelationTab
	for i := range res.Relations {
		if res.Relations[i].Slug == relSlug {
			rel = &res.Relations[i]
			break
		}
	}
	if rel == nil {
		return web.Abort(http.StatusNotFound)
	}

	conn := db.From(r)
	var total int64
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE "%s" = $1`, rel.Table, rel.ForeignKey)
	if err := conn.QueryRowContext(r, countSQL, id).Scan(&total); err != nil {
		return web.Fail(err)
	}

	seen := map[string]bool{"id": true}
	selectCols := []string{`"id"`}
	for _, c := range rel.Columns {
		if !seen[c.Name] {
			seen[c.Name] = true
			selectCols = append(selectCols, fmt.Sprintf(`"%s"`, c.Name))
		}
	}

	querySQL := fmt.Sprintf(
		`SELECT %s FROM "%s" WHERE "%s" = $1 ORDER BY "id" DESC LIMIT 50`,
		strings.Join(selectCols, ", "), rel.Table, rel.ForeignKey,
	)
	rows, err := queryRowsAsMaps(r, conn, querySQL, id)
	if err != nil {
		return web.Fail(err)
	}

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{
		"records":   rows,
		"total":     total,
		"server_ms": ms,
	})
}

func (p *Panel) handleDestroy(r *web.Request, res *Resource) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	if _, err := db.From(r).ExecContext(r, fmt.Sprintf(`DELETE FROM "%s" WHERE "id" = $1`, res.Table), id); err != nil {
		return web.Fail(err)
	}

	r.Session().Flash("flash", fmt.Sprintf("Deleted %s #%d.", res.SingularLabel, id))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleBulkDelete(r *web.Request, res *Resource) *web.Response {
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

	ph := make([]string, len(body.IDs))
	args := make([]any, len(body.IDs))
	for i, id := range body.IDs {
		ph[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	sqlStr := fmt.Sprintf(`DELETE FROM "%s" WHERE "id" IN (%s)`, res.Table, strings.Join(ph, ", "))
	if _, err := db.From(r).ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}

	r.Session().Flash("flash", fmt.Sprintf("Deleted %d %s(s).", len(body.IDs), res.SingularLabel))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleExportCSV(r *web.Request, res *Resource) *web.Response {
	joins, _ := res.relationJoins()
	joinSQL := buildJoinSQL(joins)
	selectCols := res.selectColumnsAliased(joins)
	sqlStr := fmt.Sprintf(`SELECT %s FROM "%s" AS base%s ORDER BY base."id" DESC LIMIT 5000`, strings.Join(selectCols, ", "), res.Table, joinSQL)
	rows, err := queryRowsAsMaps(r, db.From(r), sqlStr)
	if err != nil {
		return web.Fail(err)
	}

	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF") // UTF-8 BOM for Excel
	w := csv.NewWriter(&buf)

	headers := make([]string, 0, len(res.Columns)+1)
	headers = append(headers, "ID")
	for _, c := range res.Columns {
		headers = append(headers, c.Label)
	}
	_ = w.Write(headers)

	for _, row := range rows {
		line := make([]string, 0, len(res.Columns)+1)
		line = append(line, fmt.Sprint(row["id"]))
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
				line = append(line, fmt.Sprint(v))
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
	for _, f := range res.Fields {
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

func loadRelationOptions(r *web.Request, conn *db.DB, res *Resource) map[string][]Option {
	out := make(map[string][]Option)
	for _, f := range res.Fields {
		if f.RelationTable == "" || f.RelationLabelCol == "" {
			continue
		}
		q := fmt.Sprintf(`SELECT "id", "%s" FROM "%s" ORDER BY "%s" ASC LIMIT 500`, f.RelationLabelCol, f.RelationTable, f.RelationLabelCol)
		sqlRows, err := conn.QueryContext(r, q)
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

func extractFieldValues(res *Resource, payload map[string]any) ([]string, []string, []any, map[string]string) {
	cols := make([]string, 0, len(res.Fields))
	placeholders := make([]string, 0, len(res.Fields))
	vals := make([]any, 0, len(res.Fields))
	errs := make(map[string]string)

	for _, f := range res.Fields {
		raw := payload[f.Name]
		strVal := strings.TrimSpace(fmt.Sprint(raw))
		if raw == nil {
			strVal = ""
		}

		if f.Required && strVal == "" {
			errs[f.Name] = fmt.Sprintf("%s is required.", f.Label)
			continue
		}

		var val any = strVal
		switch f.Type {
		case "number":
			if strVal == "" {
				val = int64(0)
			} else if n, ok := parseNumericValue(raw); ok {
				val = n
			} else {
				errs[f.Name] = fmt.Sprintf("%s must be a valid number.", f.Label)
				continue
			}
		case "belongs_to":
			if strVal == "" {
				val = nil
			} else if n, ok := parseNumericValue(raw); ok {
				val = n
			} else {
				errs[f.Name] = fmt.Sprintf("%s must be a valid selection.", f.Label)
				continue
			}
		}

		cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
		vals = append(vals, val)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
	}
	return cols, placeholders, vals, errs
}

func queryRowsAsMaps(r *web.Request, conn *db.DB, query string, args ...any) ([]map[string]any, error) {
	sqlRows, err := conn.QueryContext(r, query, args...)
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
				m[name] = string(v)
			case time.Time:
				m[name] = v.Format("2006-01-02")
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
		pattern := "%" + q + "%"

		for _, res := range p.Resources {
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

			selectCols := res.selectColumnsAliased(joins)
			querySQL := fmt.Sprintf(
				`SELECT %s FROM "%s" AS base%s WHERE (%s) ORDER BY base."id" DESC LIMIT 5`,
				strings.Join(selectCols, ", "), res.Table, joinSQL, strings.Join(searchCols, " OR "),
			)
			rows, err := queryRowsAsMaps(r, conn, querySQL, pattern)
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

	// 1. KPI aggregates
	var activeOrders, totalPipeline, enterpriseCustomers int64
	_ = conn.QueryRowContext(r, `SELECT COUNT(*), COALESCE(SUM("amount"), 0) FROM "orders" WHERE "status" != 'cancelled'`).Scan(&activeOrders, &totalPipeline)
	_ = conn.QueryRowContext(r, `SELECT COUNT(*) FROM "customers" WHERE "rank" = 'vip'`).Scan(&enterpriseCustomers)

	var avgOrderValue int64
	if activeOrders > 0 {
		avgOrderValue = totalPipeline / activeOrders
	}

	kpis := []StatCard{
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

	if sbRows, err := conn.QueryContext(r, `SELECT "status", COUNT(*), COALESCE(SUM("amount"), 0) FROM "orders" GROUP BY "status"`); err == nil {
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

	statusBreakdown := make([]StatusBreakdownItem, 0, len(statusOrder))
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
	topCustomers := make([]TopCustomerItem, 0, 6)
	topSQL := `
		SELECT c."id", c."company_name", COUNT(o."id") AS order_count, COALESCE(SUM(o."amount"), 0) AS revenue
		FROM "customers" c
		LEFT JOIN "orders" o ON o."customer_id" = c."id" AND o."status" != 'cancelled'
		GROUP BY c."id", c."company_name"
		ORDER BY revenue DESC, c."id" ASC
		LIMIT 6
	`
	if tcRows, err := conn.QueryContext(r, topSQL); err == nil {
		for tcRows.Next() {
			var item TopCustomerItem
			if err := tcRows.Scan(&item.ID, &item.CompanyName, &item.OrderCount, &item.Revenue); err == nil {
				topCustomers = append(topCustomers, item)
			}
		}
		_ = tcRows.Close()
	}

	// 4. Recent 8 orders joined with customers.company_name
	recentOrders := make([]RecentOrderItem, 0, 8)
	recentSQL := `
		SELECT o."id", o."order_number", COALESCE(c."company_name", o."customer_name", '') AS customer_name,
		       o."item_summary", o."status", o."amount", o."due_date"
		FROM "orders" o
		LEFT JOIN "customers" c ON o."customer_id" = c."id"
		ORDER BY o."id" DESC
		LIMIT 8
	`
	if roRows, err := conn.QueryContext(r, recentSQL); err == nil {
		for roRows.Next() {
			var item RecentOrderItem
			if err := roRows.Scan(&item.ID, &item.OrderNumber, &item.CustomerName, &item.ItemSummary, &item.Status, &item.Amount, &item.DueDate); err == nil {
				recentOrders = append(recentOrders, item)
			}
		}
		_ = roRows.Close()
	}

	nav := p.navigation(r)
	serverMs := float64(time.Since(started).Microseconds()) / 1000.0

	return inertia.Render("Admin/Dashboard", inertia.Props{
		"panelTitle":      p.Title,
		"prefix":          p.Prefix,
		"navigation":      nav,
		"serverMs":        serverMs,
		"kpis":            kpis,
		"statusBreakdown": statusBreakdown,
		"topCustomers":    topCustomers,
		"recentOrders":    recentOrders,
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
