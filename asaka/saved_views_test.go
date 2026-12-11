package asaka_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func savedViewsClient(t *testing.T, changes ...func(*asaka.Panel)) *laraveltest.Client {
	return mcpClient(t, func(p *asaka.Panel) {
		p.Tenancy = nil
		p.TenantColumn = ""
		p.Resources[0].Policy = asaka.Policy{}
		p.WithSavedViews(asaka.SavedViewsConfig{Enabled: true, Owner: func(r *web.Request) string { return r.Header.Get("X-View-Owner") }})
		for _, change := range changes {
			change(p)
		}
	})
}
func viewInput(name string, shared, defaultView bool) map[string]any {
	return map[string]any{"name": name, "shared": shared, "is_default": defaultView, "query": map[string]string{"search": "Alpha"}, "hidden_columns": []string{}}
}
func viewPath(v map[string]any) string { return fmt.Sprintf("/admin/docs/views/%.0f", v["id"]) }

func TestSavedViewsCRUDSharingAndOwner(t *testing.T) {
	c := savedViewsClient(t).WithHeader("X-View-Owner", "alice")
	private := c.PostJSON("/admin/docs/views", viewInput(" Z private ", false, false)).AssertStatus(201).JSON[map[string]any]()
	shared := c.PostJSON("/admin/docs/views", viewInput("A shared", true, false)).AssertStatus(201).JSON[map[string]any]()
	if private["name"] != "Z private" || private["mine"] != true {
		t.Fatal(private)
	}
	bob := c.WithHeader("X-View-Owner", "bob")
	own := bob.PostJSON("/admin/docs/views", viewInput("Z own", false, false)).AssertStatus(201).JSON[map[string]any]()
	views := bob.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any]()
	if len(views) != 2 || views[0]["id"] != own["id"] || views[1]["id"] != shared["id"] || views[1]["mine"] != false {
		t.Fatal(views)
	}
	bob.PutJSON(viewPath(shared), viewInput("Taken", false, false)).AssertStatus(403)
	bob.Delete(viewPath(shared)).AssertStatus(403)
	bob.PutJSON(viewPath(private), viewInput("Private taken", false, false)).AssertStatus(403)
	bob.Delete(viewPath(private)).AssertStatus(403)
	c.WithHeader("X-View-Owner", "alice").PutJSON(viewPath(shared), viewInput("Renamed", false, false)).AssertOK().AssertSee("Renamed")
	if views := bob.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 1 {
		t.Fatal(views)
	}
	c.WithHeader("X-View-Owner", "alice").Delete(viewPath(private)).AssertStatus(204)
	c.WithHeader("X-View-Owner", "alice").Delete(viewPath(private)).AssertStatus(404)
}

func TestSavedViewsValidationAndLimit(t *testing.T) {
	c := savedViewsClient(t)
	for _, name := range []string{"", " \t\n", strings.Repeat("界", 101)} {
		c.PostJSON("/admin/docs/views", viewInput(name, false, false)).AssertStatus(422).AssertSee("name")
	}
	v := c.PostJSON("/admin/docs/views", viewInput(strings.Repeat("界", 100), false, false)).AssertStatus(201).JSON[map[string]any]()
	c.PostJSON("/admin/docs/views", viewInput(strings.Repeat("界", 100), false, false)).AssertStatus(422).AssertSee("name")
	c.PutJSON(viewPath(v), viewInput(strings.Repeat("界", 100), false, false)).AssertOK()
	c.PutJSON(viewPath(v), viewInput(" ", false, false)).AssertStatus(422)
	for i := 1; i < 50; i++ {
		c.PostJSON("/admin/docs/views", viewInput(fmt.Sprintf("View %02d", i), false, false)).AssertStatus(201)
	}
	c.PostJSON("/admin/docs/views", viewInput("Too many", false, false)).AssertStatus(422)
	c.PutJSON(viewPath(v), viewInput("Updated at limit", false, false)).AssertOK()
	c.WithHeader("X-View-Owner", "other").PostJSON("/admin/docs/views", viewInput("Too many", false, false)).AssertStatus(201)
}

func TestSavedViewsDefaultAndIndexProps(t *testing.T) {
	c := savedViewsClient(t).WithHeader("X-View-Owner", "alice")
	first := c.PostJSON("/admin/docs/views", viewInput("First", false, true)).AssertStatus(201).JSON[map[string]any]()
	second := c.PostJSON("/admin/docs/views", viewInput("Second", false, true)).AssertStatus(201).JSON[map[string]any]()
	check := func(want any) {
		t.Helper()
		views := c.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any]()
		count := 0
		for _, v := range views {
			if v["mine"] != true && v["is_default"] == true {
				t.Fatalf("another user's default must not show: %v", views)
			}
			if v["mine"] == true && v["is_default"] == true {
				count++
				if v["id"] != want {
					t.Fatal(views)
				}
			}
		}
		if count != 1 {
			t.Fatal(views)
		}
	}
	check(second["id"])
	first = c.PutJSON(viewPath(first), viewInput("First", false, true)).AssertOK().JSON[map[string]any]()
	check(first["id"])
	c.WithoutRedirects().Get("/admin/docs").AssertStatus(302).AssertRedirect(first["url"].(string))
	c.WithToken("test").WithoutRedirects().Get("/api/admin/docs").AssertOK()
	page := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
	props := page.Get(first["url"].(string)).AssertOK().JSON[map[string]any]()["props"].(map[string]any)
	if props["active_view"].(map[string]any)["id"] != first["id"] || len(props["saved_views"].([]any)) != 2 {
		t.Fatal(props)
	}
	for _, suffix := range []string{"?page=1", "?search=", "?view=999999"} {
		props := page.Get("/admin/docs" + suffix).AssertOK().JSON[map[string]any]()["props"].(map[string]any)
		if props["active_view"] != nil {
			t.Fatal(props["active_view"])
		}
	}
	page.WithHeader("X-View-Owner", "bob").WithoutRedirects().Get("/admin/docs").AssertOK()
	bobDefault := c.WithHeader("X-View-Owner", "bob").PostJSON("/admin/docs/views", viewInput("Bob default", true, true)).AssertStatus(201).JSON[map[string]any]()
	check(first["id"])
	c.WithoutRedirects().Get("/admin/docs").AssertStatus(302).AssertRedirect(first["url"].(string))
	c.WithHeader("X-View-Owner", "bob").WithoutRedirects().Get("/admin/docs").AssertStatus(302).AssertRedirect(bobDefault["url"].(string))
}

func TestSavedViewsSanitizeResourceState(t *testing.T) {
	c := savedViewsClient(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Columns = []asaka.Column{asaka.TextColumn("title", "Title").MakeSortable(), asaka.TextColumn("amount", "Amount").MakeToggleable()}
		r.Filters = []asaka.Filter{{Name: "owner_id", Type: "select"}, {Name: "created_at", Type: "date_range"}, {Name: "amount", Type: "number_range"}, asaka.QueryBuilderFilter("rules", "Rules", asaka.TextConstraint("title", "Title"))}
		r.Tabs = []asaka.TableTab{{Key: "open", Label: "Open"}}
		r.Groups = []asaka.TableGroup{{Column: "owner_id", Label: "Owner"}}
	})
	input := viewInput("Filtered", false, false)
	query := map[string]string{"search": "a&b", "sort": "title", "dir": "desc", "group": "owner_id", "tab": "open", "per_page": "100", "page": "9", "cursor": "old", "view": "123", "evil": "bad", "filter_missing": "bad", "filter_owner_id": "1", "filter_created_at_from": "2026-01-01", "filter_created_at_to": "2026-12-31", "filter_amount_min": "1", "filter_amount_max": "99", "filter_rules": `{"rules":[{"field":"title","op":"contains","value":"Alpha"}]}`}
	input["query"], input["hidden_columns"] = query, []string{"amount", "title", "unknown", "amount"}
	v := c.PostJSON("/admin/docs/views", input).AssertStatus(201).JSON[map[string]any]()
	saved := v["query"].(map[string]any)
	for _, key := range []string{"page", "cursor", "view", "evil", "filter_missing"} {
		if _, ok := saved[key]; ok {
			t.Fatal(saved)
		}
	}
	for _, key := range []string{"search", "sort", "dir", "group", "tab", "per_page", "filter_owner_id", "filter_created_at_from", "filter_created_at_to", "filter_amount_min", "filter_amount_max", "filter_rules"} {
		if saved[key] != query[key] {
			t.Fatal(key, saved)
		}
	}
	hidden := v["hidden_columns"].([]any)
	if len(hidden) != 1 || hidden[0] != "amount" || !strings.Contains(v["url"].(string), "search=a%26b") {
		t.Fatal(v)
	}
	query["sort"], query["tab"], query["group"] = "missing", "missing", "missing"
	v = c.PutJSON(viewPath(v), input).AssertOK().JSON[map[string]any]()
	for _, key := range []string{"sort", "tab", "group"} {
		if _, ok := v["query"].(map[string]any)[key]; ok {
			t.Fatal(v)
		}
	}
}

func TestSavedViewsTenantIsolation(t *testing.T) {
	c := savedViewsClient(t, func(p *asaka.Panel) {
		p.TenantColumn = "tenant_id"
		p.TenantResolver = func(ctx context.Context) (any, bool) {
			if r, ok := ctx.(*web.Request); ok && r.Header.Get("X-Tenant") != "" {
				return r.Header.Get("X-Tenant"), true
			}
			return nil, false
		}
	}).WithHeader("X-View-Owner", "alice").WithHeader("X-Tenant", "one")
	v := c.PostJSON("/admin/docs/views", viewInput("Shared", true, true)).AssertStatus(201).JSON[map[string]any]()
	other := c.WithHeader("X-Tenant", "two")
	if views := other.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 0 {
		t.Fatal(views)
	}
	other.PutJSON(viewPath(v), viewInput("Changed", true, true)).AssertStatus(404)
	other.Delete(viewPath(v)).AssertStatus(404)
	other.PostJSON("/admin/docs/views", viewInput("Shared", false, true)).AssertStatus(201)
	unknown := c.WithHeader("X-Tenant", "")
	if views := unknown.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 0 {
		t.Fatal(views)
	}
	unknown.PostJSON("/admin/docs/views", viewInput("Missing tenant", false, false)).AssertStatus(403)
}

func TestSavedViewsAuthorizationAndDisabled(t *testing.T) {
	c := savedViewsClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{CanView: func(*web.Request) bool { return false }}
	})
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		request, _ := http.NewRequest(method, "/admin/docs/views", strings.NewReader(`{"name":"x"}`))
		if method == "PUT" || method == "DELETE" {
			request.URL.Path += "/1"
		}
		request.Header.Set("Content-Type", "application/json")
		c.Do(request).AssertStatus(403)
	}
	off := savedViewsClient(t, func(p *asaka.Panel) { p.WithSavedViews(asaka.SavedViewsConfig{}) })
	off.Get("/admin/docs/views").AssertStatus(404)
	// Without /views registered, POST /admin/docs/views matches /{id} (GET/PUT/DELETE only).
	off.PostJSON("/admin/docs/views", viewInput("Disabled", false, false)).AssertStatus(http.StatusMethodNotAllowed)
	off.PutJSON("/admin/docs/views/1", viewInput("Disabled", false, false)).AssertStatus(404)
	off.Delete("/admin/docs/views/1").AssertStatus(404)
	off.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs").AssertOK().AssertDontSee(`"saved_views"`).AssertDontSee(`"active_view"`)
	denied := savedViewsClient(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{Enabled: true, ResolveUserID: func(*web.Request) string { return "no-role" }})
	})
	denied.Get("/admin/docs/views").AssertStatus(403)
	denied.PostJSON("/admin/docs/views", viewInput("Forbidden", false, false)).AssertStatus(403)
}

func TestSavedViewsOwnerResolverAndAnonymous(t *testing.T) {
	// An app guard's framework identity is also the job owner, without Owner.
	c := savedViewsClient(t, func(p *asaka.Panel) { p.WithSavedViews(asaka.SavedViewsConfig{Enabled: true}) })
	alice := c.ActingAs(&RsUser{ID: 1})
	v := alice.PostJSON("/admin/docs/views", viewInput("Owned", false, false)).AssertStatus(201).JSON[map[string]any]()
	bob := c.ActingAs(&RsUser{ID: 2})
	if views := bob.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 0 {
		t.Fatal(views)
	}
	alice.Delete(viewPath(v)).AssertStatus(204)
	anonymous := savedViewsClient(t)
	anonymous.PostJSON("/admin/docs/views", viewInput("Anonymous", false, false)).AssertStatus(201)
	if views := anonymous.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 1 || views[0]["mine"] != true {
		t.Fatal(views)
	}
	// All notifications may go to a common recipient; the override keeps views apart.
	distinct := savedViewsClient(t, func(p *asaka.Panel) { p.WithNotificationRecipient(func(*web.Request) string { return "everyone" }) })
	distinct.WithHeader("X-View-Owner", "alice").PostJSON("/admin/docs/views", viewInput("Private", false, false)).AssertStatus(201)
	if views := distinct.WithHeader("X-View-Owner", "bob").Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 0 {
		t.Fatal(views)
	}
}

func TestSavedViewsAccountWithEmptyOwner(t *testing.T) {
	res := rsDocResource("docs", asaka.Abilities[RsDoc, RsUser]{}, &rsRun{})
	res.Policy = asaka.Policy{}
	p := asaka.New("Auth", "/admin").WithDialect(asaka.DialectSQLite).
		WithAuth(asaka.AuthConfig{Enabled: true, LoadUser: func(context.Context, int64) (*asaka.AuthUser, error) {
			return &asaka.AuthUser{ID: 1, Name: "User"}, nil
		}}).
		WithSavedViews(asaka.SavedViewsConfig{Enabled: true, Owner: func(r *web.Request) string { return r.Header.Get("X-View-Owner") }}).
		Register(res)
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
	}}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:", "SESSION_DRIVER": "memory", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	// Log in to the legacy panel account guard while the view resolver is empty.
	c = c.WithSession(map[string]any{"asaka_auth_uid_admin": int64(1)})
	v := c.WithHeader("X-View-Owner", "alice").PostJSON("/admin/docs/views", viewInput("Shared", true, false)).AssertStatus(201).JSON[map[string]any]()
	c.PostJSON("/admin/docs/views", viewInput("Refused", false, false)).AssertStatus(403)
	c.PutJSON(viewPath(v), viewInput("Refused", false, false)).AssertStatus(403)
	c.Delete(viewPath(v)).AssertStatus(403)
	if views := c.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 0 {
		t.Fatal(views)
	}
}

func TestSavedViewsRuntimeAndMigrationAgree(t *testing.T) {
	c := savedViewsClient(t)
	c.PostJSON("/admin/docs/views", viewInput("Before migration", false, false)).AssertStatus(201)
	c.Command("migrate").AssertSuccessful()
	if views := c.Get("/admin/docs/views").AssertOK().JSON[[]map[string]any](); len(views) != 1 || views[0]["name"] != "Before migration" {
		t.Fatal(views)
	}
	c.PostJSON("/admin/private/views", viewInput("Before migration", false, true)).AssertStatus(201)
}
