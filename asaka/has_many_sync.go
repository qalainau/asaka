package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// HasManySync declares a normalized child table that is created, updated,
// reordered, and deleted atomically inside the parent Resource's create/update
// transaction (designed for invoice/order line-item grids and Warp Repeater).
//
// When a parent form submits payload[Field] as an array of row objects:
//   - Existing rows carrying an "id" that belongs to this parent are updated.
//   - Rows without "id" are inserted with ForeignKey set to the parent's key.
//   - Existing child rows omitted from payload[Field] are deleted (or soft-deleted).
//   - Existing row "id" values that do not belong to this parent are rejected (422).
//
// On update, if payload does not contain the Field key at all (e.g. a partial
// or section save), existing child rows are left untouched.
type HasManySync struct {
	// Field is the form/JSON payload key holding the child row slice (e.g. "items").
	Field string
	// Table is the child database table name. May be omitted when Model is set.
	Table string
	// Model optionally binds the child table to a Laravel for Go model so that
	// child inserts, updates, and deletes invoke model hooks and events.
	Model ModelBinding
	// ForeignKey is the column on the child table referencing the parent's "id".
	ForeignKey string
	// OrderColumn optionally stores the 1-based row position (1, 2, 3...) and
	// is used to order hydrated rows on View/Edit pages.
	OrderColumn string
	// SoftDeletes marks omitted child rows with deleted_at instead of hard deleting.
	SoftDeletes bool
	// Fields declares the child row fields to validate and persist. When empty,
	// Asaka falls back to SubFields of the parent Resource's matching Field.
	Fields []Field
	// BeforeSync optionally runs before the parent write, allowing server-side
	// recalculation of line totals, subtotals, tax, and grand totals. Mutations
	// to parentValues are persisted on the parent record; mutations to rows[i]
	// are persisted on each child row.
	BeforeSync func(ctx context.Context, parentValues map[string]any, rows []map[string]any) error
}

func (s HasManySync) tableName() string {
	if s.Table != "" {
		return s.Table
	}
	if s.Model != nil {
		return s.Model.table()
	}
	return ""
}

func (s HasManySync) softDeletes() bool {
	return s.SoftDeletes || (s.Model != nil && s.Model.hasColumn("deleted_at"))
}

func (s HasManySync) effectiveFields(res *Resource) []Field {
	if len(s.Fields) > 0 {
		return s.Fields
	}
	if res == nil {
		return nil
	}
	for _, f := range res.EffectiveFields() {
		if f.Name == s.Field && len(f.SubFields) > 0 {
			return f.SubFields
		}
	}
	return nil
}

func (res *Resource) hasManySyncField(name string) bool {
	for _, s := range res.HasManySyncs {
		if s.Field == name {
			return true
		}
	}
	return false
}

type preparedHasManyRow struct {
	id     any
	rowKey string
	values map[string]any
}

type preparedHasManySync struct {
	spec HasManySync
	rows []preparedHasManyRow
}

// hasManyValidationError is returned inside a transaction when a child write
// fails validation (e.g. forged foreign child ID or model hook error).
type hasManyValidationError struct {
	errors map[string]string
}

func (e *hasManyValidationError) Error() string {
	return formatFieldErrorsSummary(e.errors)
}

func (p *Panel) prepareHasManySyncs(r *web.Request, res *Resource, payload map[string]any, op string) ([]preparedHasManySync, map[string]string, error) {
	if len(res.HasManySyncs) == 0 {
		return nil, nil, nil
	}
	tr := p.tr(r)
	allErrs := map[string]string{}
	var prepared []preparedHasManySync

	for _, spec := range res.HasManySyncs {
		if spec.Field == "" || spec.tableName() == "" || spec.ForeignKey == "" {
			continue
		}
		rawVal, present := payload[spec.Field]
		if !present {
			if op == "edit" {
				// Partial/section update without the child field leaves children untouched.
				continue
			}
			// Create without payload[Field]: still allow BeforeSync with empty slice.
			prepared = append(prepared, preparedHasManySync{spec: spec, rows: nil})
			continue
		}

		rawRows, ok := decodeHasManyRows(rawVal)
		if !ok {
			allErrs[spec.Field] = "Invalid list of items."
			continue
		}

		fields := spec.effectiveFields(res)
		var writable []Field
		for _, f := range fields {
			if !f.SkipSave && !f.NotEditable && f.Name != spec.ForeignKey && f.Name != "id" {
				writable = append(writable, f)
			}
		}

		rows := make([]preparedHasManyRow, 0, len(rawRows))
		for idx, rawRow := range rawRows {
			rowKey := strconv.Itoa(idx)
			if k, ok := rawRow["_key"].(string); ok && strings.TrimSpace(k) != "" {
				rowKey = strings.TrimSpace(k)
			}
			var parsedID any
			if rawID, hasID := rawRow["id"]; hasID && rawID != nil && strings.TrimSpace(fmt.Sprint(rawID)) != "" {
				var idOK bool
				parsedID, idOK = parseHasManyChildKey(spec, rawID)
				if !idOK {
					allErrs[fmt.Sprintf("%s.%s.id", spec.Field, rowKey)] = "Invalid item ID."
					continue
				}
			}

			cleaned, errs := extractFieldsIn(tr, writable, rawRow)
			if len(errs) == 0 && len(writable) > 0 {
				cols := make([]string, 0, len(writable))
				vals := make([]any, 0, len(writable))
				for _, f := range writable {
					cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
					vals = append(vals, cleaned[f.Name])
				}
				btErrs, err := p.belongsToErrors(r, db.From(r), writable, cols, vals, spec.tableName(), parsedID, nil)
				if err != nil {
					return nil, nil, err
				}
				for k, v := range btErrs {
					errs[k] = v
				}
			}
			if len(errs) == 0 && len(writable) > 0 {
				upErrs, err := p.uploadFieldErrors(r, writable, cleaned)
				if err != nil {
					return nil, nil, err
				}
				for k, v := range upErrs {
					errs[k] = v
				}
			}
			if len(errs) > 0 {
				for fieldName, msg := range errs {
					allErrs[fmt.Sprintf("%s.%s.%s", spec.Field, rowKey, fieldName)] = msg
				}
				continue
			}

			rows = append(rows, preparedHasManyRow{
				id:     parsedID,
				rowKey: rowKey,
				values: cleaned,
			})
		}

		prepared = append(prepared, preparedHasManySync{spec: spec, rows: rows})
	}

	if len(allErrs) > 0 {
		return nil, allErrs, nil
	}
	return prepared, nil, nil
}

func decodeHasManyRows(raw any) ([]map[string]any, bool) {
	if raw == nil {
		return []map[string]any{}, true
	}
	switch v := raw.(type) {
	case []map[string]any:
		return v, true
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return []map[string]any{}, true
		}
		var out []map[string]any
		if err := json.Unmarshal([]byte(s), &out); err != nil {
			return nil, false
		}
		return out, true
	default:
		return nil, false
	}
}

func parseHasManyChildKey(spec HasManySync, raw any) (any, bool) {
	if raw == nil {
		return nil, false
	}
	var rawStr string
	switch v := raw.(type) {
	case float64:
		if v != float64(int64(v)) {
			return nil, false
		}
		rawStr = strconv.FormatInt(int64(v), 10)
	case int64:
		rawStr = strconv.FormatInt(v, 10)
	case int:
		rawStr = strconv.Itoa(v)
	case json.Number:
		rawStr = v.String()
	case string:
		rawStr = strings.TrimSpace(v)
	default:
		rawStr = strings.TrimSpace(fmt.Sprint(v))
	}
	if rawStr == "" {
		return nil, false
	}
	if spec.Model != nil {
		return spec.Model.parseKey(rawStr)
	}
	if n, err := strconv.ParseInt(rawStr, 10, 64); err == nil {
		return n, true
	}
	return rawStr, true
}

func applyHasManyBeforeSync(ctx context.Context, prepared []preparedHasManySync, parentValues map[string]any) error {
	for i := range prepared {
		if prepared[i].spec.BeforeSync == nil {
			continue
		}
		rowMaps := make([]map[string]any, len(prepared[i].rows))
		for j := range prepared[i].rows {
			rowMaps[j] = prepared[i].rows[j].values
		}
		if err := prepared[i].spec.BeforeSync(ctx, parentValues, rowMaps); err != nil {
			return err
		}
	}
	return nil
}

// mergeParentValues merges recalculated keys from parentValues back into cols/vals
// for table-only (non-Model) resources.
func mergeParentValues(cols, placeholders []string, vals []any, parentValues map[string]any) ([]string, []string, []any) {
	idxByCol := make(map[string]int, len(cols))
	for i, c := range cols {
		idxByCol[strings.Trim(c, `"`)] = i
	}
	keys := make([]string, 0, len(parentValues))
	for k := range parentValues {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if idx, exists := idxByCol[k]; exists {
			vals[idx] = parentValues[k]
		} else {
			cols = append(cols, quoteIdent(k))
			vals = append(vals, parentValues[k])
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
		}
	}
	return cols, placeholders, vals
}

func (p *Panel) execHasManySyncs(ctx context.Context, r *web.Request, res *Resource, parentKey any, prepared []preparedHasManySync, isCreate bool) error {
	if len(prepared) == 0 {
		return nil
	}
	conn := db.From(ctx)
	tCol, tVal, hasTenant := p.tenantScope(r, res)

	for _, item := range prepared {
		spec := item.spec
		table := spec.tableName()
		soft := spec.softDeletes()

		var childTenantCol string
		var childTenantVal any
		childHasTenant := false
		if hasTenant && (spec.Model == nil || spec.Model.hasColumn(tCol)) {
			childTenantCol = tCol
			childTenantVal = tVal
			childHasTenant = true
		}

		// Load existing child IDs owned by this parent when updating.
		existingIDs := map[string]any{}
		if !isCreate {
			where := []string{fmt.Sprintf(`%s = $1`, quoteIdent(spec.ForeignKey))}
			args := []any{sqlKey(parentKey)}
			if soft {
				where = append(where, `"deleted_at" IS NULL`)
			}
			if childHasTenant {
				args = append(args, childTenantVal)
				where = append(where, fmt.Sprintf(`%s = $%d`, quoteIdent(childTenantCol), len(args)))
			}
			q := fmt.Sprintf(`SELECT "id" FROM %s WHERE %s`, quoteIdent(table), strings.Join(where, " AND "))
			q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
			rows, err := conn.QueryContext(ctx, q, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var rawID any
				if err := rows.Scan(&rawID); err != nil {
					_ = rows.Close()
					return err
				}
				if b, ok := rawID.([]byte); ok {
					rawID = string(b)
				}
				if parsed, ok := parseHasManyChildKey(spec, rawID); ok {
					existingIDs[fmt.Sprint(sqlKey(parsed))] = parsed
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}

		seenExisting := map[string]bool{}
		for idx, row := range item.rows {
			vals := make(map[string]any, len(row.values)+3)
			for k, v := range row.values {
				if k == "id" || k == "_key" {
					continue
				}
				vals[k] = v
			}
			if spec.OrderColumn != "" {
				vals[spec.OrderColumn] = int64(idx + 1)
			}

			if row.id != nil && !isCreate {
				idStr := fmt.Sprint(sqlKey(row.id))
				if _, owned := existingIDs[idStr]; !owned {
					return &hasManyValidationError{
						errors: map[string]string{
							fmt.Sprintf("%s.%s.id", spec.Field, row.rowKey): "Item does not belong to this record.",
						},
					}
				}
				seenExisting[idStr] = true

				if spec.Model != nil {
					scope := recordScope{liveOnly: soft}
					if childHasTenant {
						scope.tenantColumn = childTenantCol
						scope.tenantValue = childTenantVal
					}
					fieldErrs, err := spec.Model.update(ctx, row.id, vals, scope, nil, nil)
					if err != nil {
						return err
					}
					if len(fieldErrs) > 0 {
						prefixed := make(map[string]string, len(fieldErrs))
						for k, v := range fieldErrs {
							prefixed[fmt.Sprintf("%s.%s.%s", spec.Field, row.rowKey, k)] = v
						}
						return &hasManyValidationError{errors: prefixed}
					}
				} else {
					if err := p.execHasManyRawUpdate(ctx, conn, table, spec, row.id, parentKey, vals, soft, childHasTenant, childTenantCol, childTenantVal); err != nil {
						return err
					}
				}
				continue
			}

			// Insert new child row.
			vals[spec.ForeignKey] = sqlKey(parentKey)
			if childHasTenant {
				vals[childTenantCol] = childTenantVal
			}
			if spec.Model != nil {
				_, fieldErrs, err := spec.Model.create(ctx, vals, nil)
				if err != nil {
					return err
				}
				if len(fieldErrs) > 0 {
					prefixed := make(map[string]string, len(fieldErrs))
					for k, v := range fieldErrs {
						prefixed[fmt.Sprintf("%s.%s.%s", spec.Field, row.rowKey, k)] = v
					}
					return &hasManyValidationError{errors: prefixed}
				}
			} else {
				if err := p.execHasManyRawInsert(ctx, conn, table, vals); err != nil {
					return err
				}
			}
		}

		// Delete (or soft-delete) omitted existing child rows.
		if !isCreate {
			for idStr, existingKey := range existingIDs {
				if seenExisting[idStr] {
					continue
				}
				if spec.Model != nil {
					scope := recordScope{liveOnly: soft}
					if childHasTenant {
						scope.tenantColumn = childTenantCol
						scope.tenantValue = childTenantVal
					}
					if err := spec.Model.delete(ctx, existingKey, scope, soft, nil); err != nil {
						return err
					}
				} else {
					if err := p.execHasManyRawDelete(ctx, conn, table, spec, existingKey, parentKey, soft, childHasTenant, childTenantCol, childTenantVal); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func (p *Panel) execHasManyRawInsert(ctx context.Context, conn *db.DB, table string, vals map[string]any) error {
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	cols := make([]string, 0, len(keys)+2)
	args := make([]any, 0, len(keys)+2)
	holders := make([]string, 0, len(keys)+2)
	for _, k := range keys {
		cols = append(cols, quoteIdent(k))
		args = append(args, vals[k])
		holders = append(holders, fmt.Sprintf("$%d", len(args)))
	}
	now := time.Now()
	if _, ok := vals["created_at"]; !ok {
		cols = append(cols, `"created_at"`)
		args = append(args, now)
		holders = append(holders, fmt.Sprintf("$%d", len(args)))
	}
	if _, ok := vals["updated_at"]; !ok {
		cols = append(cols, `"updated_at"`)
		args = append(args, now)
		holders = append(holders, fmt.Sprintf("$%d", len(args)))
	}
	q := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, quoteIdent(table), strings.Join(cols, ", "), strings.Join(holders, ", "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	_, err := conn.ExecContext(ctx, q, args...)
	return err
}

func (p *Panel) execHasManyRawUpdate(ctx context.Context, conn *db.DB, table string, spec HasManySync, childKey, parentKey any, vals map[string]any, soft, hasTenant bool, tenantCol string, tenantVal any) error {
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	sets := make([]string, 0, len(keys)+1)
	args := make([]any, 0, len(keys)+4)
	for _, k := range keys {
		args = append(args, vals[k])
		sets = append(sets, fmt.Sprintf(`%s = $%d`, quoteIdent(k), len(args)))
	}
	if _, ok := vals["updated_at"]; !ok {
		args = append(args, time.Now())
		sets = append(sets, fmt.Sprintf(`"updated_at" = $%d`, len(args)))
	}
	args = append(args, sqlKey(childKey), sqlKey(parentKey))
	where := []string{
		fmt.Sprintf(`"id" = $%d`, len(args)-1),
		fmt.Sprintf(`%s = $%d`, quoteIdent(spec.ForeignKey), len(args)),
	}
	if soft {
		where = append(where, `"deleted_at" IS NULL`)
	}
	if hasTenant {
		args = append(args, tenantVal)
		where = append(where, fmt.Sprintf(`%s = $%d`, quoteIdent(tenantCol), len(args)))
	}
	q := fmt.Sprintf(`UPDATE %s SET %s WHERE %s`, quoteIdent(table), strings.Join(sets, ", "), strings.Join(where, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	_, err := conn.ExecContext(ctx, q, args...)
	return err
}

func (p *Panel) execHasManyRawDelete(ctx context.Context, conn *db.DB, table string, spec HasManySync, childKey, parentKey any, soft, hasTenant bool, tenantCol string, tenantVal any) error {
	args := []any{sqlKey(childKey), sqlKey(parentKey)}
	where := []string{
		`"id" = $1`,
		fmt.Sprintf(`%s = $2`, quoteIdent(spec.ForeignKey)),
	}
	if soft {
		where = append(where, `"deleted_at" IS NULL`)
	}
	if hasTenant {
		args = append(args, tenantVal)
		where = append(where, fmt.Sprintf(`%s = $%d`, quoteIdent(tenantCol), len(args)))
	}
	var q string
	if soft {
		args = append(args, time.Now())
		q = fmt.Sprintf(`UPDATE %s SET "deleted_at" = $%d WHERE %s`, quoteIdent(table), len(args), strings.Join(where, " AND "))
	} else {
		q = fmt.Sprintf(`DELETE FROM %s WHERE %s`, quoteIdent(table), strings.Join(where, " AND "))
	}
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	_, err := conn.ExecContext(ctx, q, args...)
	return err
}

// hydrateHasManySyncs loads normalized child rows for each HasManySync onto
// record[sync.Field] so View/Edit pages and API show endpoints populate
// Repeater / Warp Repeater fields directly from the child tables.
func (p *Panel) hydrateHasManySyncs(r *web.Request, res *Resource, parentKey any, record map[string]any) error {
	if len(res.HasManySyncs) == 0 || record == nil {
		return nil
	}
	conn := db.From(r)
	tCol, tVal, hasTenant := p.tenantScope(r, res)

	for _, spec := range res.HasManySyncs {
		table := spec.tableName()
		if spec.Field == "" || table == "" || spec.ForeignKey == "" {
			continue
		}
		if res.hiddenFields[spec.Field] {
			continue
		}
		where := []string{fmt.Sprintf(`%s = $1`, quoteIdent(spec.ForeignKey))}
		args := []any{sqlKey(parentKey)}
		if spec.softDeletes() {
			where = append(where, `"deleted_at" IS NULL`)
		}
		if hasTenant && (spec.Model == nil || spec.Model.hasColumn(tCol)) {
			args = append(args, tVal)
			where = append(where, fmt.Sprintf(`%s = $%d`, quoteIdent(tCol), len(args)))
		}
		orderBy := `"id" ASC`
		if spec.OrderColumn != "" {
			orderBy = fmt.Sprintf(`%s ASC, "id" ASC`, quoteIdent(spec.OrderColumn))
		}
		q := fmt.Sprintf(`SELECT * FROM %s WHERE %s ORDER BY %s`, quoteIdent(table), strings.Join(where, " AND "), orderBy)
		q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
		rows, err := queryRowsAsMaps(r, conn, q, args...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if idVal, ok := row["id"]; ok && idVal != nil {
				row["_key"] = fmt.Sprint(idVal)
			}
		}
		if rows == nil {
			rows = []map[string]any{}
		}
		record[spec.Field] = rows
	}
	return nil
}

func hasManyFailure(t translator, err error) *web.Response {
	var hmErr *hasManyValidationError
	if errors.As(err, &hmErr) {
		return web.JSON(map[string]any{"errors": hmErr.errors}).WithStatus(http.StatusUnprocessableEntity)
	}
	return nil
}
