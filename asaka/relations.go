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
	if _, _, ok := p.tenantScope(r, res); !ok {
		return true
	}
	whereParts := []string{`"id" = $1`}
	args := []any{parentID}
	argIdx := 2
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, argIdx)
	q := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE %s)`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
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
	whereParts, args, argIdx = p.appendTenantWhere(r, res, "", whereParts, args, argIdx)

	if search != "" {
		var searchOr []string
		for _, c := range rel.Columns {
			if c.Searchable || c.Type == "text" {
				searchOr = append(searchOr, fmt.Sprintf(`CAST("%s" AS TEXT) ILIKE $%d`, c.Name, argIdx))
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
	if err := conn.QueryRowContext(r, countSQL, args...).Scan(&total); err != nil {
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
			searchOr = append(searchOr, fmt.Sprintf(`CAST(rel."%s" AS TEXT) ILIKE $%d`, c.Name, argIdx))
		}
		if len(searchOr) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchOr, " OR ")+")")
			args = append(args, "%"+search+"%")
		}
	}
	whereSQL := strings.Join(whereParts, " AND ")

	var total int64
	countSQL := fmt.Sprintf(
		`SELECT COUNT(*) FROM "%s" AS rel INNER JOIN "%s" AS piv ON piv."%s" = rel."id" WHERE %s`,
		rel.Table, rel.PivotTable, rel.RelatedPivotKey, whereSQL,
	)
	if err := conn.QueryRowContext(r, countSQL, args...).Scan(&total); err != nil {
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
	if rel == nil || !rel.CanCreate {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	fields := rel.EffectiveFields()
	cleaned, fieldErrs := extractFieldsFromList(fields, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	cols := []string{fmt.Sprintf(`"%s"`, rel.ForeignKey)}
	vals := []any{parentID}
	placeholders := []string{"$1"}

	for _, f := range fields {
		if f.SkipSave || f.Name == rel.ForeignKey {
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

	var childID int64
	sqlStr := fmt.Sprintf(
		`INSERT INTO "%s" (%s) VALUES (%s) RETURNING "id"`,
		rel.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
	)
	if err := conn.QueryRowContext(r, sqlStr, vals...).Scan(&childID); err != nil {
		return web.Fail(err)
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
	if rel == nil || !rel.CanUpdate {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	fields := rel.EffectiveFields()
	cleaned, fieldErrs := extractFieldsFromList(fields, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}

	setParts := make([]string, 0, len(fields)+1)
	vals := make([]any, 0, len(fields)+3)
	for _, f := range fields {
		if f.SkipSave || f.Name == rel.ForeignKey {
			continue
		}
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
	whereParts, vals, _ = p.appendTenantWhere(r, res, "", whereParts, vals, len(vals)+1)

	sqlStr := fmt.Sprintf(`UPDATE "%s" SET %s WHERE %s`, rel.Table, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "))
	if _, err := conn.ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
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
	if rel == nil || !rel.CanDelete {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}

	whereParts := []string{`"id" = $1`, fmt.Sprintf(`"%s" = $2`, rel.ForeignKey)}
	args := []any{childID, parentID}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 3)

	sqlStr := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, rel.Table, strings.Join(whereParts, " AND "))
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

	cols := []string{fmt.Sprintf(`"%s"`, rel.ParentPivotKey), fmt.Sprintf(`"%s"`, rel.RelatedPivotKey)}
	vals := []any{parentID, body.RelatedID}
	placeholders := []string{"$1", "$2"}

	if len(rel.PivotFields) > 0 && body.Pivot != nil {
		cleaned, errs := extractFieldsFromList(rel.PivotFields, body.Pivot)
		if len(errs) > 0 {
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
	if _, err := conn.ExecContext(r, sqlStr, vals...); err != nil {
		return web.Fail(err)
	}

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
	if rel == nil || rel.Type != "belongs_to_many" || !rel.CanDetach || rel.PivotTable == "" {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	if !p.verifyParentTenant(r, conn, res, parentID) {
		return web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeParent(r, res, parentID, true); resp != nil {
		return resp
	}

	sqlStr := fmt.Sprintf(
		`DELETE FROM "%s" WHERE "%s" = $1 AND "%s" = $2`,
		rel.PivotTable, rel.ParentPivotKey, rel.RelatedPivotKey,
	)
	if _, err := conn.ExecContext(r, sqlStr, parentID, childID); err != nil {
		return web.Fail(err)
	}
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
		whereParts = append(whereParts, fmt.Sprintf(`CAST(%s AS TEXT) ILIKE $%d`, quoteIdent(titleCol), argIdx))
		args = append(args, "%"+q+"%")
	}
	sqlStr := fmt.Sprintf(`SELECT "id", %s FROM %s WHERE %s ORDER BY %s ASC LIMIT 50`, quoteIdent(titleCol), quoteIdent(rel.Table), strings.Join(whereParts, " AND "), quoteIdent(titleCol))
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
			opts = append(opts, Option{Value: fmt.Sprintf("%d", id), Label: fmt.Sprintf("%v", label)})
		}
	}
	return web.JSON(map[string]any{"options": opts})
}
