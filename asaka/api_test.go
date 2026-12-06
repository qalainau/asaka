package asaka_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func apiClient(t *testing.T, mutate ...func(*asaka.Panel)) *laraveltest.Client {
	t.Helper()
	dsn := "sqlite://" + t.TempDir() + "/api.sqlite"
	rsSchema(t, "sqlite", dsn)
	raw, err := db.Open(db.Config{URL: dsn}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.ExecContext(context.Background(), `ALTER TABLE rs_docs ADD COLUMN password TEXT`)
	_ = raw.Close()
	if err != nil {
		t.Fatal(err)
	}
	res := rsDocResource("docs", asaka.Abilities[RsDoc, RsUser]{Scope: rsOwned}, &rsRun{})
	res.API = true
	res.Columns = append(res.Columns, asaka.TextColumn("owner_id", "Owner").VisibleFor(func(*web.Request) bool { return false }))
	res.Fields = append(res.Fields, asaka.HiddenInput("tenant_id"), asaka.PasswordInput("password", "Password"))
	res.BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithForm(asaka.TextInput("note", "Note").MakeRequired().Node()).WithEach(func(context.Context, map[string]any, map[string]any) error { return nil }), asaka.NewAction("private", "Private").WithRun(func(context.Context, []int64) (string, error) { return "", nil })}
	p := asaka.New("API", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).WithAPI(asaka.APIConfig{Guard: auth.Via(func(r *web.Request) (*RsUser, error) {
		if r.BearerToken() == "test" {
			return &RsUser{ID: 1}, nil
		}
		return nil, nil
	}), PerMinute: 1000}).WithTenancy("tenant_id", asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
		return []asaka.TenantOption{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}}, nil
	}}).Register(res, &asaka.Resource{Slug: "private", Table: "rs_docs"})
	for _, m := range mutate {
		m(p)
	}
	return laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
}

func TestAPIExposureAndGuard(t *testing.T) {
	c := apiClient(t)
	c.Get("/api/admin/docs").AssertStatus(401)
	apiHeaders(c, map[string]string{"Cookie": "laravel_session=panel-only"}).Get("/api/admin/docs").AssertStatus(401)
	apiHeaders(c, map[string]string{"Authorization": "Bearer test"}).Get("/api/admin/private").AssertStatus(404)
	apiHeaders(c, map[string]string{"Authorization": "Bearer test"}).PostJSON("/api/admin/docs/actions/private", map[string]any{}).AssertStatus(404)
	apiHeaders(c, map[string]string{"Authorization": "Bearer test", "X-Asaka-Tenant": "99"}).Get("/api/admin/docs").AssertStatus(403)
	apiHeaders(c, map[string]string{"Authorization": "Bearer test"}).Get("/api/admin/").AssertStatus(200).AssertSee("touch").AssertDontSee("password").AssertDontSee("owner_id").AssertDontSee("private")
}

func TestAPIReadAndAction(t *testing.T) {
	c := apiClient(t)
	_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id,title,owner_id,amount,tenant_id,created_at,updated_at) VALUES (1,'Alpha',1,10,1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),(2,'Other owner',2,20,1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),(3,'Other tenant',1,30,2,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"Authorization": "Bearer test"}
	apiHeaders(c, h).Get("/api/admin/docs").AssertStatus(200).AssertSee("Alpha").AssertDontSee("Other owner").AssertDontSee("Other tenant").AssertDontSee("owner_id").AssertDontSee("password")
	apiHeaders(c, h).Get("/api/admin/docs/1").AssertStatus(200).AssertSee("Alpha")
	apiHeaders(c, h).Get("/api/admin/docs/2").AssertStatus(404)
	apiHeaders(c, h).Get("/api/admin/docs/3").AssertStatus(404)
	apiHeaders(c, map[string]string{"Authorization": "Bearer test", "X-Asaka-Tenant": "2"}).Get("/api/admin/docs/3").AssertStatus(200)
	apiHeaders(c, h).PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(422).AssertSee("note")
	apiHeaders(c, h).PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1, 2, 3}, "data": map[string]any{"note": "OK"}}).AssertStatus(200).AssertSee("done").AssertSee("skipped").AssertDontSee("Other owner")
}

func TestAPIRateLimit(t *testing.T) {
	c := apiClient(t, func(p *asaka.Panel) {
		p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 42}, nil }), PerMinute: 1})
	})
	c.Get("/api/admin/").AssertStatus(200)
	c.Get("/api/admin/").AssertStatus(429)
}

func TestActionInput(t *testing.T) {
	type input struct {
		Note  string `json:"note"`
		Count int    `json:"count"`
	}
	var got input
	a := asaka.ActionInput(asaka.NewAction("typed", "Typed"), func(_ context.Context, _ []int64, v input) (string, error) { got = v; return "", nil })
	raw := map[string]any{}
	_ = json.Unmarshal([]byte(`{"note":"hello","count":3}`), &raw)
	if _, err := a.RunWithForm(context.Background(), nil, raw); err != nil || got.Note != "hello" || got.Count != 3 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestAPIListPaging(t *testing.T) {
	c := apiClient(t)
	for i := 1; i <= 105; i++ {
		_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id,title,owner_id,amount,tenant_id,created_at,updated_at) VALUES (?, ?,1,?,1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, i, fmt.Sprintf("Doc %03d", i), i)
		if err != nil {
			t.Fatal(err)
		}
	}
	apiHeaders(c, map[string]string{"Authorization": "Bearer test"}).Get("/api/admin/docs?limit=1000").AssertStatus(200).AssertSee(`"per_page":100`).AssertDontSee("Doc 001")
	apiHeaders(c, map[string]string{"Authorization": "Bearer test"}).Get("/api/admin/docs?search=Doc%20001").AssertStatus(200).AssertSee("Doc 001").AssertDontSee("Doc 002")
}

func apiHeaders(c *laraveltest.Client, h map[string]string) *laraveltest.Client {
	for k, v := range h {
		c = c.WithHeader(k, v)
	}
	return c
}

func TestAPIStartupRequiresGuard(t *testing.T) {
	p := asaka.New("Bad", "/admin").WithoutAuth().WithAPI(asaka.APIConfig{})
	_, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "guard") {
		t.Fatalf("expected guard error, got %v", err)
	}
}

func TestAPIPanelOff(t *testing.T) {
	p := asaka.New("Off", "/admin").WithoutAuth().Register(&asaka.Resource{Slug: "docs", Table: "rs_docs", API: true})
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{asaka.Package(p)}})
	c.Get("/api/admin/docs").AssertStatus(404)
	c.PostJSON("/api/admin/docs/actions/touch", nil).AssertStatus(404)
}

func TestAPIActionRefusalsAndNoSession(t *testing.T) {
	for _, refusal := range []string{"authorize", "visible", "policy", "record", "disabled"} {
		t.Run(refusal, func(t *testing.T) {
			c := apiClient(t, func(p *asaka.Panel) {
				res := p.Resources[0]
				a := &res.BulkActions[0]
				a.Each = func(ctx context.Context, _ map[string]any, _ map[string]any) error {
					if ctx.(*web.Request).HasSession() {
						t.Error("API action has a session")
					}
					t.Error("refused action ran")
					return nil
				}
				switch refusal {
				case "authorize":
					a.Authorize = func(*web.Request, map[string]any) bool { return false }
				case "visible":
					a.Visible = func(map[string]any) bool { return false }
				case "disabled":
					a.Disabled = func(map[string]any) bool { return true }
				case "policy":
					res.Policy.CanUpdate = func(*web.Request) bool { return false }
				case "record":
					res.Policy.CanUpdateRecord = func(*web.Request, map[string]any) bool { return false }
				}
			})
			apiSeed(t, c, 1, "Alpha")
			response := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}, "data": map[string]any{"note": "OK"}}).AssertStatus(200).AssertHeaderMissing("Set-Cookie").JSON[map[string]any]()
			if response["rejected"] != float64(1) || response["done"] != float64(0) {
				t.Fatalf("bad result: %+v", response)
			}
			entries := response["entries"].([]any)
			entry := entries[0].(map[string]any)
			if entry["status"] != "rejected" || entry["reason"] == nil || entry["code"] != "forbidden" {
				t.Fatalf("bad entry: %+v", entry)
			}
		})
	}
}

func apiSeed(t *testing.T, c *laraveltest.Client, id int, title string) {
	t.Helper()
	_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id,title,owner_id,amount,tenant_id,created_at,updated_at) VALUES (?, ?,1,10,1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, title)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAPICursorFiltersDescribeAndTypes(t *testing.T) {
	c := apiClient(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Columns = append(r.Columns, asaka.DateColumn("created_at", "Created"))
		r.Filters = []asaka.Filter{asaka.NumberRangeFilter("amount", "Amount")}
	})
	apiSeed(t, c, 1, "Alpha")
	apiSeed(t, c, 2, "Beta")
	apiSeed(t, c, 3, "Gamma")
	first := c.WithToken("test").Get("/api/admin/docs?pagination=cursor&limit=1&sort=title&dir=asc").AssertStatus(200).JSON[map[string]any]()
	row := first["data"].([]any)[0].(map[string]any)
	if row["title"] != "Alpha" {
		t.Fatalf("%+v", row)
	}
	if _, err := time.Parse(time.RFC3339, row["created_at"].(string)); err != nil {
		t.Fatal(err)
	}
	money := row["amount"].(map[string]any)
	if money["amount"] != float64(10) || money["currency"] != "USD" {
		t.Fatalf("%+v", money)
	}
	cursor := first["meta"].(map[string]any)["next_cursor"].(string)
	c.WithToken("test").Get("/api/admin/docs?pagination=cursor&limit=1&sort=title&dir=asc&cursor=" + url.QueryEscape(cursor)).AssertStatus(200).AssertSee("Beta").AssertDontSee("Alpha").AssertDontSee("Gamma")
	c.WithToken("test").Get("/api/admin/docs?page=2&limit=1&sort=title&dir=asc").AssertStatus(200).AssertSee("Beta").AssertDontSee("Alpha")
	c.WithToken("test").Get("/api/admin/docs?filter_amount_min=11").AssertStatus(200).AssertDontSee("Alpha")
	describe := c.WithToken("test").Get("/api/admin/").AssertStatus(200).JSON[map[string]any]()
	resources := describe["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("%+v", resources)
	}
	resource := resources[0].(map[string]any)
	actions := resource["actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["name"] != "touch" {
		t.Fatalf("%+v", actions)
	}
	for _, v := range resource["fields"].([]any) {
		f := v.(map[string]any)
		if f["name"] == "password" || f["name"] == "owner_id" || f["name"] == "tenant_id" {
			t.Fatalf("hidden field: %+v", f)
		}
	}
}

func TestAPITypedInputMatchesUI(t *testing.T) {
	type input struct {
		Note    string `json:"note"`
		Count   int    `json:"count"`
		Enabled bool   `json:"enabled"`
	}
	var got []input
	var sessions []bool
	c := apiClient(t, func(p *asaka.Panel) {
		p.Resources[0].BulkActions = []asaka.Action{asaka.ActionInput(asaka.NewAction("typed", "Typed").WithAPI().WithForm(asaka.TextInput("note", "Note").MakeRequired().Node(), asaka.NumberInput("count", "Count").Node(), asaka.ToggleInput("enabled", "Enabled").Node()), func(ctx context.Context, ids []int64, v input) (string, error) {
			got = append(got, v)
			sessions = append(sessions, ctx.(*web.Request).HasSession())
			if len(ids) != 1 || ids[0] != 1 {
				t.Fatalf("bad ids: %v", ids)
			}
			return "OK", nil
		})}
	})
	apiSeed(t, c, 1, "Alpha")
	body := map[string]any{"ids": []int{1}, "data": map[string]any{"note": " hello ", "count": "3", "enabled": true}}
	c.ActingAs(&RsUser{ID: 1}).WithoutRedirects().PostJSON("/admin/docs/actions/typed", body).AssertStatus(302)
	c.WithToken("test").PostJSON("/api/admin/docs/actions/typed", body).AssertStatus(200).AssertHeaderMissing("Set-Cookie").AssertHeaderMissing("Location")
	if len(got) != 2 || got[0] != got[1] || got[0] != (input{"hello", 3, true}) {
		t.Fatalf("typed inputs: %+v", got)
	}
	if len(sessions) != 2 || !sessions[0] || sessions[1] {
		t.Fatalf("sessions UI/API: %v", sessions)
	}
}

func TestAPIHeaderAction(t *testing.T) {
	calls := 0
	c := apiClient(t, func(p *asaka.Panel) {
		p.Resources[0].HeaderActions = []asaka.Action{asaka.NewAction("header", "Header").WithAPI().WithRun(func(ctx context.Context, ids []int64) (string, error) {
			calls++
			if len(ids) != 0 || ctx.(*web.Request).HasSession() {
				t.Error("header trusted ids or touched a session")
			}
			return "OK", nil
		})}
	})
	c.WithToken("test").PostJSON("/api/admin/docs/actions/header", map[string]any{"ids": []int{999}, "tenant_id": 999, "data": map[string]any{}}).AssertStatus(200).AssertHeaderMissing("Set-Cookie")
	if calls != 1 {
		t.Fatalf("calls %d", calls)
	}
}

func TestAPICookieDoesNotAuthenticate(t *testing.T) {
	p := asaka.New("Session", "/session").WithoutAuth().WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*AcUser, error) { return nil, nil })}).Register(&asaka.Resource{Slug: "docs", Table: "rs_docs", API: true})
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[AcUser]{}) }, Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/login-test", func(r *web.Request) *web.Response {
			if err := auth.Login(r, &AcUser{ID: 1, Password: "test-password"}, false); err != nil {
				return web.Fail(err)
			}
			return web.JSON(map[string]any{"user": auth.ID(r)})
		})
	}}}, laraveltest.Env(map[string]string{"APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	c.Get("/login-test").AssertStatus(200).AssertSee(`"user":"1"`)
	c.Get("/api/session/docs").AssertStatus(401).AssertHeaderContains("Content-Type", "application/json")
	c.PostJSON("/api/session/docs/actions/nope", nil).AssertStatus(401)
}
