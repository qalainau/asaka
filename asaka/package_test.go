package asaka_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/event"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// PkItem is the model of the tables that the package tests serve.
type PkItem struct {
	ID       int64
	Name     string
	TenantID int64
}

func (PkItem) TableName() string { return "pk_items" }

var pkDrivers = []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver}

func pkIDColumn(conn *db.DB) string {
	switch conn.Dialect() {
	case db.MySQL, db.MariaDB:
		return "BIGINT AUTO_INCREMENT PRIMARY KEY"
	case db.SQLite:
		return "INTEGER PRIMARY KEY AUTOINCREMENT"
	}
	return "BIGSERIAL PRIMARY KEY"
}

// pkMigrations are the application's own migrations: the table of PkItem and
// the activity_logs table, which belongs to the application, not to the package.
func pkMigrations() []db.Migration {
	return []db.Migration{{
		Name: "2026_12_06_100000_create_pk_items_table",
		Run: func(ctx context.Context) error {
			conn := db.From(ctx)
			_, err := conn.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE pk_items (id %s, name VARCHAR(190) NOT NULL, tenant_id BIGINT NOT NULL DEFAULT 0)`, pkIDColumn(conn)))
			return err
		},
	}, {
		Name: "2026_12_06_100001_create_activity_logs_table",
		Run: func(ctx context.Context) error {
			conn := db.From(ctx)
			_, err := conn.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(190) NOT NULL, record_id BIGINT NULL, action VARCHAR(190) NOT NULL, summary TEXT NOT NULL, changes TEXT NULL, created_at TIMESTAMP NULL)`, pkIDColumn(conn)))
			return err
		},
	}}
}

func pkPanel(dialect asaka.Dialect, prefix string, mutate ...func(p *asaka.Panel)) *asaka.Panel {
	p := asaka.New("Package Admin", prefix).WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.EnableActivityLog = true
	p.Register(&asaka.Resource{
		Slug:          "pk-items",
		Model:         asaka.Model[PkItem](),
		Label:         "Items",
		SingularLabel: "Item",
		SkipTenant:    true,
		Columns:       []asaka.Column{asaka.TextColumn("name", "Name")},
		Fields:        []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
	})
	for _, m := range mutate {
		m(p)
	}
	return p
}

func pkEnv(dsn string) map[string]string {
	return map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}
}

func pkOptions(panels ...*asaka.Panel) laravel.Options {
	return laravel.Options{
		Drivers:    pkDrivers,
		Packages:   []laravel.Package{asaka.Package(panels...)},
		Migrations: pkMigrations(),
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}
}

// pkApp serves an application whose only link to Asaka is the package.
func pkApp(t *testing.T, build func(dialect asaka.Dialect) []*asaka.Panel) *laraveltest.Client {
	t.Helper()
	_, dsn, dialect := mbDriver(t)
	return laraveltest.New(t, pkOptions(build(dialect)...), laraveltest.RefreshDatabase, laraveltest.Env(pkEnv(dsn)))
}

func pkOne(prefix string, mutate ...func(p *asaka.Panel)) func(asaka.Dialect) []*asaka.Panel {
	return func(d asaka.Dialect) []*asaka.Panel { return []*asaka.Panel{pkPanel(d, prefix, mutate...)} }
}

func pkInertia(c *laraveltest.Client) *laraveltest.Client {
	return c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").WithoutRedirects()
}

func pkSeed(t *testing.T, c *laraveltest.Client, item PkItem) PkItem {
	t.Helper()
	if err := model.Create(event.Muted(c.Context()), &item); err != nil {
		t.Fatalf("seed item: %v", err)
	}
	return item
}

// pkBuild runs laravel.New on an application that is never served, to see
// what its packages say at startup.
func pkBuild(opts laravel.Options) (*laravel.App, error) {
	opts.Config = laraveltest.Config()
	opts.Env = config.NewEnv(nil)
	return laravel.New(opts)
}

func TestPackageAloneServesThePanelAndCRUD(t *testing.T) {
	c := pkApp(t, pkOne("/admin"))

	pkInertia(c).Get("/admin").AssertOK()
	pkInertia(c).Get("/admin/pk-items").AssertOK()
	pkInertia(c).Get("/admin/pk-items/create").AssertOK()
	c.WithoutRedirects().PostJSON("/admin/pk-items", map[string]any{"name": "Widget"}).AssertStatus(http.StatusFound)
	c.AssertDatabaseHas("pk_items", db.Values{"name": "Widget"})
}

func TestPackageMigrationsCreateTheTables(t *testing.T) {
	c := pkApp(t, pkOne("/admin"))

	for _, table := range []string{"asaka_notifications", "asaka_roles", "asaka_user_roles", "activity_logs"} {
		c.AssertDatabaseCount(table, 0)
	}
	// activity_logs is the application's table: the package migrates only its own.
	own, err := laravel.Migrations(laravel.Options{Config: laraveltest.Config(), Env: config.NewEnv(nil), Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(pkPanel(asaka.DialectSQLite, "/admin"))}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range own {
		if !strings.Contains(m.Name, "asaka_") {
			t.Errorf("the package migrates %s; it may only migrate asaka_* tables", m.Name)
		}
	}
	conn := db.From(c.Context())
	rows, err := conn.QueryContext(c.Context(), `SELECT changes FROM activity_logs WHERE 1=0`)
	if err != nil {
		t.Fatalf("activity_logs has no changes column: %v", err)
	}
	_ = rows.Close()

	// The column takes what the panel writes into it.
	item := pkSeed(t, c, PkItem{Name: "Before"})
	c.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/pk-items/%d", item.ID), map[string]any{"name": "After"}).AssertStatus(http.StatusFound)
	var changes *string
	if err := conn.QueryRowContext(c.Context(), `SELECT changes FROM activity_logs WHERE action = 'updated' OR summary <> '' ORDER BY id DESC LIMIT 1`).Scan(&changes); err != nil {
		t.Fatalf("read the activity log: %v", err)
	}
	if changes == nil || !strings.Contains(*changes, "After") {
		t.Fatalf("changes = %v, want the edit's old and new values", changes)
	}
}

// The DDL that the runtime made before v0.15, copied from the code of v0.14.
const (
	oldNotificationsPG = `
		CREATE TABLE IF NOT EXISTS "asaka_notifications" (
			"id" BIGSERIAL PRIMARY KEY,
			"recipient_id" TEXT NOT NULL DEFAULT '',
			"title" TEXT NOT NULL,
			"body" TEXT NOT NULL DEFAULT '',
			"tone" TEXT NOT NULL DEFAULT 'info',
			"icon" TEXT NOT NULL DEFAULT '',
			"actions_json" JSONB NOT NULL DEFAULT '[]'::jsonb,
			"read_at" TIMESTAMPTZ NULL,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`
	oldNotificationsIndex = `
		CREATE INDEX IF NOT EXISTS "idx_asaka_notifications_recipient_read"
		ON "asaka_notifications" ("recipient_id", "read_at", "id" DESC)
	`
	oldNotificationsMySQL = `
			CREATE TABLE IF NOT EXISTS ` + "`asaka_notifications`" + ` (
				` + "`id`" + ` BIGINT AUTO_INCREMENT PRIMARY KEY,
				` + "`recipient_id`" + ` VARCHAR(191) NOT NULL DEFAULT '',
				` + "`title`" + ` VARCHAR(255) NOT NULL,
				` + "`body`" + ` TEXT NOT NULL,
				` + "`tone`" + ` VARCHAR(32) NOT NULL DEFAULT 'info',
				` + "`icon`" + ` VARCHAR(64) NOT NULL DEFAULT '',
				` + "`actions_json`" + ` JSON NOT NULL,
				` + "`read_at`" + ` DATETIME(6) NULL,
				` + "`created_at`" + ` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				INDEX ` + "`idx_asaka_notifications_recipient_read`" + ` (` + "`recipient_id`, `read_at`, `id`" + `)
			)
		`
	oldRolesPG = `
		CREATE TABLE IF NOT EXISTS "asaka_roles" (
			"id" BIGSERIAL PRIMARY KEY,
			"name" TEXT UNIQUE NOT NULL,
			"label" TEXT NOT NULL,
			"permissions_json" JSONB NOT NULL DEFAULT '{}'::jsonb,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			"updated_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`
	oldUserRolesPG = `
		CREATE TABLE IF NOT EXISTS "asaka_user_roles" (
			"id" BIGSERIAL PRIMARY KEY,
			"user_id" TEXT NOT NULL,
			"role_id" BIGINT NOT NULL REFERENCES "asaka_roles"("id") ON DELETE CASCADE,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE("user_id", "role_id")
		)
	`
	oldUserRolesIndexPG = `
		CREATE INDEX IF NOT EXISTS "idx_asaka_user_roles_user_id"
		ON "asaka_user_roles" ("user_id")
	`
)

func TestPackageMigratesOverTablesTheRuntimeCreatedEarlier(t *testing.T) {
	driver, dsn, dialect := mbDriver(t)
	raw, err := db.Open(db.Config{URL: dsn}, pkDrivers...)
	if err != nil {
		t.Fatalf("open %s: %v", driver, err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	ctx := raw.Context(context.Background())

	drop := []string{"asaka_user_roles", "asaka_roles", "asaka_notifications", "activity_logs", "pk_items", "migrations"}
	reset := func() {
		for _, table := range drop {
			_, _ = raw.ExecContext(ctx, `DROP TABLE IF EXISTS `+table)
		}
	}
	reset()
	t.Cleanup(reset)
	exec := func(stmt string) {
		t.Helper()
		if _, err := raw.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("earlier table %q: %v", strings.TrimSpace(stmt)[:40], err)
		}
	}

	// The tables an application that only calls Mount has today, made by the
	// DDL of v0.14. The roles tables exist only on PostgreSQL: the runtime never
	// made them anywhere else.
	switch dialect {
	case asaka.DialectMySQL:
		exec(oldNotificationsMySQL)
	default:
		exec(dialect.RewriteSQL(oldNotificationsPG))
		exec(oldNotificationsIndex)
	}
	if driver == "postgres" {
		exec(oldRolesPG)
		exec(oldUserRolesPG)
		exec(oldUserRolesIndexPG)
	}
	if err := asaka.Notify("Earlier").SendToDatabase(ctx, ""); err != nil {
		t.Fatalf("send a notification: %v", err)
	}
	if driver == "postgres" {
		if _, err := asaka.EnsureRole(ctx, "earlier", "Earlier", nil); err != nil {
			t.Fatalf("EnsureRole on the earlier tables: %v", err)
		}
	}

	// The application's own activity_logs has a shape of its own, and an index
	// with the name that the package once used.
	appMigrations := append(pkMigrations()[:1:1], db.Migration{
		Name: "2026_12_07_000001_create_activity_logs_table",
		Run: func(ctx context.Context) error {
			conn := db.From(ctx)
			if _, err := conn.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(100) NOT NULL, action VARCHAR(100) NOT NULL, actor VARCHAR(100) NOT NULL DEFAULT '', created_at TIMESTAMP NULL)`, pkIDColumn(conn))); err != nil {
				return err
			}
			_, err := conn.ExecContext(ctx, `CREATE INDEX activity_logs_resource_slug_index ON activity_logs (action)`)
			return err
		},
	})

	// No RefreshDatabase: this application migrates the database as it is.
	opts := pkOptions(pkPanel(dialect, "/admin"))
	opts.Migrations = appMigrations
	c := laraveltest.New(t, opts, laraveltest.Env(pkEnv(dsn)))
	c.Command("migrate").AssertSuccessful()

	var notes int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM asaka_notifications`).Scan(&notes); err != nil || notes != 1 {
		t.Fatalf("old notification: count %d, err %v", notes, err)
	}
	for _, table := range []string{"asaka_roles", "asaka_user_roles", "activity_logs"} {
		if _, err := raw.ExecContext(ctx, `SELECT 1 FROM `+table+` WHERE 1=0`); err != nil {
			t.Fatalf("after migrate, %s: %v", table, err)
		}
	}
	// The application's table is what the application made.
	if _, err := raw.ExecContext(ctx, `SELECT actor FROM activity_logs WHERE 1=0`); err != nil {
		t.Fatalf("the application's activity_logs changed: %v", err)
	}
	// A second run has nothing left to do.
	c.Command("migrate").AssertSuccessful()
}

func TestPackageWithoutAccessControlStopsTheApplication(t *testing.T) {
	open := asaka.New("Open", "/open").WithDialect(asaka.DialectSQLite)
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(open)}})
	if err == nil || !strings.Contains(err.Error(), `"/open"`) || !strings.Contains(err.Error(), "no access control") {
		t.Fatalf("New returned %v, want an error that names the panel's prefix", err)
	}

	// WithoutAuth is the same choice as on the Mount path.
	if _, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(open.WithoutAuth())}}); err != nil {
		t.Fatalf("a panel with WithoutAuth: %v", err)
	}
	// Auth that is not enabled is no access control.
	disabled := asaka.New("Disabled", "/disabled")
	disabled.Auth = &asaka.AuthConfig{}
	if _, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(disabled)}}); err == nil || !strings.Contains(err.Error(), `"/disabled"`) {
		t.Fatalf("New returned %v for Auth with Enabled=false", err)
	}
}

func TestPackageReturnsEveryProblemOfTheModelBindings(t *testing.T) {
	p := asaka.New("Bad", "/bad").WithoutAuth()
	// Appended directly, as a hand-built panel could: Register's own check never saw it.
	p.Resources = append(p.Resources,
		&asaka.Resource{Slug: "wrong-table", Table: "elsewhere", Model: asaka.Model[PkItem]()},
		&asaka.Resource{Slug: "no-tenant-column", Model: asaka.Model[PkItem](), Table: "pk_items"},
		&asaka.Resource{Slug: "no-table", Model: asaka.Model[PkItem](), SkipTenant: true},
		nil,
	)
	p.TenantColumn = "branch_id"
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil {
		t.Fatal("New returned no error for a model binding the panel cannot serve")
	}
	for _, want := range []string{`resource "wrong-table"`, `resource "no-tenant-column"`, `resource "no-table"`, "branch_id"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestPackageWithoutPanelsStopsTheApplication(t *testing.T) {
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package()}})
	if err == nil || !strings.Contains(err.Error(), "panel") {
		t.Fatalf("New returned %v, want an error that asks for a panel", err)
	}
}

func routeList(app *laravel.App) []string {
	var out []string
	for _, r := range app.Routes() {
		out = append(out, strings.Join(r.Methods, ",")+" "+r.URI)
	}
	slices.Sort(out)
	return out
}

func TestPackageRegisterTwiceIsTheSameAsOnce(t *testing.T) {
	_, dsn, dialect := mbDriver(t)
	freshApp, err := pkBuild(pkOptions(pkPanel(dialect, "/admin")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = freshApp.Close() })
	wantRoutes := routeList(freshApp)
	wantMigrations, err := laravel.Migrations(pkOptions(pkPanel(dialect, "/admin")))
	if err != nil {
		t.Fatal(err)
	}

	panel := pkPanel(dialect, "/admin")
	resources := len(panel.Resources)
	opts := pkOptions(panel)
	// laravel.Migrations registers the packages as New does: each call is a
	// Register on the same package value, before the application's own.
	for range 2 {
		got, err := laravel.Migrations(opts)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(got, wantMigrations, func(a, b db.Migration) bool { return a.Name == b.Name }) {
			t.Fatalf("migrations differ after another Register: got %d, want %d", len(got), len(wantMigrations))
		}
	}
	app, err := pkBuild(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if got := routeList(app); !slices.Equal(got, wantRoutes) {
		t.Fatalf("routes after three Registers differ from one:\n got %d routes\nwant %d routes", len(got), len(wantRoutes))
	}
	for i := 1; i < len(wantRoutes); i++ {
		if wantRoutes[i] == wantRoutes[i-1] {
			t.Fatalf("route %s is registered twice", wantRoutes[i])
		}
	}
	if len(panel.Resources) != resources {
		t.Fatalf("Register changed the panel: %d resources, had %d", len(panel.Resources), resources)
	}

	c := laraveltest.New(t, opts, laraveltest.Env(pkEnv(dsn)))
	out := commandList(t, c)
	if n := strings.Count(out, "asaka:doctor"); n != 1 {
		t.Fatalf("asaka:doctor listed %d times, want 1:\n%s", n, out)
	}
	names := map[string]int{}
	for _, m := range wantMigrations {
		names[m.Name]++
	}
	for name, n := range names {
		if n != 1 {
			t.Fatalf("migration %s registered %d times", name, n)
		}
	}
	pkInertia(c).Get("/admin").AssertOK()
}

func commandList(t *testing.T, c *laraveltest.Client) string {
	t.Helper()
	res := c.Command("list").AssertSuccessful()
	return res.Stdout + res.Stderr
}

func TestPackageServesTwoPanelsAndRefusesTheSamePrefixTwice(t *testing.T) {
	c := pkApp(t, func(d asaka.Dialect) []*asaka.Panel {
		return []*asaka.Panel{pkPanel(d, "/admin"), pkPanel(d, "/ops")}
	})
	pkInertia(c).Get("/admin/pk-items").AssertOK()
	pkInertia(c).Get("/ops/pk-items").AssertOK()

	_, _, dialect := mbDriver(t)
	_, err := pkBuild(pkOptions(pkPanel(dialect, "/admin"), pkPanel(dialect, "/admin")))
	if err == nil || !strings.Contains(err.Error(), `share the prefix "/admin"`) {
		t.Fatalf("New returned %v, want an error about the shared prefix", err)
	}
}

func TestPackageAddsTheDoctorCommand(t *testing.T) {
	c := pkApp(t, pkOne("/admin"))
	c.Command("list").AssertSuccessful().AssertOutputContains("asaka:doctor").AssertOutputContains("asaka:skill")
	c.Command("asaka:doctor").AssertSuccessful().AssertOutputContains("All Asaka resources match")
	c.Command("asaka:doctor --json").AssertSuccessful().AssertOutputContains(`"ok": true`)

	broken := pkApp(t, pkOne("/admin", func(p *asaka.Panel) {
		p.Resources[0].Columns = append(p.Resources[0].Columns, asaka.TextColumn("ghost", "Ghost"))
	}))
	broken.Command("asaka:doctor").AssertFailed().AssertOutputContains("ghost")
	broken.Command("asaka:doctor --json").AssertFailed().AssertOutputContains(`"ok": false`).AssertOutputContains("ghost")
}

func TestPackageKeepsTheAccessGuards(t *testing.T) {
	user := func(r *web.Request) string { return r.Header.Get("X-User") }
	tenant := func(ctx context.Context) (any, bool) {
		if req, ok := ctx.(*web.Request); ok {
			if v := req.Header.Get("X-Tenant"); v != "" {
				var n int64
				fmt.Sscan(v, &n)
				return n, true
			}
		}
		return nil, false
	}

	t.Run("unauthenticated", func(t *testing.T) {
		c := pkApp(t, func(d asaka.Dialect) []*asaka.Panel {
			return []*asaka.Panel{
				pkPanel(d, "/admin", func(p *asaka.Panel) { p.Guard = nil; p.WithAuth(asaka.AuthConfig{}) }),
				pkPanel(d, "/guarded", func(p *asaka.Panel) {
					p.Guard = func(r *web.Request) *web.Response {
						if user(r) == "" {
							return web.Text("no").WithStatus(http.StatusUnauthorized)
						}
						return nil
					}
				}),
			}
		})
		c.WithoutRedirects().Get("/admin/pk-items").AssertStatus(http.StatusFound).AssertRedirectContains("/admin/login")
		c.WithoutRedirects().PostJSON("/admin/pk-items", map[string]any{"name": "x"}).AssertStatus(http.StatusFound)
		c.AssertDatabaseCount("pk_items", 0)
		c.Get("/guarded/pk-items").AssertStatus(http.StatusUnauthorized)
		pkInertia(c.WithHeader("X-User", "1")).Get("/guarded/pk-items").AssertOK()
	})

	t.Run("other tenant", func(t *testing.T) {
		c := pkApp(t, pkOne("/admin", func(p *asaka.Panel) {
			p.TenantColumn = "tenant_id"
			p.TenantResolver = tenant
			p.Resources[0].SkipTenant = false
		}))
		theirs := pkSeed(t, c, PkItem{Name: "Theirs", TenantID: 2})
		path := fmt.Sprintf("/admin/pk-items/%d", theirs.ID)
		mine := c.WithHeader("X-Tenant", "1").WithoutRedirects()
		pkInertia(mine).Get(path + "/edit").AssertNotFound()
		mine.PutJSON(path, map[string]any{"name": "Hijacked"}).AssertNotFound()
		mine.DeleteJSON(path).AssertNotFound()
		c.AssertDatabaseHas("pk_items", db.Values{"name": "Theirs"})
	})

	t.Run("rbac without permission", func(t *testing.T) {
		driver, _, _ := mbDriver(t)
		c := pkApp(t, pkOne("/admin", func(p *asaka.Panel) {
			p.WithRBAC(asaka.RBACConfig{ResolveUserID: user})
		}))
		item := pkSeed(t, c, PkItem{Name: "Item"})
		nobody := c.WithHeader("X-User", "nobody").WithoutRedirects()
		nobody.Get("/admin/pk-items").AssertForbidden()
		nobody.PostJSON("/admin/pk-items", map[string]any{"name": "x"}).AssertForbidden()
		nobody.DeleteJSON(fmt.Sprintf("/admin/pk-items/%d", item.ID)).AssertForbidden()
		c.AssertDatabaseCount("pk_items", 1)

		if driver != "postgres" {
			// The roles are read with PostgreSQL SQL, so granting one is a PostgreSQL test.
			return
		}
		ctx := c.Context()
		role, err := asaka.EnsureRole(ctx, "viewer", "Viewer", asaka.RolePermissions{"pk-items": {"view": true}})
		if err != nil {
			t.Fatal(err)
		}
		if err := asaka.AssignRole(ctx, "7", role); err != nil {
			t.Fatal(err)
		}
		viewer := c.WithHeader("X-User", "7").WithoutRedirects()
		pkInertia(viewer).Get("/admin/pk-items").AssertOK()
		viewer.PostJSON("/admin/pk-items", map[string]any{"name": "x"}).AssertForbidden()
	})
}

func TestPackageListsGuardedPanelsBeforePublicOnes(t *testing.T) {
	_, _, dialect := mbDriver(t)
	public := func() *asaka.Panel {
		return pkPanel(dialect, "/public", func(p *asaka.Panel) { p.Guard = nil; p.WithoutAuth() })
	}
	guarded := func() *asaka.Panel {
		return pkPanel(dialect, "/admin", func(p *asaka.Panel) {
			p.Resources[0].Fields = append(p.Resources[0].Fields, asaka.FileUploadInput("photo", "Photo"))
		})
	}

	_, err := pkBuild(pkOptions(public(), guarded()))
	if err == nil || !strings.Contains(err.Error(), "list guarded panels first") {
		t.Fatalf("New returned %v, want an error to list the guarded panel first", err)
	}
	for name, panels := range map[string][]*asaka.Panel{"guarded first": {guarded(), public()}, "public alone": {public()}} {
		app, err := pkBuild(pkOptions(panels...))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = app.Close()
	}
}

// A request that checks the roles must not run DDL: on MySQL it would commit the
// test's transaction, and the rows of the test would stay in the database.
func TestRBACCheckDoesNotCommitTheTestTransaction(t *testing.T) {
	driver, dsn, _ := mbDriver(t)
	if driver == "sqlite" {
		return // an in-memory database has no second connection to look from
	}
	c := pkApp(t, pkOne("/admin", func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
	}))
	pkSeed(t, c, PkItem{Name: "Leak"})
	c.WithHeader("X-User", "nobody").WithoutRedirects().Get("/admin/pk-items").AssertForbidden()

	if leaked := leakedRows(t, c, dsn, driver); leaked != 0 {
		t.Fatalf("%d rows of the test were committed", leaked)
	}
}

// leakedRows counts the "Leak" items of the test's database as another
// connection sees them: the rows that the test's transaction committed.
func leakedRows(t *testing.T, c *laraveltest.Client, dsn, driver string) int {
	t.Helper()
	whichDB := `SELECT DATABASE()`
	if driver == "postgres" {
		whichDB = `SELECT current_database()`
	}
	var name string
	if err := db.From(c.Context()).QueryRowContext(c.Context(), whichDB).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	other, err := db.Open(db.Config{URL: u.String()}, pkDrivers...)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var leaked int
	if err := other.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM pk_items WHERE name = 'Leak'`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	return leaked
}

// A notification must not run DDL when its table exists: on MySQL that would commit
// the test's transaction.
func TestNotificationDoesNotCommitTheTestTransaction(t *testing.T) {
	driver, dsn, _ := mbDriver(t)
	if driver == "sqlite" {
		return // an in-memory database has no second connection to look from
	}
	c := pkApp(t, pkOne("/admin"))
	pkSeed(t, c, PkItem{Name: "Leak"})
	if err := asaka.Notify("Hello").SendToDatabase(c.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if leaked := leakedRows(t, c, dsn, driver); leaked != 0 {
		t.Fatalf("%d rows of the test were committed", leaked)
	}
}
