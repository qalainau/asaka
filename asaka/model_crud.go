package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/web"
)

// This file holds the write handlers of a Resource that has a Model. The
// handlers of a Resource without one stay in handlers_crud.go, untouched.

// checkModelBinding runs when a Resource with a Model is registered. It fills
// in Table and panics, as Mount does, for a binding the panel cannot serve.
func (res *Resource) checkModelBinding() {
	if res.Table == "" {
		res.Table = res.Model.table()
	}
	if err := res.modelBindingError(); err != nil {
		panic(err.Error())
	}
}

// modelBindingError reports why the panel cannot serve the Resource's Model,
// or nil. It changes nothing, so Package can ask it of a panel again.
func (res *Resource) modelBindingError() error {
	m := res.Model
	if res.Table != "" && res.Table != m.table() {
		return fmt.Errorf("asaka: resource %q: Table %q does not match table %q of its Model; remove Table or correct it", res.Slug, res.Table, m.table())
	}
	if m.keyColumn() != "id" {
		return fmt.Errorf("asaka: resource %q: the Model's key column is %q, but the panel needs it to be \"id\"; remove the db tag from the ID field", res.Slug, m.keyColumn())
	}
	if res.SoftDeletes && !m.hasColumn("deleted_at") {
		return fmt.Errorf("asaka: resource %q: SoftDeletes is set, but the Model has no deleted_at field", res.Slug)
	}
	if m.integerKey() {
		return nil
	}
	var unsupported []string
	h := res.Hooks
	hasInt64RowActions := false
	for _, a := range res.RowActions {
		if a.usesInt64IDs() {
			hasInt64RowActions = true
			break
		}
	}
	hasInt64BulkActions := false
	for _, a := range res.BulkActions {
		if a.usesInt64IDs() {
			hasInt64BulkActions = true
			break
		}
	}
	for name, set := range map[string]bool{
		"Hooks.AfterCreate":  h.AfterCreate != nil,
		"Hooks.BeforeUpdate": h.BeforeUpdate != nil,
		"Hooks.AfterUpdate":  h.AfterUpdate != nil,
		"Hooks.BeforeDelete": h.BeforeDelete != nil,
		"Hooks.AfterDelete":  h.AfterDelete != nil,
		"RowActions":         hasInt64RowActions,
		"BulkActions":        hasInt64BulkActions,
	} {
		if set {
			unsupported = append(unsupported, name)
		}
	}
	if len(unsupported) > 0 {
		slices.Sort(unsupported)
		return fmt.Errorf("asaka: resource %q: %s cannot be used with a Model whose key is not an integer (its ids are int64); use WithEach, WithRunKeys, WithRunFormKeys, or the model's hooks and events instead", res.Slug, strings.Join(unsupported, ", "))
	}
	return nil
}

// checkModelTenants panics when the panel scopes by a tenant column that the
// Model of a tenant-scoped Resource does not have: every create would fail on a
// column that no form field can show. Mount calls it, because TenantColumn may
// be set after Register.
func (p *Panel) checkModelTenants() {
	if errs := p.modelTenantErrors(); len(errs) > 0 {
		panic(errs[0].Error())
	}
}

// modelTenantErrors lists every Resource that checkModelTenants would refuse.
func (p *Panel) modelTenantErrors() []error {
	if p.TenantColumn == "" {
		return nil
	}
	var errs []error
	for _, res := range p.Resources {
		if res != nil && res.Model != nil && !res.SkipTenant && !res.Model.hasColumn(p.TenantColumn) {
			errs = append(errs, fmt.Errorf("asaka: resource %q: the panel scopes by tenant column %q, but its Model has no such column; add the field or set SkipTenant", res.Slug, p.TenantColumn))
		}
	}
	return errs
}

// dissociateErrors lists the relation tabs with CanDissociate whose foreign key
// cannot be NULL, which the Model of the child Resource shows.
func (p *Panel) dissociateErrors() []error {
	var errs []error
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for i := range res.Relations {
			rel := &res.Relations[i]
			if !rel.CanDissociate || !rel.isHasMany() {
				continue
			}
			if child := p.resourceForTable(rel.Table, res.Slug); child != nil && child.Model != nil && !child.Model.nullable(rel.ForeignKey) {
				errs = append(errs, fmt.Errorf("asaka: resource %q: the relation %q has CanDissociate, but the foreign key %q of %s cannot be NULL; make it a pointer or a null type, or drop CanDissociate", res.Slug, rel.Slug, rel.ForeignKey, child.Model.modelType()))
			}
		}
	}
	return errs
}

// routeKey parses the {id} of a URL: a model's key type for a Resource with a
// Model, an int64 otherwise.
func (res *Resource) routeKey(raw string) (any, bool) {
	if res.Model != nil {
		return res.Model.parseKey(raw)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	return n, err == nil
}

// hookID returns key as the int64 that the Hooks of a Resource take.
func hookID(key any) int64 {
	n, _ := key.(int64)
	return n
}

func (p *Panel) modelScope(ctx context.Context, res *Resource) recordScope {
	var scope recordScope
	scope.versionSkip = res.hiddenFields
	col, val, mode := p.tenantState(ctx, res)
	switch mode {
	case tenantOn:
		scope.tenantColumn, scope.tenantValue = col, val
	case tenantUnresolved:
		scope.deny = true
	}
	if rs := p.readScopeOf(ctx, res); rs != nil {
		scope.read = rs.query
	}
	return scope
}

// valuesByColumn maps the quoted column names of extractFieldValuesForOp to their values.
func valuesByColumn(cols []string, vals []any) map[string]any {
	out := make(map[string]any, len(cols)+1)
	for i, c := range cols {
		out[strings.Trim(c, `"`)] = vals[i]
	}
	return out
}

func formErrors(message string) map[string]any {
	return map[string]any{"errors": map[string]string{"_form": message}}
}

// modelFailure turns the error of a model write into a response. An error with
// a status (not found, or one of the app's own) is that status; a database
// failure is a 500; anything else came from a model hook and is shown to the
// user above the form.
func modelFailure(t translator, err error, inline bool) *web.Response {
	form := func(message string) *web.Response {
		body := formErrors(message)
		if inline {
			body["error"] = message
		}
		return web.JSON(body).WithStatus(http.StatusUnprocessableEntity)
	}
	if db.IsUniqueViolation(err) {
		return form(t.T("valUnique"))
	}
	var queryErr *db.QueryError
	var withStatus interface{ StatusCode() int }
	if errors.As(err, &queryErr) || errors.As(err, &withStatus) {
		return web.Fail(err)
	}
	return form(err.Error())
}

func fieldErrorsResponse(errs map[string]string, inline bool) *web.Response {
	body := map[string]any{"errors": errs}
	if inline {
		for _, m := range errs {
			body["error"] = m
			break
		}
	}
	return web.JSON(body).WithStatus(http.StatusUnprocessableEntity)
}

// primeActivity finds out, outside any transaction, whether activity_logs has
// a changes column. A failed query inside a PostgreSQL transaction would abort it.
func (p *Panel) primeActivity(ctx context.Context) {
	if p.EnableActivityLog {
		p.activityHasChanges(ctx)
	}
}

func (p *Panel) activityHasChanges(ctx context.Context) bool {
	p.changesOnce.Do(func() {
		defer func() { _ = recover() }()
		conn := db.From(ctx)
		if conn == nil {
			return
		}
		q, _ := p.Dialect.RewriteSQLWithArgs(`SELECT "changes" FROM "activity_logs" WHERE 1=0`)
		rows, err := conn.QueryContext(ctx, q)
		if err != nil {
			return
		}
		_ = rows.Close()
		p.changesColumn = true
	})
	return p.changesColumn
}

func changesJSON(changes []fieldChange) any {
	out := make(map[string]map[string]any, len(changes))
	for _, c := range changes {
		out[c.Column] = map[string]any{"old": jsonSafe(c.Old), "new": jsonSafe(c.New)}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	return string(raw)
}

func jsonSafe(v any) any {
	if _, err := json.Marshal(v); err != nil {
		return fmt.Sprint(v)
	}
	return v
}

func (p *Panel) modelAudit(res *Resource, key any, action, summary string) auditFunc {
	return func(ctx context.Context, changes []fieldChange) error {
		p.recordActivityKey(ctx, res.Slug, key, action, summary, changes)
		return nil
	}
}

func (p *Panel) redirectToIndex(res *Resource) *web.Response {
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

func (p *Panel) handleStoreModel(r *web.Request, res *Resource) *web.Response {
	if r.IsAttemptingPrecognition() {
		return p.liveValidation(r, res, false)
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

	cols, _, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "create")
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
	if uniqueErrs, err := p.checkUniqueFields(r, db.From(r), res, cols, vals, nil); err != nil {
		return web.Fail(err)
	} else if len(uniqueErrs) > 0 {
		return web.JSON(map[string]any{"errors": uniqueErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	values := valuesByColumn(cols, vals)
	if len(preparedSyncs) > 0 {
		if err := applyHasManyBeforeSync(r, preparedSyncs, values); err != nil {
			return modelFailure(p.tr(r), err, false)
		}
	}
	if tCol, tVal, ok := p.tenantScope(r, res); ok {
		values[tCol] = tVal
	}

	p.primeActivity(r)
	summaryFor := func(key any) string {
		return replica.summary(fmt.Sprintf("Created %s #%v", res.SingularLabel, key))
	}
	key, fieldErrs, err := res.Model.create(r, values, func(ctx context.Context, key any) error {
		if len(preparedSyncs) > 0 {
			if err := p.execHasManySyncs(ctx, r, res, key, preparedSyncs, true); err != nil {
				return err
			}
		}
		p.recordActivityKey(ctx, res.Slug, key, "created", summaryFor(key), nil)
		if replica != nil && res.Replicate.Relations != nil {
			// In the transaction of the create: an error saves nothing.
			if err := res.Replicate.Relations(ctx, replica.key, key); err != nil {
				return &relationsError{err}
			}
		}
		return nil
	})
	if err != nil {
		if resp := hasManyFailure(p.tr(r), err); resp != nil {
			return resp
		}
		var relErr *relationsError
		if errors.As(err, &relErr) {
			err = relErr.err
		}
		return modelFailure(p.tr(r), err, false)
	}
	if len(fieldErrs) > 0 {
		return fieldErrorsResponse(fieldErrs, false)
	}

	if res.Hooks.AfterCreate != nil {
		_ = res.Hooks.AfterCreate(r, hookID(key), payload)
	}

	msg := p.tr(r).record("flashCreated", res.SingularLabel, "")
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return p.redirectToIndex(res)
}

// authorizeRecord loads the record for a Policy that looks at the record. It
// returns the response to send when the request must stop.
func (p *Panel) authorizeRecord(r *web.Request, res *Resource, key any, allowed func(*web.Request, map[string]any) bool) *web.Response {
	existing, err := p.fetchRecordByID(r, res, key, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if existing == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !allowed(r, existing) {
		return res.denied(existing)
	}
	return nil
}

func (p *Panel) handleUpdateModel(r *web.Request, res *Resource) *web.Response {
	if r.IsAttemptingPrecognition() {
		return p.liveValidation(r, res, true)
	}
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	key, ok := res.Model.parseKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if res.Policy.CanUpdateRecord != nil {
		if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsUpdateRecord); resp != nil {
			return resp
		}
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	meta := takeSaveMeta(payload)
	return p.updateModelPayload(r, res, key, payload, meta, nil)
}

// updateModelPayload shares validation, conversion, hooks and writes between
// whole-form saves, section saves and history restores.
func (p *Panel) updateModelPayload(r *web.Request, res *Resource, key any, payload map[string]any, meta saveMeta, restore *historyRestore) *web.Response {
	var err error
	// A save of one section validates and writes that section's fields; the
	// version still covers the whole record, so it is checked against full.
	full := res
	if meta.sectionSent {
		var resp *web.Response
		if res, resp = res.sectionResource(p.tr(r), meta.section, payload); resp != nil {
			return resp
		}
	}
	if restore != nil {
		partial := *res
		partial.FormSchema = nil
		partial.Fields = restore.fields
		if len(full.FormSchema) > 0 {
			required := map[string]bool{}
			for _, f := range schemaValidationFields(full.FormSchema, payload) {
				required[f.Name] = f.Required
			}
			for i := range partial.Fields {
				partial.Fields[i].Required = required[partial.Fields[i].Name]
			}
		}
		res = &partial
	}
	if restore == nil && full.RequireVersion && !full.LastWriteWins && meta.version == "" {
		return web.JSON(map[string]any{"error": "Missing _version for optimistic locking."}).WithStatus(http.StatusUnprocessableEntity)
	}
	if resp := p.refuseNotEditable(r, res, key, payload); resp != nil {
		return resp
	}
	if restore == nil && len(full.FormSchema) > 0 && schemaHasReactiveRules(full.FormSchema) {
		existing, fetchErr := p.fetchRecordByID(r, full, key, full.SoftDeletes)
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
	if resp := p.precheckVersion(r, full, key, meta); resp != nil {
		return resp
	}
	if resp := p.checkPeriodLockForRecord(r, full, key, nil, payload, "update"); resp != nil {
		return resp
	}
	if full.Numbering != nil && full.Numbering.ReadOnly && full.Numbering.Field != "" {
		delete(payload, full.Numbering.Field)
	}
	if res.Hooks.BeforeUpdate != nil {
		payload, err = res.Hooks.BeforeUpdate(r, hookID(key), payload)
		if err != nil {
			return web.Fail(err)
		}
	}

	cols, _, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "edit")
	var preparedSyncs []preparedHasManySync
	if restore == nil {
		var syncErrs map[string]string
		preparedSyncs, syncErrs, err = p.prepareHasManySyncs(r, full, payload, "edit")
		if err != nil {
			return web.Fail(err)
		}
		for k, v := range syncErrs {
			fieldErrs[k] = v
		}
	}
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}
	cols, vals = p.withoutTenantColumn(r, res, cols, vals)
	if uniqueErrs, err := p.checkUniqueFields(r, db.From(r), res, cols, vals, key); err != nil {
		return web.Fail(err)
	} else if len(uniqueErrs) > 0 {
		return web.JSON(map[string]any{"errors": uniqueErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	updateValues := valuesByColumn(cols, vals)
	if len(preparedSyncs) > 0 {
		if err := applyHasManyBeforeSync(r, preparedSyncs, updateValues); err != nil {
			return modelFailure(p.tr(r), err, false)
		}
	}

	p.primeActivity(r)
	summary := fmt.Sprintf("Updated %s #%v", res.SingularLabel, key)
	var guard versionGuard
	if meta.checks(res) {
		guard = func(ctx context.Context, version string) error {
			if version == meta.version {
				return nil
			}
			row, err := p.readRecordRow(ctx, tc, res, key, false)
			if err != nil {
				return err
			}
			return p.newStale(full, version, row, meta.original)
		}
	}
	action := "updated"
	if restore != nil {
		action = "history_restored"
		summary = fmt.Sprintf("Restored %s #%v to before entry #%d", res.SingularLabel, key, restore.entry.ID)
		guard = p.historyRestoreGuard(r, full, key, restore)
	}
	audit := p.modelAudit(res, key, action, summary)
	if len(preparedSyncs) > 0 {
		baseAudit := audit
		audit = func(ctx context.Context, changes []fieldChange) error {
			if err := p.execHasManySyncs(ctx, r, full, key, preparedSyncs, false); err != nil {
				return err
			}
			return baseAudit(ctx, changes)
		}
	}
	fieldErrs, err = res.Model.update(r, key, updateValues, p.modelScope(r, res), audit, guard)
	if err != nil {
		if resp := hasManyFailure(p.tr(r), err); resp != nil {
			return resp
		}
		var conflict *historyConflictError
		if errors.As(err, &conflict) {
			return web.JSON(map[string]any{"conflicts": conflict.conflicts}).WithStatus(http.StatusConflict)
		}
		return modelWriteFailure(p.tr(r), err, false)
	}
	if len(fieldErrs) > 0 {
		return fieldErrorsResponse(fieldErrs, false)
	}

	if res.Hooks.AfterUpdate != nil {
		_ = res.Hooks.AfterUpdate(r, hookID(key), payload)
	}

	p.publishSaved(r, full, key, meta.client)

	if restore != nil {
		r.Session().Flash("flash", p.tr(r).T("historyRestored"))
		return web.JSON(map[string]any{"ok": true, "skipped": restore.skipped})
	}
	if meta.sectionSent {
		return p.sectionSaved(r, full, res, key)
	}

	msg := p.tr(r).record("flashUpdated", res.SingularLabel, key)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return p.redirectToIndex(res)
}

func (p *Panel) handleInlineUpdateModel(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	started := time.Now()
	key, ok := res.Model.parseKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if res.Policy.CanUpdateRecord != nil {
		if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsUpdateRecord); resp != nil {
			return resp
		}
	}

	var body inlineBody
	if err := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes)).Decode(&body); err != nil {
		return web.Abort(http.StatusBadRequest)
	}

	var targetField *Field
	fields := res.EffectiveFields()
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
		row, err := p.readRecordRow(r, tc, res, key, false)
		if err != nil {
			return web.Fail(err)
		}
		if row == nil {
			return web.Abort(http.StatusNotFound)
		}
		version, err := res.Model.version(r, key, p.modelScope(r, res))
		if err != nil {
			return modelWriteFailure(p.tr(r), err, true)
		}
		if se := p.cellStale(res, body.Field, expected, version, row); se != nil {
			return staleResponse(p.tr(r), se)
		}
	}

	if resp := p.checkPeriodLockForRecord(r, res, key, nil, map[string]any{body.Field: body.Value}, "inline_update"); resp != nil {
		return resp
	}
	payload := map[string]any{body.Field: body.Value}
	if res.Numbering != nil && res.Numbering.ReadOnly && body.Field == res.Numbering.Field {
		return web.Abort(http.StatusForbidden)
	}
	var err error
	if res.Hooks.BeforeUpdate != nil {
		payload, err = res.Hooks.BeforeUpdate(r, hookID(key), payload)
		if err != nil {
			return web.Fail(err)
		}
	}

	dbVal, errMsg := validateFieldValue(*targetField, payload[body.Field])
	if errMsg != "" {
		return web.JSON(map[string]any{"error": errMsg}).WithStatus(http.StatusUnprocessableEntity)
	}
	if belongs, err := p.belongsToErrors(r, db.From(r), []Field{*targetField}, []string{fmt.Sprintf(`"%s"`, targetField.Name)}, []any{dbVal}, res.Table, key, nil); err != nil {
		return web.Fail(err)
	} else if msg := belongs[targetField.Name]; msg != "" {
		return web.JSON(map[string]any{"error": msg}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errs, err := p.uploadFieldErrors(r, []Field{*targetField}, map[string]any{targetField.Name: dbVal}); err != nil {
		return web.Fail(err)
	} else if msg := errs[targetField.Name]; msg != "" {
		return web.JSON(map[string]any{"error": msg}).WithStatus(http.StatusUnprocessableEntity)
	}
	if targetField.Unique {
		dup, err := p.checkUnique(r, db.From(r), res, targetField.Name, dbVal, key)
		if err != nil {
			return web.Fail(err)
		}
		if dup {
			return web.JSON(map[string]any{
				"error": fmt.Sprintf("%s has already been taken.", targetField.Label),
			}).WithStatus(http.StatusUnprocessableEntity)
		}
	}

	p.primeActivity(r)
	summary := fmt.Sprintf("Inline updated %s #%v (%s)", res.SingularLabel, key, body.Field)
	var guard versionGuard
	if hasExpected {
		guard = func(ctx context.Context, version string) error {
			row, err := p.readRecordRow(ctx, tc, res, key, false)
			if err != nil {
				return err
			}
			if se := p.cellStale(res, body.Field, expected, version, row); se != nil {
				return se
			}
			return nil
		}
	}
	fieldErrs, err := res.Model.update(r, key, map[string]any{body.Field: dbVal}, p.modelScope(r, res), p.modelAudit(res, key, "inline_updated", summary), guard)
	if err != nil {
		return modelWriteFailure(p.tr(r), err, true)
	}
	if len(fieldErrs) > 0 {
		return fieldErrorsResponse(fieldErrs, true)
	}

	if res.Hooks.AfterUpdate != nil {
		_ = res.Hooks.AfterUpdate(r, hookID(key), payload)
	}

	p.publishSaved(r, res, key, body.Client)

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{"ok": true, "server_ms": ms})
}

// modelWriteFailure is modelFailure for a write that may also be a stale save.
func modelWriteFailure(t translator, err error, inline bool) *web.Response {
	var se *staleError
	if errors.As(err, &se) {
		return staleResponse(t, se)
	}
	return modelFailure(t, err, inline)
}

func (p *Panel) handleDestroyModel(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsDelete(r) {
		return web.Abort(http.StatusForbidden)
	}
	key, ok := res.Model.parseKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if res.Policy.CanDeleteRecord != nil {
		if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsDeleteRecord); resp != nil {
			return resp
		}
	}
	if resp := p.checkPeriodLockForRecord(r, res, key, nil, nil, "delete"); resp != nil {
		return resp
	}
	if res.Hooks.BeforeDelete != nil {
		if err := res.Hooks.BeforeDelete(r, hookID(key)); err != nil {
			return web.Fail(err)
		}
	}

	p.primeActivity(r)
	summary := fmt.Sprintf("Deleted %s #%v", res.SingularLabel, key)
	if err := p.deleteRoleUsers(r, res, []any{key}, !res.SoftDeletes, func(ctx context.Context) error {
		return res.Model.delete(ctx, key, p.modelScope(r, res), res.SoftDeletes, p.modelAudit(res, key, "deleted", summary))
	}); err != nil {
		return modelFailure(p.tr(r), err, false)
	}
	if res.Hooks.AfterDelete != nil {
		_ = res.Hooks.AfterDelete(r, hookID(key))
	}

	msg := p.tr(r).record("flashDeleted", res.SingularLabel, key)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return p.redirectToIndex(res)
}

func (p *Panel) handleRestoreModel(r *web.Request, res *Resource) *web.Response {
	key, ok := res.Model.parseKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	if res.Policy.CanUpdateRecord != nil {
		if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsUpdateRecord); resp != nil {
			return resp
		}
	}

	p.primeActivity(r)
	summary := fmt.Sprintf("Restored %s #%v", res.SingularLabel, key)
	if err := res.Model.restore(r, key, p.modelScope(r, res), p.modelAudit(res, key, "restored", summary)); err != nil {
		return modelFailure(p.tr(r), err, false)
	}
	msg := p.tr(r).record("flashRestored", res.SingularLabel, key)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return p.redirectToIndex(res)
}

func (p *Panel) handleForceDeleteModel(r *web.Request, res *Resource) *web.Response {
	key, ok := res.Model.parseKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if res.Policy.CanDeleteRecord != nil {
		if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsDeleteRecord); resp != nil {
			return resp
		}
	}
	if resp := p.checkPeriodLockForRecord(r, res, key, nil, nil, "delete"); resp != nil {
		return resp
	}
	if res.Hooks.BeforeDelete != nil {
		if err := res.Hooks.BeforeDelete(r, hookID(key)); err != nil {
			return web.Fail(err)
		}
	}

	p.primeActivity(r)
	summary := fmt.Sprintf("Permanently deleted %s #%v", res.SingularLabel, key)
	if err := p.deleteRoleUsers(r, res, []any{key}, true, func(ctx context.Context) error {
		return res.Model.forceDelete(ctx, key, p.modelScope(r, res), p.modelAudit(res, key, "force_deleted", summary))
	}); err != nil {
		return modelFailure(p.tr(r), err, false)
	}
	if res.Hooks.AfterDelete != nil {
		_ = res.Hooks.AfterDelete(r, hookID(key))
	}
	msg := p.tr(r).record("flashForceDeleted", res.SingularLabel, key)
	Notify(msg).Warning().Send(r)
	r.Session().Flash("flash", msg)
	return p.redirectToIndex(res)
}

// importRowError is a CSV row that was refused for a reason worth showing.
type importRowError struct{ message string }

func (e *importRowError) Error() string { return e.message }

// importModelRow creates one imported row through the model, in a savepoint of
// the import's transaction so that a refused row leaves the others alone.
func (p *Panel) importModelRow(ctx context.Context, res *Resource, cols []string, vals []any, tenantCol string, tenantVal any, hasTenant bool, fkKeys *fkCache) (any, error) {
	var key any
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if uniqueErrs, err := p.checkUniqueFieldsCached(ctx, db.From(ctx), res, cols, vals, nil, fkKeys); err != nil {
			return err
		} else if len(uniqueErrs) > 0 {
			return &importRowError{formatFieldErrorsSummary(uniqueErrs)}
		}
		values := valuesByColumn(cols, vals)
		if hasTenant && tenantCol != "" {
			values[tenantCol] = tenantVal
		}
		created, fieldErrs, err := res.Model.create(ctx, values, nil)
		if err != nil {
			return err
		}
		if len(fieldErrs) > 0 {
			return &importRowError{formatFieldErrorsSummary(fieldErrs)}
		}
		key = created
		return nil
	})
	return key, err
}

// importContext returns ctx with the model events muted, unless the Resource asks for them.
func importContext(ctx context.Context, res *Resource) context.Context {
	if res.ImportDispatchesEvents {
		return ctx
	}
	return event.Muted(ctx)
}

// importCSVModel is the synchronous CSV import of a Resource with a Model.
func (p *Panel) importCSVModel(r *web.Request, res *Resource, rows []map[string]any, skipped int) *web.Response {
	tCol, tVal, hasTenant := p.tenantScope(r, res)
	imported := 0
	var refused []string
	fkKeys := newFKCache()
	err := db.Transaction(importContext(p.withRequestTenant(r, r), res), func(ctx context.Context) error {
		for n, payload := range rows {
			if res.Hooks.BeforeCreate != nil {
				var hookErr error
				if payload, hookErr = res.Hooks.BeforeCreate(r, payload); hookErr != nil {
					skipped++
					refused = append(refused, fmt.Sprintf("row %d: %s", n+1, hookErr.Error()))
					continue
				}
			}
			cols, _, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "create")
			if len(fieldErrs) > 0 {
				skipped++
				continue
			}
			key, err := p.importModelRow(ctx, res, cols, vals, tCol, tVal, hasTenant, fkKeys)
			if err != nil {
				skipped++
				continue
			}
			if res.Hooks.AfterCreate != nil {
				_ = res.Hooks.AfterCreate(r, hookID(key), payload)
			}
			imported++
		}
		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	p.recordActivity(r, res.Slug, nil, "import_csv", importSummary(translator{}, imported, skipped, refused))
	r.Session().Flash("flash", importSummary(p.tr(r), imported, skipped, refused))
	return p.redirectToIndex(res)
}

// valueContext reads its own values first, then the values of the request that
// started a background job. Cancellation comes from the first only.
type valueContext struct {
	context.Context
	values context.Context
}

func (c valueContext) Value(key any) any {
	if v := c.Context.Value(key); v != nil {
		return v
	}
	if c.values == nil {
		return nil
	}
	return c.values.Value(key)
}

// importModelAsync is the background CSV import of a Resource with a Model.
func (p *Panel) importModelAsync(bgCtx context.Context, job asyncImportJob, rows []mappedCSVRow) (int, []failedImportRow, error) {
	var ctx context.Context = valueContext{Context: bgCtx, values: job.values}
	ctx = job.conn.Context(ctx)
	if !job.dispatchEvents {
		ctx = event.Muted(ctx)
	}

	imported := 0
	var failed []failedImportRow
	fkKeys := newJobFKCache(job.fkGates)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		imported, failed = 0, nil
		for _, row := range rows {
			fail := func(msg string) {
				failed = append(failed, failedImportRow{Line: row.Line, Error: msg, Raw: row.Raw})
			}
			if bgCtx.Err() != nil {
				fail("import timed out")
				continue
			}

			payload := row.Payload
			if job.res.Hooks.BeforeCreate != nil {
				var hookErr error
				if payload, hookErr = job.res.Hooks.BeforeCreate(bgCtx, payload); hookErr != nil {
					fail(hookErr.Error())
					continue
				}
			}
			cols, _, vals, fieldErrs := extractFieldValuesIn(p.trIn(job.locale), job.res, payload, "create")
			if len(fieldErrs) > 0 {
				fail(formatFieldErrorsSummary(fieldErrs))
				continue
			}
			key, err := p.importModelRow(ctx, job.res, cols, vals, job.tenantCol, job.tenantVal, job.hasTenant, fkKeys)
			if err != nil {
				fail(err.Error())
				continue
			}
			if job.res.Hooks.AfterCreate != nil {
				_ = job.res.Hooks.AfterCreate(bgCtx, hookID(key), payload)
			}
			imported++
		}
		return nil
	})
	return imported, failed, err
}
