package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
)

// v0.27 C: a Section with a save button saves its own fields through the
// ordinary update, on the table path (sec-plain) and the Model path (sec-model).

var secSlugs = []string{"sec-plain", "sec-model"}

type secHooks struct {
	mu   sync.Mutex
	keys [][]string
}

func (h *secHooks) saw(d map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h.keys = append(h.keys, keys)
}

func (h *secHooks) last() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.keys) == 0 {
		return nil
	}
	return h.keys[len(h.keys)-1]
}

func secFormSchema() []asaka.SchemaNode {
	return asaka.Schema(
		asaka.Section("Details",
			asaka.TextInput("title", "Title").MakeRequired().Node(),
			asaka.TextInput("note", "Note").EditableFor(v27Never).Node(),
		).WithSaveButton(),
		asaka.Section("Pricing",
			asaka.NumberInput("qty", "Qty").Node(),
			asaka.TextInput("status", "Status").Node(),
		).WithSaveButton().WithKey("money"),
		asaka.Section("Internal", asaka.TextInput("slug", "Slug").Node()),
	)
}

func secResource(slug string, h *secHooks) *asaka.Resource {
	res := &asaka.Resource{
		Slug: slug, Table: "mb_orders", Label: "Orders", SingularLabel: "Order", SoftDeletes: true,
		Columns:    []asaka.Column{asaka.TextColumn("title", "Title")},
		FormSchema: secFormSchema(),
		Hooks: asaka.ResourceHooks{
			BeforeUpdate: func(_ context.Context, _ int64, d map[string]any) (map[string]any, error) {
				h.saw(d)
				return d, nil
			},
		},
	}
	if slug == "sec-model" {
		res.Table = ""
		res.Model = asaka.Model[MbOrder]()
	}
	return res
}

func secSetup(t *testing.T) (*mbEnv, *secHooks) {
	t.Helper()
	h := &secHooks{}
	e := mbSetup(t, func(p *asaka.Panel) {
		for _, slug := range secSlugs {
			p.Register(secResource(slug, h))
		}
	})
	return e, h
}

func secSeed(t *testing.T, e *mbEnv) MbOrder {
	t.Helper()
	return e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
}

func secPut(e *mbEnv, tenant, slug string, id int64, body map[string]any) (int, string) {
	res := e.http(tenant).PutJSON(stURL(slug, id), body)
	return res.Status, res.Body
}

type secSaved struct {
	Version string         `json:"version"`
	Values  map[string]any `json:"values"`
}

// 1: only the fields of the section are validated and written; the rest of the body is ignored.
func TestSectionSaveWritesOnlyItsFields(t *testing.T) {
	for _, slug := range secSlugs {
		t.Run(slug, func(t *testing.T) {
			e, h := secSetup(t)
			o := secSeed(t, e)
			v := stVersion(t, e, slug, o.ID)
			status, body := secPut(e, "1", slug, o.ID, map[string]any{
				"_section": "money", "_version": v, "_original": map[string]any{"title": "orig", "qty": 3},
				"qty": 5, "status": "open", "title": "HACKED", "slug": "HACKED", "note": "HACKED",
			})
			if status != http.StatusOK {
				t.Fatalf("status %d: %s", status, body)
			}
			var saved secSaved
			if err := json.Unmarshal([]byte(body), &saved); err != nil {
				t.Fatalf("not JSON: %v\n%s", err, body)
			}
			got := e.order(t, o.ID)
			if got.Qty != 5 || got.Status != "open" {
				t.Errorf("the section was not saved: %+v", got)
			}
			if got.Title != "orig" || got.Slug != "orig" || got.Note == nil || *got.Note != "kept" {
				t.Errorf("a field outside the section changed: %+v", got)
			}
			if saved.Values["qty"] != float64(5) || saved.Values["status"] != "open" || len(saved.Values) != 2 {
				t.Errorf("values = %v, want qty and status", saved.Values)
			}
			if want := stVersion(t, e, slug, o.ID); saved.Version != want || saved.Version == v {
				t.Errorf("version = %q, want the new version %q", saved.Version, want)
			}
			if keys := h.last(); !slices.Equal(keys, []string{"qty", "status"}) {
				t.Errorf("BeforeUpdate saw %v, want only the section's fields", keys)
			}
			acts := e.activity(t, slug)
			if len(acts) != 1 || acts[0].Action != "updated" {
				t.Errorf("activity = %+v, want one update", acts)
			}
			if slug == "sec-model" {
				ev := e.events.snapshot().orderUpdated
				if len(ev) != 1 {
					t.Fatalf("%d Updated events, want 1", len(ev))
				}
				if _, ok := changeOf(ev[0], "title"); ok {
					t.Error("the Updated event names a column outside the section")
				}
				if _, ok := changeOf(ev[0], "qty"); !ok {
					t.Error("the Updated event lacks qty")
				}
			}

			// The key of a section without WithKey is its label as a slug.
			status, body = secPut(e, "1", slug, o.ID, map[string]any{"_section": "details", "_version": saved.Version, "title": "Renamed", "qty": 99})
			if status != http.StatusOK {
				t.Fatalf("details: status %d: %s", status, body)
			}
			if got := e.order(t, o.ID); got.Title != "Renamed" || got.Qty != 5 {
				t.Errorf("details save: %+v", got)
			}
		})
	}
}

// 2: the version covers the whole row: a change anywhere since the form opened is a 409, with the changed fields.
func TestSectionSaveIsRefusedWhenTheRecordChanged(t *testing.T) {
	for _, slug := range secSlugs {
		t.Run(slug, func(t *testing.T) {
			e, h := secSetup(t)
			o := secSeed(t, e)
			v := stVersion(t, e, slug, o.ID)
			// Someone else saves another section.
			status, body := secPut(e, "1", slug, o.ID, map[string]any{"_section": "details", "_version": v, "title": "Theirs"})
			if status != http.StatusOK {
				t.Fatalf("setup: %d %s", status, body)
			}
			before := len(h.keys)
			status, body = secPut(e, "1", slug, o.ID, map[string]any{
				"_section": "money", "_version": v, "_original": map[string]any{"title": "orig", "qty": 3, "status": "draft"}, "qty": 9,
			})
			if status != http.StatusConflict {
				t.Fatalf("status %d, want 409: %s", status, body)
			}
			s := stDecode(t, body)
			if s.Code != "stale" || s.Version != stVersion(t, e, slug, o.ID) {
				t.Errorf("body = %+v", s)
			}
			if len(s.Changed) != 1 || s.Changed[0].Field != "title" {
				t.Errorf("changed = %+v, want title (a field of another section)", s.Changed)
			}
			if got := e.order(t, o.ID); got.Qty != 3 {
				t.Errorf("a refused section save wrote: %+v", got)
			}
			if len(h.keys) != before {
				t.Error("BeforeUpdate ran for a refused save")
			}
		})
	}
}

// 3: an unknown section, one without the button, a bad value and a field that may not change are 422 and write nothing.
func TestSectionSaveRefusals(t *testing.T) {
	for _, slug := range secSlugs {
		t.Run(slug, func(t *testing.T) {
			e, _ := secSetup(t)
			o := secSeed(t, e)
			put := func(why string, body map[string]any, want int, contains string) {
				t.Helper()
				body["_version"] = stVersion(t, e, slug, o.ID)
				status, out := secPut(e, "1", slug, o.ID, body)
				if status != want || !strings.Contains(out, contains) {
					t.Errorf("%s: status %d, want %d with %q: %s", why, status, want, contains, out)
				}
				if got := e.order(t, o.ID); got.Title != "orig" || got.Qty != 3 || got.Status != "draft" || *got.Note != "kept" {
					t.Errorf("%s: the row changed: %+v", why, got)
				}
			}
			put("unknown key", map[string]any{"_section": "nope", "qty": 9}, http.StatusUnprocessableEntity, "section")
			put("section without a button", map[string]any{"_section": "internal", "slug": "x"}, http.StatusUnprocessableEntity, "section")
			put("required field empty", map[string]any{"_section": "details", "title": ""}, http.StatusUnprocessableEntity, `"title"`)
			put("field that may not change", map[string]any{"_section": "details", "title": "orig", "note": "changed"}, http.StatusUnprocessableEntity, `"note"`)

			// The same value for it is no change.
			status, out := secPut(e, "1", slug, o.ID, map[string]any{"_section": "details", "_version": stVersion(t, e, slug, o.ID), "title": "New", "note": "kept"})
			if status != http.StatusOK {
				t.Errorf("unchanged read-only field: %d %s", status, out)
			}
			if got := e.order(t, o.ID); got.Title != "New" || *got.Note != "kept" {
				t.Errorf("row = %+v", got)
			}
		})
	}
}

// 4: a hook of the model refuses a section save as it refuses a full one.
func TestSectionSaveRunsTheModelHooks(t *testing.T) {
	e, _ := secSetup(t)
	// The model's Updating hook refuses a row whose status is "locked".
	o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "locked", Note: ptr("kept")})
	status, body := secPut(e, "1", "sec-model", o.ID, map[string]any{"_section": "money", "_version": stVersion(t, e, "sec-model", o.ID), "qty": 8})
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "order is locked") {
		t.Fatalf("status %d: %s", status, body)
	}
	if got := e.order(t, o.ID); got.Qty != 3 {
		t.Errorf("a refused save wrote: %+v", got)
	}
}

// 5: another tenant's row is not found, with a version or without one.
func TestSectionSaveStaysInTheTenant(t *testing.T) {
	for _, slug := range secSlugs {
		t.Run(slug, func(t *testing.T) {
			e, _ := secSetup(t)
			o := secSeed(t, e)
			for _, version := range []string{"", "whatever"} {
				body := map[string]any{"_section": "money", "qty": 77}
				if version != "" {
					body["_version"] = version
				}
				if status, out := secPut(e, "2", slug, o.ID, body); status != http.StatusNotFound {
					t.Errorf("version %q: status %d, want 404: %s", version, status, out)
				}
			}
			if got := e.order(t, o.ID); got.Qty != 3 {
				t.Errorf("another tenant wrote: %+v", got)
			}
		})
	}
}

// 6: sections that cannot be told apart, or a replicate action without Replicate, stop the application at startup.
func TestSectionAndReplicateStartupErrors(t *testing.T) {
	build := func(res *asaka.Resource) error {
		p := asaka.New("P", "/p").WithoutAuth().WithDialect(asaka.DialectSQLite)
		p.Register(res)
		_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
		return err
	}
	field := func(name string) asaka.SchemaNode { return asaka.TextInput(name, name).Node() }
	cases := []struct {
		name string
		res  *asaka.Resource
		want string
	}{
		{"duplicate keys", &asaka.Resource{Slug: "a", Table: "a", FormSchema: asaka.Schema(
			asaka.Section("Pricing", field("x")).WithSaveButton(),
			asaka.Tabs(asaka.Tab("T", asaka.Section("pricing", field("y")).WithSaveButton())),
		)}, `"pricing"`},
		{"no key to derive", &asaka.Resource{Slug: "b", Table: "b", FormSchema: asaka.Schema(
			asaka.Section("***", field("x")).WithSaveButton(),
		)}, "WithKey"},
		{"replicate action without Replicate", &asaka.Resource{Slug: "c", Table: "c", RowActions: []asaka.Action{asaka.ReplicateAction()}}, "Replicate"},
	}
	for _, c := range cases {
		if err := build(c.res); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Package = %v, want an error naming %s", c.name, err, c.want)
		}
	}
	ok := &asaka.Resource{Slug: "d", Table: "d", FormSchema: asaka.Schema(
		asaka.Section("Pricing", field("x")).WithSaveButton(),
		asaka.Section("Pricing", field("y")).WithSaveButton().WithKey("pricing-2"),
		asaka.Section("Pricing", field("z")),
	)}
	if err := build(ok); err != nil {
		t.Errorf("distinct keys: %v", err)
	}
}

// 7: the schema tells the page the key of every section with a button.
func TestSectionKeysReachTheSchema(t *testing.T) {
	e, _ := secSetup(t)
	o := secSeed(t, e)
	props := stProps(t, e, "1", "sec-plain", o.ID)
	res, _ := props["resource"].(map[string]any)
	var keys []string
	fs, _ := res["form_schema"].([]any)
	for _, n := range fs {
		m := n.(map[string]any)
		if m["save_button"] == true {
			keys = append(keys, fmt.Sprint(m["key"]))
		}
	}
	if !slices.Equal(keys, []string{"details", "money"}) {
		t.Errorf("keys = %v", keys)
	}
}
