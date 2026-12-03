package admin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/qalainau/asaka/asaka"
)

func NewPanel() *asaka.Panel {
	p := asaka.New("Asaka", "/admin")
	p.EnableActivityLog = true
	return p.Register(
		OrdersResource(),
		CustomersResource(),
		ActivityLogsResource(),
	)
}

func orderStatuses() []asaka.Option {
	return []asaka.Option{
		{Value: "pending", Label: "Pending", Color: "amber"},
		{Value: "processing", Label: "Processing", Color: "sky"},
		{Value: "shipped", Label: "Shipped", Color: "indigo"},
		{Value: "completed", Label: "Completed", Color: "emerald"},
		{Value: "cancelled", Label: "Cancelled", Color: "rose"},
	}
}

func OrdersResource() *asaka.Resource {
	statuses := orderStatuses()

	return &asaka.Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		Icon:          "shopping-cart",
		Group:         "Sales & Operations",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		Columns: []asaka.Column{
			asaka.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable(),
			asaka.BelongsToColumn("customer_id", "Customer", "customers", "company_name").MakeSortable().MakeSearchable(),
			asaka.TextColumn("item_summary", "Line Item").MakeSearchable(),
			asaka.BadgeColumn("status", "Status", statuses).MakeSortable(),
			asaka.MoneyColumn("amount", "Amount").MakeSortable().MakeEditable().SummarizeSum(),
			asaka.DateColumn("due_date", "Due Date").MakeSortable().MakeEditable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("status", "Status", statuses),
			asaka.DateRangeFilter("due_date", "Due Date"),
			asaka.NumberRangeFilter("amount", "Amount"),
		},
		RowActions: []asaka.Action{
			{
				Name:           "mark_shipped",
				Label:          "Mark Shipped",
				Tone:           "sky",
				ConfirmMessage: "Mark this order as shipped?",
				Run: func(ctx context.Context, ids []int64) (string, error) {
					if err := updateOrdersStatus(ctx, ids, "shipped"); err != nil {
						return "", err
					}
					if len(ids) == 1 {
						return fmt.Sprintf("Marked order #%d as shipped.", ids[0]), nil
					}
					return fmt.Sprintf("Marked %d order(s) as shipped.", len(ids)), nil
				},
			},
		},
		BulkActions: []asaka.Action{
			{
				Name:           "bulk_complete",
				Label:          "Mark Completed",
				Tone:           "emerald",
				ConfirmMessage: "Mark selected orders as completed?",
				Run: func(ctx context.Context, ids []int64) (string, error) {
					if err := updateOrdersStatus(ctx, ids, "completed"); err != nil {
						return "", err
					}
					return fmt.Sprintf("Marked %d order(s) as completed.", len(ids)), nil
				},
			},
		},
		FormSchema: asaka.Schema(
			asaka.Tabs(
				asaka.Tab("Order Details",
					asaka.Grid(2,
						asaka.TextInput("order_number", "Order Number").MakeRequired().MakeUnique().WithPlaceholder("ORD-2026-10999").Node(),
						asaka.BelongsToSelect("customer_id", "Customer", "customers", "company_name").MakeRequired().MakeSearchable().Node(),
						asaka.TextInput("item_summary", "Line Item").MakeRequired().WithPlaceholder("Aluminum Extrusion A-400 (50 pcs)").Node(),
						asaka.SelectInput("status", "Status", statuses).MakeRequired().MakeSearchable().Node(),
					),
					asaka.Section("Pricing",
						asaka.NumberInput("amount", "Amount (USD)").MakeRequired().WithMin(1).WithDefault(2400).Node(),
					),
				),
				asaka.Tab("Line Items",
					asaka.Repeater("line_items", "Order Line Items",
						asaka.TextInput("sku", "SKU").MakeRequired().WithPlaceholder("ALU-400"),
						asaka.TextInput("name", "Item Name").MakeRequired().WithPlaceholder("Aluminum Extrusion"),
						asaka.NumberInput("qty", "Qty").MakeRequired().WithDefault(1),
						asaka.NumberInput("unit_price", "Unit Price ($)").MakeRequired().WithDefault(100),
					).WithAddLabel("Add Line Item").Node(),
				),
				asaka.Tab("Delivery & Notes",
					asaka.DateInput("due_date", "Due Date").WithDefault("2026-12-20").Node().VisibleWhen("status", "!=", "cancelled"),
					asaka.TextareaInput("notes", "Delivery Notes").WithPlaceholder("Dock B receiving, call 24h ahead...").Node(),
				),
			),
		),
		Stats: func(ctx context.Context) ([]asaka.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, activeCount, totalAmount int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(amount), 0) FROM "orders" WHERE "status" != 'cancelled'`).Scan(&totalCount, &totalAmount)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "orders" WHERE "status" IN ('pending', 'processing')`).Scan(&activeCount)
			return []asaka.StatCard{
				{Label: "Active Orders", Value: formatCount(totalCount), Description: "Excluding cancelled", Tone: "default"},
				{Label: "In Progress", Value: formatCount(activeCount), Description: "Pending & processing", Tone: "amber"},
				{Label: "Total Pipeline Value", Value: formatUSD(totalAmount), Description: "Live PostgreSQL aggregate", Tone: "emerald"},
			}, nil
		},
	}
}

func CustomersResource() *asaka.Resource {
	ranks := []asaka.Option{
		{Value: "vip", Label: "Enterprise", Color: "emerald"},
		{Value: "standard", Label: "Standard", Color: "sky"},
		{Value: "lead", Label: "New Lead", Color: "amber"},
	}

	return &asaka.Resource{
		Slug:          "customers",
		Table:         "customers",
		Label:         "Customers",
		SingularLabel: "Customer",
		Icon:          "building",
		Group:         "Directory",
		DefaultSort:   "total_sales",
		DefaultDir:    "desc",
		PerPage:       25,
		Columns: []asaka.Column{
			asaka.TextColumn("company_name", "Company").MakeSortable().MakeSearchable(),
			asaka.TextColumn("contact_name", "Contact").MakeSortable().MakeSearchable(),
			asaka.TextColumn("email", "Email").MakeSearchable(),
			asaka.BadgeColumn("rank", "Tier", ranks).MakeSortable(),
			asaka.MoneyColumn("total_sales", "Lifetime Value").MakeSortable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("rank", "Tier", ranks),
		},
		FormSchema: asaka.Schema(
			asaka.Section("Account Details",
				asaka.TextInput("company_name", "Company Name").MakeRequired().WithPlaceholder("Northwind Logistics LLC").Node(),
				asaka.TextInput("contact_name", "Contact Person").MakeRequired().WithPlaceholder("Sarah Chen").Node(),
				asaka.EmailInput("email", "Email Address").MakeRequired().MakeUnique().WithPlaceholder("sarah@northwind.example.com").Node(),
				asaka.SelectInput("rank", "Customer Tier", ranks).MakeRequired().Node(),
			).WithColumns(2),
			asaka.Section("Billing & Notes",
				asaka.NumberInput("total_sales", "Lifetime Value (USD)").WithDefault(0).Node(),
				asaka.TextareaInput("notes", "Account Notes").WithPlaceholder("Net-30 billing terms...").Node(),
			).WithColumns(2),
		),
		Relations: []asaka.RelationTab{
			{
				Slug:       "orders",
				Label:      "Related Orders",
				Table:      "orders",
				ForeignKey: "customer_id",
				Columns: []asaka.Column{
					asaka.TextColumn("order_number", "Order #"),
					asaka.TextColumn("item_summary", "Line Item"),
					asaka.BadgeColumn("status", "Status", orderStatuses()),
					asaka.MoneyColumn("amount", "Amount"),
					asaka.DateColumn("due_date", "Due Date"),
				},
			},
		},
		Stats: func(ctx context.Context) ([]asaka.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, vipCount, salesSum int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(total_sales), 0) FROM "customers"`).Scan(&totalCount, &salesSum)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "customers" WHERE "rank" = 'vip'`).Scan(&vipCount)
			return []asaka.StatCard{
				{Label: "Total Customers", Value: formatCount(totalCount), Description: "Active B2B accounts", Tone: "default"},
				{Label: "Enterprise Accounts", Value: formatCount(vipCount), Description: "Priority SLA tier", Tone: "emerald"},
				{Label: "Lifetime Revenue", Value: formatUSD(salesSum), Description: "Across all accounts", Tone: "sky"},
			}, nil
		},
	}
}

func ActivityLogsResource() *asaka.Resource {
	deny := func(*web.Request) bool { return false }

	resourceOpts := []asaka.Option{
		{Value: "orders", Label: "Orders"},
		{Value: "customers", Label: "Customers"},
	}

	actionOpts := []asaka.Option{
		{Value: "created", Label: "Created", Color: "emerald"},
		{Value: "updated", Label: "Updated", Color: "sky"},
		{Value: "inline_updated", Label: "Inline Updated", Color: "sky"},
		{Value: "deleted", Label: "Deleted", Color: "rose"},
		{Value: "bulk_deleted", Label: "Bulk Deleted", Color: "rose"},
		{Value: "import_csv", Label: "CSV Import", Color: "indigo"},
		{Value: "action:mark_shipped", Label: "Mark Shipped", Color: "sky"},
		{Value: "action:bulk_complete", Label: "Mark Completed", Color: "emerald"},
	}

	return &asaka.Resource{
		Slug:          "activity-logs",
		Table:         "activity_logs",
		Label:         "Activity Logs",
		SingularLabel: "Activity Log",
		Icon:          "activity",
		Group:         "System",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		Policy: asaka.Policy{
			CanCreate: deny,
			CanUpdate: deny,
			CanDelete: deny,
		},
		Columns: []asaka.Column{
			asaka.TextColumn("resource_slug", "Resource").MakeSortable().MakeSearchable(),
			asaka.TextColumn("record_id", "Record ID").MakeSortable(),
			asaka.BadgeColumn("action", "Action", actionOpts).MakeSortable(),
			asaka.TextColumn("summary", "Summary").MakeSearchable(),
			asaka.DateColumn("created_at", "Timestamp").MakeSortable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("resource_slug", "Resource", resourceOpts),
			asaka.SelectFilter("action", "Action", actionOpts),
		},
	}
}

func updateOrdersStatus(ctx context.Context, ids []int64, status string) error {
	if len(ids) == 0 {
		return nil
	}
	ph := make([]string, len(ids))
	args := make([]any, 0, len(ids)+2)
	args = append(args, status, time.Now())
	for i, id := range ids {
		ph[i] = fmt.Sprintf("$%d", i+3)
		args = append(args, id)
	}
	sqlStr := fmt.Sprintf(`UPDATE "orders" SET "status" = $1, "updated_at" = $2 WHERE "id" IN (%s)`, strings.Join(ph, ", "))
	_, err := db.From(ctx).ExecContext(ctx, sqlStr, args...)
	return err
}

func formatCount(n int64) string {
	return formatWithCommas(n)
}

func formatUSD(n int64) string {
	return "$" + formatWithCommas(n)
}

func formatWithCommas(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}
