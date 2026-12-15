package asaka_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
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

// MbOrder has an int64 key, timestamps, a tenant column, soft deletes, a
// Creating hook that sets the slug and an Updating hook that refuses locked rows.
type MbOrder struct {
	ID        int64
	Title     string
	Slug      string
	Note      *string
	Qty       int64
	Status    string
	TenantID  int64
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (MbOrder) TableName() string { return "mb_orders" }

func (o *MbOrder) Creating(ctx context.Context) error {
	o.Slug = strings.ToLower(o.Title)
	return nil
}

func (o *MbOrder) Updating(ctx context.Context, values db.Values) error {
	if o.Status == "locked" {
		return fmt.Errorf("order is locked")
	}
	return nil
}

// MbTag has a uuid key and no timestamps.
type MbTag struct {
	ID   uuid.UUID
	Name string
}

// MbNote has an int64 key and no timestamps.
type MbNote struct {
	ID   int64
	Body string
}

// MbSecret has an encrypted column.
type MbSecret struct {
	ID    int64
	Label string
	Token crypt.Encrypted[string]
}

// MbDefault has a column that the form never sets and the database defaults.
type MbDefault struct {
	ID    int64
	Name  string
	Level int64 `db:",default"`
}

// MbUlid has a ULID string key.
type MbUlid struct {
	ID   string `db:",ulid"`
	Name string
}

// MbBadKey keeps its key in a column other than id.
type MbBadKey struct {
	ID   int64 `db:"order_id"`
	Name string
}

type mbEvents struct {
	mu             sync.Mutex
	orderCreated   []string
	orderUpdated   [][]model.Change
	orderDeleted   []int64
	tagCreated     int
	tagDeleted     int
	noteCreated    int
	noteDeleted    int
	noteUpdatedCnt int
	// noteCreatedErr is what the MbNote Created listener returns.
	noteCreatedErr error
}

func (e *mbEvents) snapshot() *mbEvents {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &mbEvents{
		orderCreated: slices.Clone(e.orderCreated), orderUpdated: slices.Clone(e.orderUpdated), orderDeleted: slices.Clone(e.orderDeleted),
		tagCreated: e.tagCreated, tagDeleted: e.tagDeleted, noteCreated: e.noteCreated, noteDeleted: e.noteDeleted, noteUpdatedCnt: e.noteUpdatedCnt,
		noteCreatedErr: e.noteCreatedErr,
	}
}

func (e *mbEvents) reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.orderCreated, e.orderUpdated, e.orderDeleted = nil, nil, nil
	e.tagCreated, e.tagDeleted, e.noteCreated, e.noteDeleted, e.noteUpdatedCnt = 0, 0, 0, 0, 0
}

type mbEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	events *mbEvents
	driver string
	panel  *asaka.Panel
}

func mbDriver(t *testing.T) (driver, dsn string, dialect asaka.Dialect) {
	t.Helper()
	driver = strings.ToLower(strings.TrimSpace(os.Getenv("ASAKA_TEST_DRIVER")))
	dsn = strings.TrimSpace(os.Getenv("ASAKA_TEST_DSN"))
	if driver == "" {
		driver = "sqlite"
	}
	switch driver {
	case "postgres":
		dialect = asaka.DialectPostgres
	case "mysql":
		dialect = asaka.DialectMySQL
	case "sqlite":
		dialect = asaka.DialectSQLite
		if dsn == "" {
			dsn = "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "asaka-model.sqlite"))
		}
	default:
		t.Fatalf("unsupported ASAKA_TEST_DRIVER %q", driver)
	}
	if dsn == "" {
		t.Fatalf("ASAKA_TEST_DSN is required for %s", driver)
	}
	return driver, dsn, dialect
}

func mbSchema(t *testing.T, driver, dsn string) {
	t.Helper()
	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatalf("open %s: %v", driver, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	idCol, ts, uuidCol := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ", "UUID"
	switch driver {
	case "mysql":
		idCol, ts, uuidCol = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)", "CHAR(36)"
	case "sqlite":
		idCol, ts, uuidCol = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME", "TEXT"
	}
	drop := []string{
		`DROP TABLE IF EXISTS mb_orders`, `DROP TABLE IF EXISTS mb_tags`, `DROP TABLE IF EXISTS mb_notes`, `DROP TABLE IF EXISTS mb_secrets`, `DROP TABLE IF EXISTS mb_defaults`, `DROP TABLE IF EXISTS mb_ulids`, `DROP TABLE IF EXISTS activity_logs`,
	}
	create := []string{
		fmt.Sprintf(`CREATE TABLE mb_orders (id %s, title VARCHAR(190) NOT NULL, slug VARCHAR(190) NOT NULL DEFAULT '', note TEXT NULL, qty BIGINT NOT NULL DEFAULT 0, status VARCHAR(40) NOT NULL DEFAULT '', tenant_id BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts, ts),
		fmt.Sprintf(`CREATE TABLE mb_tags (id %s PRIMARY KEY, name VARCHAR(190) NOT NULL)`, uuidCol),
		fmt.Sprintf(`CREATE TABLE mb_notes (id %s, body VARCHAR(190) NOT NULL)`, idCol),
		fmt.Sprintf(`CREATE TABLE mb_secrets (id %s, label VARCHAR(190) NOT NULL, token TEXT NULL)`, idCol),
		fmt.Sprintf(`CREATE TABLE mb_defaults (id %s, name VARCHAR(190) NOT NULL, level BIGINT NOT NULL DEFAULT 7)`, idCol),
		`CREATE TABLE mb_ulids (id VARCHAR(26) PRIMARY KEY, name VARCHAR(190) NOT NULL)`,
		fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(190) NOT NULL, record_id BIGINT NULL, action VARCHAR(190) NOT NULL, summary TEXT NOT NULL, changes TEXT NULL, created_at %s NULL)`, idCol, ts),
	}
	for _, s := range append(drop, create...) {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() {
		for _, s := range drop {
			_, _ = conn.ExecContext(ctx, s)
		}
	})
}

var mbOrderFields = []asaka.Field{
	asaka.TextInput("title", "Title").MakeRequired(),
	asaka.NumberInput("qty", "Qty"),
	asaka.TextInput("status", "Status"),
	asaka.TextInput("note", "Note"),
}

func mbOrdersResource(slug string) *asaka.Resource {
	return &asaka.Resource{
		Slug:          slug,
		Model:         asaka.Model[MbOrder](),
		Label:         "Orders",
		SingularLabel: "Order",
		SoftDeletes:   true,
		Columns:       []asaka.Column{asaka.TextColumn("title", "Title").MakeSortable(), asaka.TextColumn("qty", "Qty")},
		Fields:        mbOrderFields,
		Policy: asaka.Policy{
			CanUpdateRecord: func(_ *web.Request, record map[string]any) bool { return fmt.Sprint(record["title"]) != "protected" },
		},
	}
}

func mbSetup(t *testing.T, mutate ...func(p *asaka.Panel)) *mbEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	mbSchema(t, driver, dsn)

	ev := &mbEvents{}
	p := asaka.New("Model Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.EnableActivityLog = true
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(ctx context.Context) (any, bool) {
		if req, ok := ctx.(*web.Request); ok {
			if v := req.Header.Get("X-Tenant"); v != "" {
				var n int64
				fmt.Sscan(v, &n)
				return n, true
			}
		}
		return nil, false
	}
	p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }

	eventsResource := mbOrdersResource("mb-orders-events")
	eventsResource.ImportDispatchesEvents = true
	openOrders := mbOrdersResource("mb-orders-open")
	openOrders.Policy = asaka.Policy{}
	p.Register(
		mbOrdersResource("mb-orders"),
		eventsResource,
		openOrders,
		&asaka.Resource{Slug: "mb-secrets", Model: asaka.Model[MbSecret](), SkipTenant: true, Columns: []asaka.Column{asaka.TextColumn("label", "Label")},
			Fields: []asaka.Field{asaka.TextInput("label", "Label").MakeRequired(), asaka.TextInput("token", "Token")}},
		&asaka.Resource{Slug: "mb-defaults", Model: asaka.Model[MbDefault](), SkipTenant: true, Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields: []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()}},
		&asaka.Resource{Slug: "mb-ulids", Model: asaka.Model[MbUlid](), SkipTenant: true, Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields: []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()}},
		&asaka.Resource{
			Slug:           "mb-tags",
			Model:          asaka.Model[MbTag](),
			Label:          "Tags",
			SingularLabel:  "Tag",
			SkipTenant:     true,
			PerPage:        2,
			PaginationMode: asaka.PaginationCursor,
			Columns:        []asaka.Column{asaka.TextColumn("name", "Name").MakeSortable()},
			Fields:         []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
		},
		&asaka.Resource{
			Slug:          "mb-notes",
			Model:         asaka.Model[MbNote](),
			Label:         "Notes",
			SingularLabel: "Note",
			SkipTenant:    true,
			Columns:       []asaka.Column{asaka.TextColumn("body", "Body")},
			Fields:        []asaka.Field{asaka.TextInput("body", "Body").MakeRequired()},
		},
	)
	for _, m := range mutate {
		m(p)
	}

	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Routes:  laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
		Listeners: []laravel.Listener{
			laravel.Listen(func(ctx context.Context, e model.Created[MbOrder]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.orderCreated = append(ev.orderCreated, e.Model.Slug)
				return nil
			}),
			laravel.Listen(func(ctx context.Context, e model.Updated[MbOrder]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.orderUpdated = append(ev.orderUpdated, e.Changes)
				return nil
			}),
			laravel.Listen(func(ctx context.Context, e model.Deleted[MbOrder]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.orderDeleted = append(ev.orderDeleted, e.Model.ID)
				return nil
			}),
			laravel.Listen(func(ctx context.Context, e model.Created[MbTag]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.tagCreated++
				return nil
			}),
			laravel.Listen(func(ctx context.Context, e model.Deleted[MbTag]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.tagDeleted++
				return nil
			}),
			laravel.Listen(func(ctx context.Context, e model.Created[MbNote]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.noteCreated++
				return ev.noteCreatedErr
			}),
			laravel.Listen(func(ctx context.Context, e model.Updated[MbNote]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.noteUpdatedCnt++
				return nil
			}),
			laravel.Listen(func(ctx context.Context, e model.Deleted[MbNote]) error {
				ev.mu.Lock()
				defer ev.mu.Unlock()
				ev.noteDeleted++
				return nil
			}),
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))

	return &mbEnv{client: client, ctx: client.Context(), events: ev, driver: driver, panel: p}
}

func (e *mbEnv) http(tenant string) *webtest.Client {
	c := e.client.Client.WithoutRedirects()
	if tenant != "" {
		c = c.WithHeader("X-Tenant", tenant)
	}
	return c
}

func (e *mbEnv) page(tenant string) *webtest.Client {
	return e.http(tenant).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

func (e *mbEnv) seedOrder(t *testing.T, o MbOrder) MbOrder {
	t.Helper()
	if o.TenantID == 0 {
		o.TenantID = 1
	}
	if err := model.Create(event.Muted(e.ctx), &o); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	return o
}

func (e *mbEnv) order(t *testing.T, id int64) MbOrder {
	t.Helper()
	o, err := model.Find[MbOrder](e.ctx, id)
	if err != nil {
		t.Fatalf("find order %d: %v", id, err)
	}
	return o
}

type activityRow struct {
	Action  string
	Summary string
	Changes *string
	Record  *int64
}

func (e *mbEnv) activity(t *testing.T, slug string) []activityRow {
	t.Helper()
	rows, err := db.From(e.ctx).QueryContext(e.ctx, `SELECT action, summary, changes, record_id FROM activity_logs WHERE resource_slug = `+e.ph()+` ORDER BY id`, slug)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	defer rows.Close()
	var out []activityRow
	for rows.Next() {
		var r activityRow
		if err := rows.Scan(&r.Action, &r.Summary, &r.Changes, &r.Record); err != nil {
			t.Fatalf("scan activity: %v", err)
		}
		out = append(out, r)
	}
	return out
}

func (e *mbEnv) ph() string {
	if e.driver == "postgres" {
		return "$1"
	}
	return "?"
}

func changeOf(changes []model.Change, column string) (model.Change, bool) {
	for _, c := range changes {
		if c.Column == column {
			return c, true
		}
	}
	return model.Change{}, false
}

func TestModelCreateRunsHookAndDispatchesCreated(t *testing.T) {
	e := mbSetup(t)

	e.http("1").PostJSON("/admin/mb-orders", map[string]any{"title": "Hello World", "qty": 3}).AssertStatus(http.StatusFound)

	orders, err := model.Query[MbOrder]().Get(e.ctx)
	if err != nil || len(orders) != 1 {
		t.Fatalf("orders = %v, err = %v", orders, err)
	}
	o := orders[0]
	if o.Slug != "hello world" || o.Qty != 3 || o.TenantID != 1 || o.CreatedAt.IsZero() || o.UpdatedAt.IsZero() {
		t.Fatalf("unexpected order after create: %+v", o)
	}
	if got := e.events.snapshot().orderCreated; len(got) != 1 || got[0] != "hello world" {
		t.Fatalf("Created events = %v, want one with the slug set by the Creating hook", got)
	}
	if rows := e.activity(t, "mb-orders"); len(rows) != 1 || rows[0].Action != "created" || rows[0].Record == nil || *rows[0].Record != o.ID {
		t.Fatalf("activity = %+v", rows)
	}
}

func TestModelUpdateDispatchesChangesAndWritesActivityChanges(t *testing.T) {
	e := mbSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "Hello", Qty: 3, Status: "draft"})
	path := fmt.Sprintf("/admin/mb-orders/%d", o.ID)

	e.http("1").PutJSON(path, map[string]any{"title": "Hello", "qty": 5, "status": "draft"}).AssertStatus(http.StatusFound)

	got := e.events.snapshot().orderUpdated
	if len(got) != 1 {
		t.Fatalf("Updated events = %d, want 1", len(got))
	}
	qty, ok := changeOf(got[0], "qty")
	if !ok || fmt.Sprint(qty.Old) != "3" || fmt.Sprint(qty.New) != "5" {
		t.Fatalf("qty change = %+v ok=%v", qty, ok)
	}
	for _, col := range []string{"title", "status", "note"} {
		if _, ok := changeOf(got[0], col); ok {
			t.Fatalf("unchanged column %q is in Changes: %+v", col, got[0])
		}
	}
	if e.order(t, o.ID).Qty != 5 {
		t.Fatal("qty not saved")
	}

	rows := e.activity(t, "mb-orders")
	if len(rows) != 1 || rows[0].Action != "updated" || rows[0].Changes == nil {
		t.Fatalf("activity = %+v", rows)
	}
	var logged map[string]map[string]any
	if err := json.Unmarshal([]byte(*rows[0].Changes), &logged); err != nil {
		t.Fatalf("changes %q: %v", *rows[0].Changes, err)
	}
	if len(logged) != 1 || fmt.Sprint(logged["qty"]["old"]) != "3" || fmt.Sprint(logged["qty"]["new"]) != "5" {
		t.Fatalf("logged changes = %v, want only qty 3 -> 5 without updated_at", logged)
	}

	e.events.reset()
	e.http("1").PutJSON(path, map[string]any{"title": "Hello", "qty": 5, "status": "draft"}).AssertStatus(http.StatusFound)
	if n := len(e.events.snapshot().orderUpdated); n != 0 {
		t.Fatalf("saving unchanged values dispatched %d Updated events", n)
	}

	// Inline edit goes the same way.
	e.http("1").PatchJSON(path+"/inline", map[string]any{"field": "qty", "value": 9}).AssertOK()
	got = e.events.snapshot().orderUpdated
	if len(got) != 1 {
		t.Fatalf("inline Updated events = %d, want 1", len(got))
	}
	if c, ok := changeOf(got[0], "qty"); !ok || fmt.Sprint(c.New) != "9" {
		t.Fatalf("inline change = %+v", got[0])
	}
}

func TestModelDeleteAndBulkDeleteDispatchEvents(t *testing.T) {
	e := mbSetup(t)

	// Soft delete: the row stays with deleted_at set and the event is Updated.
	a := e.seedOrder(t, MbOrder{Title: "A"})
	b := e.seedOrder(t, MbOrder{Title: "B"})
	c := e.seedOrder(t, MbOrder{Title: "C"})
	e.http("1").DeleteJSON(fmt.Sprintf("/admin/mb-orders/%d", a.ID)).AssertStatus(http.StatusFound)
	snap := e.events.snapshot()
	if len(snap.orderUpdated) != 1 || len(snap.orderDeleted) != 0 {
		t.Fatalf("soft delete events: updated=%d deleted=%d", len(snap.orderUpdated), len(snap.orderDeleted))
	}
	if _, ok := changeOf(snap.orderUpdated[0], "deleted_at"); !ok {
		t.Fatalf("no deleted_at change in %+v", snap.orderUpdated[0])
	}
	if got := e.order(t, a.ID); got.DeletedAt == nil {
		t.Fatal("soft deleted row has no deleted_at")
	}
	rows := e.activity(t, "mb-orders")
	if len(rows) != 1 || rows[0].Action != "deleted" || rows[0].Changes == nil || !strings.Contains(*rows[0].Changes, "deleted_at") {
		t.Fatalf("activity = %+v", rows)
	}

	e.events.reset()
	e.http("1").PostJSON("/admin/mb-orders/bulk-delete", map[string]any{"ids": []int64{b.ID, c.ID}}).AssertStatus(http.StatusFound)
	snap = e.events.snapshot()
	if len(snap.orderUpdated) != 2 || len(snap.orderDeleted) != 0 {
		t.Fatalf("bulk soft delete events: updated=%d deleted=%d", len(snap.orderUpdated), len(snap.orderDeleted))
	}
	if e.order(t, b.ID).DeletedAt == nil || e.order(t, c.ID).DeletedAt == nil {
		t.Fatal("bulk soft delete did not set deleted_at")
	}

	// Hard delete: Deleted per row.
	n1 := &MbNote{Body: "one"}
	n2 := &MbNote{Body: "two"}
	n3 := &MbNote{Body: "three"}
	for _, n := range []*MbNote{n1, n2, n3} {
		if err := model.Create(event.Muted(e.ctx), n); err != nil {
			t.Fatal(err)
		}
	}
	e.events.reset()
	e.http("").DeleteJSON(fmt.Sprintf("/admin/mb-notes/%d", n1.ID)).AssertStatus(http.StatusFound)
	if got := e.events.snapshot().noteDeleted; got != 1 {
		t.Fatalf("Deleted events after single delete = %d", got)
	}
	e.http("").PostJSON("/admin/mb-notes/bulk-delete", map[string]any{"ids": []int64{n2.ID, n3.ID}}).AssertStatus(http.StatusFound)
	if got := e.events.snapshot().noteDeleted; got != 3 {
		t.Fatalf("Deleted events after bulk delete = %d, want 3", got)
	}
	if left, _ := model.Query[MbNote]().Get(e.ctx); len(left) != 0 {
		t.Fatalf("notes left: %v", left)
	}

	// Restore clears deleted_at through the model (an Updated event) and force delete dispatches Deleted.
	e.events.reset()
	e.http("1").PostJSON(fmt.Sprintf("/admin/mb-orders/_api/restore/%d", a.ID), nil).AssertStatus(http.StatusFound)
	if e.order(t, a.ID).DeletedAt != nil {
		t.Fatal("restore left deleted_at set")
	}
	if len(e.events.snapshot().orderUpdated) != 1 {
		t.Fatalf("restore events = %+v", e.events.snapshot().orderUpdated)
	}
	// A force delete takes only what is in the trash.
	e.http("1").DeleteJSON(fmt.Sprintf("/admin/mb-orders/_api/force-delete/%d", a.ID)).AssertStatus(http.StatusNotFound)
	e.http("1").DeleteJSON(fmt.Sprintf("/admin/mb-orders/%d", a.ID)).AssertStatus(http.StatusFound)
	e.events.reset()
	e.http("1").DeleteJSON(fmt.Sprintf("/admin/mb-orders/_api/force-delete/%d", a.ID)).AssertStatus(http.StatusFound)
	if got := e.events.snapshot().orderDeleted; len(got) != 1 || got[0] != a.ID {
		t.Fatalf("force delete events = %v", got)
	}
	if _, err := model.Find[MbOrder](e.ctx, a.ID); !db.IsNotFound(err) {
		t.Fatalf("force deleted row still there: %v", err)
	}
}

func TestModelHookErrorIsA422AndLeavesTheRow(t *testing.T) {
	e := mbSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "Frozen", Qty: 1, Status: "locked"})

	res := e.http("1").PutJSON(fmt.Sprintf("/admin/mb-orders/%d", o.ID), map[string]any{"title": "Changed", "qty": 2, "status": "locked"})
	res.AssertStatus(http.StatusUnprocessableEntity)
	body := res.JSON[map[string]map[string]string]()
	if !strings.Contains(body["errors"]["_form"], "order is locked") {
		t.Fatalf("body = %s", res.Body)
	}
	if got := e.order(t, o.ID); got.Title != "Frozen" || got.Qty != 1 {
		t.Fatalf("row changed: %+v", got)
	}
	if n := len(e.events.snapshot().orderUpdated); n != 0 {
		t.Fatalf("Updated events = %d", n)
	}
	if rows := e.activity(t, "mb-orders"); len(rows) != 0 {
		t.Fatalf("activity written for a failed update: %+v", rows)
	}
}

func TestModelNeverCrossesTenantsAndKeepsPolicy(t *testing.T) {
	e := mbSetup(t)
	other := e.seedOrder(t, MbOrder{Title: "Theirs", Qty: 1, TenantID: 2})
	trashed := e.seedOrder(t, MbOrder{Title: "Theirs trashed", TenantID: 2})
	now := time.Now()
	if err := model.Update(event.Muted(e.ctx), &trashed, db.Values{"deleted_at": now}); err != nil {
		t.Fatal(err)
	}
	mine := e.seedOrder(t, MbOrder{Title: "Mine", TenantID: 1})
	e.events.reset()

	id := fmt.Sprint(other.ID)
	e.page("1").Get("/admin/mb-orders/" + id + "/edit").AssertNotFound()
	e.http("1").PutJSON("/admin/mb-orders/"+id, map[string]any{"title": "Hijacked", "qty": 9}).AssertNotFound()
	e.http("1").PatchJSON("/admin/mb-orders/"+id+"/inline", map[string]any{"field": "qty", "value": 9}).AssertNotFound()
	e.http("1").DeleteJSON("/admin/mb-orders/" + id).AssertNotFound()
	e.http("1").PostJSON(fmt.Sprintf("/admin/mb-orders/_api/restore/%d", trashed.ID), nil).AssertNotFound()
	e.http("1").DeleteJSON(fmt.Sprintf("/admin/mb-orders/_api/force-delete/%d", trashed.ID)).AssertNotFound()

	// Bulk delete skips the foreign row and deletes the own one.
	e.http("1").PostJSON("/admin/mb-orders/bulk-delete", map[string]any{"ids": []int64{other.ID, mine.ID}}).AssertStatus(http.StatusFound)
	if got := e.order(t, other.ID); got.Title != "Theirs" || got.Qty != 1 || got.DeletedAt != nil {
		t.Fatalf("other tenant's order changed: %+v", got)
	}
	if e.order(t, trashed.ID).DeletedAt == nil {
		t.Fatal("other tenant's trashed order was restored")
	}
	if e.order(t, mine.ID).DeletedAt == nil {
		t.Fatal("own order was not deleted")
	}
	if snap := e.events.snapshot(); len(snap.orderUpdated) != 1 || len(snap.orderDeleted) != 0 {
		t.Fatalf("events after cross-tenant attempts: %+v", snap)
	}

	// A Policy that denies the update still wins on the model path.
	protected := e.seedOrder(t, MbOrder{Title: "protected", Qty: 1})
	e.http("1").PutJSON(fmt.Sprintf("/admin/mb-orders/%d", protected.ID), map[string]any{"title": "changed", "qty": 2}).AssertForbidden()
	e.http("1").PatchJSON(fmt.Sprintf("/admin/mb-orders/%d/inline", protected.ID), map[string]any{"field": "qty", "value": 2}).AssertForbidden()
	if got := e.order(t, protected.ID); got.Title != "protected" || got.Qty != 1 {
		t.Fatalf("protected order changed: %+v", got)
	}
}

func TestModelUUIDKeyResource(t *testing.T) {
	e := mbSetup(t)

	for i := 1; i <= 5; i++ {
		e.http("").PostJSON("/admin/mb-tags", map[string]any{"name": fmt.Sprintf("tag-%d", i)}).AssertStatus(http.StatusFound)
		time.Sleep(2 * time.Millisecond)
	}
	tags, err := model.Query[MbTag]().Get(e.ctx)
	if err != nil || len(tags) != 5 {
		t.Fatalf("tags = %v err = %v", tags, err)
	}
	if got := e.events.snapshot().tagCreated; got != 5 {
		t.Fatalf("Created events = %d", got)
	}

	// Cursor pagination walks every row exactly once.
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		path := "/admin/mb-tags"
		if cursor != "" {
			path += "?cursor=" + cursor
		}
		var props struct {
			Props struct {
				Records []map[string]any `json:"records"`
				Meta    struct {
					NextCursor string `json:"next_cursor"`
				} `json:"meta"`
			} `json:"props"`
		}
		res := e.page("").Get(path).AssertOK()
		if err := json.Unmarshal([]byte(res.Body), &props); err != nil {
			t.Fatalf("page %d: %v\n%s", page, err, res.Body)
		}
		for _, r := range props.Props.Records {
			id, ok := r["id"].(string)
			if !ok {
				t.Fatalf("record id is %T, want a string: %v", r["id"], r)
			}
			if seen[id] {
				t.Fatalf("record %s listed twice", id)
			}
			seen[id] = true
		}
		cursor = props.Props.Meta.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(seen) != 5 {
		t.Fatalf("cursor pagination listed %d rows, want 5", len(seen))
	}

	tag := tags[0]
	path := "/admin/mb-tags/" + tag.ID.String()
	e.page("").Get(path + "/edit").AssertOK()
	e.page("").Get(path).AssertOK()
	e.http("").PutJSON(path, map[string]any{"name": "renamed"}).AssertStatus(http.StatusFound)
	if got, _ := model.Find[MbTag](e.ctx, tag.ID.String()); got.Name != "renamed" {
		t.Fatalf("tag = %+v", got)
	}

	for _, bad := range []string{"not-a-uuid", "42"} {
		e.page("").Get("/admin/mb-tags/" + bad + "/edit").AssertNotFound()
		e.http("").PutJSON("/admin/mb-tags/"+bad, map[string]any{"name": "x"}).AssertNotFound()
		e.http("").DeleteJSON("/admin/mb-tags/" + bad).AssertNotFound()
	}

	e.http("").DeleteJSON(path).AssertStatus(http.StatusFound)
	if _, err := model.Find[MbTag](e.ctx, tag.ID.String()); !db.IsNotFound(err) {
		t.Fatalf("deleted tag still found: %v", err)
	}
	if got := e.events.snapshot().tagDeleted; got != 1 {
		t.Fatalf("Deleted events = %d", got)
	}

	// Bulk delete takes the keys as strings.
	e.http("").PostJSON("/admin/mb-tags/bulk-delete", map[string]any{"ids": []string{tags[1].ID.String(), tags[2].ID.String()}}).AssertStatus(http.StatusFound)
	if left, _ := model.Query[MbTag]().Get(e.ctx); len(left) != 2 {
		t.Fatalf("tags left = %d, want 2", len(left))
	}
	if got := e.events.snapshot().tagDeleted; got != 3 {
		t.Fatalf("Deleted events = %d, want 3", got)
	}

	// The activity log keeps the uuid in the summary: record_id is a bigint.
	rows := e.activity(t, "mb-tags")
	if len(rows) == 0 {
		t.Fatal("no activity for uuid resource")
	}
	for _, r := range rows {
		if r.Record != nil {
			t.Fatalf("record_id = %d for a uuid key", *r.Record)
		}
	}
	if !strings.Contains(rows[0].Summary, "#") {
		t.Fatalf("summary %q has no key", rows[0].Summary)
	}
}

func TestModelWithoutTimestampsCreatesAndUpdates(t *testing.T) {
	e := mbSetup(t)

	e.http("").PostJSON("/admin/mb-notes", map[string]any{"body": "first"}).AssertStatus(http.StatusFound)
	notes, err := model.Query[MbNote]().Get(e.ctx)
	if err != nil || len(notes) != 1 || notes[0].Body != "first" {
		t.Fatalf("notes = %v err = %v", notes, err)
	}
	e.http("").PutJSON(fmt.Sprintf("/admin/mb-notes/%d", notes[0].ID), map[string]any{"body": "second"}).AssertStatus(http.StatusFound)
	if got, _ := model.Find[MbNote](e.ctx, notes[0].ID); got.Body != "second" {
		t.Fatalf("note = %+v", got)
	}
	snap := e.events.snapshot()
	if snap.noteCreated != 1 || snap.noteUpdatedCnt != 1 {
		t.Fatalf("events = %+v", snap)
	}
}

func TestModelCSVImportMutesEventsButRunsHooks(t *testing.T) {
	csv := "title,qty\nAlpha,1\nBeta,2\n"

	t.Run("sync", func(t *testing.T) {
		e := mbSetup(t)
		e.http("1").PostJSON("/admin/mb-orders/import.csv", map[string]any{"csv": csv}).AssertStatus(http.StatusFound)
		orders, _ := model.Query[MbOrder]().OrderBy("id").Get(e.ctx)
		if len(orders) != 2 || orders[0].Slug != "alpha" || orders[1].Slug != "beta" || orders[0].TenantID != 1 {
			t.Fatalf("orders = %+v", orders)
		}
		if got := e.events.snapshot().orderCreated; len(got) != 0 {
			t.Fatalf("Created events during a default import: %v", got)
		}

		e.http("1").PostJSON("/admin/mb-orders-events/import.csv", map[string]any{"csv": csv}).AssertStatus(http.StatusFound)
		if got := e.events.snapshot().orderCreated; len(got) != 2 {
			t.Fatalf("Created events with ImportDispatchesEvents = %v, want 2", got)
		}
	})

	t.Run("async", func(t *testing.T) {
		e := mbSetup(t)
		e.http("1").PostJSON("/admin/mb-orders/import-async", map[string]any{"csv": csv}).AssertAccepted()
		orders, _ := model.Query[MbOrder]().OrderBy("id").Get(e.ctx)
		if len(orders) != 2 || orders[0].Slug != "alpha" || orders[0].TenantID != 1 {
			t.Fatalf("orders = %+v", orders)
		}
		if got := e.events.snapshot().orderCreated; len(got) != 0 {
			t.Fatalf("Created events during a default async import: %v", got)
		}

		e.http("1").PostJSON("/admin/mb-orders-events/import-async", map[string]any{"csv": csv}).AssertAccepted()
		if got := e.events.snapshot().orderCreated; len(got) != 2 {
			t.Fatalf("Created events with ImportDispatchesEvents = %v, want 2", got)
		}
	})
}

func TestModelRegisterRejectsBadBindings(t *testing.T) {
	mustPanic := func(t *testing.T, want string, f func()) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil {
				t.Fatalf("no panic, want one containing %q", want)
			}
			if !strings.Contains(fmt.Sprint(r), want) {
				t.Fatalf("panic = %v, want it to contain %q", r, want)
			}
		}()
		f()
	}

	t.Run("table mismatch", func(t *testing.T) {
		mustPanic(t, "mb_orders", func() {
			asaka.New("A", "/admin").Register(&asaka.Resource{Slug: "x", Table: "wrong_table", Model: asaka.Model[MbOrder]()})
		})
	})
	t.Run("table matching the model is fine", func(t *testing.T) {
		asaka.New("A", "/admin").Register(&asaka.Resource{Slug: "x", Table: "mb_orders", Model: asaka.Model[MbOrder]()})
	})
	t.Run("int64 hooks on a uuid resource", func(t *testing.T) {
		mustPanic(t, "AfterCreate", func() {
			asaka.New("A", "/admin").Register(&asaka.Resource{
				Slug: "tags", Model: asaka.Model[MbTag](),
				Hooks: asaka.ResourceHooks{AfterCreate: func(context.Context, int64, map[string]any) error { return nil }},
			})
		})
	})
	t.Run("int64 row actions on a uuid resource", func(t *testing.T) {
		mustPanic(t, "RowActions", func() {
			asaka.New("A", "/admin").Register(&asaka.Resource{
				Slug: "tags", Model: asaka.Model[MbTag](),
				RowActions: []asaka.Action{asaka.NewAction("ping", "Ping").WithRun(func(context.Context, []int64) (string, error) { return "ok", nil })},
			})
		})
	})
	t.Run("BeforeCreate stays allowed on a uuid resource", func(t *testing.T) {
		asaka.New("A", "/admin").Register(&asaka.Resource{
			Slug: "tags", Model: asaka.Model[MbTag](),
			Hooks: asaka.ResourceHooks{BeforeCreate: func(_ context.Context, d map[string]any) (map[string]any, error) { return d, nil }},
		})
	})
	t.Run("key column other than id", func(t *testing.T) {
		mustPanic(t, "order_id", func() {
			asaka.New("A", "/admin").Register(&asaka.Resource{Slug: "bad", Model: asaka.Model[MbBadKey]()})
		})
	})
	t.Run("soft deletes without a deleted_at field", func(t *testing.T) {
		mustPanic(t, "deleted_at", func() {
			asaka.New("A", "/admin").Register(&asaka.Resource{Slug: "notes", SoftDeletes: true, Model: asaka.Model[MbNote]()})
		})
	})
}

func TestModelCreateSurvivesAFailingCreatedListener(t *testing.T) {
	e := mbSetup(t)
	e.events.noteCreatedErr = fmt.Errorf("listener boom")

	res := e.http("").PostJSON("/admin/mb-notes", map[string]any{"body": "kept"})
	res.AssertStatus(http.StatusFound)
	if strings.Contains(res.Body, "boom") {
		t.Fatalf("listener text leaked: %s", res.Body)
	}
	notes, err := model.Query[MbNote]().Get(e.ctx)
	if err != nil || len(notes) != 1 || notes[0].Body != "kept" {
		t.Fatalf("notes = %v err = %v", notes, err)
	}
	if rows := e.activity(t, "mb-notes"); len(rows) != 1 || rows[0].Action != "created" {
		t.Fatalf("activity = %+v", rows)
	}
}

func TestModelScopedFindStopsOtherTenantsWithoutRecordPolicies(t *testing.T) {
	e := mbSetup(t)
	other := e.seedOrder(t, MbOrder{Title: "Theirs", Qty: 1, TenantID: 2})
	e.events.reset()

	id := fmt.Sprint(other.ID)
	e.http("1").PutJSON("/admin/mb-orders-open/"+id, map[string]any{"title": "Hijacked", "qty": 9}).AssertNotFound()
	e.http("1").PatchJSON("/admin/mb-orders-open/"+id+"/inline", map[string]any{"field": "qty", "value": 9}).AssertNotFound()
	e.http("1").DeleteJSON("/admin/mb-orders-open/" + id).AssertNotFound()
	if got := e.order(t, other.ID); got.Title != "Theirs" || got.Qty != 1 || got.DeletedAt != nil {
		t.Fatalf("other tenant's order changed: %+v", got)
	}
	if n := len(e.events.snapshot().orderUpdated); n != 0 {
		t.Fatalf("Updated events = %d", n)
	}
}

func TestModelColumnWithoutAFieldKeepsItsDatabaseDefault(t *testing.T) {
	e := mbSetup(t)

	e.http("").PostJSON("/admin/mb-defaults", map[string]any{"name": "x"}).AssertStatus(http.StatusFound)
	rows, err := model.Query[MbDefault]().Get(e.ctx)
	if err != nil || len(rows) != 1 || rows[0].Level != 7 {
		t.Fatalf("rows = %+v err = %v, want level 7 from the database default", rows, err)
	}
}

func TestModelEncryptedColumn(t *testing.T) {
	e := mbSetup(t)

	e.http("").PostJSON("/admin/mb-secrets", map[string]any{"label": "a", "token": "s3cret"}).AssertStatus(http.StatusFound)
	rows, err := model.Query[MbSecret]().Get(e.ctx)
	if err != nil || len(rows) != 1 || rows[0].Token.Value != "s3cret" {
		t.Fatalf("rows = %+v err = %v", rows, err)
	}
	var stored string
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT token FROM mb_secrets`).Scan(&stored); err != nil || stored == "s3cret" || stored == "" {
		t.Fatalf("stored token = %q err = %v, want ciphertext", stored, err)
	}
	e.http("").PutJSON(fmt.Sprintf("/admin/mb-secrets/%d", rows[0].ID), map[string]any{"label": "a", "token": "changed"}).AssertStatus(http.StatusFound)
	if got, _ := model.Find[MbSecret](e.ctx, rows[0].ID); got.Token.Value != "changed" {
		t.Fatalf("token = %q", got.Token.Value)
	}
}

func TestModelULIDKeyResource(t *testing.T) {
	e := mbSetup(t)

	e.http("").PostJSON("/admin/mb-ulids", map[string]any{"name": "one"}).AssertStatus(http.StatusFound)
	rows, err := model.Query[MbUlid]().Get(e.ctx)
	if err != nil || len(rows) != 1 || len(rows[0].ID) != 26 {
		t.Fatalf("rows = %+v err = %v", rows, err)
	}
	path := "/admin/mb-ulids/" + rows[0].ID
	e.page("").Get(path + "/edit").AssertOK()
	e.http("").PutJSON(path, map[string]any{"name": "two"}).AssertStatus(http.StatusFound)
	if got, _ := model.Find[MbUlid](e.ctx, rows[0].ID); got.Name != "two" {
		t.Fatalf("row = %+v", got)
	}
	for _, bad := range []string{"not-a-ulid", "42"} {
		e.page("").Get("/admin/mb-ulids/" + bad + "/edit").AssertNotFound()
		e.http("").PutJSON("/admin/mb-ulids/"+bad, map[string]any{"name": "x"}).AssertNotFound()
		e.http("").DeleteJSON("/admin/mb-ulids/" + bad).AssertNotFound()
	}
	e.http("").DeleteJSON(path).AssertStatus(http.StatusFound)
	if left, _ := model.Query[MbUlid]().Get(e.ctx); len(left) != 0 {
		t.Fatalf("rows left: %+v", left)
	}
}

func TestModelMountRejectsAResourceWithoutTheTenantColumn(t *testing.T) {
	p := asaka.New("A", "/admin")
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.TenantColumn = "tenant_id"
	p.Register(&asaka.Resource{Slug: "tags", Model: asaka.Model[MbTag]()})
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "tenant_id") || !strings.Contains(fmt.Sprint(r), "tags") {
			t.Fatalf("panic = %v, want one naming the resource and tenant_id", r)
		}
	}()
	p.Mount(routing.New())
}

func TestModelMountAllowsSkipTenantWithoutTheColumn(t *testing.T) {
	p := asaka.New("A", "/admin")
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.TenantColumn = "tenant_id"
	p.Register(&asaka.Resource{Slug: "tags", SkipTenant: true, Model: asaka.Model[MbTag]()})
	p.Mount(routing.New())
}

func TestDoctorNotesTellWhatModelBindingSkips(t *testing.T) {
	e := mbSetup(t, func(p *asaka.Panel) {
		p.NotificationRecipient = func(*web.Request) string { return "7" }
		p.Register(&asaka.Resource{Slug: "plain", Table: "mb_notes"})
	})
	notes := e.panel.DoctorNotes(e.ctx)
	if len(notes) != 1 || !strings.Contains(notes[0], "plain") || !strings.Contains(notes[0], "model hooks and events") {
		t.Fatalf("notes = %v", notes)
	}
}

func TestDoctorNotesTellWhenNoNotificationRecipientHidesBellMessages(t *testing.T) {
	e := mbSetup(t, func(p *asaka.Panel) {
		p.Guard = nil
		p.WithoutAuth()
	})
	var found string
	for _, n := range e.panel.DoctorNotes(e.ctx) {
		if strings.Contains(n, "NotificationRecipient") {
			found = n
		}
	}
	if !strings.Contains(found, "asaka.Bell") {
		t.Fatalf("notes = %v, want one about NotificationRecipient and asaka.Bell", e.panel.DoctorNotes(e.ctx))
	}
	e.panel.NotificationRecipient = func(*web.Request) string { return "7" }
	for _, n := range e.panel.DoctorNotes(e.ctx) {
		if strings.Contains(n, "NotificationRecipient") {
			t.Fatalf("note %q although the panel has a NotificationRecipient", n)
		}
	}
}
