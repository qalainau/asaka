package asaka

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// fetchRecordByID loads a single record with its BelongsTo relation display columns
// and respects multi-tenant scoping and soft deletes.
func (p *Panel) fetchRecordByID(r *web.Request, res *Resource, id int64, includeTrashed bool) (map[string]any, error) {
	conn := db.From(r)
	joins, _ := res.relationJoins()
	joinSQL := buildJoinSQL(joins)
	selectCols := res.selectColumnsAliased(joins)

	whereParts := []string{`base."id" = $1`}
	args := []any{id}
	if res.SoftDeletes && !includeTrashed {
		whereParts = append(whereParts, `base."deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendTenantWhere(r, res, "base", whereParts, args, 2)

	q := fmt.Sprintf(
		`SELECT %s FROM "%s" AS base%s WHERE %s LIMIT 1`,
		strings.Join(selectCols, ", "), res.Table, joinSQL, strings.Join(whereParts, " AND "),
	)
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	rows, err := queryRowsAsMaps(r, conn, q, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

// buildResourceSchema constructs the JSON-serializable schema for any resource page.
func (res *Resource) toSchema() ResourceSchema {
	pageMode := res.PageMode
	if pageMode == "" {
		pageMode = "modal"
	}
	tableLayout := res.TableLayout
	if tableLayout == "" {
		tableLayout = "table"
	}
	return ResourceSchema{
		Slug:            res.Slug,
		Label:           res.Label,
		SingularLabel:   res.SingularLabel,
		Icon:            res.Icon,
		Group:           res.Group,
		Cluster:         res.Cluster,
		PaginationMode:  string(res.PaginationMode.Normalized()),
		PageMode:        pageMode,
		HasViewPage:     res.HasViewPage,
		SoftDeletes:     res.SoftDeletes,
		ReorderColumn:   res.ReorderColumn,
		TableLayout:     tableLayout,
		PollIntervalSec: res.PollIntervalSec,
		Columns:         res.Columns,
		Filters:         res.EffectiveFilters(),
		Tabs:            res.Tabs,
		Groups:          res.Groups,
		Fields:          res.EffectiveFields(),
		FormSchema:      res.FormSchema,
		InfolistSchema:  res.EffectiveInfolist(),
		HeaderActions:   res.HeaderActions,
		RowActions:      res.RowActions,
		BulkActions:     res.BulkActions,
		Relations:       res.Relations,
	}
}

// EffectiveFilters returns resource filters plus an automatic Trashed filter when SoftDeletes is enabled.
func (res *Resource) EffectiveFilters() []Filter {
	if !res.SoftDeletes {
		return res.Filters
	}
	for _, f := range res.Filters {
		if f.Type == "trashed" {
			return res.Filters
		}
	}
	out := make([]Filter, 0, len(res.Filters)+1)
	out = append(out, res.Filters...)
	out = append(out, Filter{
		Name:  "trashed",
		Label: "Deleted Records",
		Type:  "trashed",
		Options: []Option{
			{Value: "without", Label: "Without trashed"},
			{Value: "with", Label: "With trashed"},
			{Value: "only", Label: "Only trashed"},
		},
	})
	return out
}

// evaluateRecordMeta computes per-record policy flags and action visibility/URLs.
func (res *Resource) evaluateRecordMeta(r *web.Request, record map[string]any) map[string]any {
	meta := map[string]any{
		"can_view":   res.Policy.AllowsViewRecord(r, record),
		"can_update": res.Policy.AllowsUpdateRecord(r, record),
		"can_delete": res.Policy.AllowsDeleteRecord(r, record),
	}
	if len(res.RowActions) > 0 {
		actMeta := make(map[string]map[string]any, len(res.RowActions))
		for _, a := range res.RowActions {
			m := map[string]any{"visible": true, "disabled": false}
			if a.Visible != nil {
				m["visible"] = a.Visible(record)
			}
			if a.Disabled != nil {
				m["disabled"] = a.Disabled(record)
			}
			if a.URLFunc != nil {
				m["url"] = a.URLFunc(record)
			} else if a.URL != "" {
				m["url"] = a.URL
			}
			actMeta[a.Name] = m
		}
		meta["actions"] = actMeta
	}
	return meta
}

func (p *Panel) handleCreatePage(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}
	conn := db.From(r)
	relationOptions := p.loadRelationOptions(r, conn, res)

	props := p.sharedPageProps(r)
	props["resource"] = res.toSchema()
	props["relation_options"] = relationOptions
	props["header_widgets"] = resolveWidgets(r, res.HeaderWidgets, nil)
	props["footer_widgets"] = resolveWidgets(r, res.FooterWidgets, nil)
	return inertia.Render("Admin/ResourceCreate", inertia.Props(props))
}

func (p *Panel) handleViewPage(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	record, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		return web.Abort(http.StatusForbidden)
	}

	props := p.sharedPageProps(r)
	props["resource"] = res.toSchema()
	props["record"] = record
	props["record_meta"] = res.evaluateRecordMeta(r, record)
	props["header_widgets"] = resolveWidgets(r, res.HeaderWidgets, nil)
	props["footer_widgets"] = resolveWidgets(r, res.FooterWidgets, nil)
	return inertia.Render("Admin/ResourceView", inertia.Props(props))
}

func (p *Panel) handleEditPage(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	record, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsUpdateRecord(r, record) {
		return web.Abort(http.StatusForbidden)
	}
	if res.Hooks.BeforeFill != nil {
		record = res.Hooks.BeforeFill(r, record)
	}

	conn := db.From(r)
	relationOptions := p.loadRelationOptions(r, conn, res)

	props := p.sharedPageProps(r)
	props["resource"] = res.toSchema()
	props["record"] = record
	props["record_meta"] = res.evaluateRecordMeta(r, record)
	props["relation_options"] = relationOptions
	props["header_widgets"] = resolveWidgets(r, res.HeaderWidgets, nil)
	props["footer_widgets"] = resolveWidgets(r, res.FooterWidgets, nil)
	return inertia.Render("Admin/ResourceEdit", inertia.Props(props))
}

// extractFieldsFromSchema validates payload against an arbitrary list of Field definitions
// (used by Action modal forms, Custom Pages, and Relation Manager CRUD).
func extractFieldsFromList(fields []Field, payload map[string]any) (map[string]any, map[string]string) {
	cleaned := make(map[string]any, len(fields))
	errs := map[string]string{}
	for _, f := range fields {
		raw, exists := payload[f.Name]
		if !exists {
			raw = f.Default
		}
		val, errMsg := validateFieldValue(f, raw)
		if errMsg != "" {
			errs[f.Name] = errMsg
			continue
		}
		cleaned[f.Name] = val
	}
	return cleaned, errs
}
