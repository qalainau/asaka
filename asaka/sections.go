package asaka

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	"go.laravel.com/web"
)

// This file holds the sections of a form that save themselves (v0.27): the
// key of a section, the lookup of one in a request, and what a save of one
// section writes.

// sectionKey is the name a save of the Section sends: its Key, or its label as a slug.
func (n SchemaNode) sectionKey() string {
	if n.Key != "" {
		return n.Key
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(n.Label) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	return b.String()
}

// saveSections lists the Sections of the tree that have a save button.
func saveSections(nodes []SchemaNode) []SchemaNode {
	var out []SchemaNode
	for _, n := range nodes {
		if n.Kind == "section" && n.SaveButton {
			out = append(out, n)
		}
		out = append(out, saveSections(n.Children)...)
	}
	return out
}

// withSectionKeys is nodes with the key of every section that has a save
// button filled in, so that the page sends what the server looks up. It is
// nodes itself when no section has one.
func withSectionKeys(nodes []SchemaNode) []SchemaNode {
	if len(saveSections(nodes)) == 0 {
		return nodes
	}
	var fill func(nodes []SchemaNode) []SchemaNode
	fill = func(nodes []SchemaNode) []SchemaNode {
		out := make([]SchemaNode, len(nodes))
		for i, n := range nodes {
			if n.Kind == "section" && n.SaveButton {
				n.Key = n.sectionKey()
			}
			if len(n.Children) > 0 {
				n.Children = fill(n.Children)
			}
			out[i] = n
		}
		return out
	}
	return fill(nodes)
}

// sectionErrors lists the Resources whose sections cannot be told apart by key.
func (p *Panel) sectionErrors() []error {
	var errs []error
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		seen := map[string]bool{}
		for _, n := range saveSections(res.FormSchema) {
			key := n.sectionKey()
			switch {
			case key == "":
				errs = append(errs, fmt.Errorf("asaka: resource %q: the section %q has a save button but no key can be made from its label; call WithKey", res.Slug, n.Label))
			case seen[key]:
				errs = append(errs, fmt.Errorf("asaka: resource %q: two sections with a save button have the key %q; call WithKey on one", res.Slug, key))
			}
			seen[key] = true
		}
	}
	return errs
}

// sectionRefusal is the 422 of a save that names no section that can be saved alone.
func sectionRefusal(t translator) *web.Response {
	return web.JSON(formErrors(t.T("sectionRefused"))).WithStatus(http.StatusUnprocessableEntity)
}

// sectionResource is res reduced to the fields of the section that key names:
// the Resource that the save of that section validates and writes. It refuses
// (422) a key that no section with a save button has, and drops from payload
// what is not a field of the section. A hidden field is not in the tree, so a
// section that lost all its fields to VisibleFor is not found either.
func (res *Resource) sectionResource(t translator, key string, payload map[string]any) (*Resource, *web.Response) {
	for _, n := range saveSections(res.FormSchema) {
		if n.sectionKey() != key {
			continue
		}
		var fields []Field
		collectSchemaFields(n.Children, &fields)
		required := map[string]bool{}
		for _, f := range schemaValidationFields(res.FormSchema, payload) {
			required[f.Name] = f.Required
		}
		for i := range fields {
			fields[i].Required = required[fields[i].Name]
		}
		names := make(map[string]bool, len(fields))
		for _, f := range fields {
			names[f.Name] = true
		}
		for k := range payload {
			if !names[k] {
				delete(payload, k)
			}
		}
		c := *res
		c.FormSchema = nil
		c.Fields = fields
		return &c, nil
	}
	return nil, sectionRefusal(t)
}

// sectionSaved is the answer of a saved section: the version of the record now,
// the saved value of each field of the section as the edit page shows it, and
// every field of the form as the edit page shows it (record), so that the page
// does not keep the old value of what another save or a hook changed outside
// the section. A row that left the user's Scope with this save was saved all
// the same: the answer says out_of_scope, with no values.
func (p *Panel) sectionSaved(r *web.Request, full, section *Resource, key any) *web.Response {
	record, err := p.fetchRecordByID(r, full, key, full.SoftDeletes)
	if err != nil {
		slog.WarnContext(r, "asaka: section saved but record reload failed", "resource", full.Slug, "error", err)
		return web.JSON(map[string]any{
			"saved":                true,
			"saved_without_reload": true,
			"message":              p.tr(r).record("flashUpdated", full.SingularLabel, key),
			"version":              "",
			"values":               map[string]any{},
			"record":               nil,
		})
	}
	if record == nil {
		// The row is there, in the tenant, but not in the user's Scope: it was saved and left it.
		// A row that is not there at all (another tenant's) was not saved.
		tc := p.tenantCondOf(r, full)
		tc.scope = nil
		row, err := p.readRecordRow(r, tc, full, key, false)
		if err != nil {
			slog.WarnContext(r, "asaka: section saved but scope recheck failed", "resource", full.Slug, "error", err)
			return web.JSON(map[string]any{
				"saved":                true,
				"saved_without_reload": true,
				"message":              p.tr(r).record("flashUpdated", full.SingularLabel, key),
				"version":              "",
				"values":               map[string]any{},
				"record":               nil,
			})
		}
		if row == nil {
			return web.Abort(http.StatusNotFound)
		}
		msg := p.tr(r).T("sectionSavedOutOfScope")
		Notify(msg).Success().Send(r)
		r.Session().Flash("flash", msg)
		return web.JSON(map[string]any{"version": "", "values": map[string]any{}, "record": nil, "out_of_scope": true})
	}
	version, err := p.recordVersion(r, full, key)
	if err != nil {
		slog.WarnContext(r, "asaka: section saved but version reload failed", "resource", full.Slug, "error", err)
		return web.JSON(map[string]any{
			"saved":                true,
			"saved_without_reload": true,
			"message":              p.tr(r).record("flashUpdated", full.SingularLabel, key),
			"version":              "",
			"values":               map[string]any{},
			"record":               nil,
		})
	}
	full.stripPolicyColumns(record)
	if full.Hooks.BeforeFill != nil {
		record = full.Hooks.BeforeFill(r, record)
	}
	values := map[string]any{}
	for _, f := range section.EffectiveFields() {
		if f.showsOnEdit() {
			values[f.Name] = record[f.Name]
		}
	}
	return web.JSON(map[string]any{"version": version, "values": values, "record": record})
}
