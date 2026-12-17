package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

func findRelation(res *Resource, slug string) *RelationTab {
	for i := range res.Relations {
		if res.Relations[i].Slug == slug {
			return &res.Relations[i]
		}
	}
	return nil
}

// verifyParentTenant verifies that parentKey exists in res.Table under the active tenant scope
// (and is not soft-deleted when res.SoftDeletes is enabled).
func (p *Panel) verifyParentTenant(r *web.Request, conn *db.DB, res *Resource, parentKey any) bool {
	if _, _, mode := p.tenantState(r, res); mode == tenantOff && p.readScopeOf(r, res) == nil {
		return true
	}
	whereParts := []string{`"id" = $1`}
	args := []any{sqlKey(parentKey)}
	argIdx := 2
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendReadWhere(r, res, "", whereParts, args, argIdx)
	q := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE %s)`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	var exists bool
	if err := conn.QueryRowContext(r, q, args...).Scan(&exists); err != nil {
		return false
	}
	return exists
}

// authorizeParent applies the record policy of the Resource to the parent of a
// relation manager: the view of the record for a read, its update for a write.
// A tenant check has already said that the parent exists.
func (p *Panel) authorizeParent(r *web.Request, res *Resource, parentKey any, write bool) *web.Response {
	has, allows := res.Policy.CanViewRecord != nil, res.Policy.AllowsViewRecord
	if write {
		has, allows = res.Policy.CanUpdateRecord != nil, res.Policy.AllowsUpdateRecord
	}
	if !has {
		return nil
	}
	record, err := p.fetchRecordByID(r, res, parentKey, false)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !allows(r, record) {
		return res.denied(record)
	}
	return nil
}

// handleRelatedList lists related records (supports has_many, has_one, belongs_to_many, search, and pagination).
func (p *Panel) handleRelatedList(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	started := time.Now()
	parentKey, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil {
		return web.Abort(http.StatusNotFound)
	}
	table := rel.tableName()

	search := strings.TrimSpace(r.URL.Query().Get("search"))
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentKey) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentKey, false); resp != nil {
		return resp
	}

	if rel.Type == "belongs_to_many" && rel.PivotTable != "" {
		return p.handleRelatedManyToManyList(r, conn, res, rel, parentKey, search, started)
	}

	whereParts := []string{fmt.Sprintf(`"%s" = $1`, rel.ForeignKey)}
	args := []any{sqlKey(parentKey)}
	argIdx := 2
	if all := p.resourcesForTable(table, ""); len(all) > 0 {
		whereParts, args, argIdx = p.appendTargetWhere(r, all, "", whereParts, args, argIdx)
	} else {
		whereParts, args, argIdx = p.appendTenantWhere(r, res, "", whereParts, args, argIdx)
		if rel.Model != nil && rel.Model.hasColumn("deleted_at") {
			whereParts = append(whereParts, `"deleted_at" IS NULL`)
		}
	}

	if search != "" {
		var searchOr []string
		for _, c := range rel.Columns {
			if c.Searchable || c.Type == "text" {
				searchOr = append(searchOr, p.Dialect.ILIKE(quoteIdent(c.Name), fmt.Sprintf("$%d", argIdx)))
			}
		}
		if len(searchOr) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchOr, " OR ")+")")
			args = append(args, "%"+escapeLike(search)+"%")
		}
	}

	whereSQL := strings.Join(whereParts, " AND ")
	var total int64
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE %s`, table, whereSQL)
	countSQL, countArgs := p.Dialect.RewriteSQLWithArgs(countSQL, args...)
	if err := conn.QueryRowContext(r, countSQL, countArgs...).Scan(&total); err != nil {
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
	for _, f := range rel.EffectiveFields() {
		if !seen[f.Name] {
			seen[f.Name] = true
			selectCols = append(selectCols, fmt.Sprintf(`"%s"`, f.Name))
		}
	}

	limit := 50
	if rel.Type == "has_one" {
		limit = 1
	}
	querySQL := fmt.Sprintf(
		`SELECT %s FROM "%s" WHERE %s ORDER BY "id" DESC LIMIT %d`,
		strings.Join(selectCols, ", "), table, whereSQL, limit,
	)
	querySQL, args = p.Dialect.RewriteSQLWithArgs(querySQL, args...)
	rows, err := queryRowsAsMaps(r, conn, querySQL, args...)
	if err != nil {
		return web.Fail(err)
	}

	// Attach optimistic-locking _version to each row when possible.
	verRes := p.relatedChildOf(r, res, rel)
	if verRes == nil {
		verRes = &Resource{Table: table, SkipTenant: res.SkipTenant, Fields: rel.EffectiveFields()}
	}
	for _, row := range rows {
		if rawID, ok := row["id"]; ok && rawID != nil {
			if k, ok := parseRawResourceKey(verRes, rawID); ok {
				if v, err := p.recordVersion(r, verRes, k); err == nil && v != "" {
					row["_version"] = v
				}
			}
		}
	}

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{
		"records":   rows,
		"total":     total,
		"server_ms": ms,
	})
}

func (p *Panel) handleRelatedManyToManyList(
	r *web.Request,
	conn *db.DB,
	res *Resource,
	rel *RelationTab,
	parentKey any,
	search string,
	started time.Time,
) *web.Response {
	table := rel.tableName()
	whereParts := []string{fmt.Sprintf(`piv."%s" = $1`, rel.ParentPivotKey)}
	args := []any{rel.pivotParentKey(parentKey)}
	argIdx := 2
	if search != "" {
		var searchOr []string
		for _, c := range rel.Columns {
			searchOr = append(searchOr, p.Dialect.ILIKE("rel."+quoteIdent(c.Name), fmt.Sprintf("$%d", argIdx)))
		}
		if len(searchOr) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchOr, " OR ")+")")
			args = append(args, "%"+escapeLike(search)+"%")
		}
	}
	// The rows of the target are read as its own Resources read them: their
	// tenant, their Scope and their trash.
	if all := p.resourcesForTable(table, ""); len(all) > 0 {
		whereParts, args, _ = p.appendTargetWhere(r, all, "rel", whereParts, args, len(args)+1)
	}
	whereSQL := strings.Join(whereParts, " AND ")

	var total int64
	countSQL := fmt.Sprintf(
		`SELECT COUNT(*) FROM "%s" AS rel INNER JOIN "%s" AS piv ON piv."%s" = rel."id" WHERE %s`,
		table, rel.PivotTable, rel.RelatedPivotKey, whereSQL,
	)
	countSQL, countArgs := p.Dialect.RewriteSQLWithArgs(countSQL, args...)
	if err := conn.QueryRowContext(r, countSQL, countArgs...).Scan(&total); err != nil {
		return web.Fail(err)
	}

	seen := map[string]bool{"id": true}
	selectCols := []string{`rel."id"`}
	for _, c := range rel.Columns {
		if !seen[c.Name] {
			seen[c.Name] = true
			selectCols = append(selectCols, fmt.Sprintf(`rel."%s"`, c.Name))
		}
	}
	for _, pf := range rel.PivotFields {
		selectCols = append(selectCols, fmt.Sprintf(`piv."%s" AS "pivot_%s"`, pf.Name, pf.Name))
	}

	querySQL := fmt.Sprintf(
		`SELECT %s FROM "%s" AS rel INNER JOIN "%s" AS piv ON piv."%s" = rel."id" WHERE %s ORDER BY rel."id" DESC LIMIT 50`,
		strings.Join(selectCols, ", "), table, rel.PivotTable, rel.RelatedPivotKey, whereSQL,
	)
	querySQL, args = p.Dialect.RewriteSQLWithArgs(querySQL, args...)
	rows, err := queryRowsAsMaps(r, conn, querySQL, args...)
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

// handleRelatedCreate creates a child record linked to parent {id}.
func (p *Panel) handleRelatedCreate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentKey, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || !rel.CanCreate || !rel.isHasMany() {
		return web.Abort(http.StatusForbidden)
	}
	table := rel.tableName()
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentKey) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentKey, true); resp != nil {
		return resp
	}

	if child := p.relatedChild(r, res, rel); child != nil {
		return p.relatedCreateThrough(r, res, rel, child, parentKey)
	}
	// A tab with a gap inserts by SQL, but its Resource says who may create and in which tenant.
	gapChild := p.relatedChildOf(r, res, rel)
	tenantRes := res
	if gapChild != nil {
		tenantRes = gapChild
		if !gapChild.Policy.AllowsCreate(r) {
			return web.Abort(http.StatusForbidden)
		}
		for _, o := range p.relatedOthers(res, rel, gapChild) {
			if !o.Policy.AllowsCreate(r) {
				return web.Abort(http.StatusForbidden)
			}
		}
		if p.tenantUnknown(r, gapChild) {
			return web.Abort(http.StatusForbidden)
		}
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	if gapChild != nil && gapChild.Hooks.BeforeCreate != nil {
		if payload, err = gapChild.Hooks.BeforeCreate(r, payload); err != nil {
			return web.Fail(err)
		}
	}

	fields, cleaned, resp := p.relatedPrepare(r, rel, tenantRes, payload, nil, nil)
	if resp != nil {
		return resp
	}

	cols := []string{fmt.Sprintf(`"%s"`, rel.ForeignKey)}
	vals := []any{sqlKey(parentKey)}
	placeholders := []string{"$1"}

	for _, f := range fields {
		cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
		vals = append(vals, cleaned[f.Name])
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
	}

	cols, placeholders, vals = p.pinTenantColumn(r, tenantRes, cols, placeholders, vals)

	now := time.Now()
	cols = append(cols, `"created_at"`, `"updated_at"`)
	vals = append(vals, now, now)
	placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)-1), fmt.Sprintf("$%d", len(vals)))

	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s)`,
		table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	childID, err := insertReturningID(r, conn, p.Dialect, sqlStr, vals...)
	if err != nil {
		return web.Fail(err)
	}

	if gapChild != nil && gapChild.Hooks.AfterCreate != nil {
		_ = gapChild.Hooks.AfterCreate(r, childID, payload)
	}
	p.recordActivityKey(r, res.Slug, parentKey, "related_created", fmt.Sprintf("Added %s #%d to %s #%v", rel.Label, childID, res.SingularLabel, parentKey), nil)
	return web.JSON(map[string]any{"ok": true, "id": childID}).WithStatus(http.StatusCreated)
}

// handleRelatedUpdate updates an existing child record owned by parent {id}.
func (p *Panel) handleRelatedUpdate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentKey, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || !rel.CanUpdate || !rel.isHasMany() {
		return web.Abort(http.StatusForbidden)
	}
	table := rel.tableName()
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentKey) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentKey, true); resp != nil {
		return resp
	}
	if child := p.relatedChild(r, res, rel); child != nil {
		return p.relatedUpdateThrough(r, res, rel, child, parentKey)
	}
	childKey, ok := p.parseRelatedChildKey(r, res, rel, r.PathValue("childId"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	// A tab with a gap writes by SQL, after the Resource that owns the table has read the row.
	gapChild := p.relatedChildOf(r, res, rel)
	if gapChild != nil {
		if _, resp := p.relatedRawGuard(r, res, rel, gapChild, parentKey, "update"); resp != nil {
			return resp
		}
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	meta := takeSaveMeta(payload)
	verRes := gapChild
	if verRes == nil {
		verRes = &Resource{Table: table, SkipTenant: res.SkipTenant, Fields: rel.EffectiveFields()}
	}
	if resp := p.precheckVersion(r, verRes, childKey, meta); resp != nil {
		return resp
	}
	if gapChild != nil && gapChild.Hooks.BeforeUpdate != nil {
		if payload, err = gapChild.Hooks.BeforeUpdate(r, hookID(childKey), payload); err != nil {
			return web.Fail(err)
		}
	}

	fields, cleaned, resp := p.relatedPrepare(r, rel, resourceOr(gapChild, res), payload, childKey, p.relatedRow(r, table, childKey))
	if resp != nil {
		return resp
	}

	execRaw := func(ctx context.Context) error {
		setParts := make([]string, 0, len(fields)+1)
		vals := make([]any, 0, len(fields)+3)
		for _, f := range fields {
			vals = append(vals, cleaned[f.Name])
			setParts = append(setParts, fmt.Sprintf(`"%s" = $%d`, f.Name, len(vals)))
		}
		vals = append(vals, time.Now())
		setParts = append(setParts, fmt.Sprintf(`"updated_at" = $%d`, len(vals)))

		vals = append(vals, sqlKey(childKey), sqlKey(parentKey))
		whereParts := []string{
			fmt.Sprintf(`"id" = $%d`, len(vals)-1),
			fmt.Sprintf(`"%s" = $%d`, rel.ForeignKey, len(vals)),
		}
		tenantRes := res
		if gapChild != nil {
			tenantRes = gapChild
			if gapChild.SoftDeletes {
				whereParts = append(whereParts, `"deleted_at" IS NULL`)
			}
		}
		whereParts, vals, _ = p.appendTenantWhere(r, tenantRes, "", whereParts, vals, len(vals)+1)

		sqlStr := fmt.Sprintf(`UPDATE "%s" SET %s WHERE %s`, table, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "))
		sqlStr, vals = p.Dialect.RewriteSQLWithArgs(sqlStr, vals...)
		_, err := db.From(ctx).ExecContext(ctx, sqlStr, vals...)
		return err
	}

	if meta.checks(verRes) {
		tc := p.tenantCondOf(r, verRes)
		err = db.Transaction(r, func(ctx context.Context) error {
			row, err := p.readRecordRow(ctx, tc, verRes, childKey, true)
			if err != nil {
				return err
			}
			if row == nil {
				return errChildNotFound
			}
			if cur := hashRow(ctx, row, verRes.hiddenFields); cur != meta.version {
				return p.newStale(verRes, cur, row, meta.original)
			}
			return execRaw(ctx)
		})
		if err != nil {
			var se *staleError
			if errors.As(err, &se) {
				return staleResponse(p.tr(r), se)
			}
			if err == errChildNotFound {
				return web.Abort(http.StatusNotFound)
			}
			return web.Fail(err)
		}
	} else if err := execRaw(r); err != nil {
		return web.Fail(err)
	}
	if gapChild != nil && gapChild.Hooks.AfterUpdate != nil {
		_ = gapChild.Hooks.AfterUpdate(r, hookID(childKey), payload)
	}

	p.recordActivityKey(r, res.Slug, parentKey, "related_updated", fmt.Sprintf("Updated %s #%v on %s #%v", rel.Label, childKey, res.SingularLabel, parentKey), nil)
	out := map[string]any{"ok": true}
	if v, err := p.recordVersion(r, verRes, childKey); err == nil && v != "" {
		out["version"] = v
	}
	return web.JSON(out)
}

// handleRelatedDestroy deletes a child record owned by parent {id}.
func (p *Panel) handleRelatedDestroy(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentKey, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || !rel.CanDelete || !rel.isHasMany() {
		return web.Abort(http.StatusForbidden)
	}
	table := rel.tableName()
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentKey) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentKey, true); resp != nil {
		return resp
	}
	if child := p.relatedChild(r, res, rel); child != nil {
		return p.relatedDestroyThrough(r, res, rel, child, parentKey)
	}
	childKey, ok := p.parseRelatedChildKey(r, res, rel, r.PathValue("childId"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	// A tab with a gap deletes by SQL, after the Resource that owns the table has read the row;
	// its tenant, its soft deletes and its hooks apply, not the parent's.
	if gapChild := p.relatedChildOf(r, res, rel); gapChild != nil {
		key, resp := p.relatedRawGuard(r, res, rel, gapChild, parentKey, "delete")
		if resp != nil {
			return resp
		}
		if gapChild.Hooks.BeforeDelete != nil {
			if err := gapChild.Hooks.BeforeDelete(r, hookID(key)); err != nil {
				return web.Fail(err)
			}
		}
		if err := p.deleteRawChild(r, gapChild, key); err != nil {
			return relatedFailure(p.tr(r), err)
		}
		if gapChild.Hooks.AfterDelete != nil {
			_ = gapChild.Hooks.AfterDelete(r, hookID(key))
		}
		p.recordActivityKey(r, res.Slug, parentKey, "related_deleted", fmt.Sprintf("Deleted %s #%v from %s #%v", rel.Label, key, res.SingularLabel, parentKey), nil)
		return web.JSON(map[string]any{"ok": true})
	}

	whereParts := []string{`"id" = $1`, fmt.Sprintf(`"%s" = $2`, rel.ForeignKey)}
	args := []any{sqlKey(childKey), sqlKey(parentKey)}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 3)

	sqlStr := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, table, strings.Join(whereParts, " AND "))
	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	if _, err := conn.ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}

	p.recordActivityKey(r, res.Slug, parentKey, "related_deleted", fmt.Sprintf("Deleted %s #%v from %s #%v", rel.Label, childKey, res.SingularLabel, parentKey), nil)
	return web.JSON(map[string]any{"ok": true})
}

// handleRelatedAttach attaches an existing related record in a belongs_to_many pivot table.
func (p *Panel) handleRelatedAttach(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentKey, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || rel.Type != "belongs_to_many" || !rel.CanAttach || rel.PivotTable == "" {
		return web.Abort(http.StatusForbidden)
	}
	if rel.userRoles && !p.canManageUserRoles(r) {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentKey) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentKey, true); resp != nil {
		return resp
	}

	var body struct {
		RelatedID any            `json:"related_id"`
		Pivot     map[string]any `json:"pivot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.RelatedID == nil {
		return web.JSON(map[string]any{"error": "related_id is required"}).WithStatus(http.StatusBadRequest)
	}
	var rawRelated string
	switch v := body.RelatedID.(type) {
	case float64:
		if v <= 0 || v != float64(int64(v)) {
			return web.JSON(map[string]any{"error": "related_id is required"}).WithStatus(http.StatusBadRequest)
		}
		rawRelated = strconv.FormatInt(int64(v), 10)
	case string:
		rawRelated = strings.TrimSpace(v)
	default:
		rawRelated = strings.TrimSpace(fmt.Sprint(v))
	}
	relatedKey, ok := p.parseRelatedChildKey(r, res, rel, rawRelated)
	if !ok {
		return web.JSON(map[string]any{"error": "related_id is required"}).WithStatus(http.StatusBadRequest)
	}

	if ok, err := p.relatedTargetExists(r, res, rel, relatedKey); err != nil {
		return web.Fail(err)
	} else if !ok {
		return web.Abort(http.StatusNotFound)
	}

	if rel.userRoles {
		if resp := p.authorizeUserRole(r, relatedKey); resp != nil {
			return resp
		}
	}

	if rel.userRoles {
		q, args := p.Dialect.RewriteSQLWithArgs(`SELECT COUNT(*) FROM "asaka_user_roles" WHERE "user_id" = $1 AND "role_id" = $2`, rel.pivotParentKey(parentKey), sqlKey(relatedKey))
		var count int
		if err := conn.QueryRowContext(r, q, args...).Scan(&count); err != nil {
			return web.Fail(err)
		}
		if count > 0 {
			return web.JSON(map[string]any{"error": p.tr(r).T("This role is already assigned.")}).WithStatus(http.StatusUnprocessableEntity)
		}
	}
	cols := []string{fmt.Sprintf(`"%s"`, rel.ParentPivotKey), fmt.Sprintf(`"%s"`, rel.RelatedPivotKey)}
	vals := []any{rel.pivotParentKey(parentKey), sqlKey(relatedKey)}
	placeholders := []string{"$1", "$2"}

	if len(rel.PivotFields) > 0 && body.Pivot != nil {
		cleaned, errs := extractFieldsIn(p.tr(r), rel.PivotFields, body.Pivot)
		if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errs, err := p.belongsToFieldErrors(r, rel.PivotFields, cleaned); err != nil {
			return web.Fail(err)
		} else if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errs, err := p.uploadFieldErrors(r, rel.PivotFields, cleaned); err != nil {
			return web.Fail(err)
		} else if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		for _, pf := range rel.PivotFields {
			cols = append(cols, fmt.Sprintf(`"%s"`, pf.Name))
			vals = append(vals, cleaned[pf.Name])
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
		}
	}

	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s)`,
		rel.PivotTable, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	sqlStr, vals = p.Dialect.RewriteSQLWithArgs(sqlStr, vals...)
	if _, err := conn.ExecContext(r, sqlStr, vals...); err != nil {
		if rel.userRoles && db.IsUniqueViolation(err) {
			return web.JSON(map[string]any{"error": p.tr(r).T("This role is already assigned.")}).WithStatus(http.StatusUnprocessableEntity)
		}
		return web.Fail(err)
	}

	p.recordActivityKey(r, res.Slug, parentKey, "related_attached", fmt.Sprintf("Attached %s #%v to %s #%v", rel.Label, relatedKey, res.SingularLabel, parentKey), nil)
	return web.JSON(map[string]any{"ok": true}).WithStatus(http.StatusCreated)
}

// handleRelatedDetach removes a pivot row linking parentKey and childKey.
func (p *Panel) handleRelatedDetach(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentKey, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil {
		return web.Abort(http.StatusForbidden)
	}
	dissociate := rel.isHasMany()
	if dissociate && !rel.CanDissociate || !dissociate && (rel.Type != "belongs_to_many" || !rel.CanDetach || rel.PivotTable == "") {
		return web.Abort(http.StatusForbidden)
	}
	if rel.userRoles && !p.canManageUserRoles(r) {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentKey) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentKey, true); resp != nil {
		return resp
	}
	if dissociate {
		return p.handleRelatedDissociate(r, res, rel, parentKey)
	}
	childKey, ok := p.parseRelatedChildKey(r, res, rel, r.PathValue("childId"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	if rel.userRoles {
		if resp := p.detachUserRole(r, res, parentKey, childKey); resp != nil {
			return resp
		}
	} else {
		sqlStr := fmt.Sprintf(
			`DELETE FROM "%s" WHERE "%s" = $1 AND "%s" = $2`,
			rel.PivotTable, rel.ParentPivotKey, rel.RelatedPivotKey,
		)
		sqlStr, args := p.Dialect.RewriteSQLWithArgs(sqlStr, sqlKey(parentKey), sqlKey(childKey))
		if _, err := conn.ExecContext(r, sqlStr, args...); err != nil {
			return web.Fail(err)
		}
	}
	p.recordActivityKey(r, res.Slug, parentKey, "related_detached", fmt.Sprintf("Detached %s #%v from %s #%v", rel.Label, childKey, res.SingularLabel, parentKey), nil)
	return web.JSON(map[string]any{"ok": true})
}

// handleRelatedAttachableOptions lists candidate records that can be attached in a belongs_to_many relation.
func (p *Panel) handleRelatedAttachableOptions(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || rel.Type != "belongs_to_many" {
		return web.Abort(http.StatusNotFound)
	}
	var parentKey any
	if rel.userRoles {
		if !res.Policy.AllowsUpdate(r) || !p.canManageUserRoles(r) {
			return web.Abort(http.StatusForbidden)
		}
		var ok bool
		parentKey, ok = res.routeKey(r.PathValue("id"))
		if !ok || !p.verifyParentTenant(r, db.From(r), res, parentKey) {
			return web.Abort(http.StatusNotFound)
		}
		if resp := p.authorizeParent(r, res, parentKey, false); resp != nil {
			return resp
		}
		if resp := p.authorizeParent(r, res, parentKey, true); resp != nil {
			return resp
		}
	}
	table := rel.tableName()
	titleCol := rel.TitleColumn
	if titleCol == "" && len(rel.Columns) > 0 {
		titleCol = rel.Columns[0].Name
	}
	if titleCol == "" {
		titleCol = "id"
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1
	if q != "" {
		whereParts = append(whereParts, p.Dialect.ILIKE(quoteIdent(titleCol), fmt.Sprintf("$%d", argIdx)))
		args = append(args, "%"+escapeLike(q)+"%")
		argIdx++
	}
	if rel.userRoles && !p.isUserRolesSuperAdmin(r) {
		whereParts = append(whereParts, fmt.Sprintf(`TRIM("name") <> $%d`, argIdx))
		args = append(args, p.RBAC.superAdminRole())
		argIdx++
	}
	if rel.userRoles {
		// A role the user already holds would only be refused as a duplicate.
		whereParts = append(whereParts, fmt.Sprintf(`"id" NOT IN (SELECT %s FROM %s WHERE %s = $%d)`, quoteIdent(rel.RelatedPivotKey), quoteIdent(rel.PivotTable), quoteIdent(rel.ParentPivotKey), argIdx))
		args = append(args, rel.pivotParentKey(parentKey))
		argIdx++
	}
	if rel.userRoles {
		// RBAC roles are global even when the parent belongs to a tenant.
		whereParts, args, _ = p.appendTargetWhere(r, p.resourcesForTable(table, ""), "", whereParts, args, argIdx)
	} else {
		whereParts, args, _ = p.appendTargetOptionWhere(r, res, table, whereParts, args, argIdx)
	}
	sqlStr := fmt.Sprintf(`SELECT "id", %s FROM %s WHERE %s ORDER BY %s ASC, "id" LIMIT 50`, quoteIdent(titleCol), quoteIdent(table), strings.Join(whereParts, " AND "), quoteIdent(titleCol))
	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	rows, err := db.From(r).QueryContext(r, sqlStr, args...)
	if err != nil {
		return web.Fail(err)
	}
	defer rows.Close()

	opts := []Option{}
	for rows.Next() {
		var id any
		var label any
		if err := rows.Scan(&id, &label); err == nil {
			if b, ok := id.([]byte); ok {
				id = string(b)
			}
			if b, ok := label.([]byte); ok {
				label = string(b) // MySQL gives text as bytes
			}
			opts = append(opts, Option{Value: fmt.Sprint(id), Label: fmt.Sprintf("%v", label)})
		}
	}
	return web.JSON(map[string]any{"options": opts})
}
