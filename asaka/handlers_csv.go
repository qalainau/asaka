package asaka

import (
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

	"go.laravel.com/db"
	"go.laravel.com/web"
)

func (p *Panel) handleImportCSV(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}

	var reader io.Reader
	dryRun := isDryRunQuery(r)
	filename := "upload.csv"
	const maxSyncCSVBytes = 10 << 20 // 10 MiB ceiling for synchronous CSV import
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		var body struct {
			CSV      string `json:"csv"`
			DryRun   bool   `json:"dry_run"`
			Filename string `json:"filename"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, maxSyncCSVBytes)).Decode(&body); err != nil {
			r.Session().Flash("flash", p.tr(r).T("importFailedJSON"))
			return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
		}
		if body.DryRun {
			dryRun = true
		}
		if strings.TrimSpace(body.Filename) != "" {
			filename = strings.TrimSpace(body.Filename)
		}
		reader = strings.NewReader(body.CSV)
	} else {
		if err := r.ParseMultipartForm(maxSyncCSVBytes); err != nil {
			r.Session().Flash("flash", p.tr(r).T("importFailedFile"))
			return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
		}
		if v := strings.ToLower(strings.TrimSpace(r.FormValue("dry_run"))); v == "true" || v == "1" {
			dryRun = true
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			if csvText := r.FormValue("csv"); strings.TrimSpace(csvText) != "" {
				reader = io.LimitReader(strings.NewReader(csvText), maxSyncCSVBytes)
			} else {
				r.Session().Flash("flash", p.tr(r).T("importFailedNoInput"))
				return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
			}
		} else {
			defer file.Close()
			if header != nil && header.Filename != "" {
				filename = header.Filename
			}
			reader = io.LimitReader(file, maxSyncCSVBytes)
		}
	}

	if dryRun {
		report, err := p.dryRunImportCSV(r, res, reader)
		if err != nil {
			return web.JSON(map[string]any{"errors": map[string]string{"_form": err.Error()}}).WithStatus(http.StatusUnprocessableEntity)
		}
		return web.JSON(report)
	}
	_ = filename

	const maxImportRows = 200
	parsedRows, parseSkipped, err := parseCSVRows(res, reader, maxImportRows)
	if err != nil {
		r.Session().Flash("flash", p.tr(r).T("importFailed", "error", err.Error()))
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	if res.Model != nil {
		return p.importCSVModel(r, res, parsedRows, parseSkipped)
	}

	conn := db.From(r)
	imported := 0
	skipped := parseSkipped
	var refused []string // the rows that BeforeCreate refused, with its message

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
		fkKeys := newFKCache()

		for n, payload := range parsedRows {
			if res.Hooks.BeforeCreate != nil {
				var hookErr error
				if payload, hookErr = res.Hooks.BeforeCreate(r, payload); hookErr != nil {
					skipped++
					refused = append(refused, fmt.Sprintf("row %d: %s", n+1, hookErr.Error()))
					continue
				}
			}
			cols, placeholders, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "create")
			if len(fieldErrs) > 0 {
				skipped++
				continue
			}

			if uniqueErrs, err := p.checkUniqueFieldsCached(r, tx, res, cols, vals, 0, fkKeys); err != nil || len(uniqueErrs) > 0 {
				skipped++
				continue
			}

			cols, placeholders, vals = p.pinTenantColumn(r, res, cols, placeholders, vals)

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
			insertedID, err := insertReturningID(r, sp, dialectOf(sp), sqlStr, vals...)
			if err != nil {
				_ = sp.Rollback(r)
				skipped++
				continue
			}
			if err := sp.Commit(r); err != nil {
				return web.Fail(err)
			}
			if res.Hooks.AfterCreate != nil {
				_ = res.Hooks.AfterCreate(r, insertedID, payload)
			}
			imported++
		}

		if err := tx.Commit(r); err != nil {
			return web.Fail(err)
		}
		committed = true
	}

	p.recordActivity(r, res.Slug, nil, "import_csv", importSummary(translator{}, imported, skipped, refused))
	r.Session().Flash("flash", importSummary(p.tr(r), imported, skipped, refused))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

// buildFilterWhere constructs parameterized SQL predicates for select, date_range, number_range, ternary, custom, trashed, and query_builder filters.
func buildFilterWhere(res *Resource, q url.Values, whereParts []string, args []any, argIdx int) (map[string]string, []string, []any, int) {
	return buildFilterWhereFor(Dialect(""), res, q, whereParts, args, argIdx)
}

// buildFilterWhereFor is buildFilterWhere for the quoting of d.
func buildFilterWhereFor(
	d Dialect,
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
		case "shared_tags":
			val := strings.TrimSpace(q.Get("filter_" + f.Name))
			if val != "" {
				pool := f.SharedTagsPool
				if pool == "" {
					pool = f.Name
				}
				clause, tagArgs, nextIdx := sharedTagsFilterClause(d, res, pool, val, argIdx)
				if clause != "" {
					activeFilters[f.Name] = val
					whereParts = append(whereParts, clause)
					args = append(args, tagArgs...)
					argIdx = nextIdx
				}
			}
		case "query_builder":
			raw := strings.TrimSpace(q.Get("filter_" + f.Name))
			if raw != "" {
				clause, qbArgs, nextIdx := buildQueryBuilderClause(f, raw, argIdx, d)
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
					rebased := rebaseSQLFor(d, f.WhereSQL, argIdx)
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
	if err := notEditableMapped(fields, colIndexToField); err != nil {
		return nil, 0, err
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
			break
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
// RecordActivity writes an entry to the panel's activity log when EnableActivityLog is true.
func (p *Panel) RecordActivity(ctx context.Context, resourceSlug string, recordID *int64, action, summary string) {
	p.recordActivity(ctx, resourceSlug, recordID, action, summary)
}

func (p *Panel) recordActivity(ctx context.Context, resourceSlug string, recordID *int64, action, summary string) {
	var key any
	if recordID != nil {
		key = *recordID
	}
	p.recordActivityKey(ctx, resourceSlug, key, action, summary, nil)
}

// The write is best-effort, as it always was: a failing insert never blocks
// the edit that it logs.
//
// recordActivityKey is recordActivity for a record of any key type. An integer
// key goes into record_id; any other key leaves it NULL (record_id is a
// BIGINT), so the caller puts the key in the summary. The changes are written
// only when activity_logs has a changes column.
func (p *Panel) recordActivityKey(ctx context.Context, resourceSlug string, key any, action, summary string, changes []fieldChange) {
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
	if n, ok := key.(int64); ok {
		recVal = n
	}
	var q string
	var args []any
	if p.activityHasChanges(ctx) {
		meta := p.resolveAuditMeta(ctx)
		q, args = p.Dialect.RewriteSQLWithArgs(
			`INSERT INTO "activity_logs" ("resource_slug", "record_id", "action", "summary", "changes", "created_at") VALUES ($1, $2, $3, $4, $5, $6)`,
			resourceSlug, recVal, action, summary, changesWithMetaJSON(changes, meta), time.Now(),
		)
	} else {
		q, args = p.Dialect.RewriteSQLWithArgs(
			`INSERT INTO "activity_logs" ("resource_slug", "record_id", "action", "summary", "created_at") VALUES ($1, $2, $3, $4, $5)`,
			resourceSlug, recVal, action, summary, time.Now(),
		)
	}
	insert := func(ctx context.Context) error {
		_, err := db.From(ctx).ExecContext(ctx, q, args...)
		return err
	}
	if db.InTransaction(ctx) {
		// A savepoint keeps a failed insert from aborting the caller's PostgreSQL transaction.
		_ = db.Transaction(ctx, insert)
		return
	}
	_ = insert(ctx)
}

func (p *Panel) handleExportCSV(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	joins, joinMap := res.relationJoins()
	joinSQL, args := p.joinSQLFor(r, res, joins)
	selectCols := res.selectColumnsAliased(joins)
	if res.Policy.CanViewRecord != nil {
		selectCols = res.selectColumnsForPolicy(joins)
	}

	whereParts := []string{"1=1"}
	argIdx := len(args) + 1

	whereParts, args, argIdx = p.appendReadWhere(r, res, "base", whereParts, args, argIdx)
	_, whereParts, args, argIdx = buildFilterWhereFor(p.Dialect, res, r.URL.Query(), whereParts, args, argIdx)

	search := strings.TrimSpace(r.URL.Query().Get("search"))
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

	whereClause := " WHERE " + strings.Join(whereParts, " AND ")
	sqlStr, finalArgs := p.Dialect.RewriteSQLWithArgs(
		fmt.Sprintf(`SELECT %s FROM %s AS base%s%s ORDER BY base."id" DESC LIMIT 50000`, strings.Join(selectCols, ", "), quoteIdent(res.Table), joinSQL, whereClause),
		args...,
	)
	conn := db.From(r)
	reqCtx := r.Context()

	return web.Stream(func(out io.Writer) error {
		qctx, cancel := p.queryCtx(reqCtx)
		defer cancel()

		sqlRows, err := conn.QueryContext(qctx, sqlStr, finalArgs...)
		if err != nil {
			return err
		}
		defer sqlRows.Close()

		colNames, err := sqlRows.Columns()
		if err != nil {
			return err
		}

		// UTF-8 BOM for Excel compatibility
		if _, err := io.WriteString(out, "\xEF\xBB\xBF"); err != nil {
			return err
		}
		cw := csv.NewWriter(out)

		headers := make([]string, 0, len(res.Columns)+1)
		headers = append(headers, "ID")
		for _, c := range res.Columns {
			headers = append(headers, neutralizeCSVCell(c.Label))
		}
		if err := cw.Write(headers); err != nil {
			return err
		}

		rawVals := make([]any, len(colNames))
		ptrs := make([]any, len(colNames))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		line := make([]string, len(res.Columns)+1)
		rowCount := 0

		colIdx := make(map[string]int, len(colNames))
		for i, name := range colNames {
			colIdx[name] = i
		}

		for sqlRows.Next() {
			if err := sqlRows.Scan(ptrs...); err != nil {
				return err
			}
			if res.Policy.CanViewRecord != nil {
				rowMap := make(map[string]any, len(colNames))
				for i, name := range colNames {
					v := rawVals[i]
					if b, ok := v.([]byte); ok {
						rowMap[name] = string(b)
					} else {
						rowMap[name] = v
					}
				}
				if !res.Policy.AllowsViewRecord(r, rowMap) {
					continue
				}
			}
			line[0] = ""
			if idx, ok := colIdx["id"]; ok && rawVals[idx] != nil {
				line[0] = neutralizeCSVCell(formatCSVScanVal(rawVals[idx]))
			}
			for i, c := range res.Columns {
				key := c.Name
				if c.RelationTable != "" {
					key = c.Name + "__label"
				}
				if idx, ok := colIdx[key]; ok && rawVals[idx] != nil {
					line[i+1] = neutralizeCSVCell(formatCSVScanVal(rawVals[idx]))
				} else {
					line[i+1] = ""
				}
			}
			if err := cw.Write(line); err != nil {
				return err
			}
			rowCount++
			if rowCount%256 == 0 {
				cw.Flush()
				if err := cw.Error(); err != nil {
					return err
				}
			}
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return err
		}
		return sqlRows.Err()
	}).
		WithHeader("Content-Type", "text/csv; charset=utf-8").
		WithHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, res.Slug))
}

func formatCSVScanVal(v any) string {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.Format(time.RFC3339)
	default:
		return fmt.Sprint(x)
	}
}

func (res *Resource) selectColumnsAliased(joins []relationJoin) []string {
	seen := map[string]bool{"id": true}
	cols := []string{`base."id"`}
	for _, c := range res.Columns {
		if c.SharedTagsPool != "" || c.Type == "media" {
			continue
		}
		if !seen[c.Name] {
			seen[c.Name] = true
			cols = append(cols, fmt.Sprintf(`base."%s"`, c.Name))
		}
	}
	for _, f := range res.EffectiveFields() {
		if res.hasManySyncField(f.Name) || f.SharedTagsPool != "" || f.Type == "media" {
			continue
		}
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
	for _, f := range res.EffectiveFields() {
		if f.RelationTable == "" || f.RelationLabelCol == "" || f.AsyncSearch {
			continue
		}
		opts := p.relationFieldOptions(r, conn, res, f, 500)
		out[f.Name] = opts
	}
	return out
}

// importSummary is the flash of a synchronous import: the counts, and the
// message of the first rows that BeforeCreate refused.
func importSummary(t translator, imported, skipped int, refused []string) string {
	msg := t.T("importSummary", "imported", imported, "skipped", skipped)
	if len(refused) > 3 {
		refused = append(refused[:3:3], t.T("importMore", "count", len(refused)-3))
	}
	if len(refused) > 0 {
		msg += ": " + strings.Join(refused, "; ")
	}
	return msg
}

func (p *Panel) relationFieldOptions(r *web.Request, conn *db.DB, res *Resource, f Field, limit int) []Option {
	qctx, cancel := p.queryCtx(r)
	defer cancel()
	whereParts, args, _ := p.appendTargetOptionWhere(r, res, f.RelationTable, nil, nil, 1)
	whereClause := ""
	if len(whereParts) > 0 {
		whereClause = " WHERE " + strings.Join(whereParts, " AND ")
	}
	q := fmt.Sprintf(`SELECT "id", %s FROM %s%s ORDER BY %s ASC, "id" LIMIT %d`, quoteIdent(f.RelationLabelCol), quoteIdent(f.RelationTable), whereClause, quoteIdent(f.RelationLabelCol), limit)
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	sqlRows, err := conn.QueryContext(qctx, q, args...)
	if err != nil {
		return nil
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
	return opts
}
