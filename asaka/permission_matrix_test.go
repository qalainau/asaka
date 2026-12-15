package asaka_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

func TestRolePermissionMatrixWrites(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{RegisterRolesResource: true, ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User-ID") }})
	})
	c = c.WithoutRedirects().WithHeader("X-User-ID", "super_admin")
	path := fmt.Sprintf("/admin/roles/%d", roles["editor"])
	bad := map[string]any{"name": "matrix", "label": "Matrix", "permissions_json": `{"orders":{"udpate":true}}`}
	c.PostJSON("/admin/roles", bad).AssertUnprocessable().AssertJSONPath("errors.permissions_json", `Unknown ability "udpate" for "orders". Use view, create, update, delete or *.`)
	c.PutJSON(path, bad).AssertUnprocessable().AssertJSONPath("errors.permissions_json", `Unknown ability "udpate" for "orders". Use view, create, update, delete or *.`)
	for i, value := range []string{`{"other_panel":{"view":true,"*":false}}`, "   "} {
		name := fmt.Sprintf("matrix_%d", i)
		data := map[string]any{"name": name, "label": "Matrix", "permissions_json": value}
		c.PostJSON("/admin/roles", data).AssertStatus(302)
		want := value
		if i == 1 {
			want = "{}"
		}
		var stored string
		if err := db.From(ctx).QueryRowContext(ctx, `SELECT permissions_json FROM asaka_roles WHERE name = $1`, name).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored != want {
			t.Fatalf("stored %q, want %q", stored, want)
		}
		data["name"] = "editor"
		c.PutJSON(path, data).AssertStatus(302)
		if err := db.From(ctx).QueryRowContext(ctx, `SELECT permissions_json FROM asaka_roles WHERE id = $1`, roles["editor"]).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored != want {
			t.Fatalf("updated %q, want %q", stored, want)
		}
	}
	for _, value := range []string{`null`, `[]`, `{"orders":null}`, `{"orders":{"view":null}}`, `{"orders":{"view":1}}`} {
		c.PutJSON(path, map[string]any{"name": "editor", "label": "Editor", "permissions_json": value}).AssertUnprocessable().AssertJSONPath("errors.permissions_json", "Permissions Matrix must be a JSON object mapping resource slugs to ability booleans.")
	}
	c.WithCookie("asaka_lang", "ja").PutJSON(path, bad).AssertUnprocessable().AssertJSONPath("errors.permissions_json", "「orders」の操作名「udpate」は不明です。view、create、update、delete、* を使用してください。")
}

func TestRolePermissionMatrixRequestSchema(t *testing.T) {
	c, _, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{RegisterRolesResource: true, ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User-ID") }})
		p.Register(&asaka.Resource{Slug: "late", Table: "p4_customers", Label: "Late", Group: "Work", NavigationSort: -10})
		p.WithLabelTranslations("ja", map[string]string{"Late": "後から", "Work": "業務"})
	})
	c = c.WithoutRedirects().WithHeader("X-User-ID", "super_admin").WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
	for _, path := range []string{"/admin/roles", "/admin/roles/create", fmt.Sprintf("/admin/roles/%d/edit", roles["editor"]), fmt.Sprintf("/admin/roles/%d", roles["editor"])} {
		body := c.WithCookie("asaka_lang", "ja").Get(path).AssertOK().Body
		var page struct {
			Props struct {
				Resource asaka.ResourceSchema `json:"resource"`
				Schema   asaka.ResourceSchema `json:"schema"`
			} `json:"props"`
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			t.Fatal(err)
		}
		schema := page.Props.Resource
		if path == "/admin/roles" {
			schema = page.Props.Schema
		}
		var checkEntries func([]asaka.InfolistNode) bool
		checkEntries = func(nodes []asaka.InfolistNode) bool {
			for _, node := range nodes {
				if node.Entry != nil && node.Entry.Name == "permissions_json" {
					return node.Entry.Type == "permission_matrix" && len(node.Entry.Options) == 3
				}
				if checkEntries(node.Children) {
					return true
				}
			}
			return false
		}
		if !checkEntries(schema.InfolistSchema) {
			t.Fatalf("permission infolist missing at %s", path)
		}
		found := false
		for _, f := range schema.Fields {
			if f.Name != "permissions_json" {
				continue
			}
			found = true
			if f.Type != "permission_matrix" || !f.SpanFull {
				t.Fatalf("unexpected field: %+v", f)
			}
			if len(f.Options) != 3 || f.Options[0].Value != "late" || f.Options[0].Label != "後から" || f.Options[0].Group != "業務" {
				t.Fatalf("unexpected rows: %+v", f.Options)
			}
			slugs := map[string]bool{}
			for _, option := range f.Options {
				slugs[option.Value] = true
			}
			if !slugs["users"] || !slugs["roles"] {
				t.Fatalf("missing rows: %+v", slugs)
			}
		}
		if !found {
			t.Fatalf("permission field missing at %s", path)
		}
	}
}

func TestRolePermissionMatrixSystemAbilities(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{RegisterRolesResource: true, ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User-ID") }})
		p.WithSystemPages(asaka.SystemPages{FailedJobs: true, Authorize: func(*web.Request, string) bool { return true }, AcrossTenants: true})
	})
	c = c.WithoutRedirects().WithHeader("X-User-ID", "super_admin")
	path := fmt.Sprintf("/admin/roles/%d", roles["editor"])
	ok := `{"system.jobs":{"view":true,"retry":true,"forget":true}}`
	c.PutJSON(path, map[string]any{"name": "editor", "label": "Editor", "permissions_json": ok}).AssertStatus(302)
	var stored string
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT permissions_json FROM asaka_roles WHERE id = $1`, roles["editor"]).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != ok {
		t.Fatalf("stored %q, want %q", stored, ok)
	}
	c.PutJSON(path, map[string]any{"name": "editor", "label": "Editor", "permissions_json": `{"system.jobs":{"cancel":true}}`}).
		AssertUnprocessable().AssertJSONPath("errors.permissions_json", `Unknown ability "cancel" for "system.jobs". Use view, retry, forget, payload or *.`)
	c.PutJSON(path, map[string]any{"name": "editor", "label": "Editor", "permissions_json": `{"orders":{"retry":true}}`}).
		AssertUnprocessable().AssertJSONPath("errors.permissions_json", `Unknown ability "retry" for "orders". Use view, create, update, delete or *.`)

	body := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(path + "/edit").AssertOK().Body
	var page struct {
		Props struct {
			Resource asaka.ResourceSchema `json:"resource"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	for _, f := range page.Props.Resource.Fields {
		if f.Name != "permissions_json" {
			continue
		}
		for _, o := range f.Options {
			if o.Value == "system.jobs" && o.Group == "System" {
				return
			}
		}
		t.Fatalf("system.jobs row missing: %+v", f.Options)
	}
	t.Fatal("permissions_json field missing")
}
