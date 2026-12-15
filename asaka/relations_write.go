package asaka

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// relatedChild is the Resource of the panel that a relation tab writes
// through, for the request; nil when the tab keeps the raw path: no Resource
// owns its table, or the tab has a field that is no column of the Resource's
// Model. A change to a child goes through that Resource, so its policy,
// hooks, Scope, tenant and soft deletes apply as they do on its own pages.
//
// The tab names its Resource (RelationTab.Resource); a tab on the table of its
// owner is written through the owner; otherwise it is the first Resource on the
// table other than the owner, and then relatedOthers must allow the write too.
func (p *Panel) relatedChild(r *web.Request, res *Resource, rel *RelationTab) *Resource {
	child := p.relatedChildOf(r, res, rel)
	if child == nil || len(tabGap(child, rel)) > 0 {
		return nil
	}
	return child
}

// relatedChildOf is relatedChild without the test of the gap: the Resource that
// owns the rows of the tab, for the request, or nil when no Resource does. A
// tab with a gap writes by SQL, but only after the rows are read through this one.
func (p *Panel) relatedChildOf(r *web.Request, res *Resource, rel *RelationTab) *Resource {
	table := rel.tableName()
	var child *Resource
	switch {
	case table == "":
		return nil
	case rel.Resource != "":
		for _, c := range p.resourcesForTable(table, "") {
			if c.Slug == rel.Resource {
				child = c
			}
		}
	case table == res.Table:
		// The owner is found by its slug: res may be the copy of a request.
		for _, c := range p.resourcesForTable(table, "") {
			if c.Slug == res.Slug {
				child = c
			}
		}
	default:
		child = p.resourceForTable(table, res.Slug)
	}
	if child == nil {
		if rel.Model != nil {
			synth := &Resource{
				Slug:          res.Slug + "/" + rel.Slug,
				Table:         table,
				Label:         rel.Label,
				SingularLabel: rel.Label,
				Model:         rel.Model,
				SoftDeletes:   rel.Model.hasColumn("deleted_at"),
				SkipTenant:    res.SkipTenant || (p.TenantColumn != "" && !rel.Model.hasColumn(p.TenantColumn)),
				Fields:        rel.EffectiveFields(),
			}
			return synth.forRequest(r)
		}
		return nil
	}
	return child.forRequest(r)
}

// relationResourceErrors lists the tabs that name a Resource of the panel that
// does not exist, or that is not on the table of the tab.
func (p *Panel) relationResourceErrors() []error {
	var errs []error
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for i := range res.Relations {
			rel := &res.Relations[i]
			if rel.Resource == "" {
				continue
			}
			found := false
			for _, c := range p.resourcesForTable(rel.Table, "") {
				found = found || c.Slug == rel.Resource
			}
			if !found {
				errs = append(errs, fmt.Errorf("asaka: resource %q: the relation %q names the Resource %q, which is not a Resource of the panel on the table %q", res.Slug, rel.Slug, rel.Resource, rel.Table))
			}
		}
	}
	return errs
}

// relatedRawGuard is what a tab with a gap does before its write by SQL: the
// row is read through the Resource that owns it, so the tenant, the Scope and
// the soft delete rule of that Resource give a 404, and its policy gives a 403.
// It returns the key of the child, or the response to send.
func (p *Panel) relatedRawGuard(r *web.Request, res *Resource, rel *RelationTab, child *Resource, parentKey any, op string) (any, *web.Response) {
	allows := child.Policy.AllowsUpdate
	if op == "delete" {
		allows = child.Policy.AllowsDelete
	}
	if !allows(r) {
		return nil, web.Abort(http.StatusForbidden)
	}
	key, ok := child.routeKey(r.PathValue("childId"))
	if !ok {
		return nil, web.Abort(http.StatusNotFound)
	}
	if resp := p.relatedChildRecord(r, child, p.relatedOthers(res, rel, child), rel, key, parentKey, op); resp != nil {
		return nil, resp
	}
	return key, nil
}

// relatedOthers are the other Resources on the table of a tab that does not
// name its Resource. Their record policy and Scope must also allow a write.
func (p *Panel) relatedOthers(res *Resource, rel *RelationTab, child *Resource) []*Resource {
	if rel.Resource != "" {
		return nil
	}
	var out []*Resource
	for _, o := range p.resourcesForTable(rel.Table, res.Slug) {
		if o.Slug != child.Slug {
			out = append(out, o)
		}
	}
	return out
}

// tabGap lists the fields of a tab that are no column of the Model of child:
// those cannot be written through the Model.
func tabGap(child *Resource, rel *RelationTab) []string {
	if child.Model == nil {
		return nil
	}
	var gap []string
	if rel.ForeignKey != "" && !child.Model.hasColumn(rel.ForeignKey) {
		gap = append(gap, rel.ForeignKey)
	}
	for _, f := range rel.EffectiveFields() {
		if !f.SkipSave && f.Name != rel.ForeignKey && !child.Model.hasColumn(f.Name) {
			gap = append(gap, f.Name)
		}
	}
	return gap
}

// warnRelationGaps says once, at Mount, which tabs write by SQL because a field
// is no column of the Model of their Resource.
func (p *Panel) warnRelationGaps() {
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for i := range res.Relations {
			rel := &res.Relations[i]
			if !rel.isHasMany() {
				continue
			}
			for _, child := range p.resourcesForTable(rel.Table, res.Slug) {
				if gap := tabGap(child, rel); len(gap) > 0 && (rel.Resource == "" || rel.Resource == child.Slug) {
					slog.Warn("asaka: a relation tab writes by SQL, not through the Resource of its table, because its fields are no column of the Model", "resource", res.Slug, "tab", rel.Slug, "child", child.Slug, "columns", gap)
					break
				}
			}
		}
	}
}

// isHasMany is true for the tab types whose children hold the foreign key.
func (rt *RelationTab) isHasMany() bool {
	return rt.Type == "" || rt.Type == "has_many" || rt.Type == "has_one"
}

// childInParent reports whether the child row belongs to the parent of the tab.
func (p *Panel) childInParent(r *web.Request, child *Resource, rel *RelationTab, childKey any, parentKey any) (bool, error) {
	q := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE "id" = $1 AND %s = $2)`, quoteIdent(rel.tableName()), quoteIdent(rel.ForeignKey))
	q, args := p.Dialect.RewriteSQLWithArgs(q, sqlKey(childKey), sqlKey(parentKey))
	var ok bool
	if err := db.From(r).QueryRowContext(r, q, args...).Scan(&ok); err != nil {
		return false, err
	}
	return ok, nil
}

// relatedChildRecord loads the child for a write and applies the record policy
// (allowed) and the membership of the parent; then the record policy and the
// Scope of the other Resources on the table. It returns the response to send
// when the request must stop. op is "update" or "delete".
func (p *Panel) relatedChildRecord(r *web.Request, child *Resource, others []*Resource, rel *RelationTab, childKey any, parentKey any, op string) *web.Response {
	check := func(res *Resource, resourceLevel bool) *web.Response {
		allowsRes, allowsRecord := res.Policy.AllowsUpdate, res.Policy.AllowsUpdateRecord
		if op == "delete" {
			allowsRes, allowsRecord = res.Policy.AllowsDelete, res.Policy.AllowsDeleteRecord
		}
		if resourceLevel && !allowsRes(r) {
			return web.Abort(http.StatusForbidden)
		}
		record, err := p.fetchRecordByID(r, res, childKey, false)
		if err != nil {
			return web.Fail(err)
		}
		if record == nil {
			return web.Abort(http.StatusNotFound)
		}
		if !allowsRecord(r, record) {
			return res.denied(record)
		}
		return nil
	}
	if resp := check(child, false); resp != nil {
		return resp
	}
	in, err := p.childInParent(r, child, rel, childKey, parentKey)
	if err != nil {
		return web.Fail(err)
	}
	if !in {
		return web.Abort(http.StatusNotFound)
	}
	for _, o := range others {
		if resp := check(o, true); resp != nil {
			return resp
		}
	}
	return nil
}

// relatedPrepare validates the payload of a tab as a tab always did: every
// field it may write, an absent one taking its default. It refuses, with a 422,
// a field that the user may not change (existing is the row for an update; nil
// for a create; key is its key; tenantRes is the Resource whose tenant column is the panel's) and a belongs_to value that is not inside the target. It
// returns the fields that are written and their values.
func (p *Panel) relatedPrepare(r *web.Request, rel *RelationTab, tenantRes *Resource, payload map[string]any, key any, existing func() (map[string]any, error)) ([]Field, map[string]any, *web.Response) {
	fields := rel.EffectiveFields()
	sent := false
	for _, f := range fields {
		if _, ok := payload[f.Name]; ok && f.NotEditable {
			sent = true
		}
	}
	if sent {
		var row map[string]any
		if existing != nil {
			var err error
			if row, err = existing(); err != nil {
				return nil, nil, web.Fail(err)
			}
		}
		if errs := notEditableChangesOf(fields, payload, row); errs != nil {
			return nil, nil, notEditableResponse(p.tr(r), errs)
		}
	}
	var writable []Field
	for _, f := range fields {
		if !f.SkipSave && !f.NotEditable && f.Name != rel.ForeignKey {
			writable = append(writable, f)
		}
	}
	if tCol, _, ok := p.tenantScope(r, tenantRes); ok && key != nil {
		// An update does not move a row to another tenant: the tenant column is not a field of the tab.
		writable = slices.DeleteFunc(writable, func(f Field) bool { return f.Name == tCol })
	}
	cleaned, errs := extractFieldsIn(p.tr(r), writable, payload)
	if len(errs) == 0 {
		cols := make([]string, 0, len(writable))
		vals := make([]any, 0, len(writable))
		for _, f := range writable {
			cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
			vals = append(vals, cleaned[f.Name])
		}
		var err error
		if errs, err = p.belongsToErrors(r, db.From(r), writable, cols, vals, rel.Table, key, nil); err != nil {
			return nil, nil, web.Fail(err)
		}
	}
	uploads, err := p.uploadFieldErrors(r, writable, cleaned)
	if err != nil {
		return nil, nil, web.Fail(err)
	}
	if errs == nil {
		errs = map[string]string{}
	}
	for name, message := range uploads {
		errs[name] = message
	}
	if len(errs) > 0 {
		return nil, nil, web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}
	return writable, cleaned, nil
}

// relatedRow is the row of a table as it is, for the comparison of a field that may not change.
func (p *Panel) relatedRow(r *web.Request, table string, key any) func() (map[string]any, error) {
	return func() (map[string]any, error) {
		q, args := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(`SELECT * FROM %s WHERE "id" = $1`, quoteIdent(table)), sqlKey(key))
		rows, err := queryRowsAsMaps(r, db.From(r), q, args...)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
}

// relatedView is the child Resource with the fields of the tab, which are the
// fields that the tab may write.
func relatedView(child *Resource, rel *RelationTab) *Resource {
	view := *child
	view.FormSchema = nil
	view.Fields = nil
	for _, f := range rel.EffectiveFields() {
		if f.Name != rel.ForeignKey {
			view.Fields = append(view.Fields, f)
		}
	}
	return &view
}

// updateChild writes values to a child through its Resource: with its Model
// when it has one, otherwise by SQL that keeps its tenant and soft deletes.
func (p *Panel) updateChild(r *web.Request, child *Resource, childKey any, values map[string]any, action, summary string) error {
	return p.updateChildWithMeta(r, child, childKey, values, action, summary, saveMeta{})
}

func (p *Panel) updateChildWithMeta(r *web.Request, child *Resource, childKey any, values map[string]any, action, summary string, meta saveMeta) error {
	if child.Model != nil {
		p.primeActivity(r)
		var guard versionGuard
		if meta.checks(child) {
			tc := p.tenantCondOf(r, child)
			guard = func(ctx context.Context, version string) error {
				if version == meta.version {
					return nil
				}
				row, err := p.readRecordRow(ctx, tc, child, childKey, false)
				if err != nil {
					return err
				}
				return p.newStale(child, version, row, meta.original)
			}
		}
		fieldErrs, err := child.Model.update(r, childKey, values, p.modelScope(r, child), p.modelAudit(child, childKey, action, summary), guard)
		if err != nil {
			return err
		}
		if len(fieldErrs) > 0 {
			return fmt.Errorf("asaka: %s", formatFieldErrorsSummary(fieldErrs))
		}
		return nil
	}
	if meta.checks(child) {
		tc := p.tenantCondOf(r, child)
		return db.Transaction(r, func(ctx context.Context) error {
			row, err := p.readRecordRow(ctx, tc, child, childKey, true)
			if err != nil {
				return err
			}
			if row == nil {
				return errChildNotFound
			}
			if cur := hashRow(ctx, row, child.hiddenFields); cur != meta.version {
				return p.newStale(child, cur, row, meta.original)
			}
			return p.execRawChildUpdate(ctx, r, child, childKey, values, action, summary)
		})
	}
	return p.execRawChildUpdate(r, r, child, childKey, values, action, summary)
}

func (p *Panel) execRawChildUpdate(ctx context.Context, r *web.Request, child *Resource, childKey any, values map[string]any, action, summary string) error {
	sets := make([]string, 0, len(values)+1)
	args := make([]any, 0, len(values)+3)
	for col, v := range values {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf(`%s = $%d`, quoteIdent(col), len(args)))
	}
	args = append(args, time.Now())
	sets = append(sets, fmt.Sprintf(`"updated_at" = $%d`, len(args)))
	args = append(args, sqlKey(childKey))
	where := []string{fmt.Sprintf(`"id" = $%d`, len(args))}
	if child.SoftDeletes {
		where = append(where, `"deleted_at" IS NULL`)
	}
	where, args, _ = p.appendTenantWhere(r, child, "", where, args, len(args)+1)
	q := fmt.Sprintf(`UPDATE %s SET %s WHERE %s`, quoteIdent(child.Table), strings.Join(sets, ", "), strings.Join(where, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	res, err := db.From(ctx).ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return errChildNotFound
	}
	p.recordActivityKey(ctx, child.Slug, childKey, action, summary, nil)
	return nil
}

var errChildNotFound = fmt.Errorf("asaka: related record not found")

func relatedFailure(t translator, err error) *web.Response {
	var se *staleError
	if errors.As(err, &se) {
		return staleResponse(t, se)
	}
	if err == errChildNotFound {
		return web.Abort(http.StatusNotFound)
	}
	return modelWriteFailure(t, err, true)
}

// relatedUpdateThrough is handleRelatedUpdate for a table that a Resource owns.
func (p *Panel) relatedUpdateThrough(r *web.Request, res *Resource, rel *RelationTab, child *Resource, parentKey any) *web.Response {
	if !child.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	key, ok := child.routeKey(r.PathValue("childId"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.relatedChildRecord(r, child, p.relatedOthers(res, rel, child), rel, key, parentKey, "update"); resp != nil {
		return resp
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	meta := takeSaveMeta(payload)
	if resp := p.precheckVersion(r, child, key, meta); resp != nil {
		return resp
	}
	if child.Hooks.BeforeUpdate != nil {
		if payload, err = child.Hooks.BeforeUpdate(r, hookID(key), payload); err != nil {
			return web.Fail(err)
		}
	}
	_, cleaned, resp := p.relatedPrepare(r, rel, child, payload, key, p.relatedRow(r, rel.tableName(), key))
	if resp != nil {
		return resp
	}
	summary := fmt.Sprintf("Updated %s #%v", child.SingularLabel, key)
	if err := p.updateChildWithMeta(r, child, key, cleaned, "updated", summary, meta); err != nil {
		return relatedFailure(p.tr(r), err)
	}
	if child.Hooks.AfterUpdate != nil {
		_ = child.Hooks.AfterUpdate(r, hookID(key), payload)
	}
	p.recordActivityKey(r, res.Slug, parentKey, "related_updated", fmt.Sprintf("Updated %s #%v on %s #%v", rel.Label, key, res.SingularLabel, parentKey), nil)
	out := map[string]any{"ok": true}
	if v, err := p.recordVersion(r, child, key); err == nil && v != "" {
		out["version"] = v
	}
	return web.JSON(out)
}

// relatedDestroyThrough is handleRelatedDestroy for a table that a Resource
// owns: a soft delete when the Resource has SoftDeletes.
func (p *Panel) relatedDestroyThrough(r *web.Request, res *Resource, rel *RelationTab, child *Resource, parentKey any) *web.Response {
	if !child.Policy.AllowsDelete(r) {
		return web.Abort(http.StatusForbidden)
	}
	key, ok := child.routeKey(r.PathValue("childId"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.relatedChildRecord(r, child, p.relatedOthers(res, rel, child), rel, key, parentKey, "delete"); resp != nil {
		return resp
	}
	if child.Hooks.BeforeDelete != nil {
		if err := child.Hooks.BeforeDelete(r, hookID(key)); err != nil {
			return web.Fail(err)
		}
	}
	summary := fmt.Sprintf("Deleted %s #%v", child.SingularLabel, key)
	if child.Model != nil {
		p.primeActivity(r)
		if err := p.deleteRoleUsers(r, child, []any{key}, !child.SoftDeletes, func(ctx context.Context) error {
			return child.Model.delete(ctx, key, p.modelScope(r, child), child.SoftDeletes, p.modelAudit(child, key, "deleted", summary))
		}); err != nil {
			return modelFailure(p.tr(r), err, true)
		}
	} else if err := p.deleteRawChild(r, child, key); err != nil {
		return relatedFailure(p.tr(r), err)
	}
	if child.Hooks.AfterDelete != nil {
		_ = child.Hooks.AfterDelete(r, hookID(key))
	}
	p.recordActivityKey(r, res.Slug, parentKey, "related_deleted", fmt.Sprintf("Deleted %s #%v from %s #%v", rel.Label, key, res.SingularLabel, parentKey), nil)
	return web.JSON(map[string]any{"ok": true})
}

func (p *Panel) deleteRawChild(r *web.Request, child *Resource, key any) error {
	where := []string{`"id" = $1`}
	args := []any{sqlKey(key)}
	var q string
	if child.SoftDeletes {
		where = append(where, `"deleted_at" IS NULL`)
	}
	where, args, _ = p.appendTenantWhere(r, child, "", where, args, 2)
	if child.SoftDeletes {
		q = fmt.Sprintf(`UPDATE %s SET "deleted_at" = $%d WHERE %s`, quoteIdent(child.Table), len(args)+1, strings.Join(where, " AND "))
		args = append(args, time.Now())
	} else {
		q = fmt.Sprintf(`DELETE FROM %s WHERE %s`, quoteIdent(child.Table), strings.Join(where, " AND "))
	}
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	var result sql.Result
	err := p.deleteRoleUsers(r, child, []any{key}, !child.SoftDeletes, func(ctx context.Context) error {
		var err error
		result, err = db.From(ctx).ExecContext(ctx, q, args...)
		return err
	})
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		return errChildNotFound
	}
	p.recordActivityKey(r, child.Slug, key, "deleted", fmt.Sprintf("Deleted %s #%v", child.SingularLabel, key), nil)
	return nil
}

// handleRelatedDissociate sets the foreign key of a has_many child to NULL.
// It is its own permission (CanDissociate) and is not a delete.
func (p *Panel) handleRelatedDissociate(r *web.Request, res *Resource, rel *RelationTab, parentKey any) *web.Response {
	if !rel.CanDissociate {
		return web.Abort(http.StatusForbidden)
	}
	childID := r.PathValue("childId")
	child := p.relatedChild(r, res, rel)
	if child == nil {
		tenantRes := res
		var key any
		gapChild := p.relatedChildOf(r, res, rel)
		payload := map[string]any{rel.ForeignKey: nil}
		if gapChild != nil {
			// A tab with a gap clears the key by SQL, after its Resource has read the row.
			var resp *web.Response
			if key, resp = p.relatedRawGuard(r, res, rel, gapChild, parentKey, "update"); resp != nil {
				return resp
			}
			tenantRes = gapChild
			if gapChild.Hooks.BeforeUpdate != nil {
				var err error
				if payload, err = gapChild.Hooks.BeforeUpdate(r, hookID(key), payload); err != nil {
					return web.Fail(err)
				}
			}
		} else {
			var ok bool
			if key, ok = p.parseRelatedChildKey(r, res, rel, childID); !ok {
				return web.Abort(http.StatusNotFound)
			}
		}
		if err := p.dissociateRaw(r, tenantRes, rel, key, parentKey); err != nil {
			return relatedFailure(p.tr(r), err)
		}
		if gapChild != nil {
			p.recordActivityKey(r, gapChild.Slug, key, "dissociated", fmt.Sprintf("Removed %s #%v from %s #%v", gapChild.SingularLabel, key, res.SingularLabel, parentKey), nil)
			if gapChild.Hooks.AfterUpdate != nil {
				_ = gapChild.Hooks.AfterUpdate(r, hookID(key), payload)
			}
		}
		p.recordActivityKey(r, res.Slug, parentKey, "related_dissociated", fmt.Sprintf("Removed %s #%v from %s #%v", rel.Label, key, res.SingularLabel, parentKey), nil)
		return web.JSON(map[string]any{"ok": true})
	}
	if !child.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	key, ok := child.routeKey(childID)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.relatedChildRecord(r, child, p.relatedOthers(res, rel, child), rel, key, parentKey, "update"); resp != nil {
		return resp
	}
	payload := map[string]any{rel.ForeignKey: nil}
	var err error
	if child.Hooks.BeforeUpdate != nil {
		if payload, err = child.Hooks.BeforeUpdate(r, hookID(key), payload); err != nil {
			return web.Fail(err)
		}
	}
	summary := fmt.Sprintf("Removed %s #%v from %s #%v", child.SingularLabel, key, res.SingularLabel, parentKey)
	if err := p.updateChild(r, child, key, map[string]any{rel.ForeignKey: nil}, "dissociated", summary); err != nil {
		return relatedFailure(p.tr(r), err)
	}
	if child.Hooks.AfterUpdate != nil {
		_ = child.Hooks.AfterUpdate(r, hookID(key), payload)
	}
	p.recordActivityKey(r, res.Slug, parentKey, "related_dissociated", fmt.Sprintf("Removed %s #%v from %s #%v", rel.Label, key, res.SingularLabel, parentKey), nil)
	return web.JSON(map[string]any{"ok": true})
}

func (p *Panel) dissociateRaw(r *web.Request, res *Resource, rel *RelationTab, key any, parentKey any) error {
	where := []string{`"id" = $1`, fmt.Sprintf(`%s = $2`, quoteIdent(rel.ForeignKey))}
	args := []any{sqlKey(key), sqlKey(parentKey)}
	where, args, _ = p.appendTenantWhere(r, res, "", where, args, 3)
	q := fmt.Sprintf(`UPDATE %s SET %s = NULL WHERE %s`, quoteIdent(rel.tableName()), quoteIdent(rel.ForeignKey), strings.Join(where, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	result, err := db.From(r).ExecContext(r, q, args...)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		return errChildNotFound
	}
	return nil
}

// relatedTargetExists reports whether id is a row that the user may attach: it
// is inside the tenant and the Scope of the Resource that owns the table. A
// table that no Resource owns is taken as it is.
func (p *Panel) relatedTargetExists(r *web.Request, res *Resource, rel *RelationTab, id any) (bool, error) {
	table := rel.tableName()
	all := p.resourcesForTable(table, "")
	if len(all) == 0 {
		return true, nil
	}
	where := []string{`"id" = $1`}
	where, args, _ := p.appendTargetWhere(r, all, "", where, []any{sqlKey(id)}, 2)
	q := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s`, quoteIdent(table), strings.Join(where, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	var n int64
	if err := db.From(r).QueryRowContext(r, q, args...).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// relatedCreateThrough is handleRelatedCreate for a table that a Resource
// owns: its CanCreate, hooks, Model and tenant apply, and the foreign key is
// the parent.
func (p *Panel) relatedCreateThrough(r *web.Request, res *Resource, rel *RelationTab, child *Resource, parentKey any) *web.Response {
	if !child.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}
	for _, o := range p.relatedOthers(res, rel, child) {
		if !o.Policy.AllowsCreate(r) {
			return web.Abort(http.StatusForbidden)
		}
	}
	if p.tenantUnknown(r, child) {
		return web.Abort(http.StatusForbidden)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	if child.Hooks.BeforeCreate != nil {
		if payload, err = child.Hooks.BeforeCreate(r, payload); err != nil {
			return web.Fail(err)
		}
	}
	_, values, resp := p.relatedPrepare(r, rel, child, payload, nil, nil)
	if resp != nil {
		return resp
	}
	values[rel.ForeignKey] = sqlKey(parentKey)
	if tCol, tVal, ok := p.tenantScope(r, child); ok {
		values[tCol] = tVal
	}

	var createdKey any
	if child.Model != nil {
		p.primeActivity(r)
		key, fieldErrs, err := child.Model.create(r, values, func(ctx context.Context, key any) error {
			p.recordActivityKey(ctx, child.Slug, key, "created", fmt.Sprintf("Created %s #%v", child.SingularLabel, key), nil)
			return nil
		})
		if err != nil {
			return modelFailure(p.tr(r), err, true)
		}
		if len(fieldErrs) > 0 {
			return fieldErrorsResponse(fieldErrs, true)
		}
		createdKey = key
	} else {
		names := make([]string, 0, len(values)+2)
		args := make([]any, 0, len(values)+2)
		holders := make([]string, 0, len(values)+2)
		for col, v := range values {
			names = append(names, quoteIdent(col))
			args = append(args, v)
			holders = append(holders, fmt.Sprintf("$%d", len(args)))
		}
		now := time.Now()
		names = append(names, `"created_at"`, `"updated_at"`)
		args = append(args, now, now)
		holders = append(holders, fmt.Sprintf("$%d", len(args)-1), fmt.Sprintf("$%d", len(args)))
		q := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, quoteIdent(child.Table), strings.Join(names, ", "), strings.Join(holders, ", "))
		var childID int64
		if childID, err = insertReturningID(r, db.From(r), p.Dialect, q, args...); err != nil {
			return web.Fail(err)
		}
		createdKey = childID
	}
	if child.Hooks.AfterCreate != nil {
		_ = child.Hooks.AfterCreate(r, hookID(createdKey), payload)
	}
	p.recordActivityKey(r, res.Slug, parentKey, "related_created", fmt.Sprintf("Added %s #%v to %s #%v", rel.Label, createdKey, res.SingularLabel, parentKey), nil)
	out := map[string]any{"ok": true, "id": sqlKey(createdKey)}
	if v, err := p.recordVersion(r, child, createdKey); err == nil && v != "" {
		out["version"] = v
	}
	return web.JSON(out).WithStatus(http.StatusCreated)
}

// parseRelatedChildKey parses a child record key from a route param or JSON value
// according to the child Resource/Model key type, falling back to int64 or non-empty string.
func (p *Panel) parseRelatedChildKey(r *web.Request, res *Resource, rel *RelationTab, raw string) (any, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	if child := p.relatedChildOf(r, res, rel); child != nil {
		return child.routeKey(raw)
	}
	if rel.Model != nil {
		return rel.Model.parseKey(raw)
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n, true
	}
	return raw, true
}

// resourceOr is child, or res when the tab has no Resource of its table.
func resourceOr(child, res *Resource) *Resource {
	if child != nil {
		return child
	}
	return res
}
