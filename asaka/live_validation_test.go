package asaka_test

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

type liveWidget struct {
	ID   int64
	Name string
	Qty  int64
}

func (liveWidget) TableName() string                          { return "asaka_ci_widgets" }
func (*liveWidget) Creating(context.Context) error            { panic("live check ran model Creating") }
func (*liveWidget) Updating(context.Context, db.Values) error { panic("live check ran model Updating") }

func TestLiveValidation(t *testing.T) {
	for _, bound := range []bool{false, true} {
		label := "raw"
		if bound {
			label = "model"
		}
		t.Run(label, func(t *testing.T) {
			if os.Getenv("ASAKA_TEST_DRIVER") == "" {
				t.Setenv("ASAKA_TEST_DRIVER", "sqlite")
			}
			calls := 0
			var panel *asaka.Panel
			e := realDBSetup(t, func(p *asaka.Panel) {
				panel = p
				r := p.Resources[0]
				if bound {
					r.Model = asaka.Model[liveWidget]()
				}
				r.FormSchema = nil
				r.Fields = []asaka.Field{asaka.TextInput("name", "Name").MakeRequired().MakeUnique(), asaka.TextInput("other", "Other").MakeRequired(), asaka.FileUploadInput("file", "File").MakeRequired()}
				r.Numbering = &asaka.DocumentNumbering{Field: "number", Format: func(string, string, int64) string { calls++; return "bad" }}
				r.Hooks.BeforeCreate = func(_ context.Context, m map[string]any) (map[string]any, error) { calls++; return m, nil }
				r.Hooks.BeforeUpdate = func(_ context.Context, _ int64, m map[string]any) (map[string]any, error) { calls++; return m, nil }
				r.Hooks.AfterCreate = func(context.Context, int64, map[string]any) error { calls++; return nil }
				r.Hooks.AfterUpdate = r.Hooks.AfterCreate
			})
			c := webtest.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				e.handler.ServeHTTP(w, r.WithContext(e.conn.Context(r.Context())))
			})).WithPrecognition()
			for _, stmt := range []string{"ALTER TABLE asaka_ci_widgets ADD COLUMN other VARCHAR(190)", "ALTER TABLE asaka_ci_widgets ADD COLUMN file VARCHAR(190)"} {
				if _, err := e.conn.ExecContext(e.ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			only := c.WithHeader("Precognition-Validate-Only", "name")
			all := c.PostJSON("/admin/widgets", map[string]any{}).AssertStatus(422).JSON[map[string]map[string]string]()
			if len(all["errors"]) != 2 || all["errors"]["name"] == "" || all["errors"]["other"] == "" {
				t.Fatalf("all errors: %v", all)
			}

			only.PostJSON("/admin/widgets", map[string]any{"name": "valid"}).AssertSuccessfulPrecognition()
			failure := only.PostJSON("/admin/widgets", map[string]any{"name": ""}).AssertStatus(422).JSON[map[string]map[string]string]()
			if len(failure["errors"]) != 1 || failure["errors"]["name"] == "" {
				t.Fatalf("filtered errors: %v", failure)
			}
			// An unrelated invalid field cannot turn a passing requested field into 422.
			c.WithHeader("Precognition-Validate-Only", "file").PostJSON("/admin/widgets", map[string]any{}).AssertSuccessfulPrecognition()
			if _, err := e.conn.ExecContext(e.ctx, "INSERT INTO asaka_ci_widgets (id,name,qty) VALUES (1,'taken',1),(2,'other',2)"); err != nil {
				t.Fatal(err)
			}
			only.PostJSON("/admin/widgets", map[string]any{"name": "taken"}).AssertStatus(422)
			only.PutJSON("/admin/widgets/1", map[string]any{"name": "taken"}).AssertSuccessfulPrecognition()
			only.PutJSON("/admin/widgets/1", map[string]any{"name": "other"}).AssertStatus(422)
			only.PutJSON("/admin/widgets/1", map[string]any{"name": ""}).AssertStatus(422)
			r := panel.Resources[0]
			r.Policy.CanUpdateRecord = func(*web.Request, map[string]any) bool { return false }
			only.PutJSON("/admin/widgets/1", map[string]any{"name": "valid"}).AssertStatus(403)
			r.Policy.CanUpdateRecord = nil
			panel.WithTenantScope("qty", func(context.Context) (any, bool) { return int64(1), true })
			only.PutJSON("/admin/widgets/2", map[string]any{"name": "valid"}).AssertStatus(404)
			r.DisableLiveValidation = true
			only.PostJSON("/admin/widgets", map[string]any{"name": "ignored"}).AssertSuccessfulPrecognition()
			only.PutJSON("/admin/widgets/1", map[string]any{"name": "ignored"}).AssertSuccessfulPrecognition()
			var count int
			if err := e.conn.QueryRowContext(e.ctx, "SELECT COUNT(*) FROM asaka_ci_widgets").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 2 {
				t.Fatalf("saved rows: %d", count)
			}
			var name string
			if err := e.conn.QueryRowContext(e.ctx, "SELECT name FROM asaka_ci_widgets WHERE id=1").Scan(&name); err != nil {
				t.Fatal(err)
			}
			if name != "taken" {
				t.Fatalf("updated: %s", name)
			}
			if calls != 0 {
				t.Fatalf("side effect callbacks: %d", calls)
			}
		})
	}
}

func TestLiveValidationChildWildcards(t *testing.T) {
	if os.Getenv("ASAKA_TEST_DRIVER") == "" {
		t.Setenv("ASAKA_TEST_DRIVER", "sqlite")
	}
	e := realDBSetup(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.FormSchema = nil
		children := []asaka.Field{asaka.TextInput("name", "Name").MakeRequired(), asaka.TextInput("qty", "Quantity").MakeRequired(), asaka.FileUploadInput("file", "File").MakeRequired()}
		r.Fields = []asaka.Field{asaka.Repeater("items", "Items", children...)}
		r.HasManySyncs = []asaka.HasManySync{{Field: "items", Table: "asaka_ci_gadgets", ForeignKey: "widget_id", Fields: children, BeforeSync: func(context.Context, map[string]any, []map[string]any) error { panic("BeforeSync in live validation") }}}
	})
	c := webtest.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.handler.ServeHTTP(w, r.WithContext(e.conn.Context(r.Context())))
	})).WithPrecognition()
	payload := map[string]any{"items": []map[string]any{{"name": "", "qty": ""}, {"name": "", "qty": ""}}}
	result := c.WithHeader("Precognition-Validate-Only", "items.*.name, items.*.file").PostJSON("/admin/widgets", payload).AssertStatus(422).JSON[map[string]map[string]string]()
	if len(result["errors"]) != 2 || result["errors"]["items.0.name"] == "" || result["errors"]["items.1.name"] == "" {
		t.Fatalf("wildcard errors: %v", result)
	}
	c.WithHeader("Precognition-Validate-Only", "items.*.file").PostJSON("/admin/widgets", payload).AssertSuccessfulPrecognition()
}
