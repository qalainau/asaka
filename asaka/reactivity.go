package asaka

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// handleLiveFormUpdate runs Filament-style server-driven reactivity (AfterStateUpdated + OptionsResolver)
// when a field marked Live changes in the browser.
func (p *Panel) handleLiveFormUpdate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	var body struct {
		ChangedField string         `json:"changed_field"`
		State        map[string]any `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return web.JSON(map[string]any{"error": "invalid payload"}).WithStatus(http.StatusBadRequest)
	}
	if body.State == nil {
		body.State = map[string]any{}
	}

	updates := map[string]any{}
	setFn := func(field string, val any) {
		body.State[field] = val
		updates[field] = val
	}

	fields := res.EffectiveFields()
	for _, f := range fields {
		if f.Name == body.ChangedField && f.AfterStateUpdated != nil {
			f.AfterStateUpdated(r, body.State, setFn)
			break
		}
	}

	dynamicOptions := map[string][]Option{}
	for _, f := range fields {
		if f.OptionsResolver != nil {
			opts, err := f.OptionsResolver(r, body.State)
			if err == nil {
				dynamicOptions[f.Name] = opts
			}
		}
	}

	return web.JSON(map[string]any{
		"updates": updates,
		"options": dynamicOptions,
	})
}

// handleFieldOptions serves async search results for BelongsToSelect or OptionsResolver fields.
func (p *Panel) handleFieldOptions(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	fieldName := r.PathValue("field")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	var target *Field
	for _, f := range res.EffectiveFields() {
		if f.Name == fieldName {
			fc := f
			target = &fc
			break
		}
	}
	if target == nil {
		return web.Abort(http.StatusNotFound)
	}

	if target.OptionsResolver != nil {
		opts, err := target.OptionsResolver(r, map[string]any{"q": q})
		if err != nil {
			return web.Fail(err)
		}
		return web.JSON(map[string]any{"options": opts})
	}

	if target.RelationTable == "" || target.RelationLabelCol == "" {
		return web.JSON(map[string]any{"options": target.Options})
	}

	conn := db.From(r)
	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1
	if q != "" {
		whereParts = append(whereParts, fmt.Sprintf(`CAST("%s" AS TEXT) ILIKE $%d`, target.RelationLabelCol, argIdx))
		args = append(args, "%"+q+"%")
		argIdx++
	}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, argIdx)

	sqlStr := fmt.Sprintf(
		`SELECT "id", "%s" FROM "%s" WHERE %s ORDER BY "%s" ASC LIMIT 50`,
		target.RelationLabelCol, target.RelationTable, strings.Join(whereParts, " AND "), target.RelationLabelCol,
	)
	rows, err := conn.QueryContext(r, sqlStr, args...)
	if err != nil {
		return web.Fail(err)
	}
	defer rows.Close()

	opts := []Option{}
	for rows.Next() {
		var id int64
		var label string
		if err := rows.Scan(&id, &label); err == nil {
			opts = append(opts, Option{Value: fmt.Sprintf("%d", id), Label: label})
		}
	}
	return web.JSON(map[string]any{"options": opts})
}

// handleCreateOption creates a related record inline from a BelongsToSelect's CreateOptionForm modal.
func (p *Panel) handleCreateOption(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) && !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	fieldName := r.PathValue("field")
	var target *Field
	for _, f := range res.EffectiveFields() {
		if f.Name == fieldName {
			fc := f
			target = &fc
			break
		}
	}
	if target == nil || target.RelationTable == "" || len(target.CreateOptionForm) == 0 {
		return web.Abort(http.StatusNotFound)
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	var formFields []Field
	collectSchemaFields(target.CreateOptionForm, &formFields)
	cleaned, fieldErrs := extractFieldsFromList(formFields, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	cols := make([]string, 0, len(formFields)+3)
	placeholders := make([]string, 0, len(formFields)+3)
	vals := make([]any, 0, len(formFields)+3)
	for _, f := range formFields {
		if f.SkipSave {
			continue
		}
		cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
		vals = append(vals, cleaned[f.Name])
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
	}

	if tCol, tVal, ok := p.tenantScope(r, res); ok {
		cols = append(cols, fmt.Sprintf(`"%s"`, tCol))
		vals = append(vals, tVal)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
	}

	now := time.Now()
	cols = append(cols, `"created_at"`, `"updated_at"`)
	vals = append(vals, now, now)
	placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)-1), fmt.Sprintf("$%d", len(vals)))

	conn := db.From(r)
	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s) RETURNING "id"`,
		target.RelationTable, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	var newID int64
	if err := conn.QueryRowContext(r, sqlStr, vals...).Scan(&newID); err != nil {
		return web.Fail(err)
	}

	label := fmt.Sprintf("#%d", newID)
	if v, ok := cleaned[target.RelationLabelCol]; ok && v != nil {
		label = fmt.Sprintf("%v", v)
	}

	return web.JSON(map[string]any{
		"option": Option{
			Value: fmt.Sprintf("%d", newID),
			Label: label,
		},
	}).WithStatus(http.StatusCreated)
}
