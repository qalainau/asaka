package asaka_test

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func v065Client(t *testing.T, p *asaka.Panel) *laraveltest.Client {
	t.Helper()
	opts := laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{asaka.Package(p)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}
	return laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"DATABASE_URL": "sqlite::memory:",
		"APP_KEY":      "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
	}))
}

func TestV065SharedTagsSuggestionsAndIsolation(t *testing.T) {
	p := asaka.New("Admin", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).
		WithTenancy("tenant_id", asaka.TenantConfig{
			ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
				return []asaka.TenantOption{{ID: "t1", Name: "One"}, {ID: "t2", Name: "Two"}}, nil
			},
		})
	p.TenantResolver = func(context.Context) (any, bool) { return "t1", true }
	p.Register(
		&asaka.Resource{
			Slug:    "products",
			Table:   "products",
			Columns: []asaka.Column{asaka.SharedTagsColumn("topics", "Topics", "topics")},
			Fields:  []asaka.Field{asaka.TagsInput("topics", "Topics").MakeSharedTags("topics")},
		},
		&asaka.Resource{
			Slug:    "secrets",
			Table:   "secrets",
			Policy:  asaka.Policy{CanView: func(*web.Request) bool { return false }},
			Columns: []asaka.Column{asaka.SharedTagsColumn("topics", "Topics", "topics")},
		},
	)

	c := v065Client(t, p)
	ctx := c.Context()

	if err := asaka.SyncSharedTags(ctx, asaka.DialectSQLite, "t1", "products", 1, "topics", []string{"Vegan", " vegan ", "Organic", "C++"}); err != nil {
		t.Fatalf("SyncSharedTags #1: %v", err)
	}
	if err := asaka.SyncSharedTags(ctx, asaka.DialectSQLite, "t1", "products", 2, "topics", []string{"vegan", "Local"}); err != nil {
		t.Fatalf("SyncSharedTags #2: %v", err)
	}
	if err := asaka.SyncSharedTags(ctx, asaka.DialectSQLite, "t1", "secrets", 9, "topics", []string{"TopSecret"}); err != nil {
		t.Fatalf("SyncSharedTags secret: %v", err)
	}
	if err := asaka.SyncSharedTags(ctx, asaka.DialectSQLite, "t2", "products", 3, "topics", []string{"OtherTenantTag"}); err != nil {
		t.Fatalf("SyncSharedTags t2: %v", err)
	}

	tags, err := asaka.TagsOfInTenant(ctx, "t1", "products", 1, "topics")
	if err != nil || len(tags) != 3 {
		t.Fatalf("TagsOfInTenant = (%v, %v)", tags, err)
	}

	resp := c.Get("/admin/_tags/topics").AssertOK().JSON[struct {
		Tags []string `json:"tags"`
	}]()
	if len(resp.Tags) == 0 || resp.Tags[0] != "Vegan" {
		t.Fatalf("expected most-used 'Vegan' first, got %v", resp.Tags)
	}
	for _, tag := range resp.Tags {
		if tag == "TopSecret" || tag == "OtherTenantTag" {
			t.Fatalf("leaked tag %q in %v", tag, resp.Tags)
		}
	}
}

func TestV065MediaLibraryDBAndHelpers(t *testing.T) {
	p := asaka.New("Admin", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite)
	p.Register(&asaka.Resource{
		Slug:    "products",
		Table:   "products",
		Columns: []asaka.Column{asaka.MediaColumn("photos", "Photos")},
		Fields:  []asaka.Field{asaka.MediaField("photos", "Photos").MakeImage().WithMaxFiles(4)},
	})
	c := v065Client(t, p)
	ctx := c.Context()

	id, err := asaka.AddMedia(ctx, asaka.NewMedia{
		Resource:   "products",
		RecordID:   42,
		Collection: "photos",
		Path:       "admin/products/seed.png",
		Filename:   "seed.png",
		MimeType:   "image/png",
		SizeBytes:  1024,
		Width:      1600,
		Height:     800,
		Alt:        "Hero shot",
	})
	if err != nil || id <= 0 {
		t.Fatalf("AddMedia = (%d, %v)", id, err)
	}
	items, err := asaka.MediaOf(ctx, "products", 42, "photos")
	if err != nil || len(items) != 1 || items[0].Alt != "Hero shot" {
		t.Fatalf("MediaOf = (%+v, %v)", items, err)
	}
	many, err := asaka.MediaOfMany(ctx, "products", []any{42, 99}, "photos")
	if err != nil || len(many["42"]) != 1 || len(many["99"]) != 0 {
		t.Fatalf("MediaOfMany = (%+v, %v)", many, err)
	}
}

func TestV065UserDashboardsPermissionsAndQueries(t *testing.T) {
	canViewOrders := true
	canSeeAmount := true

	p := asaka.New("Admin", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).WithUserDashboards(true)
	p.NotificationRecipient = func(r *web.Request) string { return r.Header.Get("X-User") }
	p.Register(&asaka.Resource{
		Slug:  "orders",
		Table: "orders",
		Policy: asaka.Policy{
			CanView: func(*web.Request) bool { return canViewOrders },
		},
		Columns: []asaka.Column{
			asaka.TextColumn("status", "Status"),
			asaka.MoneyColumn("amount", "Amount").WithCurrency("JPY").VisibleFor(func(*web.Request) bool { return canSeeAmount }),
			asaka.DateColumn("created_at", "Created"),
		},
	})

	c := v065Client(t, p)
	ctx := c.Context()
	_, err := db.From(ctx).ExecContext(ctx, `CREATE TABLE orders (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		status TEXT NOT NULL,
		amount REAL NOT NULL,
		created_at TIMESTAMP NOT NULL
	)`)
	if err != nil {
		t.Fatalf("create orders: %v", err)
	}
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	_, _ = db.From(ctx).ExecContext(ctx, `INSERT INTO orders (status, amount, created_at) VALUES ('paid', 100, ?), ('paid', 250, ?), ('open', 50, ?)`, now, now, now)

	created := c.WithHeader("X-User", "alice").PostJSON("/admin/dashboards", map[string]any{
		"name":   "Revenue",
		"shared": true,
		"widgets": []map[string]any{
			{"id": "w1", "label": "Total Revenue", "type": "stat", "resource": "orders", "metric": "sum", "column": "amount"},
			{"id": "w2", "label": "By Status", "type": "bar", "resource": "orders", "metric": "count", "group_by": "status"},
			{"id": "w3", "label": "Daily Orders", "type": "line", "resource": "orders", "metric": "count", "date_column": "created_at", "interval": "day"},
		},
	}).AssertStatus(201).JSON[map[string]any]()
	if created["id"] == nil {
		t.Fatalf("missing id: %+v", created)
	}

	// 1. Alice sees full numbers.
	aliceData := c.WithHeader("X-User", "alice").Get("/admin/dashboards/1/data").AssertOK().JSON[struct {
		Results []asaka.UserDashboardWidgetResult `json:"results"`
	}]()
	if len(aliceData.Results) != 3 || aliceData.Results[0].Value == nil || *aliceData.Results[0].Value != 400 {
		t.Fatalf("expected sum=400, got %+v", aliceData.Results)
	}
	if aliceData.Results[0].Currency != "JPY" {
		t.Fatalf("expected JPY currency, got %q", aliceData.Results[0].Currency)
	}
	if len(aliceData.Results[1].Series) != 2 {
		t.Fatalf("expected 2 status groups, got %+v", aliceData.Results[1].Series)
	}

	// 2. Bob without VisibleFor(amount) sees w1 hidden, w2 visible.
	canSeeAmount = false
	bobData := c.WithHeader("X-User", "bob").Get("/admin/dashboards/1/data").AssertOK().JSON[struct {
		Results []asaka.UserDashboardWidgetResult `json:"results"`
	}]()
	if !bobData.Results[0].Hidden || bobData.Results[0].Value != nil {
		t.Fatalf("expected w1 hidden for bob, got %+v", bobData.Results[0])
	}
	if bobData.Results[1].Hidden {
		t.Fatalf("expected w2 visible for bob")
	}

	// 3. Bob cannot delete Alice's shared dashboard.
	c.WithHeader("X-User", "bob").Delete("/admin/dashboards/1").AssertStatus(403)

	// 4. Viewer without CanView(orders) sees every widget hidden.
	canViewOrders = false
	deniedData := c.WithHeader("X-User", "bob").Get("/admin/dashboards/1/data").AssertOK().JSON[struct {
		Results []asaka.UserDashboardWidgetResult `json:"results"`
	}]()
	for _, r := range deniedData.Results {
		if !r.Hidden {
			t.Fatalf("expected widget %q hidden when CanView=false", r.ID)
		}
	}
}

func TestV065BuiltinPluginsHealthLogsCalendar(t *testing.T) {
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "app.log")
	_ = os.WriteFile(logFile, []byte("2026-12-30 07:00:00 ERROR database timeout\n2026-12-30 07:01:00 WARN slow query\n"), 0o600)
	ring := asaka.NewLogRing(50)
	ring.Add("ERROR", "worker panic recovered")

	p := asaka.New("Admin", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite)
	p.Register(&asaka.Resource{
		Slug:  "tasks",
		Table: "tasks",
		Policy: asaka.Policy{
			CanViewRecord: func(_ *web.Request, rec map[string]any) bool {
				return rec["title"] != "Hidden"
			},
		},
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title"),
			asaka.DateColumn("due_date", "Due Date"),
		},
	})
	p.Plugin(
		asaka.HealthPlugin(asaka.HealthPluginConfig{
			StoragePath: tmpDir,
			Checks: []asaka.HealthCheck{
				{Name: "CustomCache", Check: func(context.Context) (bool, string) { return true, "ping 1ms" }},
			},
		}),
		asaka.LogViewerPlugin(asaka.LogViewerConfig{Path: logFile, Ring: ring}),
		asaka.CalendarPlugin(asaka.CalendarConfig{
			Sources: []asaka.CalendarSource{
				{Resource: "tasks", DateColumn: "due_date", TitleColumn: "title", Color: "emerald"},
			},
		}),
	)

	c := v065Client(t, p)
	ctx := c.Context()
	_, err := db.From(ctx).ExecContext(ctx, `CREATE TABLE tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		due_date TEXT NOT NULL
	)`)
	if err != nil {
		t.Fatalf("create tasks: %v", err)
	}
	_, _ = db.From(ctx).ExecContext(ctx, `INSERT INTO tasks (title, due_date) VALUES ('Launch', '2026-12-20'), ('Hidden', '2026-12-21')`)

	// 1. Health endpoint
	healthRes := c.Get("/admin/_plugins/health").AssertOK()
	if !strings.Contains(healthRes.Body, "CustomCache") {
		t.Fatalf("expected CustomCache in health response: %s", healthRes.Body)
	}

	// 2. Log Viewer endpoint with level & query filter
	logResp := c.Get("/admin/_plugins/logs?level=ERROR&q=timeout").AssertOK().JSON[struct {
		Count int `json:"count"`
	}]()
	if logResp.Count != 1 {
		t.Fatalf("expected 1 filtered ERROR log, got %d", logResp.Count)
	}

	// 3. Calendar endpoint honors CanViewRecord
	calResp := c.Get("/admin/_plugins/calendar?from=2026-12-01&to=2026-12-31").AssertOK().JSON[struct {
		Events []map[string]any `json:"events"`
	}]()
	if len(calResp.Events) != 1 || calResp.Events[0]["title"] != "Launch" {
		t.Fatalf("expected only visible event 'Launch', got %+v", calResp.Events)
	}
}
