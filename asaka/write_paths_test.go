package asaka_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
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
	"go.laravel.com/event"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

// v0.26 part B: every path that writes goes through the Resource that owns the
// table, and a panel that cannot tell its tenant reads and writes nothing.

type WpUser struct{ ID int64 }

type WpParent struct {
	ID        int64
	Name      string
	TagID     *int64
	TenantID  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (WpParent) TableName() string { return "wp_parents" }

type WpChild struct {
	ID        int64
	ParentID  *int64
	Name      string
	TenantID  int64
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (WpChild) TableName() string { return "wp_children" }

// wpDeleting counts the Deleting hooks of WpChild that ran.
var wpDeleting struct {
	sync.Mutex
	n int
}

// Deleting refuses the child that is called "nodelete".
func (c *WpChild) Deleting(context.Context) error {
	wpDeleting.Lock()
	defer wpDeleting.Unlock()
	wpDeleting.n++
	if c.Name == "nodelete" {
		return errors.New("this child may not be deleted")
	}
	return nil
}

type WpTag struct {
	ID        int64
	Name      string
	TenantID  int64
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (WpTag) TableName() string { return "wp_tags" }

// WpDoc has a date, a flag and a JSON text that the user may not change, and a required one that the user cannot send.
type WpDoc struct {
	ID     int64
	Name   string
	Due    *time.Time
	Active bool
	Meta   string
	Kind   string
}

func (WpDoc) TableName() string { return "wp_docs" }

// WpStrict has a foreign key that cannot be NULL.
type WpStrict struct {
	ID       int64
	ParentID int64
	Name     string
}

func (WpStrict) TableName() string { return "wp_strict" }

type wpEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	panel  *asaka.Panel
	driver string

	mu    sync.Mutex
	calls map[string]int
}

func (e *wpEnv) hit(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls[name]++
}

func (e *wpEnv) took(name string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls[name]
}

func wpDenyByName(name string) func(*WpChild) auth.Ability[WpUser] {
	return func(c *WpChild) auth.Ability[WpUser] {
		return func(context.Context, *WpUser) error { return auth.Allow(c.Name != name) }
	}
}

func wpNever(*web.Request) bool { return false }

func wpResources(e *wpEnv) []*asaka.Resource {
	childPolicy := asaka.ModelPolicy(asaka.Abilities[WpChild, WpUser]{
		Update: wpDenyByName("locked"),
		Delete: wpDenyByName("locked"),
		Create: func() auth.Ability[WpUser] {
			return func(context.Context, *WpUser) error { return auth.Allow(!e.took2("deny_child_create")) }
		},
		View: wpDenyByName("nosee kid"),
		Scope: func(_ context.Context, _ *WpUser, q *model.Builder[WpChild]) *model.Builder[WpChild] {
			return q.Where("name", "<>", "secret")
		},
	})
	tagPolicy := asaka.ModelPolicy(asaka.Abilities[WpTag, WpUser]{
		Create: func() auth.Ability[WpUser] {
			return func(context.Context, *WpUser) error { return auth.Allow(!e.took2("deny_tag_create")) }
		},
		Scope: func(_ context.Context, _ *WpUser, q *model.Builder[WpTag]) *model.Builder[WpTag] {
			return q.Where("name", "<>", "secret-tag")
		},
	})
	return []*asaka.Resource{
		{
			Slug: "wp-parents", Model: asaka.Model[WpParent](), Label: "Parents", SingularLabel: "Parent",
			Columns: []asaka.Column{asaka.TextColumn("name", "Name").MakeSearchable(), asaka.BelongsToColumn("tag_id", "Tag", "wp_tags", "name")},
			Fields: []asaka.Field{
				asaka.TextInput("name", "Name").MakeRequired(),
				asaka.BelongsToSelect("tag_id", "Tag", "wp_tags", "name").WithCreateOptionForm(
					asaka.FieldNode(asaka.TextInput("name", "Name").MakeRequired()),
				),
			},
			Relations: []asaka.RelationTab{
				{Slug: "children", Label: "Children", Table: "wp_children", ForeignKey: "parent_id",
					CanCreate: true, CanUpdate: true, CanDelete: true, CanDissociate: true,
					Columns: []asaka.Column{asaka.TextColumn("name", "Name"), asaka.TextColumn("secret_note", "Note")},
					Fields:  []asaka.Field{asaka.TextInput("name", "Name")}},
				{Slug: "kidsb", Label: "Kids B", Table: "wp_children", ForeignKey: "parent_id", Resource: "wp-children-b",
					CanCreate: true, CanUpdate: true, CanDelete: true,
					Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
					Fields:  []asaka.Field{asaka.TextInput("name", "Name")}},
				{Slug: "tags", Label: "Tags", Type: "belongs_to_many", Table: "wp_tags", PivotTable: "wp_pivot", ParentPivotKey: "parent_id", RelatedPivotKey: "tag_id",
					CanAttach: true, CanDetach: true, CanCreate: true, CanUpdate: true,
					Columns: []asaka.Column{asaka.TextColumn("name", "Name")}},
			},
		},
		{
			Slug: "wp-children", Model: asaka.Model[WpChild](), Label: "Children", SingularLabel: "Child", SoftDeletes: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name").MakeSearchable()},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
			Relations: []asaka.RelationTab{
				{Slug: "self", Label: "Under", Table: "wp_children", ForeignKey: "parent_id", CanCreate: true, CanUpdate: true, CanDelete: true,
					Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
					Fields:  []asaka.Field{asaka.TextInput("name", "Name")}},
			},
			Policy: childPolicy,
			Hooks: asaka.ResourceHooks{
				BeforeCreate: func(_ context.Context, d map[string]any) (map[string]any, error) {
					e.hit("child.before_create")
					if d["name"] == "bad" {
						return nil, errors.New("bad name")
					}
					return d, nil
				},
				AfterCreate: func(context.Context, int64, map[string]any) error { e.hit("child.after_create"); return nil },
				BeforeUpdate: func(_ context.Context, _ int64, d map[string]any) (map[string]any, error) {
					e.hit("child.before_update")
					return d, nil
				},
				AfterUpdate:  func(context.Context, int64, map[string]any) error { e.hit("child.after_update"); return nil },
				BeforeDelete: func(context.Context, int64) error { e.hit("child.before_delete"); return nil },
				AfterDelete:  func(context.Context, int64) error { e.hit("child.after_delete"); return nil },
			},
		},
		{
			Slug: "wp-tags", Model: asaka.Model[WpTag](), Label: "Tags", SingularLabel: "Tag", SoftDeletes: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
			Policy:  tagPolicy,
			Hooks: asaka.ResourceHooks{
				BeforeCreate: func(_ context.Context, d map[string]any) (map[string]any, error) {
					e.hit("tag.before_create")
					return d, nil
				},
				AfterCreate: func(context.Context, int64, map[string]any) error { e.hit("tag.after_create"); return nil },
			},
		},
		{
			Slug: "wp-docs", Model: asaka.Model[WpDoc](), Label: "Docs", SingularLabel: "Doc", SkipTenant: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields: []asaka.Field{
				asaka.TextInput("name", "Name").MakeRequired(),
				asaka.DateInput("due", "Due").EditableFor(wpNever),
				asaka.ToggleInput("active", "Active").EditableFor(wpNever),
				asaka.TextareaInput("meta", "Meta").EditableFor(wpNever),
				asaka.TextInput("kind", "Kind").MakeRequired().WithDefault("std").EditableFor(wpNever),
			},
		},
		{
			// A second Resource on the table of the tags, with a Scope of its own.
			Slug: "wp-tags-b", Model: asaka.Model[WpTag](), Label: "Tags B", SingularLabel: "Tag B", SoftDeletes: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name")},
			Policy: asaka.ModelPolicy(asaka.Abilities[WpTag, WpUser]{
				Scope: func(_ context.Context, _ *WpUser, q *model.Builder[WpTag]) *model.Builder[WpTag] {
					return q.Where("name", "<>", "b-secret")
				},
			}),
		},
		{
			// A second Resource on the table of the children: its policy and hooks are its own.
			Slug: "wp-children-b", Model: asaka.Model[WpChild](), Label: "Children B", SingularLabel: "Child B", SoftDeletes: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name")},
			Policy: asaka.ModelPolicy(asaka.Abilities[WpChild, WpUser]{
				Update: wpDenyByName("bblocked"),
				Scope: func(_ context.Context, _ *WpUser, q *model.Builder[WpChild]) *model.Builder[WpChild] {
					return q.Where("name", "<>", "bsecret")
				},
			}),
			Hooks: asaka.ResourceHooks{
				BeforeUpdate: func(_ context.Context, _ int64, d map[string]any) (map[string]any, error) {
					e.hit("childb.before_update")
					return d, nil
				},
				BeforeCreate: func(_ context.Context, d map[string]any) (map[string]any, error) {
					e.hit("childb.before_create")
					return d, nil
				},
			},
		},
		{
			// A Resource without a Model, whose records the policy looks at.
			Slug: "wp-raw", Table: "wp_raw", Label: "Raw", SingularLabel: "Raw", SoftDeletes: true, SkipTenant: true, ReorderColumn: "sort_order",
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
			Policy: asaka.Policy{
				CanUpdateRecord: func(_ *web.Request, rec map[string]any) bool { return rec["name"] != "locked" },
				CanDeleteRecord: func(_ *web.Request, rec map[string]any) bool { return rec["name"] != "locked" },
			},
			Hooks: asaka.ResourceHooks{
				BeforeCreate: func(_ context.Context, d map[string]any) (map[string]any, error) {
					e.hit("raw.before_create")
					if d["name"] == "bad" {
						return nil, errors.New("bad name")
					}
					return d, nil
				},
				AfterCreate:  func(context.Context, int64, map[string]any) error { e.hit("raw.after_create"); return nil },
				BeforeDelete: func(context.Context, int64) error { e.hit("raw.before_delete"); return nil },
				AfterDelete:  func(context.Context, int64) error { e.hit("raw.after_delete"); return nil },
			},
		},
	}
}

func (e *wpEnv) took2(name string) bool { return e.took(name) > 0 }

func wpSetup(t *testing.T, mutate ...func(e *wpEnv, p *asaka.Panel)) *wpEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	dctx := conn.Context(context.Background())
	idCol, ts := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	switch driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	tables := []string{"wp_parents", "wp_children", "wp_tags", "wp_pivot", "wp_raw", "wp_docs", "activity_logs"}
	for _, tbl := range tables {
		_, _ = conn.ExecContext(dctx, `DROP TABLE IF EXISTS `+tbl)
	}
	for _, s := range []string{
		fmt.Sprintf(`CREATE TABLE wp_parents (id %s, name VARCHAR(190) NOT NULL, tag_id BIGINT NULL, tenant_id BIGINT NOT NULL DEFAULT 0, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts),
		fmt.Sprintf(`CREATE TABLE wp_children (id %s, parent_id BIGINT NULL, name VARCHAR(190) NOT NULL, secret_note VARCHAR(190) NOT NULL DEFAULT '', tenant_id BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts, ts),
		fmt.Sprintf(`CREATE TABLE wp_tags (id %s, name VARCHAR(190) NOT NULL, tenant_id BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts, ts),
		`CREATE TABLE wp_pivot (parent_id BIGINT NOT NULL, tag_id BIGINT NOT NULL)`,
		fmt.Sprintf(`CREATE TABLE wp_raw (id %s, name VARCHAR(190) NOT NULL, sort_order BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts, ts),
		fmt.Sprintf(`CREATE TABLE wp_docs (id %s, name VARCHAR(190) NOT NULL, due %s NULL, active BOOLEAN NOT NULL DEFAULT FALSE, meta TEXT NULL, kind VARCHAR(190) NOT NULL DEFAULT 'db-default')`, idCol, ts),
		fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(190) NOT NULL, record_id BIGINT NULL, action VARCHAR(190) NOT NULL, summary TEXT NOT NULL, changes TEXT NULL, created_at %s NULL)`, idCol, ts),
	} {
		if _, err := conn.ExecContext(dctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() {
		for _, tbl := range tables {
			_, _ = conn.ExecContext(dctx, `DROP TABLE IF EXISTS `+tbl)
		}
	})

	e := &wpEnv{driver: driver, calls: map[string]int{}}
	p := asaka.New("Wp Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.EnableActivityLog = true
	p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }
	// X-Tenant: a number is that tenant, "all" reads every tenant, none says nothing.
	p.WithTenantScope("tenant_id", func(ctx context.Context) (any, bool) {
		r, ok := ctx.(*web.Request)
		if !ok {
			return nil, false
		}
		switch v := r.Header.Get("X-Tenant"); v {
		case "":
			return nil, false
		case "all":
			return asaka.AllTenants, true
		default:
			var n int64
			_, _ = fmt.Sscan(v, &n)
			return n, true
		}
	})
	p.Register(wpResources(e)...)
	for _, m := range mutate {
		m(e, p)
	}
	e.panel = p
	e.client = laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Routes:  laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "SESSION_DRIVER": "memory", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	e.ctx = e.client.Context()
	return e
}

// as sends requests as a user of the tenant ("" is no tenant, "all" is every tenant).
func (e *wpEnv) as(tenant string) *laraveltest.Client {
	c := e.client.ActingAs(&WpUser{ID: 1}).WithoutRedirects().WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
	if tenant != "" {
		c = c.WithHeader("X-Tenant", tenant)
	}
	return c
}

func wpSeed[T any](t *testing.T, e *wpEnv, rows ...T) []T {
	t.Helper()
	for i := range rows {
		if err := model.Create(event.Muted(e.ctx), &rows[i]); err != nil {
			t.Fatal(err)
		}
	}
	return rows
}

func (e *wpEnv) exec(t *testing.T, q string) {
	t.Helper()
	if _, err := db.From(e.ctx).ExecContext(e.ctx, q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (e *wpEnv) scalar(t *testing.T, q string) string {
	t.Helper()
	var s any
	if err := db.From(e.ctx).QueryRowContext(e.ctx, q).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	if b, ok := s.([]byte); ok {
		return string(b)
	}
	if s == nil {
		return "NULL"
	}
	return fmt.Sprint(s)
}

func (e *wpEnv) activities(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := db.From(e.ctx).QueryRowContext(e.ctx, fmt.Sprintf(`SELECT COUNT(*) FROM activity_logs WHERE action = '%s'`, action)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wpStatus(t *testing.T, what string, res *webtest.Response, want int) {
	t.Helper()
	rsStatus(t, what, res, want)
}

// 1: a panel that cannot tell the tenant reads no rows and refuses writes.
func TestTenantUnknownReadsNothingAndRefusesWrites(t *testing.T) {
	e := wpSetup(t)
	parents := wpSeed(t, e, WpParent{Name: "p1", TenantID: 1}, WpParent{Name: "p2", TenantID: 2})
	id := fmt.Sprint(parents[0].ID)

	none := e.as("")
	res := none.Get("/admin/wp-parents").AssertOK()
	if ids := rsIDs(t, rsPage(t, res)["records"]); len(ids) != 0 {
		t.Errorf("an unknown tenant reads %v", ids)
	}
	wpStatus(t, "show", none.Get("/admin/wp-parents/"+id), http.StatusNotFound)
	wpStatus(t, "csv", none.Get("/admin/wp-parents/export.csv"), http.StatusOK)
	if body := none.Get("/admin/wp-parents/export.csv").Body; strings.Contains(body, "p1") {
		t.Errorf("the CSV of an unknown tenant: %s", body)
	}
	wpStatus(t, "create", none.PostJSON("/admin/wp-parents", map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "update", none.PutJSON("/admin/wp-parents/"+id, map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "delete", none.DeleteJSON("/admin/wp-parents/"+id), http.StatusForbidden)
	wpStatus(t, "bulk delete", none.PostJSON("/admin/wp-parents/bulk-delete", map[string]any{"ids": []int64{parents[0].ID}}), http.StatusForbidden)
	if n := e.scalar(t, `SELECT COUNT(*) FROM wp_parents`); n != "2" {
		t.Fatalf("%s parents left, want 2", n)
	}
	if got := e.scalar(t, `SELECT name FROM wp_parents WHERE id = `+id); got != "p1" {
		t.Fatalf("the parent is %q", got)
	}

	// A tenant that is known sees its own rows, and AllTenants sees every row and may write.
	if ids := rsIDs(t, rsPage(t, e.as("1").Get("/admin/wp-parents").AssertOK())["records"]); len(ids) != 1 {
		t.Errorf("tenant 1 reads %v", ids)
	}
	if ids := rsIDs(t, rsPage(t, e.as("all").Get("/admin/wp-parents").AssertOK())["records"]); len(ids) != 2 {
		t.Errorf("AllTenants reads %v, want both", ids)
	}
	wpStatus(t, "AllTenants update", e.as("all").PutJSON("/admin/wp-parents/"+id, map[string]any{"name": "all"}), http.StatusSeeOther)
}

// 1b: WithTenancy picks the first tenant of ListTenants, and a tenant that the user lost is replaced, calling ListTenants once a request.
func TestTenancySelectsTheFirstTenantAndChecksTheSessionOnceARequest(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	list := []asaka.TenantOption{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}}
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		p.TenantResolver = nil
		p.Tenancy = &asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			return list, nil
		}}
	})
	wpSeed(t, e, WpParent{Name: "p1", TenantID: 1}, WpParent{Name: "p2", TenantID: 2})
	c := e.client.ActingAs(&WpUser{ID: 1}).WithoutRedirects().WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")

	// No tenant in the session: the first one is chosen.
	mu.Lock()
	calls = 0
	mu.Unlock()
	res := c.Get("/admin/wp-parents").AssertOK()
	if ids := rsIDs(t, rsPage(t, res)["records"]); len(ids) != 1 {
		t.Fatalf("with no tenant chosen the list has %v, want tenant 1's row", ids)
	}
	mu.Lock()
	if calls != 1 {
		t.Errorf("ListTenants ran %d times in the request, want 1", calls)
	}
	mu.Unlock()

	// A tenant that is in the session but not in the list is replaced.
	s := e.client.WithSession(map[string]any{"asaka_tenant_id_admin": "9"}).ActingAs(&WpUser{ID: 1}).WithoutRedirects().WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
	if ids := rsIDs(t, rsPage(t, s.Get("/admin/wp-parents").AssertOK())["records"]); len(ids) != 1 {
		t.Errorf("a tenant that is not listed read %v", ids)
	}
	// One that is listed stays.
	s = e.client.WithSession(map[string]any{"asaka_tenant_id_admin": "2"}).ActingAs(&WpUser{ID: 1}).WithoutRedirects().WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
	body := s.Get("/admin/wp-parents").AssertOK().Body
	if !strings.Contains(body, "p2") || strings.Contains(body, "p1") {
		t.Errorf("the tenant of the session is not used: %.300s", body)
	}
}

// 2: a change of a related record goes through the Resource of its table.
func TestRelatedUpdateAndDeleteGoThroughTheChildResource(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	kids := wpSeed(t, e,
		WpChild{ParentID: &pid, Name: "kid", TenantID: 1},
		WpChild{ParentID: &pid, Name: "locked", TenantID: 1},
		WpChild{ParentID: &pid, Name: "secret", TenantID: 1},
		WpChild{ParentID: &pid, Name: "other tenant", TenantID: 2},
	)
	as := e.as("1")
	base := "/admin/wp-parents/" + fmt.Sprint(pid) + "/related/children/"

	// update: hooks run, the policy of the record and the Scope and the tenant of the child Resource apply.
	wpStatus(t, "update", as.PutJSON(base+fmt.Sprint(kids[0].ID), map[string]any{"name": "renamed"}), http.StatusOK)
	if e.took("child.before_update") != 1 || e.took("child.after_update") != 1 {
		t.Errorf("update hooks ran %d and %d times, want 1 and 1", e.took("child.before_update"), e.took("child.after_update"))
	}
	wpStatus(t, "update of a locked child", as.PutJSON(base+fmt.Sprint(kids[1].ID), map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "update of a child out of the Scope", as.PutJSON(base+fmt.Sprint(kids[2].ID), map[string]any{"name": "x"}), http.StatusNotFound)
	wpStatus(t, "update of a child of another tenant", as.PutJSON(base+fmt.Sprint(kids[3].ID), map[string]any{"name": "x"}), http.StatusNotFound)
	if got := e.scalar(t, fmt.Sprintf(`SELECT name FROM wp_children WHERE id = %d`, kids[1].ID)); got != "locked" {
		t.Fatalf("a refused update changed the child to %q", got)
	}

	// delete: soft (the child Resource has SoftDeletes), hooks run, the policy applies.
	wpStatus(t, "delete of a locked child", as.DeleteJSON(base+fmt.Sprint(kids[1].ID)), http.StatusForbidden)
	wpStatus(t, "delete of a child out of the Scope", as.DeleteJSON(base+fmt.Sprint(kids[2].ID)), http.StatusNotFound)
	wpStatus(t, "delete", as.DeleteJSON(base+fmt.Sprint(kids[0].ID)), http.StatusOK)
	if got := e.scalar(t, fmt.Sprintf(`SELECT deleted_at IS NOT NULL FROM wp_children WHERE id = %d`, kids[0].ID)); got != "1" && got != "true" {
		t.Fatalf("the child was not soft deleted (%q)", got)
	}
	if e.took("child.before_delete") != 1 || e.took("child.after_delete") != 1 {
		t.Errorf("delete hooks ran %d and %d times, want 1 and 1", e.took("child.before_delete"), e.took("child.after_delete"))
	}
	// A child that is in the trash cannot be changed again.
	wpStatus(t, "update of a deleted child", as.PutJSON(base+fmt.Sprint(kids[0].ID), map[string]any{"name": "again"}), http.StatusNotFound)
	// And an unknown tenant writes nothing.
	wpStatus(t, "update with no tenant", e.as("").PutJSON(base+fmt.Sprint(kids[1].ID), map[string]any{"name": "x"}), http.StatusForbidden)
}

// 2b: CanUpdate and CanDelete of the tab are still needed.
func TestRelatedWritesNeedTheTabsOwnPermission(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		rel := &p.Resources[0].Relations[0]
		rel.CanUpdate, rel.CanDelete, rel.CanDissociate = false, false, false
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	kid := wpSeed(t, e, WpChild{ParentID: &pid, Name: "kid", TenantID: 1})[0]
	base := "/admin/wp-parents/" + fmt.Sprint(pid) + "/related/children/"
	wpStatus(t, "update", e.as("1").PutJSON(base+fmt.Sprint(kid.ID), map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "delete", e.as("1").DeleteJSON(base+fmt.Sprint(kid.ID)), http.StatusForbidden)
	wpStatus(t, "dissociate", e.as("1").DeleteJSON(base+"detach/"+fmt.Sprint(kid.ID)), http.StatusForbidden)
}

// 2c: CanDissociate sets the foreign key to NULL, through the policy of the child, and does not delete.
func TestRelatedDissociateClearsTheForeignKey(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	kids := wpSeed(t, e, WpChild{ParentID: &pid, Name: "kid", TenantID: 1}, WpChild{ParentID: &pid, Name: "locked", TenantID: 1})
	base := "/admin/wp-parents/" + fmt.Sprint(pid) + "/related/children/detach/"
	wpStatus(t, "dissociate of a locked child", e.as("1").DeleteJSON(base+fmt.Sprint(kids[1].ID)), http.StatusForbidden)
	wpStatus(t, "dissociate", e.as("1").DeleteJSON(base+fmt.Sprint(kids[0].ID)), http.StatusOK)
	if got := e.scalar(t, fmt.Sprintf(`SELECT parent_id FROM wp_children WHERE id = %d`, kids[0].ID)); got != "NULL" {
		t.Fatalf("parent_id = %q, want NULL", got)
	}
	if got := e.scalar(t, fmt.Sprintf(`SELECT deleted_at FROM wp_children WHERE id = %d`, kids[0].ID)); got != "NULL" {
		t.Fatalf("the child was deleted (%q)", got)
	}
	if e.took("child.before_update") != 1 {
		t.Errorf("the update hook ran %d times", e.took("child.before_update"))
	}
	if e.activities(t, "related_dissociated") != 1 {
		t.Errorf("no activity of the dissociation")
	}
}

// 2d: a CanDissociate on a foreign key that cannot be NULL stops the application at startup.
func TestCanDissociateNeedsANullableForeignKey(t *testing.T) {
	_, _, dialect := mbDriver(t)
	strict := &asaka.Resource{Slug: "wp-strict", Model: asaka.Model[WpStrict](), Label: "Strict", Columns: []asaka.Column{asaka.TextColumn("name", "Name")}}
	parent := &asaka.Resource{Slug: "wp-parents", Model: asaka.Model[WpParent](), Label: "Parents", Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
		Relations: []asaka.RelationTab{{Slug: "strict", Label: "Strict", Table: "wp_strict", ForeignKey: "parent_id", CanDissociate: true}}}
	p := asaka.New("P", "/p").WithoutAuth().WithDialect(dialect)
	p.Register(parent, strict)
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "parent_id") || !strings.Contains(err.Error(), "CanDissociate") {
		t.Fatalf("Package = %v, want an error that names CanDissociate and parent_id", err)
	}
}

// 3 and 4: a raw restore and force delete look at the policy of the record; a force delete takes only what is in the trash.
func TestRawRestoreAndForceDeleteCheckThePolicyAndTheTrash(t *testing.T) {
	e := wpSetup(t)
	raws := make([]int64, 0, 4)
	for _, name := range []string{"ok", "locked", "live"} {
		trashed := "NULL"
		if name != "live" {
			trashed = "CURRENT_TIMESTAMP"
		}
		e.exec(t, fmt.Sprintf(`INSERT INTO wp_raw (name, deleted_at, created_at, updated_at) VALUES ('%s', %s, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, name, trashed))
	}
	for _, name := range []string{"ok", "locked", "live"} {
		var id int64
		if err := db.From(e.ctx).QueryRowContext(e.ctx, fmt.Sprintf(`SELECT id FROM wp_raw WHERE name = '%s'`, name)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		raws = append(raws, id)
	}
	as := e.as("1")
	wpStatus(t, "restore of a locked record", as.PostJSON("/admin/wp-raw/_api/restore/"+fmt.Sprint(raws[1]), nil), http.StatusForbidden)
	wpStatus(t, "force delete of a locked record", as.DeleteJSON("/admin/wp-raw/_api/force-delete/"+fmt.Sprint(raws[1])), http.StatusForbidden)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_raw WHERE name = 'locked' AND deleted_at IS NOT NULL`) != "1" {
		t.Fatal("a refused restore or force delete changed the record")
	}
	wpStatus(t, "force delete of a live record", as.DeleteJSON("/admin/wp-raw/_api/force-delete/"+fmt.Sprint(raws[2])), http.StatusNotFound)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_raw WHERE name = 'live'`) != "1" {
		t.Fatal("a force delete removed a record that was not in the trash")
	}
	wpStatus(t, "force delete of a trashed record", as.DeleteJSON("/admin/wp-raw/_api/force-delete/"+fmt.Sprint(raws[0])), http.StatusSeeOther)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_raw WHERE name = 'ok'`) != "0" {
		t.Fatal("a trashed record was not force deleted")
	}

	// The same on a Resource with a Model.
	pid := int64(1)
	kids := wpSeed(t, e, WpChild{ParentID: &pid, Name: "live kid", TenantID: 1})
	wpStatus(t, "model force delete of a live record", as.DeleteJSON("/admin/wp-children/_api/force-delete/"+fmt.Sprint(kids[0].ID)), http.StatusNotFound)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_children WHERE name = 'live kid'`) != "1" {
		t.Fatal("a model force delete removed a record that was not in the trash")
	}
}

// 5: a create-option goes through the Resource of the target table, and is allowed by the screen that asks.
func TestCreateOptionGoesThroughTheTargetResource(t *testing.T) {
	e := wpSetup(t)
	as := e.as("1")
	path := "/admin/wp-parents/_api/options/tag_id/create"

	wpStatus(t, "create option", as.PostJSON(path, map[string]any{"name": "new tag", "_screen": "create"}), http.StatusCreated)
	if e.took("tag.before_create") != 1 || e.took("tag.after_create") != 1 {
		t.Errorf("the hooks of the target ran %d and %d times", e.took("tag.before_create"), e.took("tag.after_create"))
	}
	if got := e.scalar(t, `SELECT tenant_id FROM wp_tags WHERE name = 'new tag'`); got != "1" {
		t.Errorf("the tag has tenant %q, want 1", got)
	}
	wpStatus(t, "no tenant", e.as("").PostJSON(path, map[string]any{"name": "x", "_screen": "create"}), http.StatusForbidden)

	// The policy of the target says no.
	e.mu.Lock()
	e.calls["deny_tag_create"] = 1
	e.mu.Unlock()
	wpStatus(t, "create option refused by the target", as.PostJSON(path, map[string]any{"name": "refused", "_screen": "create"}), http.StatusForbidden)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_tags WHERE name = 'refused'`) != "0" {
		t.Fatal("a refused create option wrote the tag")
	}
}

func TestCreateOptionIsAllowedByTheScreenThatAsks(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{CanCreate: func(*web.Request) bool { return false }}
	})
	as := e.as("1")
	path := "/admin/wp-parents/_api/options/tag_id/create"
	// The parent may not be created, but may be edited: the edit screen is allowed, the create screen is not.
	wpStatus(t, "from the create page", as.PostJSON(path, map[string]any{"name": "a", "_screen": "create"}), http.StatusForbidden)
	wpStatus(t, "from the edit page", as.PostJSON(path, map[string]any{"name": "b", "_screen": "edit"}), http.StatusCreated)
	// An old page that names no screen: Create or Update of the current Resource.
	wpStatus(t, "from nowhere", as.PostJSON(path, map[string]any{"name": "c"}), http.StatusCreated)
}

// 6: an attach checks the related id against the Resource of its table, and attach and detach are in the activity log.
func TestAttachChecksTheRelatedIDAndWritesActivity(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	tags := wpSeed(t, e, WpTag{Name: "good", TenantID: 1}, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "foreign", TenantID: 2})
	as := e.as("1")
	base := "/admin/wp-parents/" + fmt.Sprint(parent.ID) + "/related/tags/"

	wpStatus(t, "attach out of the Scope", as.PostJSON(base+"attach", map[string]any{"related_id": tags[1].ID}), http.StatusNotFound)
	wpStatus(t, "attach of another tenant", as.PostJSON(base+"attach", map[string]any{"related_id": tags[2].ID}), http.StatusNotFound)
	wpStatus(t, "attach of nothing", as.PostJSON(base+"attach", map[string]any{"related_id": 99999}), http.StatusNotFound)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_pivot`) != "0" {
		t.Fatal("a refused attach wrote the pivot")
	}
	wpStatus(t, "attach", as.PostJSON(base+"attach", map[string]any{"related_id": tags[0].ID}), http.StatusCreated)
	if e.activities(t, "related_attached") != 1 {
		t.Errorf("no activity of the attach")
	}
	wpStatus(t, "detach", as.DeleteJSON(base+"detach/"+fmt.Sprint(tags[0].ID)), http.StatusOK)
	if e.activities(t, "related_detached") != 1 {
		t.Errorf("no activity of the detach")
	}
	if e.scalar(t, `SELECT COUNT(*) FROM wp_pivot`) != "0" {
		t.Fatal("the detach did not remove the pivot row")
	}
}

// 7: a synchronous CSV import calls the hooks as the asynchronous one does.
func TestSyncImportCallsTheCreateHooks(t *testing.T) {
	e := wpSetup(t)
	as := e.as("1")
	for _, tc := range []struct{ slug, prefix string }{{"wp-raw", "raw"}, {"wp-children", "child"}} {
		res := as.PostJSON("/admin/"+tc.slug+"/import.csv", map[string]any{"csv": "name\nfine\nbad\nalso fine\n"})
		if res.Status != http.StatusFound && res.Status != http.StatusSeeOther {
			t.Fatalf("%s import: status %d %s", tc.slug, res.Status, res.Body)
		}
		if got := e.took(tc.prefix + ".before_create"); got != 3 {
			t.Errorf("%s: BeforeCreate ran %d times, want 3", tc.slug, got)
		}
		if got := e.took(tc.prefix + ".after_create"); got != 2 {
			t.Errorf("%s: AfterCreate ran %d times, want 2 (one row was refused)", tc.slug, got)
		}
	}
	if e.scalar(t, `SELECT COUNT(*) FROM wp_raw WHERE name = 'bad'`) != "0" || e.scalar(t, `SELECT COUNT(*) FROM wp_raw`) != "2" {
		t.Error("the refused row was imported, or an allowed one was not")
	}
}

// 8: Cmd+K drops the rows that the policy of the record refuses to show.
func TestCmdKDropsRowsTheRecordPolicyDenies(t *testing.T) {
	e := wpSetup(t)
	wpSeed(t, e, WpChild{Name: "visible kid", TenantID: 1}, WpChild{Name: "nosee kid", TenantID: 1})
	body := e.as("1").Get("/admin/search?q=kid").AssertOK().Body
	if !strings.Contains(body, "visible kid") || strings.Contains(body, "nosee") {
		t.Errorf("Cmd+K = %s, want the visible kid and not the other", body)
	}
}

// 9: a soft delete of a Model calls its Deleting hook first, and an error stops it.
func TestSoftDeleteCallsTheModelsDeletingHook(t *testing.T) {
	e := wpSetup(t)
	kids := wpSeed(t, e, WpChild{Name: "fine", TenantID: 1}, WpChild{Name: "nodelete", TenantID: 1}, WpChild{Name: "bulk", TenantID: 1})
	as := e.as("1")
	wpDeleting.Lock()
	wpDeleting.n = 0
	wpDeleting.Unlock()

	wpStatus(t, "delete", as.DeleteJSON("/admin/wp-children/"+fmt.Sprint(kids[0].ID)), http.StatusSeeOther)
	res := as.DeleteJSON("/admin/wp-children/" + fmt.Sprint(kids[1].ID))
	if res.Status < 400 {
		t.Errorf("a delete that Deleting refused answered %d", res.Status)
	}
	if e.scalar(t, fmt.Sprintf(`SELECT deleted_at IS NULL FROM wp_children WHERE id = %d`, kids[1].ID)) == "0" {
		t.Error("a child that Deleting refused was soft deleted")
	}
	as.PostJSON("/admin/wp-children/bulk-delete", map[string]any{"ids": []int64{kids[2].ID}})
	wpDeleting.Lock()
	n := wpDeleting.n
	wpDeleting.Unlock()
	if n != 3 {
		t.Errorf("Deleting ran %d times, want 3 (delete, refused delete, bulk delete)", n)
	}
}

// 10: a reorder works on every database.
func TestReorderWorksOnEveryDatabase(t *testing.T) {
	e := wpSetup(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		e.exec(t, fmt.Sprintf(`INSERT INTO wp_raw (name, created_at, updated_at) VALUES ('%s', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, n))
	}
	var ids []int64
	rows, err := db.From(e.ctx).QueryContext(e.ctx, `SELECT id FROM wp_raw ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	_ = rows.Close()

	// c, a, b move to 1, 2, 3; d is not named and stays at 0.
	wpStatus(t, "reorder", e.as("1").PostJSON("/admin/wp-raw/reorder", map[string]any{"ids": []int64{ids[2], ids[0], ids[1]}}), http.StatusOK)
	for i, want := range map[int]string{0: "2", 1: "3", 2: "1", 3: "0"} {
		if got := e.scalar(t, fmt.Sprintf(`SELECT sort_order FROM wp_raw WHERE id = %d`, ids[i])); got != want {
			t.Errorf("the record %d has sort_order %s, want %s", i, got, want)
		}
	}
}

// 11: the asynchronous import is in the activity log; a related list leaves out deleted children; a related create refuses a tab of the wrong type.
func TestAsyncImportWritesActivity(t *testing.T) {
	e := wpSetup(t)
	wpStatus(t, "import", e.as("1").PostJSON("/admin/wp-raw/import-async", map[string]any{"csv": "name\none\ntwo\n"}), http.StatusAccepted)
	if e.activities(t, "import_csv") != 1 {
		t.Errorf("the asynchronous import is not in the activity log")
	}
}

func TestRelatedListLeavesOutDeletedChildren(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	wpSeed(t, e, WpChild{ParentID: &pid, Name: "alive", TenantID: 1})
	gone := wpSeed(t, e, WpChild{ParentID: &pid, Name: "gone kid", TenantID: 1})[0]
	e.exec(t, fmt.Sprintf(`UPDATE wp_children SET deleted_at = CURRENT_TIMESTAMP WHERE id = %d`, gone.ID))
	body := e.as("1").Get("/admin/wp-parents/" + fmt.Sprint(pid) + "/related/children").AssertOK().Body
	if !strings.Contains(body, "alive") || strings.Contains(body, "gone kid") {
		t.Errorf("the related list = %s", body)
	}
}

func TestRelatedCreateAndUpdateCheckTheTabsType(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	tag := wpSeed(t, e, WpTag{Name: "t", TenantID: 1})[0]
	base := "/admin/wp-parents/" + fmt.Sprint(parent.ID) + "/related/tags"
	wpStatus(t, "create on a many to many tab", e.as("1").PostJSON(base, map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "update on a many to many tab", e.as("1").PutJSON(base+"/"+fmt.Sprint(tag.ID), map[string]any{"name": "x"}), http.StatusForbidden)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_tags`) != "1" {
		t.Fatal("a related create wrote a row on a tab that is not has_many")
	}
}

// A-fix-1: a name hidden by a field hides the column of that name too.
func TestAHiddenFieldHidesTheColumnOfTheSameName(t *testing.T) {
	e := fpSetup(t, func(run *rsRun) *asaka.Resource {
		return fpResource("fp-union", run, func(res *asaka.Resource) {
			res.Columns[1] = asaka.TextColumn("wholesale", fpSecretLabel).MakeSearchable().MakeSortable() // the column has no rule
		})
	})
	items := fpSeed(t, e)
	for what, path := range map[string]string{
		"list":   "/admin/fp-union",
		"search": "/admin/fp-union?search=Widget",
		"sorted": "/admin/fp-union?sort=wholesale",
		"csv":    "/admin/fp-union/export.csv",
		"view":   "/admin/fp-union/" + fmt.Sprint(items[0].ID),
	} {
		body := e.as(false).Get(path).AssertOK().Body
		if strings.Contains(body, fpSecret) || strings.Contains(body, fpSecretLabel) {
			t.Errorf("%s shows the column that its field hides: %.300s", what, body)
		}
	}
}

// A-fix-1b: a name hidden by an infolist entry hides the column and the field.
func TestAHiddenInfolistEntryHidesTheNameEverywhere(t *testing.T) {
	e := fpSetup(t, func(run *rsRun) *asaka.Resource {
		return fpResource("fp-entry", run, func(res *asaka.Resource) {
			res.Columns[1] = asaka.TextColumn("wholesale", fpSecretLabel).MakeSearchable()
			res.Fields[1] = asaka.TextInput("wholesale", fpSecretLabel)
			res.InfolistSchema = []asaka.InfolistNode{
				asaka.EntryNode(asaka.InfolistEntry{Name: "name", Label: "Name", Type: "text"}),
				asaka.EntryNode(asaka.InfolistEntry{Name: "wholesale", Label: fpSecretLabel, Type: "text"}).VisibleFor(asaka.Allows(fpAdminOnly)),
			}
		})
	})
	items := fpSeed(t, e)
	for what, path := range map[string]string{
		"list":   "/admin/fp-entry",
		"edit":   "/admin/fp-entry/" + fmt.Sprint(items[0].ID) + "/edit",
		"view":   "/admin/fp-entry/" + fmt.Sprint(items[0].ID),
		"csv":    "/admin/fp-entry/export.csv",
		"search": "/admin/search?q=Widget",
	} {
		body := e.as(false).Get(path).AssertOK().Body
		if strings.Contains(body, fpSecret) || strings.Contains(body, fpSecretLabel) {
			t.Errorf("%s shows a name that an infolist entry hides: %.300s", what, body)
		}
	}
}

// A-fix-4: the tab of a relation hides what its own rules and the rules of the child Resource hide.
func TestRelationTabsHonourFieldPermissions(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		// The child Resource hides secret_note from everyone but an admin, and the tab hides name from a user with no tenant 9.
		p.Resources[1].Columns = append(p.Resources[1].Columns, asaka.TextColumn("secret_note", "Note").VisibleFor(func(*web.Request) bool { return false }))
		tab := &p.Resources[0].Relations[0]
		tab.Fields = append(tab.Fields, asaka.TextInput("own_field", "Own").VisibleFor(func(*web.Request) bool { return false }))
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	wpSeed(t, e, WpChild{ParentID: &pid, Name: "kid", TenantID: 1})
	e.exec(t, `UPDATE wp_children SET secret_note = 'CHILD-SECRET-NOTE'`)
	body := e.as("1").Get("/admin/wp-parents/" + fmt.Sprint(pid) + "/related/children").AssertOK().Body
	if strings.Contains(body, "CHILD-SECRET-NOTE") || strings.Contains(body, "secret_note") {
		t.Errorf("the related list shows a column that the child Resource hides: %s", body)
	}
	page := e.as("1").Get("/admin/wp-parents/" + fmt.Sprint(pid) + "/edit").AssertOK().Body
	if strings.Contains(page, "own_field") || strings.Contains(page, "secret_note") {
		t.Errorf("the edit page names a hidden column or field of a tab: %.400s", page)
	}
}

// A-fix-3: what the MySQL gaps were.
func TestListCountsAndOptionLabelsWorkOnEveryDatabase(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		p.Resources[1].Tabs = []asaka.TableTab{{Key: "all", Label: "All"}, {Key: "ones", Label: "Ones", WhereSQL: `base."name" LIKE $1`, WhereArgs: []any{"one%"}}}
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	wpSeed(t, e, WpChild{Name: "one", TenantID: 1}, WpChild{Name: "two", TenantID: 1})
	tag := wpSeed(t, e, WpTag{Name: "Label", TenantID: 1})[0]
	_ = tag

	props := rsPage(t, e.as("1").Get("/admin/wp-children").AssertOK())
	schema, _ := props["schema"].(map[string]any)
	counts := map[string]float64{}
	for _, tab := range schema["tabs"].([]any) {
		m := tab.(map[string]any)
		counts[m["key"].(string)], _ = m["count"].(float64)
	}
	if counts["all"] != 2 || counts["ones"] != 1 {
		t.Errorf("tab counts = %v, want all 2 and ones 1", counts)
	}
	navCount := -1.0
	for _, item := range props["navigation"].([]any) {
		if m := item.(map[string]any); m["slug"] == "wp-children" {
			navCount, _ = m["count"].(float64)
		}
	}
	if navCount != 2 {
		t.Errorf("the navigation count = %v, want 2", navCount)
	}
	body := e.as("1").Get("/admin/wp-parents/" + fmt.Sprint(parent.ID) + "/related/tags/attachable").AssertOK().Body
	if !strings.Contains(body, `"Label"`) {
		t.Errorf("the attachable label = %s, want the text", body)
	}
	if e.as("1").Get("/admin/wp-children/export.pdf").Status != http.StatusOK {
		t.Errorf("the PDF list does not work")
	}
}

// Follow-up 1: a related create goes through the Resource of the child table.
func TestRelatedCreateGoesThroughTheChildResource(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	base := "/admin/wp-parents/" + fmt.Sprint(parent.ID) + "/related/children"
	as := e.as("1")

	wpStatus(t, "create", as.PostJSON(base, map[string]any{"name": "new kid"}), http.StatusCreated)
	if e.took("child.before_create") != 1 || e.took("child.after_create") != 1 {
		t.Errorf("create hooks ran %d and %d times, want 1 and 1", e.took("child.before_create"), e.took("child.after_create"))
	}
	if got := e.scalar(t, `SELECT parent_id FROM wp_children WHERE name = 'new kid'`); got != fmt.Sprint(parent.ID) {
		t.Errorf("parent_id = %q, want %d", got, parent.ID)
	}
	if got := e.scalar(t, `SELECT tenant_id FROM wp_children WHERE name = 'new kid'`); got != "1" {
		t.Errorf("tenant_id = %q, want 1", got)
	}
	// The hook may refuse.
	res := as.PostJSON(base, map[string]any{"name": "bad"})
	if res.Status < 400 || e.scalar(t, `SELECT COUNT(*) FROM wp_children WHERE name = 'bad'`) != "0" {
		t.Errorf("a create that BeforeCreate refused answered %d and wrote a row", res.Status)
	}
	// The policy of the child may refuse.
	e.mu.Lock()
	e.calls["deny_child_create"] = 1
	e.mu.Unlock()
	wpStatus(t, "create refused by the child", as.PostJSON(base, map[string]any{"name": "denied"}), http.StatusForbidden)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_children WHERE name = 'denied'`) != "0" {
		t.Fatal("a refused create wrote the child")
	}
	wpStatus(t, "no tenant", e.as("").PostJSON(base, map[string]any{"name": "x"}), http.StatusForbidden)
}

// Follow-up 2: a refused force delete of a raw record never runs BeforeDelete.
func TestRawForceDeleteChecksBeforeTheHook(t *testing.T) {
	e := wpSetup(t)
	e.exec(t, `INSERT INTO wp_raw (name, created_at, updated_at) VALUES ('live', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	e.exec(t, `INSERT INTO wp_raw (name, deleted_at, created_at, updated_at) VALUES ('locked', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	e.exec(t, `INSERT INTO wp_raw (name, deleted_at, created_at, updated_at) VALUES ('gone', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	id := func(name string) string { return e.scalar(t, `SELECT id FROM wp_raw WHERE name = '`+name+`'`) }
	as := e.as("1")
	wpStatus(t, "live", as.DeleteJSON("/admin/wp-raw/_api/force-delete/"+id("live")), http.StatusNotFound)
	wpStatus(t, "locked", as.DeleteJSON("/admin/wp-raw/_api/force-delete/"+id("locked")), http.StatusForbidden)
	wpStatus(t, "missing", as.DeleteJSON("/admin/wp-raw/_api/force-delete/99999"), http.StatusNotFound)
	if n := e.took("raw.before_delete"); n != 0 {
		t.Fatalf("BeforeDelete ran %d times for refused rows", n)
	}
	wpStatus(t, "trashed", as.DeleteJSON("/admin/wp-raw/_api/force-delete/"+id("gone")), http.StatusSeeOther)
	if e.took("raw.before_delete") != 1 || e.took("raw.after_delete") != 1 {
		t.Errorf("hooks ran %d and %d times for the deleted row, want 1 and 1", e.took("raw.before_delete"), e.took("raw.after_delete"))
	}
}
