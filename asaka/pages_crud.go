package asaka

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// fetchRecordByID loads a single record with its BelongsTo relation display columns
// and respects multi-tenant scoping and soft deletes.
func (p *Panel) fetchRecordByID(r *web.Request, res *Resource, id any, includeTrashed bool) (map[string]any, error) {
	conn := db.From(r)
	joins, _ := res.relationJoins()
	joinSQL, args := p.joinSQLFor(r, res, joins)
	selectCols := res.selectColumnsForPolicy(joins)
	if isAPI(r) {
		var err error
		selectCols, err = p.apiSelectColumns(r, res, selectCols)
		if err != nil {
			return nil, err
		}
	}

	whereParts := []string{fmt.Sprintf(`base."id" = $%d`, len(args)+1)}
	args = append(args, sqlKey(id))
	if res.SoftDeletes && !includeTrashed {
		whereParts = append(whereParts, `base."deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendReadWhere(r, res, "base", whereParts, args, len(args)+1)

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
// toSchemaFor is the schema as the user of r sees it: a header action that its
// Authorize or Visible refuses is left out; Disabled is evaluated with no record.
func (res *Resource) toSchemaFor(r *web.Request, panels ...*Panel) ResourceSchema {
	s := res.toSchema()
	if len(panels) > 0 {
		s = panels[0].permissionMatrixSchema(r, s)
	}
	s.RowActions = requestFormActions(r, s.RowActions)
	if len(s.HeaderActions) == 0 {
		return s
	}
	shown := make([]Action, 0, len(s.HeaderActions))
	for _, a := range s.HeaderActions {
		if (a.Authorize != nil && !a.Authorize(r, nil)) || (a.Visible != nil && !a.Visible(nil)) {
			continue
		}
		a.IsDisabled = a.Disabled != nil && a.Disabled(nil)
		shown = append(shown, a)
	}
	s.HeaderActions = requestFormActions(r, shown)
	return s
}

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
		Slug:              res.Slug,
		Label:             res.Label,
		SingularLabel:     res.SingularLabel,
		Icon:              res.Icon,
		Group:             res.Group,
		Cluster:           res.Cluster,
		PaginationMode:    string(res.PaginationMode.Normalized()),
		PageMode:          pageMode,
		HasViewPage:       res.HasViewPage,
		HasApproval:       res.Approval != nil,
		SoftDeletes:       res.SoftDeletes,
		ReorderColumn:     res.ReorderColumn,
		TableLayout:       tableLayout,
		PollIntervalSec:   res.PollIntervalSec,
		Columns:           res.Columns,
		Filters:           res.EffectiveFilters(),
		Tabs:              res.Tabs,
		Groups:            res.Groups,
		Fields:            res.EffectiveFields(),
		FormSchema:        withSectionKeys(res.FormSchema),
		InfolistSchema:    res.EffectiveInfolist(),
		HeaderActions:     res.HeaderActions,
		RowActions:        res.rowActions(),
		BulkActions:       res.BulkActions,
		Relations:         res.Relations,
		DisablePresence:   res.DisablePresence,
		DisableComments:   res.DisableComments,
		DisableLiveFields: res.DisableLiveFields,
		LiveValidation:    !res.DisableLiveValidation,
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
	if res.PeriodLock != nil && res.PeriodLock.DateField != "" && res.PeriodLock.ClosedUntil != nil && r != nil {
		if cutoff, err := res.PeriodLock.ClosedUntil(r); err == nil && !cutoff.IsZero() {
			if recDate, ok := parseFlexibleDate(record[res.PeriodLock.DateField]); ok && res.PeriodLock.isDateLocked(cutoff, recDate) {
				meta["period_locked"] = true
				meta["period_lock_message"] = res.PeriodLock.messageFor(cutoff)
				if res.PeriodLock.CanBypass == nil || !res.PeriodLock.CanBypass(r) {
					meta["can_update"] = false
					meta["can_delete"] = false
				}
			}
		}
	}
	// The callbacks below get the row as the Resource shows it.
	record = res.withoutPolicyColumns(record)
	if rowActions := res.rowActions(); len(rowActions) > 0 {
		actMeta := make(map[string]map[string]any, len(rowActions))
		for _, a := range rowActions {
			m := map[string]any{"visible": true, "disabled": false}
			if a.Visible != nil {
				m["visible"] = a.Visible(record)
			}
			if a.resume != nil {
				// A list would ask the workflow store once per row.
				m["visible"] = false
			}
			if a.Authorize != nil && (r == nil || !a.Authorize(r, record)) {
				m["visible"] = false
			}
			if canView, _ := meta["can_view"].(bool); a.replicate && !res.canReplicate(r, canView) {
				m["visible"] = false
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

// evaluateRecordPageMeta is evaluateRecordMeta for the View and Edit pages,
// where a ResumeAction asks the workflow store once whether its record waits.
// trashed says that the record is soft-deleted (see recordTrashed).
func (res *Resource) evaluateRecordPageMeta(r *web.Request, record map[string]any, trashed bool) map[string]any {
	meta := res.evaluateRecordMeta(r, record)
	actions, _ := meta["actions"].(map[string]map[string]any)
	for _, a := range res.RowActions {
		if a.resume == nil || r == nil {
			continue
		}
		// The press cannot find a trashed record, so there is nothing to ask.
		shown := res.withoutPolicyColumns(record)
		visible := !trashed && res.Policy.AllowsUpdateRecord(r, record) &&
			(a.Visible == nil || a.Visible(shown)) &&
			(a.Authorize == nil || a.Authorize(r, shown))
		if visible {
			waiting, err := a.resume.waiting(r, shown)
			visible = err == nil && waiting
		}
		actions[a.Name]["visible"] = visible
	}
	return meta
}

// recordTrashed reports whether a record that the View or Edit page loaded is
// soft-deleted. The page shows trashed records, but a record is selected only
// by its columns, so deleted_at may need a separate query.
func (p *Panel) recordTrashed(r *web.Request, res *Resource, record map[string]any) bool {
	if !res.SoftDeletes {
		return false
	}
	if v, ok := record["deleted_at"]; ok {
		return v != nil
	}
	q, args := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(`SELECT 1 AS "n" FROM %s WHERE "id" = $1 AND "deleted_at" IS NOT NULL`, quoteIdent(res.Table)), sqlKey(record["id"]))
	rows, err := queryRowsAsMaps(r, db.From(r), q, args...)
	return err == nil && len(rows) > 0
}

func (p *Panel) handleCreatePage(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}
	// ?replicate={key} fills the form from a row that the user may read.
	var initial map[string]any
	var replicaOf map[string]any
	if raw := r.URL.Query().Get("replicate"); raw != "" {
		if res.Replicate == nil {
			return web.Abort(http.StatusNotFound)
		}
		key, record, status, err := p.replicaSource(r, res, raw)
		if err != nil {
			return web.Fail(err)
		}
		if status != 0 {
			return web.Abort(status)
		}
		initial = p.replicaValues(r, res, record)
		replicaOf = map[string]any{"key": key, "label": res.SingularLabel}
	}

	conn := db.From(r)
	relationOptions := p.loadRelationOptions(r, conn, res)
	resolveInitialOptions(r, res, initial, relationOptions)

	props := p.sharedPageProps(r)
	props["resource"] = res.toSchemaFor(r, p)
	props["relation_options"] = relationOptions
	props["header_widgets"] = resolveWidgets(r, res.HeaderWidgets, nil)
	props["footer_widgets"] = resolveWidgets(r, res.FooterWidgets, nil)
	if initial != nil {
		props["initial_values"] = initial
		props["replicate_of"] = replicaOf
	}
	return inertia.Render("Admin/ResourceCreate", inertia.Props(props))
}

func (p *Panel) handleViewPage(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	id, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	history := !isAPI(r) && p.hasRecordHistory(r, res)
	var historyVersion string
	var err error
	if history {
		historyVersion, err = res.Model.version(r, id, p.modelScope(r, res))
		if err != nil {
			if isNotFound(err) {
				return web.Abort(http.StatusNotFound)
			}
			return web.Fail(err)
		}
	}
	record, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		return res.denied(record)
	}
	if err := p.hydrateHasManySyncs(r, res, id, record); err != nil {
		return web.Fail(err)
	}
	p.hydrateRecordsSharedTags(r, res, []map[string]any{record})
	p.hydrateRecordsMedia(r, res, []map[string]any{record})

	if isAPI(r) {
		// Action availability is transient and deliberately excluded from _version.
		out := apiRecord(r, res, record)
		out["_actions"] = p.apiActions(r, res, record)
		return web.JSON(map[string]any{"data": out})
	}
	props := p.sharedPageProps(r)
	props["resource"] = res.toSchemaFor(r, p)
	props["record_history"] = history
	props["record_version"] = historyVersion
	recordMeta := res.evaluateRecordPageMeta(r, record, res.hasResumeAction() && p.recordTrashed(r, res, record))
	p.addReplicateURLs(res, recordMeta, record)
	props["record_meta"] = recordMeta
	res.stripPolicyColumns(record)
	props["record"] = record
	props["header_widgets"] = resolveWidgets(r, res.HeaderWidgets, nil)
	props["footer_widgets"] = resolveWidgets(r, res.FooterWidgets, nil)
	return inertia.Render("Admin/ResourceView", inertia.Props(props))
}

func (p *Panel) handleEditPage(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	id, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	// The version is read before the record: if a save comes in between, the
	// form shows newer values than its version, and its save is refused, not lost.
	version, err := p.recordVersion(r, res, id)
	if err != nil {
		return web.Fail(err)
	}
	record, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsUpdateRecord(r, record) {
		return res.denied(record)
	}
	// The meta says what the user may do with the record as stored, not with
	// what BeforeFill made of it for the form.
	meta := res.evaluateRecordPageMeta(r, record, res.hasResumeAction() && p.recordTrashed(r, res, record))
	p.addReplicateURLs(res, meta, record)
	history := p.hasRecordHistory(r, res) && res.Policy.AllowsView(r) && res.Policy.AllowsViewRecord(r, record)
	res.stripPolicyColumns(record)
	if err := p.hydrateHasManySyncs(r, res, id, record); err != nil {
		return web.Fail(err)
	}
	p.hydrateRecordsSharedTags(r, res, []map[string]any{record})
	p.hydrateRecordsMedia(r, res, []map[string]any{record})
	if res.Hooks.BeforeFill != nil {
		record = res.Hooks.BeforeFill(r, record)
	}

	conn := db.From(r)
	relationOptions := p.loadRelationOptions(r, conn, res)
	resolveInitialOptions(r, res, record, relationOptions)

	props := p.sharedPageProps(r)
	props["resource"] = res.toSchemaFor(r, p)
	props["record_history"] = history
	props["record_meta"] = meta
	props["record"] = record
	if version != "" {
		props["record_version"] = version
	}
	props["relation_options"] = relationOptions
	props["header_widgets"] = resolveWidgets(r, res.HeaderWidgets, nil)
	props["footer_widgets"] = resolveWidgets(r, res.FooterWidgets, nil)
	return inertia.Render("Admin/ResourceEdit", inertia.Props(props))
}

// extractFieldsFromSchema validates payload against an arbitrary list of Field definitions
// (used by Action modal forms, Custom Pages, and Relation Manager CRUD).
func extractFieldsFromList(fields []Field, payload map[string]any) (map[string]any, map[string]string) {
	return extractFieldsIn(translator{}, fields, payload)
}

// extractFieldsIn is extractFieldsFromList with the messages written by t.
func extractFieldsIn(t translator, fields []Field, payload map[string]any) (map[string]any, map[string]string) {
	cleaned := make(map[string]any, len(fields))
	errs := map[string]string{}
	for _, f := range fields {
		f.tx = t
		raw, exists := payload[f.Name]
		if !exists {
			raw = f.Default
		}
		if f.Type == "repeater" {
			val, errMsg, subErrs := validateRepeaterWithErrors(f, raw)
			if errMsg != "" {
				errs[f.Name] = errMsg
				for k, v := range subErrs {
					errs[k] = v
				}
				continue
			}
			cleaned[f.Name] = val
			continue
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

func resolveInitialOptions(r *web.Request, res *Resource, initial map[string]any, options map[string][]Option) {
	state := map[string]any{}
	for _, f := range res.EffectiveFields() {
		if f.Default != nil {
			state[f.Name] = f.Default
		}
	}
	for name, value := range initial {
		state[name] = value
	}
	for _, f := range res.EffectiveFields() {
		if f.OptionsResolver == nil {
			continue
		}
		if resolved, err := f.OptionsResolver(r, state); err == nil {
			options[f.Name] = resolved
		}
	}
}
