package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// --- Models for Phase 1 tests ---

type P1UUIDInvoice struct {
	ID        uuid.UUID
	Number    string
	Status    string
	SortOrder int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (P1UUIDInvoice) TableName() string { return "p1_uuid_invoices" }

type P1UUIDLine struct {
	ID        uuid.UUID
	InvoiceID uuid.UUID
	SKU       string
	Qty       int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (P1UUIDLine) TableName() string { return "p1_uuid_lines" }

type P1Order struct {
	ID          int64
	OrderNumber string
	Subtotal    int64
	TaxAmount   int64
	TotalAmount int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (P1Order) TableName() string { return "p1_orders" }

type p1HookRecorder struct {
	mu           sync.Mutex
	created      []string
	updated      []string
	deleted      []string
	failCreateOn string
}

var p1Hooks = &p1HookRecorder{}

func (r *p1HookRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = nil
	r.updated = nil
	r.deleted = nil
	r.failCreateOn = ""
}

type P1OrderLine struct {
	ID        int64
	OrderID   int64
	SKU       string
	Qty       int64
	UnitPrice int64
	LineTotal int64
	SortOrder int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (P1OrderLine) TableName() string { return "p1_order_lines" }

func (l *P1OrderLine) Creating(ctx context.Context) error {
	p1Hooks.mu.Lock()
	defer p1Hooks.mu.Unlock()
	if p1Hooks.failCreateOn != "" && l.SKU == p1Hooks.failCreateOn {
		return fmt.Errorf("sku %s is blocked", l.SKU)
	}
	p1Hooks.created = append(p1Hooks.created, l.SKU)
	return nil
}

func (l *P1OrderLine) Updating(ctx context.Context, values db.Values) error {
	p1Hooks.mu.Lock()
	defer p1Hooks.mu.Unlock()
	p1Hooks.updated = append(p1Hooks.updated, l.SKU)
	return nil
}

func (l *P1OrderLine) Deleting(ctx context.Context) error {
	p1Hooks.mu.Lock()
	defer p1Hooks.mu.Unlock()
	p1Hooks.deleted = append(p1Hooks.deleted, l.SKU)
	return nil
}

func phase1App(t *testing.T, panel *asaka.Panel) (*laraveltest.Client, context.Context) {
	t.Helper()
	dsn := "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "asaka-phase1.sqlite"))
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("APP_KEY", "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")

	conn, err := db.Open(db.Config{URL: dsn}, sqlite.Driver)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	ddl := []string{
		`CREATE TABLE p1_uuid_invoices (
			id TEXT PRIMARY KEY,
			number TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'draft',
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE p1_uuid_lines (
			id TEXT PRIMARY KEY,
			invoice_id TEXT NOT NULL,
			sku TEXT NOT NULL,
			qty INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE p1_orders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			order_number TEXT NOT NULL,
			subtotal INTEGER NOT NULL DEFAULT 0,
			tax_amount INTEGER NOT NULL DEFAULT 0,
			total_amount INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE p1_order_lines (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			order_id INTEGER NOT NULL,
			sku TEXT NOT NULL,
			qty INTEGER NOT NULL DEFAULT 1,
			unit_price INTEGER NOT NULL DEFAULT 0,
			line_total INTEGER NOT NULL DEFAULT 0,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
	}
	for _, stmt := range ddl {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("ddl failed: %v", err)
		}
	}

	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver},
		Routes:  laravel.Routes{Web: func(r *routing.Router, _ *config.Config) { panel.Mount(r) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	})
	return client, ctx
}

func TestPhase1_UUIDKeyActionsReorderRelations(t *testing.T) {
	var runKeysGot []string
	var eachGot []string

	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		Register(&asaka.Resource{
			Slug:          "p1-uuid-invoices",
			Model:         asaka.Model[P1UUIDInvoice](),
			Label:         "Invoices",
			SingularLabel: "Invoice",
			ReorderColumn: "sort_order",
			Columns: []asaka.Column{
				asaka.TextColumn("number", "Number"),
				asaka.TextColumn("status", "Status"),
			},
			Fields: []asaka.Field{
				asaka.TextInput("number", "Number").MakeRequired(),
				asaka.TextInput("status", "Status").WithDefault("draft"),
				asaka.NumberInput("sort_order", "Sort Order").WithDefault(0),
			},
			RowActions: []asaka.Action{
				asaka.NewAction("mark-sent", "Mark Sent").WithRunKeys(func(ctx context.Context, keys []any) (string, error) {
					for _, k := range keys {
						runKeysGot = append(runKeysGot, fmt.Sprint(k))
					}
					return "marked", nil
				}),
				asaka.NewAction("tag-each", "Tag Each").WithEach(func(ctx context.Context, rec map[string]any, data map[string]any) error {
					eachGot = append(eachGot, fmt.Sprint(rec["id"]))
					return nil
				}),
			},
			BulkActions: []asaka.Action{
				asaka.NewAction("bulk-note", "Bulk Note").
					WithForm(asaka.TextInput("note", "Note").MakeRequired().Node()).
					WithRunFormKeys(func(ctx context.Context, keys []any, data map[string]any) (string, error) {
						return fmt.Sprintf("noted %d: %v", len(keys), data["note"]), nil
					}),
			},
			Relations: []asaka.RelationTab{
				{
					Slug:       "lines",
					Label:      "Lines",
					Model:      asaka.Model[P1UUIDLine](),
					ForeignKey: "invoice_id",
					CanCreate:  true,
					CanUpdate:  true,
					CanDelete:  true,
					Columns: []asaka.Column{
						asaka.TextColumn("sku", "SKU"),
						asaka.TextColumn("qty", "Qty"),
					},
					Fields: []asaka.Field{
						asaka.TextInput("sku", "SKU").MakeRequired(),
						asaka.NumberInput("qty", "Qty").MakeRequired(),
					},
				},
			},
		})

	client, ctx := phase1App(t, panel)
	inv1 := &P1UUIDInvoice{Number: "INV-001", Status: "draft", SortOrder: 1}
	inv2 := &P1UUIDInvoice{Number: "INV-002", Status: "draft", SortOrder: 2}
	if err := model.Create(ctx, inv1); err != nil {
		t.Fatalf("create inv1: %v", err)
	}
	if err := model.Create(ctx, inv2); err != nil {
		t.Fatalf("create inv2: %v", err)
	}

	// 1. Reorder UUID records
	res := client.PostJSON("/admin/p1-uuid-invoices/reorder", map[string]any{
		"ids": []string{inv2.ID.String(), inv1.ID.String()},
	})
	res.AssertStatus(http.StatusOK)
	got1, err := model.Query[P1UUIDInvoice]().Find(ctx, inv1.ID)
	if err != nil || got1.SortOrder != 2 {
		t.Fatalf("expected inv1 sort_order=2, got %+v (err=%v)", got1, err)
	}
	got2, err := model.Query[P1UUIDInvoice]().Find(ctx, inv2.ID)
	if err != nil || got2.SortOrder != 1 {
		t.Fatalf("expected inv2 sort_order=1, got %+v (err=%v)", got2, err)
	}

	// 2. RowAction WithRunKeys on UUID
	res = client.WithoutRedirects().PostJSON("/admin/p1-uuid-invoices/actions/mark-sent", map[string]any{
		"ids": []string{inv1.ID.String()},
	})
	res.AssertStatus(http.StatusFound)
	if len(runKeysGot) != 1 || runKeysGot[0] != inv1.ID.String() {
		t.Fatalf("WithRunKeys got %v, want [%s]", runKeysGot, inv1.ID.String())
	}

	// 3. RowAction WithEach on UUID
	res = client.WithoutRedirects().PostJSON("/admin/p1-uuid-invoices/actions/tag-each", map[string]any{
		"ids": []string{inv1.ID.String(), inv2.ID.String()},
	})
	res.AssertStatus(http.StatusFound)
	if len(eachGot) != 2 {
		t.Fatalf("WithEach got %v, want 2 records", eachGot)
	}

	// 4. BulkAction WithRunFormKeys on UUID
	res = client.WithoutRedirects().PostJSON("/admin/p1-uuid-invoices/actions/bulk-note", map[string]any{
		"ids":  []string{inv1.ID.String(), inv2.ID.String()},
		"data": map[string]any{"note": "shipped"},
	})
	res.AssertStatus(http.StatusFound)

	// 5. RelationManager CRUD on UUID parent & UUID child
	createRes := client.PostJSON(fmt.Sprintf("/admin/p1-uuid-invoices/%s/related/lines", inv1.ID.String()), map[string]any{
		"sku": "WIDGET-A",
		"qty": 3,
	})
	createRes.AssertStatus(http.StatusCreated)
	var created struct {
		OK      bool   `json:"ok"`
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(createRes.Body), &created); err != nil || created.ID == "" || created.Version == "" {
		t.Fatalf("unexpected create response: %s", createRes.Body)
	}

	listRes := client.Get(fmt.Sprintf("/admin/p1-uuid-invoices/%s/related/lines", inv1.ID.String()))
	listRes.AssertStatus(http.StatusOK)
	var listed struct {
		Records []map[string]any `json:"records"`
		Total   int64            `json:"total"`
	}
	if err := json.Unmarshal([]byte(listRes.Body), &listed); err != nil || listed.Total != 1 {
		t.Fatalf("unexpected list response: %s", listRes.Body)
	}
	if listed.Records[0]["_version"] == "" {
		t.Fatalf("expected _version in relation list row, got %+v", listed.Records[0])
	}

	updRes := client.PutJSON(fmt.Sprintf("/admin/p1-uuid-invoices/%s/related/lines/%s", inv1.ID.String(), created.ID), map[string]any{
		"sku":      "WIDGET-A2",
		"qty":      5,
		"_version": created.Version,
	})
	updRes.AssertStatus(http.StatusOK)

	delRes := client.Delete(fmt.Sprintf("/admin/p1-uuid-invoices/%s/related/lines/%s", inv1.ID.String(), created.ID))
	delRes.AssertStatus(http.StatusOK)
}

func TestPhase1_RelationTabModelAndOptimisticLock(t *testing.T) {
	p1Hooks.reset()

	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		Register(&asaka.Resource{
			Slug:          "p1-orders",
			Model:         asaka.Model[P1Order](),
			Label:         "Orders",
			SingularLabel: "Order",
			Fields: []asaka.Field{
				asaka.TextInput("order_number", "Order #").MakeRequired(),
			},
			Relations: []asaka.RelationTab{
				{
					Slug:       "lines",
					Label:      "Lines",
					Model:      asaka.Model[P1OrderLine](),
					ForeignKey: "order_id",
					CanCreate:  true,
					CanUpdate:  true,
					CanDelete:  true,
					Columns: []asaka.Column{
						asaka.TextColumn("sku", "SKU"),
						asaka.TextColumn("qty", "Qty"),
					},
					Fields: []asaka.Field{
						asaka.TextInput("sku", "SKU").MakeRequired(),
						asaka.NumberInput("qty", "Qty").MakeRequired(),
						asaka.NumberInput("unit_price", "Unit Price").WithDefault(100),
					},
				},
			},
		})

	client, ctx := phase1App(t, panel)
	ord := &P1Order{OrderNumber: "ORD-100"}
	if err := model.Create(ctx, ord); err != nil {
		t.Fatalf("create order: %v", err)
	}

	// Create child via RelationManager -> Creating hook fires
	res := client.PostJSON(fmt.Sprintf("/admin/p1-orders/%d/related/lines", ord.ID), map[string]any{
		"sku":        "ITEM-1",
		"qty":        2,
		"unit_price": 500,
	})
	res.AssertStatus(http.StatusCreated)
	var created struct {
		ID      int64  `json:"id"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(res.Body), &created); err != nil || created.ID == 0 || created.Version == "" {
		t.Fatalf("unexpected create response: %s", res.Body)
	}

	// Update with valid _version succeeds -> Updating hook fires
	res = client.PutJSON(fmt.Sprintf("/admin/p1-orders/%d/related/lines/%d", ord.ID, created.ID), map[string]any{
		"sku":        "ITEM-1",
		"qty":        4,
		"unit_price": 500,
		"_version":   created.Version,
	})
	res.AssertStatus(http.StatusOK)

	// Update again with stale _version -> 409 Conflict
	res = client.PutJSON(fmt.Sprintf("/admin/p1-orders/%d/related/lines/%d", ord.ID, created.ID), map[string]any{
		"sku":        "ITEM-1",
		"qty":        99,
		"unit_price": 500,
		"_version":   created.Version,
		"_original":  map[string]any{"qty": 2},
	})
	res.AssertStatus(http.StatusConflict)
	if !strings.Contains(res.Body, `"code":"stale"`) {
		t.Fatalf("expected stale conflict response, got %s", res.Body)
	}

	// Delete child -> Deleting hook fires
	res = client.Delete(fmt.Sprintf("/admin/p1-orders/%d/related/lines/%d", ord.ID, created.ID))
	res.AssertStatus(http.StatusOK)

	p1Hooks.mu.Lock()
	defer p1Hooks.mu.Unlock()
	if len(p1Hooks.created) != 1 || len(p1Hooks.updated) != 1 || len(p1Hooks.deleted) != 1 {
		t.Fatalf("expected 1 create, 1 update, 1 delete hook; got created=%v updated=%v deleted=%v",
			p1Hooks.created, p1Hooks.updated, p1Hooks.deleted)
	}
}

func TestPhase1_HasManySync(t *testing.T) {
	p1Hooks.reset()

	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		Register(&asaka.Resource{
			Slug:          "p1-orders",
			API:           true,
			Model:         asaka.Model[P1Order](),
			Label:         "Orders",
			SingularLabel: "Order",
			HasViewPage:   true,
			Fields: []asaka.Field{
				asaka.TextInput("order_number", "Order #").MakeRequired(),
				asaka.NumberInput("subtotal", "Subtotal").MakeReadOnly(),
				asaka.NumberInput("tax_amount", "Tax").MakeReadOnly(),
				asaka.NumberInput("total_amount", "Total").MakeReadOnly(),
				asaka.Repeater("items", "Line Items",
					asaka.TextInput("sku", "SKU").MakeRequired(),
					asaka.NumberInput("qty", "Qty").MakeRequired(),
					asaka.NumberInput("unit_price", "Unit Price").MakeRequired(),
				),
			},
			HasManySyncs: []asaka.HasManySync{
				{
					Field:       "items",
					Model:       asaka.Model[P1OrderLine](),
					ForeignKey:  "order_id",
					OrderColumn: "sort_order",
					BeforeSync: func(ctx context.Context, parent map[string]any, rows []map[string]any) error {
						var subtotal int64
						for _, row := range rows {
							qty := asaka.RecordInt(row, "qty")
							price := asaka.RecordInt(row, "unit_price")
							lt := qty * price
							row["line_total"] = lt
							subtotal += lt
						}
						tax := subtotal * 10 / 100
						parent["subtotal"] = subtotal
						parent["tax_amount"] = tax
						parent["total_amount"] = subtotal + tax
						return nil
					},
				},
			},
		})

	client, ctx := phase1App(t, panel)

	// 1. Atomic Create (parent + 2 child lines + server-side tax calculation)
	res := client.WithoutRedirects().PostJSON("/admin/p1-orders", map[string]any{
		"order_number": "ORD-2026-001",
		"items": []map[string]any{
			{"_key": "r1", "sku": "PAPER-A4", "qty": 2, "unit_price": 1000},
			{"_key": "r2", "sku": "TONER-BK", "qty": 1, "unit_price": 3000},
		},
	})
	res.AssertStatus(http.StatusFound)

	orders, err := model.Query[P1Order]().Get(ctx)
	if err != nil || len(orders) != 1 {
		t.Fatalf("expected 1 order, got %d (err=%v)", len(orders), err)
	}
	ord := orders[0]
	if ord.Subtotal != 5000 || ord.TaxAmount != 500 || ord.TotalAmount != 5500 {
		t.Fatalf("expected 5000/500/5500, got %d/%d/%d", ord.Subtotal, ord.TaxAmount, ord.TotalAmount)
	}
	lines, err := model.Query[P1OrderLine]().WhereEq("order_id", ord.ID).OrderBy("sort_order").Get(ctx)
	if err != nil || len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d (err=%v)", len(lines), err)
	}
	if lines[0].SKU != "PAPER-A4" || lines[0].LineTotal != 2000 || lines[0].SortOrder != 1 {
		t.Fatalf("unexpected line[0]: %+v", lines[0])
	}
	if lines[1].SKU != "TONER-BK" || lines[1].LineTotal != 3000 || lines[1].SortOrder != 2 {
		t.Fatalf("unexpected line[1]: %+v", lines[1])
	}

	// 2. Edit page (Inertia JSON) hydrates child items in order and returns record_version
	editRes := client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(fmt.Sprintf("/admin/p1-orders/%d/edit", ord.ID))
	editRes.AssertStatus(http.StatusOK)
	var editPage struct {
		Props map[string]any `json:"props"`
	}
	if err := json.Unmarshal([]byte(editRes.Body), &editPage); err != nil {
		t.Fatalf("decode edit page: %v", err)
	}
	rec, _ := editPage.Props["record"].(map[string]any)
	hydratedItems, _ := rec["items"].([]any)
	if len(hydratedItems) != 2 {
		t.Fatalf("expected 2 hydrated items on edit page, got %v", rec["items"])
	}
	version, _ := editPage.Props["record_version"].(string)
	if version == "" {
		t.Fatalf("expected record_version on edit page")
	}

	// 3. Atomic Update: update line[1], delete line[0], insert new line
	res = client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p1-orders/%d", ord.ID), map[string]any{
		"order_number": "ORD-2026-001",
		"_version":     version,
		"items": []map[string]any{
			{"id": lines[1].ID, "sku": "TONER-BK", "qty": 2, "unit_price": 3000}, // 6000
			{"sku": "PEN-BLUE", "qty": 5, "unit_price": 200},                     // 1000
		},
	})
	res.AssertStatus(http.StatusFound)

	ordReloaded, _ := model.Query[P1Order]().Find(ctx, ord.ID)
	if ordReloaded.Subtotal != 7000 || ordReloaded.TaxAmount != 700 || ordReloaded.TotalAmount != 7700 {
		t.Fatalf("expected 7000/700/7700 after sync, got %d/%d/%d", ordReloaded.Subtotal, ordReloaded.TaxAmount, ordReloaded.TotalAmount)
	}
	linesAfter, _ := model.Query[P1OrderLine]().WhereEq("order_id", ord.ID).OrderBy("sort_order").Get(ctx)
	if len(linesAfter) != 2 || linesAfter[0].SKU != "TONER-BK" || linesAfter[1].SKU != "PEN-BLUE" {
		t.Fatalf("unexpected lines after update: %+v", linesAfter)
	}

	// 4. Stale _version refuses update and leaves both parent and children untouched
	res = client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p1-orders/%d", ord.ID), map[string]any{
		"order_number": "STALE-OVERWRITE",
		"_version":     version,
		"items":        []map[string]any{},
	})
	res.AssertStatus(http.StatusConflict)
	linesStill, _ := model.Query[P1OrderLine]().WhereEq("order_id", ord.ID).Get(ctx)
	if len(linesStill) != 2 {
		t.Fatalf("stale update should not touch child lines, got %d", len(linesStill))
	}

	// 5. Partial update without "items" key keeps existing children intact
	res = client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p1-orders/%d", ord.ID), map[string]any{
		"order_number": "ORD-2026-001-REV",
	})
	res.AssertStatus(http.StatusFound)
	linesStill, _ = model.Query[P1OrderLine]().WhereEq("order_id", ord.ID).Get(ctx)
	if len(linesStill) != 2 {
		t.Fatalf("partial update without items should keep children, got %d", len(linesStill))
	}

	// 6. Transaction rollback when child model hook fails
	p1Hooks.mu.Lock()
	p1Hooks.failCreateOn = "BAD-SKU"
	p1Hooks.mu.Unlock()
	res = client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p1-orders/%d", ord.ID), map[string]any{
		"order_number": "SHOULD-ROLLBACK",
		"items": []map[string]any{
			{"sku": "BAD-SKU", "qty": 1, "unit_price": 100},
		},
	})
	res.AssertStatus(http.StatusUnprocessableEntity)
	ordCheck, _ := model.Query[P1Order]().Find(ctx, ord.ID)
	if ordCheck.OrderNumber != "ORD-2026-001-REV" {
		t.Fatalf("parent update should have rolled back, got %q", ordCheck.OrderNumber)
	}
	linesStill, _ = model.Query[P1OrderLine]().WhereEq("order_id", ord.ID).Get(ctx)
	if len(linesStill) != 2 {
		t.Fatalf("child delete should have rolled back, got %d lines", len(linesStill))
	}
	p1Hooks.mu.Lock()
	p1Hooks.failCreateOn = ""
	p1Hooks.mu.Unlock()

	// 7. IDOR guard: forging another parent's child ID is rejected with 422
	otherOrder := &P1Order{OrderNumber: "ORD-OTHER"}
	_ = model.Create(ctx, otherOrder)
	otherLine := &P1OrderLine{OrderID: otherOrder.ID, SKU: "FOREIGN", Qty: 1, UnitPrice: 999}
	_ = model.Create(ctx, otherLine)

	res = client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p1-orders/%d", ord.ID), map[string]any{
		"order_number": "ORD-2026-001-REV",
		"items": []map[string]any{
			{"id": otherLine.ID, "sku": "HIJACKED", "qty": 1, "unit_price": 1},
		},
	})
	res.AssertStatus(http.StatusUnprocessableEntity)
	foreignCheck, _ := model.Query[P1OrderLine]().Find(ctx, otherLine.ID)
	if foreignCheck.SKU != "FOREIGN" {
		t.Fatalf("foreign child row was modified: %+v", foreignCheck)
	}
}

var _ = web.JSON
