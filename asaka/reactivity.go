package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// appendTargetOptionWhere scopes option queries using the target table's own
// registered resource(s) (so a SkipTenant parent cannot leak cross-tenant options
// from a tenant-scoped target table), falling back to the parent's tenant scope
// when no resource owns the target table.
func (p *Panel) appendTargetOptionWhere(r *web.Request, parent *Resource, targetTable string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	if all := p.resourcesForTable(targetTable, ""); len(all) > 0 {
		return p.appendTargetWhere(r, all, "", whereParts, args, argIdx)
	}
	whereParts, args, argIdx = p.appendTenantWhere(r, parent, "", whereParts, args, argIdx)
	return p.appendOptionScope(r, targetTable, "", whereParts, args, argIdx)
}

// handleLiveFormUpdate runs Filament-style server-driven reactivity (AfterStateUpdated + OptionsResolver)
// when a field marked Live changes in the browser.
func (p *Panel) handleLiveFormUpdate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	var body struct {
		ChangedField  string             `json:"changed_field"`
		State         map[string]any     `json:"state"`
		PreviousState map[string]any     `json:"previous_state,omitempty"`
		RepeaterOp    *RepeaterOperation `json:"repeater_op,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes)).Decode(&body); err != nil {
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
	var repeaterState *RepeaterState
	var createdKey string
	if body.RepeaterOp != nil {
		var targetField *Field
		for _, f := range fields {
			if f.Name == body.RepeaterOp.Field && f.Type == "repeater" {
				fc := f
				targetField = &fc
				break
			}
		}
		if targetField == nil || (res.hiddenFields != nil && res.hiddenFields[body.RepeaterOp.Field]) {
			return (&RepeaterOperationError{
				Code:    "invalid_repeater_operation",
				Field:   body.RepeaterOp.Field,
				Op:      body.RepeaterOp.Op,
				Message: fmt.Sprintf("Repeater field %q not found.", body.RepeaterOp.Field),
			}).Response()
		}
		nextState, newKey, opErr := ApplyRepeaterOperation(*targetField, body.State[targetField.Name], *body.RepeaterOp)
		if opErr != nil {
			return opErr.Response()
		}
		repeaterState = &nextState
		createdKey = newKey
		setFn(targetField.Name, nextState.ToSlice())
		if body.ChangedField == "" {
			body.ChangedField = targetField.Name
		}
	}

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

	// A field that the user may not see is no part of the answer, whoever set it.
	for name := range res.hiddenFields {
		delete(updates, name)
		delete(dynamicOptions, name)
	}

	schemaNodes := res.FormSchema
	if len(schemaNodes) == 0 && len(fields) > 0 {
		schemaNodes = make([]SchemaNode, len(fields))
		for i, f := range fields {
			schemaNodes[i] = FieldNode(f)
		}
	}
	nodePatches := ComputeSchemaNodePatches(schemaNodes, body.PreviousState, body.State, res.hiddenFields, dynamicOptions)

	resp := map[string]any{
		"updates": updates,
		"options": dynamicOptions,
		"nodes":   nodePatches,
	}
	if repeaterState != nil {
		resp["repeater_state"] = repeaterState
		if createdKey != "" {
			resp["created_key"] = createdKey
		}
	}
	return web.JSON(resp)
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

	opts, err := p.fieldOptions(r, res, *target, q, 50)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"options": opts})
}

func (p *Panel) fieldOptions(r *web.Request, res *Resource, field Field, q string, limit int) ([]Option, error) {
	target := &field
	q = strings.TrimSpace(q)
	if target.OptionsResolver != nil {
		opts, err := target.OptionsResolver(r, map[string]any{"q": q})
		if err != nil {
			return nil, err
		}
		return opts, nil
	}

	if target.RelationTable == "" || target.RelationLabelCol == "" {
		return target.Options, nil
	}

	conn := db.From(r)
	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1
	if q != "" {
		whereParts = append(whereParts, p.Dialect.ILIKE(quoteIdent(target.RelationLabelCol), fmt.Sprintf("$%d", argIdx)))
		args = append(args, "%"+escapeLike(q)+"%")
		argIdx++
	}
	whereParts, args, _ = p.appendTargetOptionWhere(r, res, target.RelationTable, whereParts, args, argIdx)

	sqlStr := fmt.Sprintf(
		`SELECT "id", "%s" FROM "%s" WHERE %s ORDER BY "%s" ASC, "id" LIMIT %d`,
		target.RelationLabelCol, target.RelationTable, strings.Join(whereParts, " AND "), target.RelationLabelCol, limit,
	)
	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	rows, err := conn.QueryContext(r, sqlStr, args...)
	if err != nil {
		return nil, err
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
	return opts, rows.Err()
}

// createOptionAllowed is whether the screen that asks for a new option may
// write: the create page needs Create, the edit page Update. A request that
// names no screen (an older page) needs one of them.
func createOptionAllowed(r *web.Request, res *Resource, screen string) bool {
	switch screen {
	case "create":
		return res.Policy.AllowsCreate(r)
	case "edit":
		return res.Policy.AllowsUpdate(r)
	}
	// An older page names no screen: the Create or the Update of the Resource.
	return res.Policy.AllowsCreate(r) || res.Policy.AllowsUpdate(r)
}

// handleCreateOption creates a related record inline from a BelongsToSelect's CreateOptionForm modal.
// The record is created through the Resource of the target table when the
// panel has one: its policy, hooks, Model and tenant.
func (p *Panel) handleCreateOption(r *web.Request, res *Resource) *web.Response {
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
	screen, _ := payload["_screen"].(string)
	delete(payload, "_screen")
	if !createOptionAllowed(r, res, screen) {
		return web.Abort(http.StatusForbidden)
	}
	owner := p.resourceForTable(target.RelationTable, "")
	if owner != nil && !owner.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}
	tenantRes := res
	if owner != nil {
		tenantRes = owner
	}
	if p.tenantUnknown(r, tenantRes) {
		return web.Abort(http.StatusForbidden)
	}

	var formFields []Field
	collectSchemaFields(target.CreateOptionForm, &formFields)
	if owner != nil {
		// The rules of the Resource that owns the table: a field it hides from the user is unknown here, and one it does not let the user edit is refused.
		ownerReq := owner.forRequest(r)
		if len(ownerReq.hiddenFields) > 0 {
			visible := formFields[:0]
			for _, f := range formFields {
				if !ownerReq.hiddenFields[f.Name] {
					visible = append(visible, f)
				}
			}
			formFields = visible
			for name := range ownerReq.hiddenFields {
				delete(payload, name)
			}
		}
		if resp := refuseNotEditableCreate(p.tr(r), ownerReq, payload); resp != nil {
			return resp
		}
	}
	if owner != nil && owner.Hooks.BeforeCreate != nil {
		if payload, err = owner.Hooks.BeforeCreate(r, payload); err != nil {
			return web.Fail(err)
		}
	}
	cleaned, fieldErrs := extractFieldsIn(p.tr(r), formFields, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errs, err := p.belongsToFieldErrors(r, formFields, cleaned); err != nil {
		return web.Fail(err)
	} else if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errs, err := p.uploadFieldErrors(r, formFields, cleaned); err != nil {
		return web.Fail(err)
	} else if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}

	var newID int64
	if owner != nil && owner.Model != nil && fieldsAreColumns(owner, formFields) {
		// The values are those that extractFieldsFromList made: a field that
		// the form left out takes its default, as it always did.
		values := make(map[string]any, len(formFields))
		for _, f := range formFields {
			if !f.SkipSave {
				values[f.Name] = cleaned[f.Name]
			}
		}
		if tCol, tVal, ok := p.tenantScope(r, owner); ok {
			values[tCol] = tVal
		}
		p.primeActivity(r)
		key, fieldErrs, err := owner.Model.create(r, values, func(ctx context.Context, key any) error {
			p.recordActivityKey(ctx, owner.Slug, key, "created", fmt.Sprintf("Created %s #%v", owner.SingularLabel, key), nil)
			return nil
		})
		if err != nil {
			return modelFailure(p.tr(r), err, true)
		}
		if len(fieldErrs) > 0 {
			return fieldErrorsResponse(fieldErrs, true)
		}
		newID = hookID(key)
	} else {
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

		cols, placeholders, vals = p.pinTenantColumn(r, tenantRes, cols, placeholders, vals)

		now := time.Now()
		cols = append(cols, `"created_at"`, `"updated_at"`)
		vals = append(vals, now, now)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)-1), fmt.Sprintf("$%d", len(vals)))

		sqlStr := fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, target.RelationTable, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
		var err error
		if newID, err = insertReturningID(r, db.From(r), p.Dialect, sqlStr, vals...); err != nil {
			return web.Fail(err)
		}
	}
	if owner != nil && owner.Hooks.AfterCreate != nil {
		_ = owner.Hooks.AfterCreate(r, newID, payload)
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

// fieldsAreColumns reports whether every field that is saved is a column of the
// Model of res; a form with another field is written by SQL.
func fieldsAreColumns(res *Resource, fields []Field) bool {
	for _, f := range fields {
		if !f.SkipSave && !res.Model.hasColumn(f.Name) {
			return false
		}
	}
	return true
}
