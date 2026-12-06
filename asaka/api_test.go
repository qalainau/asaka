package asaka_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"
	"reflect"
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
	return laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
	}}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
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
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}))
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
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[AcUser]{}) }, Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/login-test", func(r *web.Request) *web.Response {
			if err := auth.Login(r, &AcUser{ID: 1, Password: "test-password"}, false); err != nil {
				return web.Fail(err)
			}
			return web.JSON(map[string]any{"user": auth.ID(r)})
		})
	}}}, laraveltest.Env(map[string]string{"APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}), laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}))
	c.Get("/login-test").AssertStatus(200).AssertSee(`"user":"1"`)
	c.Get("/api/session/docs").AssertStatus(401).AssertHeaderContains("Content-Type", "application/json")
	c.PostJSON("/api/session/docs/actions/nope", nil).AssertStatus(401)
}

// Regression cases ported from the v0.30 review reproductions.
func TestAPIReviewPanelGate(t *testing.T) {
	for _, kind := range []string{"forbidden", "redirect", "accounts"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "accounts" {
				c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
					asaka.WithAccounts(p, asaka.Accounts[AcUser]{RequireVerifiedEmail: true})
					p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*AcUser, error) { return &AcUser{ID: 1}, nil })})
				})
				c.Get("/api/accounts/").AssertStatus(403).AssertHeaderContains("Content-Type", "application/json")
				return
			}
			c := apiClient(t, func(p *asaka.Panel) {
				p.WithAuthGuard(func(*web.Request) *web.Response {
					if kind == "redirect" {
						return web.Redirect("/login")
					}
					return web.Abort(403)
				})
			})
			c.WithToken("test").Get("/api/admin/").AssertStatus(403).AssertHeaderContains("Content-Type", "application/json")
		})
	}
}

func TestAPIReviewHiddenBulkLabel(t *testing.T) {
	for _, endpoint := range []string{"/api/admin/docs/actions/touch", "/admin/docs/actions/touch"} {
		t.Run(endpoint, func(t *testing.T) {
			c := apiClient(t, func(p *asaka.Panel) {
				p.Resources[0].Policy.CanViewRecord = func(*web.Request, map[string]any) bool { return false }
			})
			apiSeed(t, c, 1, "TOP-SECRET-NAME")
			r := c.ActingAs(&RsUser{ID: 1}).WithToken("test").WithoutRedirects().PostJSON(endpoint, map[string]any{"ids": []int{1}, "data": map[string]any{"note": "OK"}})
			if strings.HasPrefix(endpoint, "/api/") {
				r.AssertStatus(200).AssertDontSee("TOP-SECRET-NAME").AssertDontSee(`"label":`).AssertSee(`"skipped":1`).AssertSee(`"code":"not_found"`)
			} else {
				r.AssertStatus(302)
				c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs").AssertStatus(200).AssertSee("TOP-SECRET-NAME").AssertSee(`"done":1`).AssertSee(`"skipped":0`)
			}
		})
	}
}

func TestAPIReviewCallbackShape(t *testing.T) {
	var seen []string
	c := apiClient(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Columns = append(r.Columns, asaka.TextColumn("price", "Price"), asaka.DateColumn("created_at", "Created"))
		r.Policy.CanUpdateRecord = func(_ *web.Request, rec map[string]any) bool {
			seen = append(seen, rec["price"].(string)+":"+rec["created_at"].(string))
			return true
		}
		r.BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithVisible(func(rec map[string]any) bool {
			price := rec["price"].(string)
			date := rec["created_at"].(string)
			return price == "12.50" && !strings.Contains(date, "T")
		}).WithEach(func(context.Context, map[string]any, map[string]any) error { return nil })}
	})
	_, err := db.From(c.Context()).ExecContext(c.Context(), `ALTER TABLE rs_docs ADD price TEXT`)
	if err != nil {
		t.Fatal(err)
	}
	apiSeed(t, c, 1, "Alpha")
	_, err = db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET price='12.50' WHERE id=1`)
	if err != nil {
		t.Fatal(err)
	}
	c.ActingAs(&RsUser{ID: 1}).WithoutRedirects().PostJSON("/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(302)
	c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(200).AssertSee(`"done":1`)
	if len(seen) != 2 || seen[0] != seen[1] {
		t.Fatalf("UI/API callback rows differ: %v", seen)
	}
}

func TestAPIReviewTypedInputErrors(t *testing.T) {
	type input struct {
		Count int `json:"count"`
	}
	for _, header := range []bool{true, false} {
		t.Run(fmt.Sprint(header), func(t *testing.T) {
			c := apiClient(t, func(p *asaka.Panel) {
				a := asaka.ActionInput(asaka.NewAction("typed", "Typed").WithAPI().WithForm(asaka.TextInput("count", "Count").Node()), func(context.Context, []int64, input) (string, error) { t.Error("invalid input ran"); return "", nil })
				if header {
					p.Resources[0].HeaderActions = []asaka.Action{a}
				} else {
					p.Resources[0].BulkActions = []asaka.Action{a}
				}
			})
			apiSeed(t, c, 1, "Alpha")
			for _, prefix := range []string{"/admin", "/api/admin"} {
				c.ActingAs(&RsUser{ID: 1}).WithToken("test").PostJSON(prefix+"/docs/actions/typed", map[string]any{"ids": []int{1}, "data": map[string]any{"count": "x"}}).AssertStatus(422).AssertSee(`"count"`)
			}
		})
	}
	p := asaka.New("Bad", "/admin").WithoutAuth().WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return nil, nil })}).Register(&asaka.Resource{Slug: "docs", Table: "rs_docs", API: true, HeaderActions: []asaka.Action{asaka.ActionInput(asaka.NewAction("typed", "Typed").WithAPI(), func(context.Context, []int64, input) (string, error) { return "", nil })}})
	_, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "Form") {
		t.Fatalf("expected missing Form startup error, got %v", err)
	}
}

func TestAPIReviewHugePage(t *testing.T) {
	c := apiClient(t)
	c.WithToken("test").Get("/api/admin/docs?page=922337203685477580&limit=100").AssertStatus(422)
	c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs?page=922337203685477580&limit=100").AssertStatus(200).AssertSee(`"current_page":1000000`)
}

func TestAPIReviewDescribePolicy(t *testing.T) {
	for _, denial := range []string{"policy", "authorize", "visible", "disabled"} {
		t.Run(denial, func(t *testing.T) {
			c := apiClient(t, func(p *asaka.Panel) {
				a := asaka.NewAction("restricted-header", "Restricted").WithAPI().WithRun(func(context.Context, []int64) (string, error) { t.Error("refused header ran"); return "", nil })
				switch denial {
				case "policy":
					p.Resources[0].Policy.CanUpdate = func(*web.Request) bool { return false }
				case "authorize":
					a.Authorize = func(*web.Request, map[string]any) bool { return false }
				case "visible":
					a.Visible = func(map[string]any) bool { return false }
				case "disabled":
					a.Disabled = func(map[string]any) bool { return true }
				}
				p.Resources[0].HeaderActions = []asaka.Action{a}
			})
			c.WithToken("test").Get("/api/admin/").AssertStatus(200).AssertDontSee("restricted-header")
			c.WithToken("test").PostJSON("/api/admin/docs/actions/restricted-header", nil).AssertStatus(403)
		})
	}
}

func TestAPIReviewGuardFailuresThrottled(t *testing.T) {
	c := apiClient(t)
	for i := 0; i < 60; i++ {
		c.Get("/api/admin/").AssertStatus(401)
	}
	c.Get("/api/admin/").AssertStatus(429)
	c.WithToken("test").Get("/api/admin/").AssertStatus(200)
	c.WithIP("203.0.113.7").WithToken("test").Get("/api/admin/").AssertStatus(200)
}

func TestAPIReviewRunErrorLogged(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	c := apiClient(t, func(p *asaka.Panel) {
		p.Resources[0].BulkActions = []asaka.Action{asaka.NewAction("broken", "Broken").WithAPI().WithRun(func(context.Context, []int64) (string, error) { return "", errors.New("review-run-error") })}
	})
	apiSeed(t, c, 1, "Alpha")
	c.WithToken("test").PostJSON("/api/admin/docs/actions/broken", map[string]any{"ids": []int{1}}).AssertStatus(200).AssertSee(`"failed":1`).AssertDontSee("review-run-error")
	if !strings.Contains(logs.String(), "review-run-error") {
		t.Fatalf("Run error not logged: %s", logs.String())
	}
}

func TestAPIReviewRejectSessionMiddleware(t *testing.T) {
	p := asaka.New("Session", "/session").WithoutAuth().WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { t.Error("guard ran with session"); return &RsUser{ID: 1}, nil })})
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.API.Append(middleware.StartSession{Store: session.NewMemoryStore(time.Hour)})
	}}, laraveltest.Env(map[string]string{"SESSION_DRIVER": "memory", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}), laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}))
	c.WithToken("test").Get("/api/session/").AssertStatus(403).AssertSee("stateless").AssertHeaderContains("Content-Type", "application/json")
}

func apiReviewClient(t *testing.T, mutate func(p *asaka.Panel, res *asaka.Resource)) *laraveltest.Client {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	rsSchema(t, driver, dsn)
	raw, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.ExecContext(context.Background(), `ALTER TABLE rs_docs ADD price DECIMAL(10,2) NULL`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	res := &asaka.Resource{
		Slug: "docs", Table: "rs_docs", Label: "Docs", SingularLabel: "Doc", API: true,
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title").MakeSearchable().MakeSortable(),
			asaka.TextColumn("price", "Price").MakeSortable(),
			asaka.DateColumn("created_at", "Created"),
		},
		Fields: []asaka.Field{asaka.TextInput("title", "Title"), asaka.NumberInput("price", "Price")},
	}
	p := asaka.New("API", "/admin").WithDialect(dialect).WithAPI(asaka.APIConfig{Guard: auth.Via(func(r *web.Request) (*RsUser, error) {
		switch r.BearerToken() {
		case "admin":
			return &RsUser{ID: 1}, nil
		case "customer":
			return &RsUser{ID: 7}, nil
		}
		return nil, nil
	}), PerMinute: 1000})
	p.WithAuthGuard(func(r *web.Request) *web.Response {
		if auth.ID(r) != "1" {
			return web.Abort(http.StatusForbidden)
		}
		return nil
	})
	p.Register(res)
	if mutate != nil {
		mutate(p, p.Resources[0])
	}
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	_, err = db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id,title,owner_id,amount,tenant_id,price,created_at,updated_at) VALUES (1,'Alpha',1,10,1,12.50,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),(2,'TOP-SECRET-NAME',1,20,1,99.99,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAPIReviewCursorDates(t *testing.T) {
	c := apiReviewClient(t, func(p *asaka.Panel, res *asaka.Resource) {
		res.Columns[2] = asaka.DateColumn("created_at", "Created").MakeSortable()
	})
	for i := 3; i <= 6; i++ {
		_, err := db.From(c.Context()).ExecContext(c.Context(), fmt.Sprintf(`INSERT INTO rs_docs (id,title,price,created_at) VALUES (%d,'D%d',%d.25,'2026-01-0%d 10:00:00.123456')`, i, i, i, i))
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _ = db.From(c.Context()).ExecContext(c.Context(), `DELETE FROM rs_docs WHERE id IN (1,2)`)
	for _, sort := range []string{"created_at", "price"} {
		cur := ""
		var got []string
		for i := 0; i < 6; i++ {
			u := "/api/admin/docs?pagination=cursor&limit=1&dir=asc&sort=" + sort
			if cur != "" {
				u += "&cursor=" + cur
			}
			r := c.WithToken("admin").Get(u)
			if r.Status != 200 {
				t.Errorf("%s: status %d %s", sort, r.Status, r.Body)
				break
			}
			m := r.JSON[map[string]any]()
			for _, row := range m["data"].([]any) {
				got = append(got, row.(map[string]any)["title"].(string))
			}
			cur, _ = m["meta"].(map[string]any)["next_cursor"].(string)
			if cur == "" {
				break
			}
		}
		t.Logf("%s order: %v", sort, got)
		if strings.Join(got, ",") != "D3,D4,D5,D6" {
			t.Errorf("BAD cursor paging by %s: %v", sort, got)
		}
		// same via UI cursor
	}
}

func TestAPIReviewDefaultSortCursor(t *testing.T) {
	c := apiReviewClient(t, func(p *asaka.Panel, res *asaka.Resource) {
		res.DefaultSort = "amount"
		res.DefaultDir = "desc"
	})
	m := c.WithToken("admin").Get("/api/admin/docs?pagination=cursor&limit=1").JSON[map[string]any]()
	cur := m["meta"].(map[string]any)["next_cursor"].(string)
	b, _ := base64.RawURLEncoding.DecodeString(cur)
	if !strings.Contains(string(b), `"s":"amount"`) || strings.Contains(string(b), `"v":null`) {
		t.Fatalf("default sort cursor: %s", b)
	}
}

func TestAPIReviewDatabaseRows(t *testing.T) {
	var seen []map[string]any
	c := apiReviewClient(t, func(p *asaka.Panel, res *asaka.Resource) {
		res.BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(_ context.Context, rec map[string]any, _ map[string]any) error {
			seen = append(seen, rec)
			return nil
		})}
	})
	c.ActingAs(&RsUser{ID: 7}).WithoutRedirects().Get("/admin/docs").AssertStatus(403)
	c.WithToken("customer").Get("/api/admin/docs").AssertStatus(403)
	c.ActingAs(&RsUser{ID: 1}).WithoutRedirects().PostJSON("/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(302)
	c.WithToken("admin").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(200)
	if len(seen) != 2 || !reflect.DeepEqual(seen[0], seen[1]) {
		t.Fatalf("UI/API rows differ: %#v", seen)
	}
	for _, path := range []string{"/api/admin/docs", "/api/admin/docs/1"} {
		c.WithToken("admin").Get(path).AssertStatus(200).AssertSee(`"price":12.5`).AssertSee("T")
	}
	c.WithToken("admin").Get("/api/admin/docs?page=922337203685477580&limit=100").AssertStatus(422)
}

func TestAPIReviewHiddenOutput(t *testing.T) {
	c := apiClient(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Columns[1] = r.Columns[1].MakeToggleable(true)
		r.Fields = append(r.Fields, asaka.TextInput("title", "Title").MakeHiddenOn("edit"))
	})
	apiSeed(t, c, 1, "Alpha")
	for _, path := range []string{"/api/admin/", "/api/admin/docs", "/api/admin/docs/1"} {
		c.WithToken("test").Get(path).AssertStatus(200).AssertDontSee(`"tenant_id"`).AssertDontSee(`"amount"`).AssertDontSee(`"title"`).AssertDontSee("Alpha")
	}
}
