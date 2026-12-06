package asaka

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"
)

// notEditableMessage is what a save that changes a field the user may not edit answers.
const notEditableMessage = "You may not change this field."

// hasFieldPermissions reports whether any column, field or infolist node of
// the Resource depends on the request.
func (res *Resource) hasFieldPermissions() bool {
	for _, c := range res.Columns {
		if c.VisibleIf != nil {
			return true
		}
	}
	for _, f := range res.EffectiveFields() {
		if f.VisibleIf != nil || f.EditableIf != nil {
			return true
		}
	}
	return infolistHasVisibleIf(res.InfolistSchema)
}

func infolistHasVisibleIf(nodes []InfolistNode) bool {
	for _, n := range nodes {
		if n.VisibleIf != nil || infolistHasVisibleIf(n.Children) {
			return true
		}
	}
	return false
}

// fieldRules is what the request may not see (hidden) and may not edit
// (readOnly), by name. A name that a Column, a Field or an infolist entry
// hides is hidden in all of them, so a rule on one cannot be got round by
// reading the name through another.
type fieldRules struct {
	hidden   map[string]bool
	readOnly map[string]bool
}

func collectRules(r *web.Request, cols []Column, fields []Field, info []InfolistNode) fieldRules {
	rules := fieldRules{hidden: map[string]bool{}, readOnly: map[string]bool{}}
	for _, c := range cols {
		if c.VisibleIf != nil && !c.VisibleIf(r) {
			rules.hidden[c.Name] = true
		}
	}
	for _, f := range fields {
		if f.VisibleIf != nil && !f.VisibleIf(r) {
			rules.hidden[f.Name] = true
		}
		if f.EditableIf != nil && !f.EditableIf(r) {
			rules.readOnly[f.Name] = true
		}
	}
	var walk func(nodes []InfolistNode)
	walk = func(nodes []InfolistNode) {
		for _, n := range nodes {
			if n.Entry != nil && n.VisibleIf != nil && !n.VisibleIf(r) {
				rules.hidden[n.Entry.Name] = true
			}
			walk(n.Children)
		}
	}
	walk(info)
	return rules
}

func (rules fieldRules) any() bool { return len(rules.hidden) > 0 || len(rules.readOnly) > 0 }

func (rules fieldRules) columns(cols []Column) []Column {
	out := make([]Column, 0, len(cols))
	for _, c := range cols {
		if rules.hidden[c.Name] {
			continue
		}
		// A cell that edits a field the user may not edit is shown, not editable.
		if c.Editable && rules.readOnly[c.Name] {
			c.Editable = false
		}
		out = append(out, c)
	}
	return out
}

// field is f for the request: ok is false when it is hidden.
func (rules fieldRules) field(f Field) (Field, bool) {
	if rules.hidden[f.Name] {
		return f, false
	}
	if rules.readOnly[f.Name] {
		f.NotEditable = true
	}
	return f, true
}

func (rules fieldRules) fields(fields []Field) []Field {
	out := make([]Field, 0, len(fields))
	for _, f := range fields {
		if f, ok := rules.field(f); ok {
			out = append(out, f)
		}
	}
	return out
}

// forRequest is the Resource as the user of r may see and edit it: a copy that
// lacks the columns, fields and infolist entries that VisibleFor hides, and
// whose fields that EditableFor refuses are marked NotEditable. Every page and
// export of the Resource is built from it, so a hidden value or name has no
// exit. It is res itself when nothing depends on the request.
func (res *Resource) forRequest(r *web.Request) *Resource {
	if res == nil || r == nil || !res.hasFieldPermissions() {
		return res
	}
	rules := collectRules(r, res.Columns, res.EffectiveFields(), res.InfolistSchema)
	c := *res
	c.hiddenFields = rules.hidden
	c.Columns = rules.columns(res.Columns)
	if len(res.FormSchema) > 0 {
		c.FormSchema = filterSchemaNodes(res.FormSchema, rules.field)
	}
	c.Fields = rules.fields(res.Fields)
	if len(rules.hidden) > 0 {
		c.Filters = filtersWithout(res.Filters, rules.hidden)
		c.Groups = nil
		for _, g := range res.Groups {
			if !rules.hidden[g.Column] {
				c.Groups = append(c.Groups, g)
			}
		}
		if rules.hidden[res.DefaultSort] {
			c.DefaultSort = "id"
		}
	}
	if len(res.InfolistSchema) > 0 {
		c.InfolistSchema = filterInfolistNodes(res.InfolistSchema, rules.hidden, r)
	}
	return &c
}

// requestResource is res.forRequest(r), and the tabs of its relations too: a
// tab shows what its own rules show, and what the Resource that owns its table
// shows, so the rows of a related table are as hidden there as in their list.
func (p *Panel) requestResource(r *web.Request, res *Resource) *Resource {
	out := res.forRequest(r)
	if res == nil || r == nil || len(res.Relations) == 0 {
		return out
	}
	rels := make([]RelationTab, len(out.Relations))
	changed := false
	for i, rel := range out.Relations {
		rels[i] = rel
		rules := collectRules(r, rel.Columns, rel.EffectiveFields(), nil)
		// The rows of the tab are rows of the table: every Resource on it,
		// the owner of the tab too, says what is hidden and what is read only.
		for _, child := range p.resourcesForTable(rel.Table, "") {
			childRules := collectRules(r, child.Columns, child.EffectiveFields(), child.InfolistSchema)
			for name := range childRules.hidden {
				rules.hidden[name] = true
			}
			for name := range childRules.readOnly {
				rules.readOnly[name] = true
			}
		}
		if !rules.any() {
			continue
		}
		changed = true
		rels[i].Columns = rules.columns(rel.Columns)
		if len(rel.FormSchema) > 0 {
			rels[i].FormSchema = filterSchemaNodes(rel.FormSchema, rules.field)
		}
		rels[i].Fields = rules.fields(rel.Fields)
	}
	if !changed {
		return out
	}
	if out == res {
		c := *res
		out = &c
	}
	out.Relations = rels
	return out
}

// resourcesForTable lists the Resources of the panel on table, in the order of
// registration, other than the one with the slug skipSlug. A Resource is known
// by its Slug and not by its pointer, because a request works on a copy of it.
func (p *Panel) resourcesForTable(table, skipSlug string) []*Resource {
	var out []*Resource
	for _, res := range p.Resources {
		if res != nil && res.Table == table && (skipSlug == "" || res.Slug != skipSlug) {
			out = append(out, res)
		}
	}
	return out
}

// resourceForTable is the first of resourcesForTable, or nil.
func (p *Panel) resourceForTable(table, skipSlug string) *Resource {
	if all := p.resourcesForTable(table, skipSlug); len(all) > 0 {
		return all[0]
	}
	return nil
}

func filterSchemaNodes(nodes []SchemaNode, visible func(Field) (Field, bool)) []SchemaNode {
	out := make([]SchemaNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Kind == "field" && n.Field != nil {
			f, ok := visible(*n.Field)
			if !ok {
				continue
			}
			n.Field = &f
			out = append(out, n)
			continue
		}
		if len(n.Children) > 0 {
			n.Children = filterSchemaNodes(n.Children, visible)
			if len(n.Children) == 0 {
				// A container that held only hidden fields would still name them.
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

func filterInfolistNodes(nodes []InfolistNode, hidden map[string]bool, r *web.Request) []InfolistNode {
	out := make([]InfolistNode, 0, len(nodes))
	for _, n := range nodes {
		if n.VisibleIf != nil && !n.VisibleIf(r) {
			continue
		}
		if n.Entry != nil && hidden[n.Entry.Name] {
			continue
		}
		if len(n.Children) > 0 {
			n.Children = filterInfolistNodes(n.Children, hidden, r)
			if len(n.Children) == 0 {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

// filtersWithout drops the filters that read a hidden column, and the
// constraints of a query builder that name one: a filter would tell a value by
// the rows it leaves.
func filtersWithout(filters []Filter, hidden map[string]bool) []Filter {
	out := make([]Filter, 0, len(filters))
	for _, f := range filters {
		switch f.Type {
		case "trashed", "custom":
		case "query_builder":
			kept := make([]QueryConstraint, 0, len(f.Constraints))
			for _, qc := range f.Constraints {
				if !hidden[qc.Name] {
					kept = append(kept, qc)
				}
			}
			f.Constraints = kept
		default:
			if hidden[f.Name] {
				continue
			}
		}
		out = append(out, f)
	}
	return out
}

// notEditableChanges answers the fields of payload that the user may not edit
// and that differ from the record: a map for the 422 of a form, nil when all
// is well. record is nil for a create, where a value that is empty or the
// default of the field is no change (the modal sends every field).
func (res *Resource) notEditableChanges(payload map[string]any, record map[string]any) map[string]string {
	return notEditableChangesOf(res.EffectiveFields(), payload, record)
}

func notEditableChangesOf(fields []Field, payload map[string]any, record map[string]any) map[string]string {
	var errs map[string]string
	for _, f := range fields {
		if !f.NotEditable {
			continue
		}
		v, sent := payload[f.Name]
		if !sent {
			continue
		}
		if record != nil {
			if sameFieldValue(f, v, record[f.Name]) {
				continue
			}
		} else if c := fieldCanon(f, v); c == "" || c == fieldCanon(f, f.Default) {
			continue
		}
		if errs == nil {
			errs = map[string]string{}
		}
		errs[f.Name] = notEditableMessage
	}
	return errs
}

// notEditableResponse is the 422 for a save that changes a field the user may not edit.
func notEditableResponse(t translator, errs map[string]string) *web.Response {
	out := make(map[string]string, len(errs))
	for name, msg := range errs {
		if msg == notEditableMessage {
			msg = t.T("notEditable")
		}
		out[name] = msg
	}
	return web.JSON(map[string]any{"errors": out}).WithStatus(http.StatusUnprocessableEntity)
}

// sameFieldValue compares a value of a form with the value of the record as
// the database gave it, each brought to the form that the field is written in.
func sameFieldValue(f Field, sent, stored any) bool {
	return fieldCanon(f, sent) == fieldCanon(f, stored)
}

// fieldCanon is v as one text that does not depend on how it was written: a
// number sent as text equals the number, nothing equals an empty string, a flag
// is true for 1, "1", "on" and true, a date is the same day whatever its shape,
// and a JSON text is the same JSON whatever its spacing and the order of its keys.
func fieldCanon(f Field, v any) string {
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	switch {
	case f.Type == "checkbox" || f.Type == "toggle":
		if b, ok := parseBoolValue(v); ok && b {
			return "true"
		}
		return "false"
	case v == nil:
		return ""
	}
	if t, ok := v.(time.Time); ok {
		return canonTime(f, t)
	}
	switch v.(type) {
	case map[string]any, []any:
		// A JSON column that the record reader decoded.
		if out, err := json.Marshal(v); err == nil {
			v = string(out)
		}
	}
	text := strings.TrimSpace(fmt.Sprint(v))
	if text == "" {
		return ""
	}
	if f.Type == "date" || f.Type == "datetime" {
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
			if t, err := time.Parse(layout, text); err == nil {
				return canonTime(f, t)
			}
		}
	}
	if text[0] == '{' || text[0] == '[' {
		var decoded any
		if json.Unmarshal([]byte(text), &decoded) == nil {
			if out, err := json.Marshal(decoded); err == nil {
				return string(out)
			}
		}
	}
	if n, err := strconv.ParseFloat(text, 64); err == nil {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return text
}

func canonTime(f Field, t time.Time) string {
	t = t.UTC()
	if f.Type == "date" {
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02T15:04:05")
}

// refuseNotEditable answers the save of record key that carries a different
// value for a field the user may not edit; nil when it does not. The record is
// read only when such a field was sent.
func (p *Panel) refuseNotEditable(r *web.Request, res *Resource, key any, payload map[string]any) *web.Response {
	sent := false
	for _, f := range res.EffectiveFields() {
		if _, ok := payload[f.Name]; ok && f.NotEditable {
			sent = true
			break
		}
	}
	if !sent {
		return nil
	}
	row, err := p.readRecordRow(r, p.tenantCondOf(r, res), res, key, false)
	if err != nil {
		return web.Fail(err)
	}
	if row == nil {
		return web.Abort(http.StatusNotFound)
	}
	if errs := res.notEditableChanges(payload, row); errs != nil {
		return notEditableResponse(p.tr(r), errs)
	}
	return nil
}

// refuseNotEditableCreate answers a create that carries a field the user may not edit.
func refuseNotEditableCreate(t translator, res *Resource, payload map[string]any) *web.Response {
	if errs := res.notEditableChanges(payload, nil); errs != nil {
		return notEditableResponse(t, errs)
	}
	return nil
}

// hiddenNames lists the columns and fields of the Resource of the panel with
// the slug that VisibleFor hides from the user of r. A queued export carries
// them, because the job has no user.
func (p *Panel) hiddenNames(r *web.Request, slug string) []string {
	for _, res := range p.Resources {
		if res != nil && res.Slug == slug {
			rules := collectRules(r, res.Columns, res.EffectiveFields(), res.InfolistSchema)
			names := make([]string, 0, len(rules.hidden))
			for name := range rules.hidden {
				names = append(names, name)
			}
			slices.Sort(names)
			return names
		}
	}
	return nil
}

// notEditableNames lists the fields of the Resource with the slug that
// EditableFor does not let the user of r change.
func (p *Panel) notEditableNames(r *web.Request, slug string) []string {
	for _, res := range p.Resources {
		if res != nil && res.Slug == slug {
			rules := collectRules(r, res.Columns, res.EffectiveFields(), res.InfolistSchema)
			names := make([]string, 0, len(rules.readOnly))
			for name := range rules.readOnly {
				names = append(names, name)
			}
			slices.Sort(names)
			return names
		}
	}
	return nil
}

// withFieldNames is res as the user who named them sees it: the hidden fields
// are gone, the not editable ones are marked. A job that has no user uses it.
func (res *Resource) withFieldNames(hidden, notEditable []string) *Resource {
	if len(hidden) == 0 && len(notEditable) == 0 {
		return res
	}
	rules := fieldRules{hidden: map[string]bool{}, readOnly: map[string]bool{}}
	for _, n := range hidden {
		rules.hidden[n] = true
	}
	for _, n := range notEditable {
		rules.readOnly[n] = true
	}
	c := *res
	c.Columns = rules.columns(res.Columns)
	if len(res.FormSchema) > 0 {
		c.FormSchema = filterSchemaNodes(res.FormSchema, rules.field)
	}
	c.Fields = rules.fields(res.Fields)
	return &c
}

// notEditableMapped is the error of an import that maps a column onto a field
// that the user may not change; nil when it maps none.
func notEditableMapped(fields []Field, mapped map[int]string) error {
	for _, name := range mapped {
		for _, f := range fields {
			if f.Name == name && f.NotEditable {
				return fmt.Errorf("%s: %s", f.Label, notEditableMessage)
			}
		}
	}
	return nil
}

// withoutNames is res without the columns and filters of the hidden names.
func (res *Resource) withoutNames(names []string) *Resource {
	if len(names) == 0 {
		return res
	}
	hidden := make(map[string]bool, len(names))
	for _, n := range names {
		hidden[n] = true
	}
	c := *res
	c.Columns = nil
	for _, col := range res.Columns {
		if !hidden[col.Name] {
			c.Columns = append(c.Columns, col)
		}
	}
	c.Filters = filtersWithout(res.Filters, hidden)
	if hidden[res.DefaultSort] {
		c.DefaultSort = "id"
	}
	return &c
}
