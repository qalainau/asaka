package asaka_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func (e *realDBEnv) dialect() asaka.Dialect {
	switch e.conn.Dialect() {
	case db.MySQL, db.MariaDB:
		return asaka.DialectMySQL
	case db.SQLite:
		return asaka.DialectSQLite
	default:
		return asaka.DialectPostgres
	}
}

// schema creates only disposable test tables and drops them before closing the connection.
func (e *realDBEnv) schema(t *testing.T, table, columns string) {
	t.Helper()
	q := e.dialect().QuoteIdent(table)
	if e.dialect().IsMySQL() {
		columns = strings.ReplaceAll(columns, "name VARCHAR(190)", "name VARCHAR(190) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin")
	}
	if _, err := e.conn.ExecContext(e.ctx, `DROP TABLE IF EXISTS `+q); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conn.ExecContext(e.ctx, e.dialect().RewriteSQL(`CREATE TABLE `+`"`+table+`" (`+columns+`)`)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := e.conn.ExecContext(e.ctx, `DROP TABLE IF EXISTS `+q); err != nil {
			t.Error(err)
		}
	})
}
func (e *realDBEnv) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	q, args := e.dialect().RewriteSQLWithArgs(query, args...)
	if _, err := e.conn.ExecContext(e.ctx, q, args...); err != nil {
		t.Fatal(err)
	}
}
func (e *realDBEnv) scalar(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	q, args := e.dialect().RewriteSQLWithArgs(query, args...)
	var n int64
	if err := e.conn.QueryRowContext(e.ctx, q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func realDBStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body.String())
	}
}
func realDBJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	realDBStatus(t, rec, http.StatusOK)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func realDBSeed(t *testing.T, e *realDBEnv) {
	t.Helper()
	e.exec(t, `INSERT INTO asaka_ci_widgets (name, qty) VALUES ($1, $2), ($3, $4), ($5, $6)`, "Alpha", 3, "bravo", 7, "charlie", 2)
}

func TestRealDBRBAC(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{Enabled: true, ResolveUserID: func(*web.Request) string { return "ci-user" }})
	})
	// The runtime, rather than the test fixture, must create the opt-in tables.
	for _, table := range []string{"asaka_user_roles", "asaka_roles"} {
		e.exec(t, `DROP TABLE IF EXISTS "`+table+`"`)
	}
	t.Cleanup(func() {
		e.exec(t, `DROP TABLE IF EXISTS asaka_user_roles`)
		e.exec(t, `DROP TABLE IF EXISTS asaka_roles`)
	})
	realDBStatus(t, e.do("GET", "/admin/widgets", nil), http.StatusForbidden)
	id, err := asaka.EnsureRole(e.ctx, "ci-reader", "Reader", asaka.RolePermissions{"widgets": {"view": true}})
	if err != nil || id <= 0 {
		t.Fatalf("EnsureRole: id=%d err=%v", id, err)
	}
	for range 2 {
		if err := asaka.AssignRole(e.ctx, "ci-user", id); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.scalar(t, `SELECT COUNT(*) FROM asaka_user_roles`); n != 1 {
		t.Fatalf("assign must be idempotent: %d", n)
	}
	realDBSeed(t, e)
	if got := e.names(t, "/admin/widgets"); len(got) != 3 {
		t.Fatalf("read permission: %v", got)
	}
	realDBStatus(t, e.do("POST", "/admin/widgets", map[string]any{"name": "refused"}), http.StatusForbidden)
	again, err := asaka.EnsureRole(e.ctx, "ci-reader", "Editor", asaka.RolePermissions{"widgets": {"view": true, "create": true}})
	if err != nil || again != id {
		t.Fatalf("upsert: id=%d err=%v", again, err)
	}
	rec := e.do("POST", "/admin/widgets", map[string]any{"name": "permitted", "qty": 1})
	if rec.Code >= 400 || e.count(t) != 4 {
		t.Fatalf("updated permission: %d %s", rec.Code, rec.Body.String())
	}
	var label string
	q, args := e.dialect().RewriteSQLWithArgs(`SELECT label FROM asaka_roles WHERE id=$1`, id)
	if err := e.conn.QueryRowContext(e.ctx, q, args...).Scan(&label); err != nil || label != "Editor" {
		t.Fatalf("saved label %q: %v", label, err)
	}
}

func TestRealDBQueryBuilder(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.Resources[0].Filters = []asaka.Filter{asaka.QueryBuilderFilter("rules", "Rules", asaka.TextConstraint("name", "Name"), asaka.NumberConstraint("qty", "Qty"))}
	})
	realDBSeed(t, e)
	for _, tc := range []struct{ op, value, want string }{
		{"contains", "ALP", "Alpha"}, {"not_contains", "ALP", "bravo,charlie"}, {"starts_with", "ALP", "Alpha"}, {"ends_with", "PHA", "Alpha"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"combinator": "and", "rules": []map[string]string{{"field": "name", "op": tc.op, "value": tc.value}, {"field": "qty", "op": ">=", "value": "2"}}})
			got := e.names(t, "/admin/widgets?sort=name&dir=asc&filter_rules="+url.QueryEscape(string(raw)))
			if strings.Join(got, ",") != tc.want {
				t.Fatalf("got %v want %s", got, tc.want)
			}
		})
	}
}

func TestRealDBDashboardAndGlobalSearch(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.RegisterWidgets(asaka.StatsWidget("ci-count", "Count", func(ctx context.Context, _ map[string]string) ([]asaka.WidgetStat, error) {
			var n int64
			err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM asaka_ci_widgets`).Scan(&n)
			return []asaka.WidgetStat{{Label: "Widgets", Value: fmt.Sprint(n)}}, err
		}))
	})
	realDBSeed(t, e)
	props := e.inertia(t, "/admin")
	widgets := props["widgets"].([]any)
	stats := widgets[0].(map[string]any)["stats"].([]any)
	if stats[0].(map[string]any)["value"] != "3" {
		t.Fatalf("widget: %v", widgets)
	}
	kpis := props["kpis"].([]any)
	if kpis[0].(map[string]any)["value"] != "3" {
		t.Fatalf("dashboard counts: %v", kpis)
	}
	out := realDBJSON(t, e.do("GET", "/admin/search?q=ALP", nil))
	raw, _ := json.Marshal(out)
	if !strings.Contains(string(raw), `"title":"Alpha"`) || strings.Contains(string(raw), `"title":"bravo"`) {
		t.Fatalf("search: %s", raw)
	}
}

func TestRealDBDemoDashboard(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.Register(
			&asaka.Resource{Slug: "customers", Table: "customers", Label: "Customers"},
			&asaka.Resource{Slug: "orders", Table: "orders", Label: "Orders"},
		)
	})
	e.schema(t, "customers", `id BIGINT PRIMARY KEY, company_name VARCHAR(190), "rank" VARCHAR(20)`)
	e.schema(t, "orders", `id BIGINT PRIMARY KEY, customer_id BIGINT, customer_name VARCHAR(190), order_number VARCHAR(50), item_summary VARCHAR(190), status VARCHAR(20), amount BIGINT, due_date VARCHAR(20)`)
	e.exec(t, `INSERT INTO customers (id,company_name,"rank") VALUES (1,'Acme','vip')`)
	e.exec(t, `INSERT INTO orders (id,customer_id,order_number,item_summary,status,amount,due_date) VALUES (1,1,'CI-1','Parts','pending',1200,'2026-12-11'), (2,1,'CI-2','Parts','cancelled',500,'2026-12-12')`)
	props := e.inertia(t, "/admin")
	cards := props["kpis"].([]any)
	if cards[0].(map[string]any)["value"] != "$1,200" || cards[1].(map[string]any)["value"] != "1" || cards[2].(map[string]any)["value"] != "1" {
		t.Fatalf("demo aggregates: %v", cards)
	}
	if len(props["top_customers"].([]any)) != 1 || len(props["recent_orders"].([]any)) != 2 {
		t.Fatalf("demo rows: %v", props)
	}
}

func TestRealDBOptionsReorderRestore(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.ReorderColumn = "qty"
		r.FormSchema = nil
		r.Fields = []asaka.Field{asaka.TextInput("name", "Name"), asaka.BelongsToSelect("gadget_id", "Gadget", "asaka_ci_gadgets", "name").WithCreateOptionForm(asaka.TextInput("name", "Name").MakeRequired().Node())}
	})
	realDBSeed(t, e)
	rec := e.do("POST", "/admin/widgets/_api/options/gadget_id/create", map[string]any{"name": "Gizmo"})
	realDBStatus(t, rec, http.StatusCreated)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	id := e.scalar(t, `SELECT id FROM asaka_ci_gadgets WHERE name='Gizmo'`)
	if id <= 0 || fmt.Sprint(out["option"].(map[string]any)["value"]) != fmt.Sprint(id) {
		t.Fatalf("created option: %v", out)
	}
	out = realDBJSON(t, e.do("GET", "/admin/widgets/_api/options/gadget_id?q=GIZ", nil))
	if len(out["options"].([]any)) != 1 {
		t.Fatalf("options search: %v", out)
	}
	a, b := e.idOf(t, "Alpha"), e.idOf(t, "bravo")
	realDBStatus(t, e.do("POST", "/admin/widgets/reorder", map[string]any{"ids": []int64{b, a}}), http.StatusOK)
	if e.scalar(t, `SELECT qty FROM asaka_ci_widgets WHERE id=$1`, b) != 1 || e.scalar(t, `SELECT qty FROM asaka_ci_widgets WHERE id=$1`, a) != 2 {
		t.Fatal("order not persisted")
	}
	e.do("DELETE", fmt.Sprintf("/admin/gadgets/%d", id), nil)
	if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_gadgets WHERE deleted_at IS NOT NULL`) != 1 {
		t.Fatal("not deleted")
	}
	realDBStatus(t, e.do("POST", fmt.Sprintf("/admin/gadgets/_api/restore/%d", id), nil), http.StatusFound)
	if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_gadgets WHERE deleted_at IS NULL`) != 1 {
		t.Fatal("not restored")
	}
	if got := e.names(t, "/admin/gadgets"); len(got) != 1 || got[0] != "Gizmo" {
		t.Fatalf("restored list: %v", got)
	}
}

func TestRealDBSearchedPDF(t *testing.T) {
	e := realDBSetup(t)
	realDBSeed(t, e)
	rec := e.do("GET", "/admin/widgets/export.pdf?search=ALP", nil)
	realDBStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.HasPrefix(body, "%PDF-") || !strings.Contains(body, "Alpha") || strings.Contains(body, "bravo") || strings.Contains(body, "charlie") {
		t.Fatalf("searched PDF: %s", body)
	}
}

func TestRealDBSummariesAndNullSort(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Columns = append(r.Columns, asaka.BelongsToColumn("gadget_id", "Gadget", "asaka_ci_gadgets", "name").MakeSortable().MakeSearchable())
		r.Columns[1] = r.Columns[1].SummarizeSum()
	})
	e.exec(t, `ALTER TABLE asaka_ci_widgets ADD COLUMN gadget_id BIGINT NULL`)
	realDBSeed(t, e)
	e.exec(t, `INSERT INTO asaka_ci_gadgets (name) VALUES ('Zulu'), ('Alpha')`)
	e.exec(t, `UPDATE asaka_ci_widgets SET gadget_id=(SELECT id FROM asaka_ci_gadgets WHERE name='Zulu') WHERE name='Alpha'`)
	e.exec(t, `UPDATE asaka_ci_widgets SET gadget_id=(SELECT id FROM asaka_ci_gadgets WHERE name='Alpha') WHERE name='bravo'`)
	for _, tc := range []struct{ dir, want string }{{"asc", "bravo,Alpha,charlie"}, {"desc", "Alpha,bravo,charlie"}} {
		got := e.names(t, "/admin/widgets?sort=gadget_id&dir="+tc.dir)
		if strings.Join(got, ",") != tc.want {
			t.Fatalf("%s NULLS LAST: %v", tc.dir, got)
		}
	}
	props := e.inertia(t, "/admin/widgets?search=ALP")
	if props["summaries"].(map[string]any)["qty"] != float64(10) {
		t.Fatalf("filtered sum: %v", props["summaries"])
	}
	rec := e.do("GET", "/admin/widgets/export.pdf?sort=gadget_id&dir=asc&search=ALP", nil)
	realDBStatus(t, rec, http.StatusOK)
	if body := rec.Body.String(); !strings.Contains(body, "Alpha") || !strings.Contains(body, "bravo") || strings.Contains(body, "charlie") {
		t.Fatalf("relation search PDF: %s", body)
	}
}

func TestRealDBRelationManagers(t *testing.T) {
	for _, through := range []bool{false, true} {
		t.Run(fmt.Sprint("resource=", through), func(t *testing.T) {
			e := realDBSetup(t, func(p *asaka.Panel) {
				cols := []asaka.Column{asaka.TextColumn("name", "Name").MakeSearchable()}
				fields := []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()}
				p.Resources[0].Relations = []asaka.RelationTab{
					{Slug: "children", Label: "Children", Type: "has_many", Table: "asaka_ci_children", ForeignKey: "widget_id", Columns: cols, Fields: fields, CanCreate: true, CanUpdate: true, CanDelete: true, CanDissociate: true},
					{Slug: "tags", Label: "Tags", Type: "belongs_to_many", Table: "asaka_ci_tags", PivotTable: "asaka_ci_widget_tags", ParentPivotKey: "widget_id", RelatedPivotKey: "tag_id", Columns: cols, CanAttach: true, CanDetach: true},
				}
				if through {
					p.Register(&asaka.Resource{Slug: "children", Table: "asaka_ci_children", Label: "Children", SingularLabel: "Child", Columns: cols, Fields: fields})
				}
			})
			e.schema(t, "asaka_ci_children", `id BIGSERIAL PRIMARY KEY, widget_id BIGINT NULL, name VARCHAR(190), created_at TIMESTAMPTZ NULL, updated_at TIMESTAMPTZ NULL`)
			e.schema(t, "asaka_ci_tags", `id BIGSERIAL PRIMARY KEY, name VARCHAR(190)`)
			e.schema(t, "asaka_ci_widget_tags", `widget_id BIGINT, tag_id BIGINT`)
			realDBSeed(t, e)
			parent := e.idOf(t, "Alpha")
			base := fmt.Sprintf("/admin/widgets/%d/related/", parent)
			realDBStatus(t, e.do("POST", base+"children", map[string]any{"name": "ChildAlpha"}), http.StatusCreated)
			child := e.scalar(t, `SELECT id FROM asaka_ci_children WHERE widget_id=$1`, parent)
			out := realDBJSON(t, e.do("GET", base+"children?search=ALP", nil))
			if out["total"] != float64(1) || len(out["records"].([]any)) != 1 {
				t.Fatalf("child search: %v", out)
			}
			realDBStatus(t, e.do("PUT", fmt.Sprintf("%schildren/%d", base, child), map[string]any{"name": "Updated"}), http.StatusOK)
			if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_children WHERE name='Updated'`) != 1 {
				t.Fatal("child update not saved")
			}
			realDBStatus(t, e.do("DELETE", fmt.Sprintf("%schildren/detach/%d", base, child), nil), http.StatusOK)
			if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_children WHERE widget_id IS NULL`) != 1 {
				t.Fatal("child dissociation not saved")
			}
			realDBStatus(t, e.do("POST", base+"children", map[string]any{"name": "Delete me"}), http.StatusCreated)
			child = e.scalar(t, `SELECT id FROM asaka_ci_children WHERE widget_id=$1`, parent)
			realDBStatus(t, e.do("DELETE", fmt.Sprintf("%schildren/%d", base, child), nil), http.StatusOK)
			if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_children WHERE widget_id=$1`, parent) != 0 {
				t.Fatal("child delete not saved")
			}
			e.exec(t, `INSERT INTO asaka_ci_tags (name) VALUES ('TagAlpha'), ('Other')`)
			tag := e.scalar(t, `SELECT id FROM asaka_ci_tags WHERE name='TagAlpha'`)
			out = realDBJSON(t, e.do("GET", base+"tags/attachable?q=ALP", nil))
			if len(out["options"].([]any)) != 1 {
				t.Fatalf("attachable search: %v", out)
			}
			realDBStatus(t, e.do("POST", base+"tags/attach", map[string]any{"related_id": tag}), http.StatusCreated)
			if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_widget_tags WHERE widget_id=$1 AND tag_id=$2`, parent, tag) != 1 {
				t.Fatal("attach not saved")
			}
			out = realDBJSON(t, e.do("GET", base+"tags?search=ALP", nil))
			if out["total"] != float64(1) || len(out["records"].([]any)) != 1 {
				t.Fatalf("many-to-many search: %v", out)
			}
			realDBStatus(t, e.do("DELETE", fmt.Sprintf("%stags/detach/%d", base, tag), nil), http.StatusOK)
			if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_widget_tags`) != 0 {
				t.Fatal("detach not saved")
			}
		})
	}
}

// Account pages need the application's hash, rate limiter and auth services.
// The HTTP client uses the same disposable database selected by realDBSetup.
func realDBAccountsClient(t *testing.T, e *realDBEnv, p *asaka.Panel, accounts bool) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": e.dsn, "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "BCRYPT_ROUNDS": "4"}),
		Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			if accounts {
				m.Web.Append(auth.Session[NvUser]{})
			}
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
		Routes: laravel.Routes{Web: func(rt *routing.Router, _ *config.Config) { p.Mount(rt) }},
	}).WithoutRedirects()
}

func TestRealDBAuthAndProfile(t *testing.T) {
	e := realDBSetup(t)
	e.schema(t, "asaka_ci_users", `id BIGSERIAL PRIMARY KEY, name VARCHAR(190), email VARCHAR(190) UNIQUE, password VARCHAR(255), created_at TIMESTAMPTZ NULL, updated_at TIMESTAMPTZ NULL`)
	p := asaka.New("Auth", "/admin").WithDialect(e.dialect()).WithAuth(asaka.AuthConfig{Table: "asaka_ci_users", EnableProfile: true, EnableRegistration: true})
	c := realDBAccountsClient(t, e, p, false)
	c.PostJSON("/admin/register", map[string]any{"name": "Taylor", "email": "ci@example.com", "password": "password123", "password_confirmation": "password123"}).AssertOK()
	if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_users WHERE email='ci@example.com'`) != 1 {
		t.Fatal("registration not saved")
	}
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/profile").AssertOK().AssertSee("Taylor")
	c.PutJSON("/admin/profile", map[string]any{"name": "Updated", "email": "ci@example.com", "current_password": "password123", "password": "newpassword123", "password_confirmation": "newpassword123"}).AssertOK()
	if e.scalar(t, `SELECT COUNT(*) FROM asaka_ci_users WHERE name='Updated'`) != 1 {
		t.Fatal("profile not saved")
	}
	c.PostJSON("/admin/logout", nil).AssertOK()
	c.PostJSON("/admin/login", map[string]any{"email": "ci@example.com", "password": "newpassword123"}).AssertOK()
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/profile").AssertOK().AssertSee("Updated")
}

func TestRealDBAccountsAndProfile(t *testing.T) {
	e := realDBSetup(t)
	e.schema(t, "nv_users", `id BIGSERIAL PRIMARY KEY, name VARCHAR(190), email VARCHAR(190) UNIQUE, password VARCHAR(255), remember_token VARCHAR(100) NULL, created_at TIMESTAMPTZ NULL, updated_at TIMESTAMPTZ NULL`)
	p := asaka.WithAccounts(asaka.New("Accounts", "/accounts").WithDialect(e.dialect()), asaka.Accounts[NvUser]{Register: func(ctx context.Context, in asaka.Registration) (*NvUser, error) {
		hashed, err := hash.Make(ctx, in.Password)
		if err != nil {
			return nil, err
		}
		u := &NvUser{Name: in.Name, Email: in.Email, Password: hashed}
		return u, model.Create(ctx, u)
	}})
	c := realDBAccountsClient(t, e, p, true)
	c.PostJSON("/accounts/register", map[string]any{"name": "Taylor", "email": "ci@example.com", "password": "password123", "password_confirmation": "password123"}).AssertOK()
	if e.scalar(t, `SELECT COUNT(*) FROM nv_users WHERE email='ci@example.com'`) != 1 {
		t.Fatal("registration not saved")
	}
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertOK().AssertSee("Taylor")
	c.PutJSON("/accounts/profile", map[string]any{"name": "Updated", "email": "changed@example.com", "current_password": "password123", "password": "newpassword123", "password_confirmation": "newpassword123"}).AssertOK()
	if e.scalar(t, `SELECT COUNT(*) FROM nv_users WHERE name='Updated' AND email='changed@example.com'`) != 1 {
		t.Fatal("profile not saved")
	}
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c.PostJSON("/accounts/login", map[string]any{"email": "CHANGED@example.com", "password": "newpassword123"}).AssertOK()
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertOK().AssertSee("Updated")
}

// TestRealDBSavedViews uses the runtime DDL and INSERT id handling on all
// supported databases, including an atomic switch of the owner's default.
func TestRealDBSavedViews(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.WithSavedViews(asaka.SavedViewsConfig{Enabled: true, Owner: func(*web.Request) string { return "ci-view-owner" }})
	})
	e.exec(t, `DROP TABLE IF EXISTS "asaka_saved_views"`)
	t.Cleanup(func() { e.exec(t, `DROP TABLE IF EXISTS "asaka_saved_views"`) })
	create := func(name string) map[string]any {
		t.Helper()
		rec := e.do("POST", "/admin/widgets/views", viewInput(name, false, true))
		realDBStatus(t, rec, 201)
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if v["id"].(float64) <= 0 {
			t.Fatal(v)
		}
		return v
	}
	first, second := create("First"), create("Second")
	if n := e.scalar(t, `SELECT COUNT(*) FROM "asaka_saved_views" WHERE "is_default"=TRUE`); n != 1 {
		t.Fatalf("defaults: %d", n)
	}
	if n := e.scalar(t, `SELECT COUNT(*) FROM "asaka_saved_views" WHERE "id"=$1 AND "is_default"=TRUE`, int64(second["id"].(float64))); n != 1 {
		t.Fatal("new default not selected")
	}
	// A row whose JSON does not decode is skipped; the others still list.
	e.exec(t, `UPDATE "asaka_saved_views" SET "query"='{broken' WHERE "id"=$1`, int64(second["id"].(float64)))
	list := e.do("GET", "/admin/widgets/views", nil)
	realDBStatus(t, list, 200)
	var listed []map[string]any
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed) != 1 || listed[0]["name"] != "First" {
		t.Fatalf("broken row: %s", list.Body.String())
	}
	firstPath := fmt.Sprintf("/admin/widgets/views/%.0f", first["id"])
	realDBStatus(t, e.do("PUT", firstPath, viewInput("First renamed", true, true)), 200)
	if n := e.scalar(t, `SELECT COUNT(*) FROM "asaka_saved_views" WHERE "id"=$1 AND "is_default"=TRUE`, int64(first["id"].(float64))); n != 1 {
		t.Fatal("updated default not selected")
	}
	if n := e.scalar(t, `SELECT COUNT(*) FROM "asaka_saved_views" WHERE "is_default"=TRUE`); n != 1 {
		t.Fatalf("defaults after update: %d", n)
	}
	realDBStatus(t, e.do("DELETE", firstPath, nil), 204)
	if n := e.scalar(t, `SELECT COUNT(*) FROM "asaka_saved_views"`); n != 1 {
		t.Fatalf("remaining: %d", n)
	}
	realDBStatus(t, e.do("GET", "/admin/widgets/views", nil), 200)
}

// The shared fixture creates activity_logs and Model-backed resources in the
// disposable database selected by ASAKA_TEST_DRIVER (SQLite, MySQL or PostgreSQL).
func TestRealDBRecordHistory(t *testing.T) {
	rhRoundTrip(t)
}

func TestRealDBDoctor(t *testing.T) {
	var panel *asaka.Panel
	e := realDBSetup(t, func(p *asaka.Panel) { panel = p })
	issues, err := panel.Doctor(e.ctx)
	if err != nil {
		t.Fatalf("Doctor failed on %s: %v", e.dialect(), err)
	}
	if len(issues) != 0 {
		t.Fatalf("expected 0 Doctor issues on %s, got:\n%s", e.dialect(), asaka.FormatDoctorReportForDialect(issues, e.dialect()))
	}

	panel.Resources[0].Columns = append(panel.Resources[0].Columns, asaka.TextColumn("nonexistent_col", "Missing"))
	issues, err = panel.Doctor(e.ctx)
	if err != nil {
		t.Fatalf("Doctor with missing column failed on %s: %v", e.dialect(), err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0].Location, "nonexistent_col") {
		t.Fatalf("expected missing column issue on %s, got: %+v", e.dialect(), issues)
	}
}

func TestRealDBCollaborationComments(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.WithCollaboration(asaka.CollaborationConfig{
			Presence:   true,
			Comments:   true,
			LiveFields: true,
			Viewer: func(*web.Request) asaka.Collaborator {
				return asaka.Collaborator{ID: "u1", Name: "Alice"}
			},
		})
	})
	realDBSeed(t, e)
	e.exec(t, `DROP TABLE IF EXISTS "asaka_comments"`)
	t.Cleanup(func() {
		e.exec(t, `DROP TABLE IF EXISTS "asaka_comments"`)
	})

	created := e.do("POST", "/admin/_collab/comments", map[string]any{
		"target": "widgets/1",
		"body":   "RealDB comment check — 日本語 & العربية",
	})
	realDBStatus(t, created, http.StatusCreated)
	var postBody map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &postBody); err != nil {
		t.Fatal(err)
	}
	comment := postBody["comment"].(map[string]any)
	id := int64(comment["id"].(float64))

	listed := e.do("GET", "/admin/_collab/comments?target=widgets/1", nil)
	realDBStatus(t, listed, http.StatusOK)
	var listBody map[string]any
	if err := json.Unmarshal(listed.Body.Bytes(), &listBody); err != nil {
		t.Fatal(err)
	}
	items := listBody["comments"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["body"] != "RealDB comment check — 日本語 & العربية" {
		t.Fatalf("unexpected comments on %s: %+v", e.dialect(), items)
	}

	updated := e.do("PUT", fmt.Sprintf("/admin/_collab/comments/%d", id), map[string]any{
		"target": "widgets/1",
		"body":   "Updated RealDB comment",
	})
	realDBStatus(t, updated, http.StatusOK)

	deleted := e.do("DELETE", fmt.Sprintf("/admin/_collab/comments/%d?target=widgets/1", id), nil)
	realDBStatus(t, deleted, http.StatusOK)
	if n := e.scalar(t, `SELECT COUNT(*) FROM "asaka_comments"`); n != 0 {
		t.Fatalf("expected 0 comments remaining on %s, got %d", e.dialect(), n)
	}
}

func TestRealDBUserRolesIntegerParent(t *testing.T) {
	e := realDBSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(*web.Request) string { return "1" }}).
			Register(&asaka.Resource{
				Slug: "users", Table: "asaka_ci_users", Label: "Users",
				Columns:   []asaka.Column{asaka.TextColumn("name", "Name")},
				Relations: []asaka.RelationTab{asaka.UserRolesTab()},
			})
	})
	e.schema(t, "asaka_ci_users", `id BIGINT PRIMARY KEY, name VARCHAR(190) NOT NULL`)
	for _, table := range []string{"asaka_user_roles", "asaka_roles"} {
		e.exec(t, `DROP TABLE IF EXISTS "`+table+`"`)
	}
	t.Cleanup(func() {
		e.exec(t, `DROP TABLE IF EXISTS asaka_user_roles`)
		e.exec(t, `DROP TABLE IF EXISTS asaka_roles`)
	})
	e.exec(t, `INSERT INTO asaka_ci_users (id, name) VALUES (1, 'Owner'), (2, 'Member')`)
	roleID, err := asaka.EnsureRole(e.ctx, "super_admin", "Owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := asaka.AssignRole(e.ctx, "1", roleID); err != nil {
		t.Fatal(err)
	}
	base := "/admin/users/2/related/roles"
	realDBStatus(t, e.do("POST", base+"/attach", map[string]any{"related_id": roleID}), http.StatusCreated)
	out := realDBJSON(t, e.do("GET", base, nil))
	records, _ := out["records"].([]any)
	if len(records) != 1 || records[0].(map[string]any)["name"] != "super_admin" {
		t.Fatalf("assigned role missing: %v", out)
	}
	if n := e.scalar(t, `SELECT COUNT(*) FROM asaka_user_roles WHERE user_id = $1 AND role_id = $2`, "2", roleID); n != 1 {
		t.Fatalf("assignment count = %d", n)
	}
	realDBStatus(t, e.do("DELETE", fmt.Sprintf("%s/detach/%d", base, roleID), nil), http.StatusOK)
	if n := e.scalar(t, `SELECT COUNT(*) FROM asaka_user_roles WHERE user_id = $1`, "2"); n != 0 {
		t.Fatalf("detached assignment count = %d", n)
	}
	realDBStatus(t, e.do("DELETE", fmt.Sprintf("/admin/users/1/related/roles/detach/%d", roleID), nil), http.StatusUnprocessableEntity)
	if n := e.scalar(t, `SELECT COUNT(*) FROM asaka_user_roles WHERE user_id = $1 AND role_id = $2`, "1", roleID); n != 1 {
		t.Fatalf("last super admin assignment count = %d", n)
	}
}
