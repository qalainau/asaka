package asaka

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// WithRecordHistory opts model resources into viewing and restoring recorded changes.
// Activity logging and the application's activity_logs.changes column are required.
func (p *Panel) WithRecordHistory(enabled bool) *Panel { p.recordHistory = enabled; return p }

func (p *Panel) hasRecordHistory(ctx context.Context, res *Resource) bool {
	// Entries of a non-integer key have no record_id, so such a record has no history to show.
	return p.recordHistory && p.EnableActivityLog && res.Model != nil && res.Model.integerKey() && p.activityHasChanges(ctx)
}

type historyChange struct {
	Column     string `json:"column"`
	Label      string `json:"label"`
	Old        any    `json:"old"`
	New        any    `json:"new"`
	Restorable bool   `json:"restorable"`
}
type historyEntry struct {
	ID           int64           `json:"id"`
	Action       string          `json:"action"`
	Summary      string          `json:"summary"`
	CreatedAt    string          `json:"created_at"`
	Channel      string          `json:"channel"`
	SourceDetail string          `json:"source_detail,omitempty"`
	RequestID    string          `json:"request_id,omitempty"`
	ActorID      string          `json:"actor_id,omitempty"`
	ActorName    string          `json:"actor_name,omitempty"`
	Changes      []historyChange `json:"changes"`
	Restorable   bool            `json:"restorable"`
	Reason       string          `json:"reason"`
}
type historySkipped struct {
	Column string `json:"column"`
	Label  string `json:"label"`
	Reason string `json:"reason"`
}
type historyRestore struct {
	entry   historyEntry
	fields  []Field
	skipped []historySkipped
	version string
	force   bool
}
type historyConflict struct {
	Column      string `json:"column"`
	Label       string `json:"label"`
	Current     any    `json:"current"`
	WillRestore any    `json:"will_restore"`
}
type historyConflictError struct{ conflicts []historyConflict }

func (e *historyConflictError) Error() string { return "record history conflicts" }

// historyRecord uses exactly the detail page's record visibility checks.
func (p *Panel) historyRecord(r *web.Request, res *Resource) (any, *web.Response) {
	if !p.hasRecordHistory(r, res) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsView(r) {
		return nil, web.Abort(http.StatusForbidden)
	}
	key, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return nil, web.Abort(http.StatusNotFound)
	}
	if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsViewRecord); resp != nil {
		return nil, resp
	}
	return key, nil
}

// Use an allowlist: complex fields and future field types need their own restore semantics.
func historyFieldReason(f Field) string {
	if f.NotEditable || f.Disabled || f.ReadOnly || f.SkipSave || !f.showsOnEdit() {
		return "historyReadOnly"
	}
	switch f.Type {
	case "text", "email", "number", "textarea", "select", "toggle", "checkbox", "radio", "toggle_buttons", "date", "datetime", "time", "color", "slider", "rich_editor", "markdown_editor", "code_editor":
		if f.RelationTable == "" && !f.Multiple {
			return ""
		}
	}
	return "historyUnsupported"
}
func historyUpdated(action string) bool { return action == "updated" || action == "inline_updated" }

func (p *Panel) readHistory(r *web.Request, res *Resource, key any, page int, entry int64) ([]historyEntry, error) {
	channelFilter := ""
	if r != nil && r.URL != nil {
		if ch := strings.TrimSpace(r.URL.Query().Get("channel")); validAuditChannel(ch) {
			channelFilter = ch
		}
	}
	out := []historyEntry{}
	where := `"resource_slug"=$1 AND "record_id"=$2`
	args := []any{res.Slug, sqlKey(key)}
	if entry != 0 {
		where += ` AND "id"=$3`
		args = append(args, entry)
	}
	q := `SELECT "id", "action", "summary", "created_at", "changes" FROM "activity_logs" WHERE ` + where + ` ORDER BY "created_at" DESC, "id" DESC`
	if entry == 0 && channelFilter == "" {
		q += fmt.Sprintf(" LIMIT 21 OFFSET %d", (page-1)*20)
	}
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	rows, err := db.From(r).QueryContext(r, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fields := map[string]Field{}
	tenantCol, _, _ := p.tenantScope(r, res)
	for _, f := range res.EffectiveFields() {
		if f.Type != "hidden" && f.Type != "password" && f.HiddenOn == "" && !res.hiddenFields[f.Name] {
			fields[f.Name] = f
		}
	}
	for rows.Next() {
		var e historyEntry
		var raw sql.NullString
		var stamp any
		if err := rows.Scan(&e.ID, &e.Action, &e.Summary, &stamp, &raw); err != nil {
			return nil, err
		}
		e.CreatedAt = historyTime(stamp)
		e.Changes = []historyChange{}
		meta := AuditMeta{Channel: AuditChannelUI}
		if raw.Valid {
			meta = extractAuditMetaFromChanges(raw.String)
		}
		e.Channel = meta.Channel
		e.SourceDetail = meta.SourceDetail
		e.RequestID = meta.RequestID
		e.ActorID = meta.ActorID
		e.ActorName = meta.ActorName
		if channelFilter != "" && e.Channel != channelFilter {
			continue
		}
		var changes map[string]json.RawMessage
		// Corrupt or legacy changes are never restorable.
		if raw.Valid {
			if json.Unmarshal([]byte(raw.String), &changes) != nil {
				changes = nil
			}
		}
		for col, rawChange := range changes {
			if col == "_meta" {
				continue
			}
			f, ok := fields[col]
			if !ok {
				continue
			}
			var c struct {
				Old any `json:"old"`
				New any `json:"new"`
			}
			dec := json.NewDecoder(strings.NewReader(string(rawChange)))
			dec.UseNumber()
			if dec.Decode(&c) != nil {
				continue
			}
			can := historyFieldReason(f) == "" && col != tenantCol && col != "id"
			e.Changes = append(e.Changes, historyChange{col, p.tr(r).L(f.Label), c.Old, c.New, can})
			e.Restorable = e.Restorable || can
		}
		sort.Slice(e.Changes, func(i, j int) bool { return e.Changes[i].Column < e.Changes[j].Column })
		switch {
		case !historyUpdated(e.Action):
			e.Restorable = false
			e.Reason = p.tr(r).T("historyNotUpdate")
		case !res.Policy.AllowsUpdate(r):
			e.Restorable = false
			e.Reason = p.tr(r).T("historyReadOnly")
		case !e.Restorable:
			e.Reason = p.tr(r).T("historyNothing")
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func historyTime(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.Format(time.RFC3339Nano)
	}
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999+00:00", "2006-01-02 15:04:05.999999999"} {
		if t, err := time.Parse(layout, fmt.Sprint(v)); err == nil {
			return t.Format(time.RFC3339Nano)
		}
	}
	return ""
}
func (p *Panel) handleRecordHistory(r *web.Request, res *Resource) *web.Response {
	key, resp := p.historyRecord(r, res)
	if resp != nil {
		return resp
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 1000000 {
		page = 1000000
	}
	entries, err := p.readHistory(r, res, key, page, 0)
	if err != nil {
		return web.Fail(err)
	}
	more := len(entries) > 20
	if more {
		entries = entries[:20]
	}
	// Record-specific update policy also controls the restore affordance.
	record, err := p.fetchRecordByID(r, res, key, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		return res.denied(record)
	}
	if !res.Policy.AllowsUpdateRecord(r, record) {
		for i := range entries {
			entries[i].Restorable = false
			entries[i].Reason = p.tr(r).T("historyReadOnly")
		}
	}
	return web.JSON(map[string]any{"data": entries, "page": page, "has_more": more})
}
func (p *Panel) handleHistoryRestore(r *web.Request, res *Resource) *web.Response {
	key, resp := p.historyRecord(r, res)
	if resp != nil {
		return resp
	}
	if !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	if resp := p.authorizeRecord(r, res, key, res.Policy.AllowsUpdateRecord); resp != nil {
		return resp
	}
	id, err := strconv.ParseInt(r.PathValue("entry"), 10, 64)
	if err != nil || id <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	entries, err := p.readHistory(r, res, key, 1, id)
	if err != nil {
		return web.Fail(err)
	}
	if len(entries) == 0 {
		return web.Abort(http.StatusNotFound)
	}
	restore := &historyRestore{entry: entries[0], skipped: []historySkipped{}}
	refuse := func(reason string) *web.Response {
		return web.JSON(map[string]any{"reason": p.tr(r).T(reason), "skipped": restore.skipped}).WithStatus(http.StatusUnprocessableEntity)
	}
	if !historyUpdated(restore.entry.Action) {
		return refuse("historyNotUpdate")
	}
	var body struct {
		ExpectedVersion string `json:"expected_version"`
		Force           bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if body.ExpectedVersion == "" {
		return refuse("historyVersionRequired")
	}
	restore.version, restore.force = body.ExpectedVersion, body.Force
	payload := map[string]any{}
	fields := map[string]Field{}
	for _, f := range res.EffectiveFields() {
		fields[f.Name] = f
	}
	tenantCol, _, _ := p.tenantScope(r, res)
	for _, c := range restore.entry.Changes {
		f := fields[c.Column]
		reason := historyFieldReason(f)
		if c.Column == tenantCol || c.Column == "id" {
			reason = "historyReadOnly"
		}
		if reason != "" {
			restore.skipped = append(restore.skipped, historySkipped{c.Column, c.Label, p.tr(r).T(reason)})
			continue
		}
		payload[c.Column] = c.Old
		restore.fields = append(restore.fields, f)
	}
	if len(restore.fields) == 0 {
		return refuse("historyNothing")
	}
	// The full model version is checked for restores even on a LastWriteWins resource.
	version, err := res.Model.version(r, key, p.modelScope(r, res))
	if err != nil {
		return modelWriteFailure(p.tr(r), err, false)
	}
	if version != restore.version {
		return staleResponse(p.tr(r), &staleError{version: version})
	}
	return p.updateModelPayload(r, res, key, payload, saveMeta{}, restore)
}
func (p *Panel) historyRestoreGuard(r *web.Request, res *Resource, key any, restore *historyRestore) versionGuard {
	scope := p.modelScope(r, res)
	return func(ctx context.Context, version string) error {
		if version != restore.version {
			return &staleError{version: version}
		}
		row, err := res.Model.snapshotRecord(ctx, key, scope)
		if err != nil {
			return err
		}
		if row == nil {
			return errRecordGone
		}
		conflicts := []historyConflict{}
		for _, c := range restore.entry.Changes {
			if !c.Restorable {
				continue
			}
			if !historySameCell(row[c.Column], c.New) {
				conflicts = append(conflicts, historyConflict{c.Column, c.Label, jsonSafe(row[c.Column]), c.Old})
			}
		}
		if len(conflicts) > 0 && !restore.force {
			return &historyConflictError{conflicts}
		}
		return nil
	}
}

// Compare typed model values to audit JSON without rounding large integers or
// discarding timestamp precision through the display-row formatter.
func historySameCell(a, b any) bool {
	// Audit JSON dereferences pointer columns, including nullable strings/dates.
	raw, err := json.Marshal(a)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var canonical any
	if decoder.Decode(&canonical) != nil {
		return false
	}
	a = canonical
	if ta, err := time.Parse(time.RFC3339Nano, fmt.Sprint(a)); err == nil {
		tb, err := time.Parse(time.RFC3339Nano, fmt.Sprint(b))
		return err == nil && ta.Equal(tb)
	}
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if text, ok := a.(string); ok {
		if other, ok := b.(string); ok {
			return text == other
		}
	}
	na, nb := normalizeCell(a), normalizeCell(b)
	if na == nb {
		return true
	}
	_, aText := a.(string)
	_, bText := b.(string)
	if aText && bText {
		return false
	}
	ra, aOK := new(big.Rat).SetString(na)
	rb, bOK := new(big.Rat).SetString(nb)
	return aOK && bOK && ra.Cmp(rb) == 0
}
