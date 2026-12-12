package asaka

import (
	"encoding/json"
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

// verifyParentTenant verifies that parentID exists in res.Table under the active tenant scope
// (and is not soft-deleted when res.SoftDeletes is enabled).
func (p *Panel) verifyParentTenant(r *web.Request, conn *db.DB, res *Resource, parentID int64) bool {
	if _, _, mode := p.tenantState(r, res); mode == tenantOff && p.readScopeOf(r, res) == nil {
		return true
	}
	whereParts := []string{`"id" = $1`}
	args := []any{parentID}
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
func (p *Panel) authorizeParent(r *web.Request, res *Resource, parentID int64, write bool) *web.Response {
	has, allows := res.Policy.CanViewRecord != nil, res.Policy.AllowsViewRecord
	if write {
		has, allows = res.Policy.CanUpdateRecord != nil, res.Policy.AllowsUpdateRecord
	}
	if !has {
		return nil
	}
	record, err := p.fetchRecordByID(r, res, parentID, false)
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
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil {
		return web.Abort(http.StatusNotFound)
	}

	search := strings.TrimSpace(r.URL.Query().Get("search"))
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, id) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, id, false); resp != nil {
		return resp
	}

	if rel.Type == "belongs_to_many" && rel.PivotTable != "" {
		return p.handleRelatedManyToManyList(r, conn, res, rel, id, search, started)
	}

	whereParts := []string{fmt.Sprintf(`"%s" = $1`, rel.ForeignKey)}
	args := []any{id}
	argIdx := 2
	if all := p.resourcesForTable(rel.Table, ""); len(all) > 0 {
		whereParts, args, argIdx = p.appendTargetWhere(r, all, "", whereParts, args, argIdx)
	} else {
		whereParts, args, argIdx = p.appendTenantWhere(r, res, "", whereParts, args, argIdx)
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
			args = append(args, "%"+search+"%")
		}
	}

	whereSQL := strings.Join(whereParts, " AND ")
	var total int64
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE %s`, rel.Table, whereSQL)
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
		strings.Join(selectCols, ", "), rel.Table, whereSQL, limit,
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

func (p *Panel) handleRelatedManyToManyList(
	r *web.Request,
	conn *db.DB,
	res *Resource,
	rel *RelationTab,
	parentID int64,
	search string,
	started time.Time,
) *web.Response {
	whereParts := []string{fmt.Sprintf(`piv."%s" = $1`, rel.ParentPivotKey)}
	args := []any{parentID}
	argIdx := 2
	if search != "" {
		var searchOr []string
		for _, c := range rel.Columns {
			searchOr = append(searchOr, p.Dialect.ILIKE("rel."+quoteIdent(c.Name), fmt.Sprintf("$%d", argIdx)))
		}
		if len(searchOr) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchOr, " OR ")+")")
			args = append(args, "%"+search+"%")
		}
	}
	// The rows of the target are read as its own Resources read them: their
	// tenant, their Scope and their trash.
	if all := p.resourcesForTable(rel.Table, ""); len(all) > 0 {
		whereParts, args, _ = p.appendTargetWhere(r, all, "rel", whereParts, args, len(args)+1)
	}
	whereSQL := strings.Join(whereParts, " AND ")

	var total int64
	countSQL := fmt.Sprintf(
		`SELECT COUNT(*) FROM "%s" AS rel INNER JOIN "%s" AS piv ON piv."%s" = rel."id" WHERE %s`,
		rel.Table, rel.PivotTable, rel.RelatedPivotKey, whereSQL,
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
		strings.Join(selectCols, ", "), rel.Table, rel.PivotTable, rel.RelatedPivotKey, whereSQL,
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
	parentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || !rel.CanCreate || !rel.isHasMany() {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}

	if child := p.relatedChild(r, res, rel); child != nil {
		return p.relatedCreateThrough(r, res, rel, child, parentID)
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
	vals := []any{parentID}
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
		rel.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	childID, err := insertReturningID(r, conn, p.Dialect, sqlStr, vals...)
	if err != nil {
		return web.Fail(err)
	}

	if gapChild != nil && gapChild.Hooks.AfterCreate != nil {
		_ = gapChild.Hooks.AfterCreate(r, childID, payload)
	}
	p.recordActivity(r, res.Slug, &parentID, "related_created", fmt.Sprintf("Added %s #%d to %s #%d", rel.Label, childID, res.SingularLabel, parentID))
	return web.JSON(map[string]any{"ok": true, "id": childID}).WithStatus(http.StatusCreated)
}

// handleRelatedUpdate updates an existing child record owned by parent {id}.
func (p *Panel) handleRelatedUpdate(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	childID, err := strconv.ParseInt(r.PathValue("childId"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || !rel.CanUpdate || !rel.isHasMany() {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}
	if child := p.relatedChild(r, res, rel); child != nil {
		return p.relatedUpdateThrough(r, res, rel, child, parentID)
	}
	// A tab with a gap writes by SQL, after the Resource that owns the table has read the row.
	gapChild := p.relatedChildOf(r, res, rel)
	if gapChild != nil {
		if _, resp := p.relatedRawGuard(r, res, rel, gapChild, parentID, "update"); resp != nil {
			return resp
		}
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	if gapChild != nil && gapChild.Hooks.BeforeUpdate != nil {
		if payload, err = gapChild.Hooks.BeforeUpdate(r, childID, payload); err != nil {
			return web.Fail(err)
		}
	}

	fields, cleaned, resp := p.relatedPrepare(r, rel, resourceOr(gapChild, res), payload, childID, p.relatedRow(r, rel.Table, childID))
	if resp != nil {
		return resp
	}

	setParts := make([]string, 0, len(fields)+1)
	vals := make([]any, 0, len(fields)+3)
	for _, f := range fields {
		vals = append(vals, cleaned[f.Name])
		setParts = append(setParts, fmt.Sprintf(`"%s" = $%d`, f.Name, len(vals)))
	}
	vals = append(vals, time.Now())
	setParts = append(setParts, fmt.Sprintf(`"updated_at" = $%d`, len(vals)))

	vals = append(vals, childID, parentID)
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

	sqlStr := fmt.Sprintf(`UPDATE "%s" SET %s WHERE %s`, rel.Table, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "))
	sqlStr, vals = p.Dialect.RewriteSQLWithArgs(sqlStr, vals...)
	if _, err := conn.ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
	}
	if gapChild != nil && gapChild.Hooks.AfterUpdate != nil {
		_ = gapChild.Hooks.AfterUpdate(r, childID, payload)
	}

	p.recordActivity(r, res.Slug, &parentID, "related_updated", fmt.Sprintf("Updated %s #%d on %s #%d", rel.Label, childID, res.SingularLabel, parentID))
	return web.JSON(map[string]any{"ok": true})
}

// handleRelatedDestroy deletes a child record owned by parent {id}.
func (p *Panel) handleRelatedDestroy(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	childID, err := strconv.ParseInt(r.PathValue("childId"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || !rel.CanDelete || !rel.isHasMany() {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}
	if child := p.relatedChild(r, res, rel); child != nil {
		return p.relatedDestroyThrough(r, res, rel, child, parentID)
	}

	// A tab with a gap deletes by SQL, after the Resource that owns the table has read the row;
	// its tenant, its soft deletes and its hooks apply, not the parent's.
	if gapChild := p.relatedChildOf(r, res, rel); gapChild != nil {
		key, resp := p.relatedRawGuard(r, res, rel, gapChild, parentID, "delete")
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
		p.recordActivity(r, res.Slug, &parentID, "related_deleted", fmt.Sprintf("Deleted %s #%d from %s #%d", rel.Label, childID, res.SingularLabel, parentID))
		return web.JSON(map[string]any{"ok": true})
	}

	whereParts := []string{`"id" = $1`, fmt.Sprintf(`"%s" = $2`, rel.ForeignKey)}
	args := []any{childID, parentID}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 3)

	sqlStr := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, rel.Table, strings.Join(whereParts, " AND "))
	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	if _, err := conn.ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}

	p.recordActivity(r, res.Slug, &parentID, "related_deleted", fmt.Sprintf("Deleted %s #%d from %s #%d", rel.Label, childID, res.SingularLabel, parentID))
	return web.JSON(map[string]any{"ok": true})
}

// handleRelatedAttach attaches an existing related record in a belongs_to_many pivot table.
func (p *Panel) handleRelatedAttach(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	rel := findRelation(res, r.PathValue("relSlug"))
	if rel == nil || rel.Type != "belongs_to_many" || !rel.CanAttach || rel.PivotTable == "" {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}

	var body struct {
		RelatedID int64          `json:"related_id"`
		Pivot     map[string]any `json:"pivot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.RelatedID <= 0 {
		return web.JSON(map[string]any{"error": "related_id is required"}).WithStatus(http.StatusBadRequest)
	}

	if ok, err := p.relatedTargetExists(r, res, rel, body.RelatedID); err != nil {
		return web.Fail(err)
	} else if !ok {
		return web.Abort(http.StatusNotFound)
	}

	cols := []string{fmt.Sprintf(`"%s"`, rel.ParentPivotKey), fmt.Sprintf(`"%s"`, rel.RelatedPivotKey)}
	vals := []any{parentID, body.RelatedID}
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
		return web.Fail(err)
	}

	p.recordActivity(r, res.Slug, &parentID, "related_attached", fmt.Sprintf("Attached %s #%d to %s #%d", rel.Label, body.RelatedID, res.SingularLabel, parentID))
	return web.JSON(map[string]any{"ok": true}).WithStatus(http.StatusCreated)
}

// handleRelatedDetach removes a pivot row linking parentID and childID.
func (p *Panel) handleRelatedDetach(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	parentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	childID, err := strconv.ParseInt(r.PathValue("childId"), 10, 64)
	if err != nil {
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
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}
	if dissociate {
		return p.handleRelatedDissociate(r, res, rel, parentID)
	}

	sqlStr := fmt.Sprintf(
		`DELETE FROM "%s" WHERE "%s" = $1 AND "%s" = $2`,
		rel.PivotTable, rel.ParentPivotKey, rel.RelatedPivotKey,
	)
	sqlStr, args := p.Dialect.RewriteSQLWithArgs(sqlStr, parentID, childID)
	if _, err := conn.ExecContext(r, sqlStr, args...); err != nil {
		return web.Fail(err)
	}
	p.recordActivity(r, res.Slug, &parentID, "related_detached", fmt.Sprintf("Detached %s #%d from %s #%d", rel.Label, childID, res.SingularLabel, parentID))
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
	whereParts, args, argIdx = p.appendTenantWhere(r, res, "", whereParts, args, argIdx)
	if q != "" {
		whereParts = append(whereParts, p.Dialect.ILIKE(quoteIdent(titleCol), fmt.Sprintf("$%d", argIdx)))
		args = append(args, "%"+q+"%")
		argIdx++
	}
	whereParts, args, _ = p.appendOptionScope(r, rel.Table, "", whereParts, args, argIdx)
	sqlStr := fmt.Sprintf(`SELECT "id", %s FROM %s WHERE %s ORDER BY %s ASC, "id" LIMIT 50`, quoteIdent(titleCol), quoteIdent(rel.Table), strings.Join(whereParts, " AND "), quoteIdent(titleCol))
	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	rows, err := db.From(r).QueryContext(r, sqlStr, args...)
	if err != nil {
		return web.Fail(err)
	}
	defer rows.Close()

	opts := []Option{}
	for rows.Next() {
		var id int64
		var label any
		if err := rows.Scan(&id, &label); err == nil {
			if b, ok := label.([]byte); ok {
				label = string(b) // MySQL gives text as bytes
			}
			opts = append(opts, Option{Value: fmt.Sprintf("%d", id), Label: fmt.Sprintf("%v", label)})
		}
	}
	return web.JSON(map[string]any{"options": opts})
}
