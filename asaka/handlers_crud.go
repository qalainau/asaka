package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

func (p *Panel) handleStore(r *web.Request, res *Resource) *web.Response {
	if r.IsAttemptingPrecognition() {
		return p.liveValidation(r, res, false)
	}
	if res.Model != nil {
		return p.handleStoreModel(r, res)
	}
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	replica, resp := p.takeReplicaOf(r, res, payload)
	if resp != nil {
		return resp
	}
	if resp := refuseNotEditableCreate(p.tr(r), res, payload); resp != nil {
		return resp
	}
	if len(res.FormSchema) > 0 && schemaHasReactiveRules(res.FormSchema) {
		resolved, lockErr := ResolveSchemaLocks(res.FormSchema, payload, nil, res.hiddenFields, "create")
		if lockErr != nil {
			return lockErr.Response()
		}
		payload = resolved.SanitizedPayload
	}

	if res.Hooks.BeforeCreate != nil {
		payload, err = res.Hooks.BeforeCreate(r, payload)
		if err != nil {
			return web.Fail(err)
		}
	}
	if resp := p.checkPeriodLockForCreate(r, res, payload); resp != nil {
		return resp
	}
	if res.Numbering != nil {
		tKey := ""
		if _, tVal, ok := p.tenantScope(r, res); ok && tVal != nil {
			tKey = fmt.Sprint(tVal)
		}
		if err := p.applyCreateNumbering(r, res, payload, tKey); err != nil {
			return web.Fail(err)
		}
	}

	cols, placeholders, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "create")
	preparedSyncs, syncErrs, err := p.prepareHasManySyncs(r, res, payload, "create")
	if err != nil {
		return web.Fail(err)
	}
	for k, v := range syncErrs {
		fieldErrs[k] = v
	}
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if len(preparedSyncs) > 0 {
		parentValues := valuesByColumn(cols, vals)
		if err := applyHasManyBeforeSync(r, preparedSyncs, parentValues); err != nil {
			return modelFailure(p.tr(r), err, false)
		}
		cols, placeholders, vals = mergeParentValues(cols, placeholders, vals, parentValues)
	}

	conn := db.From(r)
	if uniqueErrs, err := p.checkUniqueFields(r, conn, res, cols, vals, 0); err != nil {
		return web.Fail(err)
	} else if len(uniqueErrs) > 0 {
		return web.JSON(map[string]any{"errors": uniqueErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	// The tenant column of a scoped panel is the resolved tenant, whatever was submitted.
	cols, placeholders, vals = p.pinTenantColumn(r, res, cols, placeholders, vals)

	now := time.Now()
	cols = append(cols, `"created_at"`, `"updated_at"`)
	placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)+1), fmt.Sprintf("$%d", len(vals)+2))
	vals = append(vals, now, now)

	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s)`,
		res.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	var insertedID int64
	if (replica != nil && res.Replicate.Relations != nil) || len(preparedSyncs) > 0 {
		// Child lines are saved in the same transaction as the parent row: an error saves neither.
		err = db.Transaction(r, func(ctx context.Context) error {
			id, err := insertReturningID(ctx, db.From(ctx), p.Dialect, sqlStr, vals...)
			if err != nil {
				return err
			}
			insertedID = id
			if len(preparedSyncs) > 0 {
				if err := p.execHasManySyncs(ctx, r, res, id, preparedSyncs, true); err != nil {
					return err
				}
			}
			if replica != nil && res.Replicate.Relations != nil {
				if err := res.Replicate.Relations(ctx, replica.key, id); err != nil {
					return &relationsError{err}
				}
			}
			return nil
		})
		if resp := hasManyFailure(p.tr(r), err); resp != nil {
			return resp
		}
		var relErr *relationsError
		if errors.As(err, &relErr) {
			return modelFailure(p.tr(r), relErr.err, false)
		}
	} else {
		insertedID, err = insertReturningID(r, conn, p.Dialect, sqlStr, vals...)
	}
	if err != nil {
		return web.Fail(err)
	}

	if insertedID > 0 {
		if err := p.syncRecordSharedTags(r, res, insertedID, payload); err != nil {
			return web.Fail(err)
		}
		if mediaErrs, err := p.syncRecordMedia(r, res, insertedID, payload); err != nil {
			return web.Fail(err)
		} else if len(mediaErrs) > 0 {
			return web.JSON(map[string]any{"errors": mediaErrs}).WithStatus(http.StatusUnprocessableEntity)
		}
	}

	if res.Hooks.AfterCreate != nil {
		_ = res.Hooks.AfterCreate(r, insertedID, payload)
	}

	if insertedID > 0 {
		idCopy := insertedID
		p.recordActivity(r, res.Slug, &idCopy, "created", replica.summary(fmt.Sprintf("Created %s #%d", res.SingularLabel, insertedID)))
	} else {
		p.recordActivity(r, res.Slug, nil, "created", fmt.Sprintf("Created %s", res.SingularLabel))
	}

	msg := p.tr(r).record("flashCreated", res.SingularLabel, "")
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleUpdate(r *web.Request, res *Resource) *web.Response {
	if r.IsAttemptingPrecognition() {
		return p.liveValidation(r, res, true)
	}
	if res.Model != nil {
		return p.handleUpdateModel(r, res)
	}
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
	meta := takeSaveMeta(payload)
	if res.RequireVersion && !res.LastWriteWins && meta.version == "" {
		return web.JSON(map[string]any{"error": "Missing _version for optimistic locking."}).WithStatus(http.StatusUnprocessableEntity)
	}
	// A save of one section validates and writes that section's fields; the
	// version still covers the whole record, so it is checked against full.
	full := res
	if meta.sectionSent {
		var resp *web.Response
		if res, resp = res.sectionResource(p.tr(r), meta.section, payload); resp != nil {
			return resp
		}
	}
	if resp := p.refuseNotEditable(r, res, id, payload); resp != nil {
		return resp
	}
	if len(full.FormSchema) > 0 && schemaHasReactiveRules(full.FormSchema) {
		existing, fetchErr := p.fetchRecordByID(r, full, id, full.SoftDeletes)
		if fetchErr != nil {
			return web.Fail(fetchErr)
		}
		resolved, lockErr := ResolveSchemaLocks(full.FormSchema, payload, existing, full.hiddenFields, "edit")
		if lockErr != nil {
			return lockErr.Response()
		}
		payload = resolved.SanitizedPayload
	}
	tc := p.tenantCondOf(r, res)
	if resp := p.precheckVersion(r, full, id, meta); resp != nil {
		return resp
	}

	if resp := p.checkPeriodLockForRecord(r, full, id, nil, payload, "update"); resp != nil {
		return resp
	}
	if full.Numbering != nil && full.Numbering.ReadOnly && full.Numbering.Field != "" {
		delete(payload, full.Numbering.Field)
	}
	if res.Hooks.BeforeUpdate != nil {
		payload, err = res.Hooks.BeforeUpdate(r, id, payload)
		if err != nil {
			return web.Fail(err)
		}
	}

	cols, placeholders, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "edit")
	preparedSyncs, syncErrs, err := p.prepareHasManySyncs(r, full, payload, "edit")
	if err != nil {
		return web.Fail(err)
	}
	for k, v := range syncErrs {
		fieldErrs[k] = v
	}
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if len(preparedSyncs) > 0 {
		parentValues := valuesByColumn(cols, vals)
		if err := applyHasManyBeforeSync(r, preparedSyncs, parentValues); err != nil {
			return modelFailure(p.tr(r), err, false)
		}
		cols, _, vals = mergeParentValues(cols, placeholders, vals, parentValues)
	}
	cols, vals = p.withoutTenantColumn(r, res, cols, vals)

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
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	whereParts, vals, _ = p.appendTenantWhere(r, res, "", whereParts, vals, len(vals)+1)

	sqlStr := fmt.Sprintf(
		`UPDATE "%s" SET %s WHERE %s`,
		res.Table, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "),
	)
	sqlStr, vals = p.Dialect.RewriteSQLWithArgs(sqlStr, vals...)
	if meta.checks(res) || len(preparedSyncs) > 0 {
		// Lock and compare version (when requested) and sync children in one transaction.
		err = db.Transaction(r, func(ctx context.Context) error {
			if meta.checks(res) {
				row, err := p.readRecordRow(ctx, tc, res, id, true)
				if err != nil {
					return err
				}
				if row == nil {
					return errRecordGone
				}
				if version := hashRow(ctx, row, res.hiddenFields); version != meta.version {
					return p.newStale(full, version, row, meta.original)
				}
			}
			if _, err := db.From(ctx).ExecContext(ctx, sqlStr, vals...); err != nil {
				return err
			}
			if len(preparedSyncs) > 0 {
				return p.execHasManySyncs(ctx, r, full, id, preparedSyncs, false)
			}
			return nil
		})
		if resp := hasManyFailure(p.tr(r), err); resp != nil {
			return resp
		}
		if resp := writeFailure(p.tr(r), err); resp != nil {
			return resp
		}
	} else if _, err := conn.ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
	}

	if err := p.syncRecordSharedTags(r, res, id, payload); err != nil {
		return web.Fail(err)
	}
	if mediaErrs, err := p.syncRecordMedia(r, res, id, payload); err != nil {
		return web.Fail(err)
	} else if len(mediaErrs) > 0 {
		return web.JSON(map[string]any{"errors": mediaErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	if res.Hooks.AfterUpdate != nil {
		_ = res.Hooks.AfterUpdate(r, id, payload)
	}

	p.recordActivity(r, res.Slug, &id, "updated", fmt.Sprintf("Updated %s #%d", res.SingularLabel, id))

	p.publishSaved(r, full, id, meta.client)

	if meta.sectionSent {
		return p.sectionSaved(r, full, res, id)
	}

	msg := p.tr(r).record("flashUpdated", res.SingularLabel, id)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleInlineUpdate(r *web.Request, res *Resource) *web.Response {
	if res.Model != nil {
		return p.handleInlineUpdateModel(r, res)
	}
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

	var body inlineBody
	if err := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes)).Decode(&body); err != nil {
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
	if tCol, _, ok := p.tenantScope(r, res); ok && body.Field == tCol {
		targetField = nil // no user moves a row to another tenant: the column is an unknown field here
	}
	if targetField == nil {
		return web.Abort(http.StatusUnprocessableEntity)
	}
	if targetField.NotEditable || targetField.ReadOnly || targetField.Disabled || targetField.SkipSave || targetField.HiddenOn == "edit" {
		return web.Abort(http.StatusForbidden)
	}

	tc := p.tenantCondOf(r, res)
	expected, hasExpected := body.expectation(res)
	if res.RequireVersion && !res.LastWriteWins && !hasExpected {
		return web.JSON(map[string]any{"error": "Missing expected value for optimistic locking."}).WithStatus(http.StatusUnprocessableEntity)
	}
	if hasExpected {
		row, err := p.readRecordRow(r, tc, res, id, false)
		if err != nil {
			return web.Fail(err)
		}
		if row == nil {
			return web.Abort(http.StatusNotFound)
		}
		if se := p.cellStale(res, body.Field, expected, hashRow(r, row, res.hiddenFields), row); se != nil {
			return staleResponse(p.tr(r), se)
		}
	}

	if resp := p.checkPeriodLockForRecord(r, res, id, nil, map[string]any{body.Field: body.Value}, "inline_update"); resp != nil {
		return resp
	}
	payload := map[string]any{body.Field: body.Value}
	if res.Numbering != nil && res.Numbering.ReadOnly && body.Field == res.Numbering.Field {
		return web.Abort(http.StatusForbidden)
	}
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
	if belongs, err := p.belongsToErrors(r, db.From(r), []Field{*targetField}, []string{fmt.Sprintf(`"%s"`, targetField.Name)}, []any{dbVal}, res.Table, id, nil); err != nil {
		return web.Fail(err)
	} else if msg := belongs[targetField.Name]; msg != "" {
		return web.JSON(map[string]any{"error": msg}).WithStatus(http.StatusUnprocessableEntity)
	}

	if errs, err := p.uploadFieldErrors(r, []Field{*targetField}, map[string]any{targetField.Name: dbVal}); err != nil {
		return web.Fail(err)
	} else if msg := errs[targetField.Name]; msg != "" {
		return web.JSON(map[string]any{"error": msg}).WithStatus(http.StatusUnprocessableEntity)
	}

	conn := db.From(r)
	if targetField.Unique {
		dup, err := p.checkUnique(r, conn, res, targetField.Name, dbVal, id)
		if err != nil {
			return web.Fail(err)
		}
		if dup {
			return web.JSON(map[string]any{
				"error": p.tr(r).T("valTaken", "label", p.tr(r).L(targetField.Label)),
			}).WithStatus(http.StatusUnprocessableEntity)
		}
	}

	whereParts := []string{`"id" = $3`}
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	args := []any{dbVal, time.Now(), id}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 4)

	sqlStr := fmt.Sprintf(`UPDATE %s SET %s = $1, "updated_at" = $2 WHERE %s`, quoteIdent(res.Table), quoteIdent(body.Field), strings.Join(whereParts, " AND "))
	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	if hasExpected {
		err = db.Transaction(r, func(ctx context.Context) error {
			row, err := p.readRecordRow(ctx, tc, res, id, true)
			if err != nil {
				return err
			}
			if row == nil {
				return errRecordGone
			}
			if se := p.cellStale(res, body.Field, expected, hashRow(ctx, row, res.hiddenFields), row); se != nil {
				return se
			}
			_, err = db.From(ctx).ExecContext(ctx, sqlStr, args...)
			return err
		})
		if resp := writeFailure(p.tr(r), err); resp != nil {
			return resp
		}
	} else if _, err := conn.ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}

	if res.Hooks.AfterUpdate != nil {
		_ = res.Hooks.AfterUpdate(r, id, payload)
	}

	p.recordActivity(r, res.Slug, &id, "inline_updated", fmt.Sprintf("Inline updated %s #%d (%s)", res.SingularLabel, id, body.Field))

	p.publishSaved(r, res, id, body.Client)

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{"ok": true, "server_ms": ms})
}

// inlineBody is the body of an inline edit. Expected is the value that the
// cell showed; with it, the edit is refused when the stored value is another.
type inlineBody struct {
	Field    string          `json:"field"`
	Value    any             `json:"value"`
	Expected json.RawMessage `json:"expected"`
	// Client is the per-tab id of the page, so that it ignores its own save.
	Client string `json:"client"`
}

// expectation decodes Expected. It says no when the body has none or the
// Resource turns the check off.
func (b inlineBody) expectation(res *Resource) (any, bool) {
	if b.Expected == nil || res.LastWriteWins {
		return nil, false
	}
	// The edit form never shows a password or a hidden field, so a 409 about
	// one would tell its value to anyone who can guess: its expected is ignored.
	for _, f := range res.EffectiveFields() {
		if f.Name == b.Field && !f.showsOnEdit() {
			return nil, false
		}
	}
	var v any
	if err := json.Unmarshal(b.Expected, &v); err != nil {
		return nil, false
	}
	return v, true
}

// writeFailure turns the error of a save's transaction into a response: a 409
// for a stale save, a 404 for a record that vanished, nil for no error.
func writeFailure(t translator, err error) *web.Response {
	var se *staleError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &se):
		return staleResponse(t, se)
	case errors.Is(err, errRecordGone):
		return web.Abort(http.StatusNotFound)
	}
	return web.Fail(err)
}

func (p *Panel) handleDestroy(r *web.Request, res *Resource) *web.Response {
	if res.Model != nil {
		return p.handleDestroyModel(r, res)
	}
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

	if resp := p.checkPeriodLockForRecord(r, res, id, nil, nil, "delete"); resp != nil {
		return resp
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
		q, qArgs := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(`UPDATE "%s" SET "deleted_at" = $1, "updated_at" = $1 WHERE %s`, res.Table, strings.Join(whereParts, " AND ")), args...)
		if _, err := db.From(r).ExecContext(r, q, qArgs...); err != nil {
			return web.Fail(err)
		}
	} else {
		whereParts := []string{`"id" = $1`}
		args := []any{id}
		whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 2)
		q, qArgs := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, res.Table, strings.Join(whereParts, " AND ")), args...)
		if err := p.deleteRoleUsers(r, res, []any{id}, true, func(ctx context.Context) error {
			_, err := db.From(ctx).ExecContext(ctx, q, qArgs...)
			return err
		}); err != nil {
			return web.Fail(err)
		}
		tKey := p.tenantKeyForRecord(r, res)
		_ = deleteSharedTagsForRecord(r, p.Dialect, tKey, res.Slug, id)
		_ = deleteMediaForRecord(r, p.Dialect, tKey, res.Slug, id)
	}

	if res.Hooks.AfterDelete != nil {
		_ = res.Hooks.AfterDelete(r, id)
	}

	p.recordActivity(r, res.Slug, &id, "deleted", fmt.Sprintf("Deleted %s #%d", res.SingularLabel, id))

	msg := p.tr(r).record("flashDeleted", res.SingularLabel, id)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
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
	if !isAPI(r) && !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	actionName := r.PathValue("action")
	action, isHeader := findAction(res, actionName)
	if action != nil && action.resume != nil {
		if isHeader {
			return web.Abort(http.StatusNotFound)
		}
		return p.handleResumeAction(r, res, action)
	}
	if action == nil || !action.hasServerHandler(isHeader) {
		return web.Abort(http.StatusNotFound)
	}

	// A header action is for no record: its Authorize is asked first, and the body's ids and selection are not read at all.
	if isHeader && ((action.Authorize != nil && !action.Authorize(r, nil)) || (action.Visible != nil && !action.Visible(nil)) || (action.Disabled != nil && action.Disabled(nil))) {
		if isAPI(r) {
			return apiErrorResponse(403)
		}
		return web.Abort(http.StatusForbidden)
	}

	body, err := readBulkBody(r)
	if err != nil && (!isHeader || isAPI(r)) {
		if isAPI(r) {
			return apiErrorResponse(422)
		}
		return p.redirectToIndex(res)
	}
	if isAPI(r) && body.Selection != nil {
		return apiErrorResponse(422)
	}
	var entries []*bulkEntry
	if !isHeader {
		var resp *web.Response
		if entries, resp = p.bulkEntries(r, res, action, body); resp != nil {
			return resp
		}
		if len(entries) == 0 {
			if isAPI(r) {
				return apiErrorResponse(422)
			}
			return p.redirectToIndex(res)
		}
	}

	formData := body.Data
	if formData == nil {
		formData = map[string]any{}
	}
	if len(action.Form) > 0 {
		shownAction := requestFormActions(r, []Action{*action})[0]
		var formFields []Field
		if schemaHasReactiveRules(shownAction.Form) {
			var baseline map[string]any
			if action.FillForm != nil {
				if loaded, loadErr := action.FillForm(r, nil); loadErr == nil {
					baseline = loaded
				}
			}
			resolved, lockErr := ResolveSchemaLocks(shownAction.Form, formData, baseline, nil, "")
			if lockErr != nil {
				return lockErr.Response()
			}
			formFields = resolved.Fields
			formData = resolved.SanitizedPayload
		} else {
			formFields = schemaValidationFields(shownAction.Form, formData)
		}
		editable := formFields[:0:0]
		for _, f := range formFields {
			if !f.NotEditable && !f.Disabled && !f.ReadOnly {
				editable = append(editable, f)
			}
		}
		cleaned, errs := extractFieldsIn(p.tr(r), editable, formData)
		if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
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
		formData = cleaned
	}

	dryRun := body.DryRun || isDryRunQuery(r)
	if !isHeader {
		if dryRun {
			opKind := "bulk_action"
			if isAPI(r) {
				opKind = "action"
			}
			report, resp := p.dryRunBulkAction(r, res, action, entries, formData, opKind)
			if resp != nil {
				return resp
			}
			return web.JSON(report)
		}
		return p.runBulkAction(r, res, action, entries, body, formData)
	}

	if dryRun {
		report, resp := p.dryRunHeaderAction(r, res, action, formData, "action")
		if resp != nil {
			return resp
		}
		return web.JSON(report)
	}

	var msg string
	switch {
	case action.RunWithFormKeys != nil:
		msg, err = action.RunWithFormKeys(r, nil, formData)
	case action.RunKeys != nil:
		msg, err = action.RunKeys(r, nil)
	case action.RunWithForm != nil:
		msg, err = action.RunWithForm(r, nil, formData)
	default:
		msg, err = action.Run(r, nil)
	}
	if err != nil {
		if response := actionInputResponse(err); response != nil {
			return response
		}
		return web.Fail(err)
	}
	// The activity log keeps English: it is what the database holds.
	summary := msg
	if strings.TrimSpace(msg) == "" {
		summary = fmt.Sprintf("Executed %s.", action.Label)
		msg = p.tr(r).T("flashExecuted", "label", p.tr(r).L(action.Label))
	}
	p.recordActivityKey(r, res.Slug, nil, "action:"+action.Name, summary, nil)

	if isAPI(r) {
		return (&bulkRun{p: p, r: r, res: res, label: action.Label, kind: "action", entries: []*bulkEntry{}, requestID: body.RequestID}).finish(msg)
	}
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

// handleResumeAction presses a ResumeAction for one record. The record is read
// under the panel's tenant and checked against the policy before the workflow
// store is asked anything, because a token is an identifier, not a secret.
func (p *Panel) handleResumeAction(r *web.Request, res *Resource, action *Action) *web.Response {
	var body struct {
		IDs      []int64           `json:"ids"`
		Versions map[string]string `json:"versions"`
	}
	invalid := func() *web.Response {
		return web.JSON(map[string]any{"errors": map[string]string{"_form": p.tr(r).T("errSelectOne")}}).WithStatus(422)
	}
	if isAPI(r) {
		input, err := readBulkBody(r)
		if err != nil || len(input.IDs) != 1 || input.Selection != nil {
			return invalid()
		}
		id, err := strconv.ParseInt(rawBulkID(input.IDs[0]), 10, 64)
		if err != nil {
			return invalid()
		}
		body.IDs = []int64{id}
		body.Versions = input.Versions
	} else {
		// An id may come as a number or as text, as for every other action.
		var input struct {
			IDs []json.RawMessage `json:"ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.IDs) != 1 {
			return invalid()
		}
		id, err := strconv.ParseInt(rawBulkID(input.IDs[0]), 10, 64)
		if err != nil {
			return invalid()
		}
		body.IDs = []int64{id}
	}

	if isAPI(r) && !res.Policy.AllowsView(r) {
		return apiErrorResponse(403)
	}
	id := body.IDs[0]

	record, err := p.fetchRecordByID(r, res, id, false)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		if isAPI(r) {
			return apiErrorResponse(404)
		}
		return web.Abort(http.StatusNotFound)
	}
	if isAPI(r) && !res.Policy.AllowsViewRecord(r, record) {
		return apiErrorResponse(404)
	}
	if !res.Policy.AllowsUpdateRecord(r, record) || !res.Policy.AllowsUpdate(r) {
		if isAPI(r) {
			return apiErrorResponse(403)
		}
		return res.denied(record)
	}
	res.stripPolicyColumns(record)
	if action.Visible != nil && !action.Visible(record) {
		if isAPI(r) {
			return apiErrorResponse(403)
		}
		return web.Abort(http.StatusForbidden)
	}
	if action.Authorize != nil && !action.Authorize(r, record) {
		if isAPI(r) {
			return apiErrorResponse(403)
		}
		return web.Abort(http.StatusForbidden)
	}

	if action.Disabled != nil && action.Disabled(record) {
		if isAPI(r) {
			return apiErrorResponse(403)
		}
		return web.Abort(http.StatusForbidden)
	}

	notice := func(status, msg string, n *Notification) *web.Response {
		if isAPI(r) {
			code := 200
			if status != "done" {
				code = 409
			}
			return web.JSON(map[string]any{"status": status, "message": msg}).WithStatus(code)
		}
		n.Send(r)
		r.Session().Flash("flash", msg)
		return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
	}

	// An early press is queued by the framework when the run only claimed the
	// token, and would decide a run that has not asked yet. Resume only a run
	// that waits.
	waiting, err := action.resume.waiting(r, record)
	if err != nil {
		return web.Fail(err)
	}
	if !waiting {
		msg := p.tr(r).T("flashNotAwaiting")
		return notice("not_waiting", msg, Notify(msg).Warning())
	}
	// Reread immediately before resuming: waiting checks may consult external stores.
	// Do not wrap this check and Resume in a row-locking transaction: workflow.Resume
	// defers delivery with db.AfterCommit, so the workflow store is called only after
	// the row lock is released. A synchronous workflow can also update this record.
	// Keep the immediate check; atomic record validation and workflow delivery would
	// require framework/store support rather than a transaction around Resume.
	if isAPI(r) && body.Versions != nil {
		current, err := p.fetchRecordByID(r, res, id, false)
		if err != nil {
			return web.Fail(err)
		}
		if current == nil {
			return apiErrorResponse(404)
		}
		if body.Versions[fmt.Sprint(id)] != apiRecord(r, res, current)["_version"] {
			return web.JSON(map[string]any{"status": "stale", "message": p.tr(r).T("assistantStale")}).WithStatus(409)
		}
	}
	resumed, err := action.resume.resume(r, record)
	if err != nil {
		return web.Fail(err)
	}
	if resumeNotFound(resumed) {
		msg := p.tr(r).T("flashAlreadyDecided")
		return notice("already_decided", msg, Notify(msg).Info())
	}

	p.recordActivity(r, res.Slug, &id, "action:"+action.Name, fmt.Sprintf("%s: done.", action.Label))
	msg := p.tr(r).T("flashActionDone", "label", p.tr(r).L(action.Label))
	return notice("done", msg, Notify(msg).Success())
}
