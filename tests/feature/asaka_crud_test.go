package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/bootstrap"
	"github.com/qalainau/asaka/tests"
)

func seedCustomer(t testing.TB, ctx context.Context, company, contact, email, rank string, totalSales int64) int64 {
	t.Helper()
	var id int64
	now := time.Now()
	err := db.From(ctx).QueryRowContext(ctx, `
		INSERT INTO "customers" ("company_name", "contact_name", "email", "rank", "total_sales", "notes", "created_at", "updated_at")
		VALUES ($1, $2, $3, $4, $5, '', $6, $6)
		RETURNING "id"
	`, company, contact, email, rank, totalSales, now).Scan(&id)
	if err != nil {
		t.Fatalf("seed customer %q: %v", company, err)
	}
	return id
}

func seedOrder(t testing.TB, ctx context.Context, orderNumber string, customerID int64, itemSummary, status string, amount int64, dueDate string) int64 {
	t.Helper()
	var id int64
	now := time.Now()
	err := db.From(ctx).QueryRowContext(ctx, `
		INSERT INTO "orders" ("order_number", "customer_name", "customer_id", "item_summary", "status", "amount", "due_date", "notes", "line_items", "created_at", "updated_at")
		VALUES ($1, '', $2, $3, $4, $5, $6, '', '[]'::jsonb, $7, $7)
		RETURNING "id"
	`, orderNumber, customerID, itemSummary, status, amount, dueDate, now).Scan(&id)
	if err != nil {
		t.Fatalf("seed order %q: %v", orderNumber, err)
	}
	return id
}

func TestOrdersIndexSearchSortPaginationFiltersAndQueryBuilder(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custA := seedCustomer(t, ctx, "Apex Robotics Corp", "Alice", "alice@apex.test", "vip", 100000)
	custB := seedCustomer(t, ctx, "Beacon Supply Co", "Bob", "bob@beacon.test", "standard", 25000)

	// Seed 28 orders so pagination (per_page=25) spans 2 pages cleanly.
	for i := 1; i <= 25; i++ {
		seedOrder(t, ctx,
			fmt.Sprintf("ORD-BULK-%03d", i),
			custB,
			fmt.Sprintf("Standard Bracket #%02d", i),
			"pending",
			int64(500+i*10),
			"2026-06-15",
		)
	}
	seedOrder(t, ctx, "ORD-SHIP-001", custA, "Titanium Gearbox X1", "shipped", 4200, "2026-08-10")
	seedOrder(t, ctx, "ORD-COMP-002", custA, "Carbon Servo Motor", "completed", 8900, "2026-09-20")
	seedOrder(t, ctx, "ORD-PROC-003", custB, "Optical Sensor Array", "processing", 1500, "2026-07-05")

	// 1. Pagination: page 1 and page 2 with per_page=25
	page1 := client.Get("/admin/orders?per_page=25&page=1").
		AssertOK().
		AssertInertia("Admin/ResourceIndex").
		AssertProp("meta.total", float64(28)).
		AssertProp("meta.per_page", float64(25)).
		AssertProp("meta.current_page", float64(1)).
		AssertProp("meta.last_page", float64(2))
	if got := len(page1.Prop[[]map[string]any]("records")); got != 25 {
		t.Fatalf("expected 25 records on page 1, got %d", got)
	}

	page2 := client.Get("/admin/orders?per_page=25&page=2").
		AssertOK().
		AssertInertia("Admin/ResourceIndex").
		AssertProp("meta.current_page", float64(2)).
		AssertProp("meta.last_page", float64(2))
	if got := len(page2.Prop[[]map[string]any]("records")); got != 3 {
		t.Fatalf("expected 3 records on page 2, got %d", got)
	}

	// 2. Search across base column and joined BelongsTo column
	searchRes := client.Get("/admin/orders?search=Titanium").
		AssertOK().
		AssertInertia("Admin/ResourceIndex").
		AssertProp("meta.total", float64(1))
	searchRecords := searchRes.Prop[[]map[string]any]("records")
	if len(searchRecords) != 1 || searchRecords[0]["order_number"] != "ORD-SHIP-001" {
		t.Fatalf("unexpected search records: %+v", searchRecords)
	}

	relSearch := client.Get("/admin/orders?search=Apex+Robotics").
		AssertOK().
		AssertProp("meta.total", float64(2))
	if got := len(relSearch.Prop[[]map[string]any]("records")); got != 2 {
		t.Fatalf("expected 2 Apex Robotics orders, got %d", got)
	}

	// 3. Sort ascending and descending by amount
	ascRes := client.Get("/admin/orders?sort=amount&dir=asc&per_page=25").
		AssertOK().
		AssertProp("query.sort", "amount").
		AssertProp("query.dir", "asc")
	ascRecords := ascRes.Prop[[]map[string]any]("records")
	if ascRecords[0]["order_number"] != "ORD-BULK-001" {
		t.Fatalf("expected lowest amount first (ORD-BULK-001), got %v", ascRecords[0]["order_number"])
	}

	descRes := client.Get("/admin/orders?sort=amount&dir=desc&per_page=25").
		AssertOK().
		AssertProp("query.sort", "amount").
		AssertProp("query.dir", "desc")
	descRecords := descRes.Prop[[]map[string]any]("records")
	if descRecords[0]["order_number"] != "ORD-COMP-002" {
		t.Fatalf("expected highest amount first (ORD-COMP-002), got %v", descRecords[0]["order_number"])
	}

	// 4. Select, number_range, date_range, and tab filters
	client.Get("/admin/orders?filter_status=shipped").
		AssertOK().
		AssertProp("meta.total", float64(1))

	client.Get("/admin/orders?filter_amount_min=4000&filter_amount_max=9000").
		AssertOK().
		AssertProp("meta.total", float64(2))

	client.Get("/admin/orders?filter_due_date_from=2026-08-01&filter_due_date_to=2026-09-30").
		AssertOK().
		AssertProp("meta.total", float64(2))

	client.Get("/admin/orders?tab=processing").
		AssertOK().
		AssertProp("meta.total", float64(1))

	// 5. Compound QueryBuilder (filter_qb) with AND rules
	andQB, _ := json.Marshal(map[string]any{
		"combinator": "and",
		"rules": []map[string]any{
			{"field": "status", "op": "=", "value": "completed"},
			{"field": "amount", "op": ">=", "value": "8000"},
		},
	})
	andRes := client.Get("/admin/orders?filter_qb=" + url.QueryEscape(string(andQB))).
		AssertOK().
		AssertProp("meta.total", float64(1))
	andRecs := andRes.Prop[[]map[string]any]("records")
	if len(andRecs) != 1 || andRecs[0]["order_number"] != "ORD-COMP-002" {
		t.Fatalf("unexpected AND query builder result: %+v", andRecs)
	}

	// 6. Compound QueryBuilder (filter_qb) with OR rules
	orQB, _ := json.Marshal(map[string]any{
		"combinator": "or",
		"rules": []map[string]any{
			{"field": "order_number", "op": "=", "value": "ORD-SHIP-001"},
			{"field": "item_summary", "op": "contains", "value": "Optical Sensor"},
		},
	})
	orRes := client.Get("/admin/orders?filter_qb=" + url.QueryEscape(string(orQB))).
		AssertOK().
		AssertProp("meta.total", float64(2))
	if got := len(orRes.Prop[[]map[string]any]("records")); got != 2 {
		t.Fatalf("expected 2 OR query builder records, got %d", got)
	}
}

func TestOrdersFullCRUDLifecycle(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "Kuroda Precision", "Kenji", "kenji@kuroda.test", "vip", 50000)

	// 1. Store validation error (missing required fields + amount < min)
	client.PostJSON("/admin/orders", map[string]any{
		"order_number": "",
		"amount":       0,
	}).
		AssertUnprocessable().
		AssertJSONPath("errors.order_number", "Order Number is required.").
		AssertJSONPath("errors.customer_id", "Customer is required.").
		AssertJSONPath("errors.item_summary", "Line Item is required.")

	// 2. Store valid order
	client.WithoutRedirects().PostJSON("/admin/orders", map[string]any{
		"order_number": "ORD-CRUD-100",
		"customer_id":  custID,
		"item_summary": "Precision Spindle Assembly",
		"status":       "pending",
		"amount":       3200,
		"due_date":     "2026-12-22",
		"notes":        "Handle with care",
		"line_items": []map[string]any{
			{"sku": "SPN-100", "name": "Spindle Core", "qty": 2, "unit_price": 1600},
		},
	}).AssertRedirect("/admin/orders")

	client.AssertDatabaseHas("orders", db.Values{
		"order_number": "ORD-CRUD-100",
		"customer_id":  custID,
		"status":       "pending",
		"amount":       3200,
	})

	// Duplicate unique order_number returns 422
	client.PostJSON("/admin/orders", map[string]any{
		"order_number": "ORD-CRUD-100",
		"customer_id":  custID,
		"item_summary": "Duplicate Order",
		"status":       "pending",
		"amount":       100,
	}).AssertUnprocessable().AssertJSONStructure(map[string]any{
		"errors": []string{"order_number"},
	})

	var orderID int64
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT "id" FROM "orders" WHERE "order_number" = $1`, "ORD-CRUD-100").Scan(&orderID); err != nil {
		t.Fatalf("lookup created order: %v", err)
	}

	// 3. View & Edit page rendering
	client.Get(fmt.Sprintf("/admin/orders/%d", orderID)).
		AssertOK().
		AssertInertia("Admin/ResourceView").
		AssertProp("record.order_number", "ORD-CRUD-100").
		AssertProp("record.customer_id__label", "Kuroda Precision")

	client.Get(fmt.Sprintf("/admin/orders/%d/edit", orderID)).
		AssertOK().
		AssertInertia("Admin/ResourceEdit").
		AssertProp("record.order_number", "ORD-CRUD-100")

	// 4. Full Update (PUT)
	client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/orders/%d", orderID), map[string]any{
		"order_number": "ORD-CRUD-100",
		"customer_id":  custID,
		"item_summary": "Precision Spindle Assembly v2",
		"status":       "processing",
		"amount":       4800,
		"due_date":     "2026-12-28",
		"notes":        "Expedited air freight",
	}).AssertRedirect("/admin/orders")

	client.AssertDatabaseHas("orders", db.Values{
		"id":           orderID,
		"item_summary": "Precision Spindle Assembly v2",
		"status":       "processing",
		"amount":       4800,
	})

	// 5. Inline Update (PATCH)
	client.PatchJSON(fmt.Sprintf("/admin/orders/%d/inline", orderID), map[string]any{
		"field": "amount",
		"value": 5500,
	}).AssertOK().AssertJSONPath("ok", true)

	client.AssertDatabaseHas("orders", db.Values{
		"id":     orderID,
		"amount": 5500,
	})

	// 6. Non-soft-delete resource rejects restore & force-delete with 403
	client.PostJSON(fmt.Sprintf("/admin/orders/_api/restore/%d", orderID), map[string]any{}).
		AssertForbidden()
	client.Delete(fmt.Sprintf("/admin/orders/_api/force-delete/%d", orderID)).
		AssertForbidden()

	// 7. Single Destroy (DELETE)
	client.WithoutRedirects().Delete(fmt.Sprintf("/admin/orders/%d", orderID)).
		AssertRedirect("/admin/orders")

	client.AssertDatabaseMissing("orders", db.Values{"id": orderID})

	// 8. Bulk Delete
	id1 := seedOrder(t, ctx, "ORD-BULK-DEL-1", custID, "Item 1", "pending", 100, "2026-12-01")
	id2 := seedOrder(t, ctx, "ORD-BULK-DEL-2", custID, "Item 2", "pending", 200, "2026-12-02")
	keepID := seedOrder(t, ctx, "ORD-BULK-KEEP", custID, "Keep Item", "pending", 300, "2026-12-03")

	client.WithoutRedirects().PostJSON("/admin/orders/bulk-delete", map[string]any{
		"ids": []int64{id1, id2},
	}).AssertRedirect("/admin/orders")

	client.AssertDatabaseMissing("orders", db.Values{"id": id1})
	client.AssertDatabaseMissing("orders", db.Values{"id": id2})
	client.AssertDatabaseHas("orders", db.Values{"id": keepID})
}

func TestSoftDeleteRestoreAndForceDeleteLifecycle(t *testing.T) {
	panel := asaka.New("SoftDelete Panel", "/sd-admin").Register(&asaka.Resource{
		Slug:          "customers",
		Table:         "customers",
		Label:         "Customers",
		SingularLabel: "Customer",
		SoftDeletes:   true,
		Columns: []asaka.Column{
			asaka.TextColumn("company_name", "Company").MakeSearchable(),
			asaka.TextColumn("email", "Email"),
		},
		Fields: []asaka.Field{
			asaka.TextInput("company_name", "Company").MakeRequired(),
			asaka.TextInput("contact_name", "Contact").MakeRequired(),
			asaka.EmailInput("email", "Email").MakeRequired(),
			asaka.TextInput("rank", "Rank").WithDefault("standard"),
		},
	})

	opts := bootstrap.Options()
	opts.Routes.Web = func(route *routing.Router, cfg *config.Config) {
		panel.Mount(route)
	}

	client := laraveltest.New(t, opts,
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SESSION_DRIVER":       "memory",
		}),
		laraveltest.RefreshDatabase,
	)
	ctx := client.Context()

	// Add deleted_at inside the rolled-back test transaction (matching table.Timestamps() type).
	if _, err := db.From(ctx).ExecContext(ctx, `ALTER TABLE "customers" ADD COLUMN IF NOT EXISTS "deleted_at" TIMESTAMP`); err != nil {
		t.Fatalf("alter customers add deleted_at: %v", err)
	}

	custID := seedCustomer(t, ctx, "SoftDel Co", "Mina", "mina@softdel.test", "standard", 1000)

	// 1. Soft-delete via DELETE sets deleted_at without physically removing the row.
	client.WithoutRedirects().Delete(fmt.Sprintf("/sd-admin/customers/%d", custID)).
		AssertRedirect("/sd-admin/customers")

	var deletedAt *time.Time
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT "deleted_at" FROM "customers" WHERE "id" = $1`, custID).Scan(&deletedAt); err != nil {
		t.Fatalf("query deleted_at: %v", err)
	}
	if deletedAt == nil {
		t.Fatal("expected deleted_at to be set after soft delete")
	}

	// Hidden from default index, visible with filter_trashed=only
	client.Get("/sd-admin/customers").
		AssertOK().
		AssertProp("meta.total", float64(0))

	client.Get("/sd-admin/customers?filter_trashed=only").
		AssertOK().
		AssertProp("meta.total", float64(1))

	// 2. Restore clears deleted_at
	client.WithoutRedirects().PostJSON(fmt.Sprintf("/sd-admin/customers/_api/restore/%d", custID), map[string]any{}).
		AssertRedirect("/sd-admin/customers")

	if err := db.From(ctx).QueryRowContext(ctx, `SELECT "deleted_at" FROM "customers" WHERE "id" = $1`, custID).Scan(&deletedAt); err != nil {
		t.Fatalf("query restored deleted_at: %v", err)
	}
	if deletedAt != nil {
		t.Fatalf("expected deleted_at to be NULL after restore, got %v", deletedAt)
	}

	client.Get("/sd-admin/customers").
		AssertOK().
		AssertProp("meta.total", float64(1))

	// 3. Force delete permanently removes the row
	client.WithoutRedirects().Delete(fmt.Sprintf("/sd-admin/customers/_api/force-delete/%d", custID)).
		AssertRedirect("/sd-admin/customers")

	client.AssertDatabaseMissing("customers", db.Values{"id": custID})
}
