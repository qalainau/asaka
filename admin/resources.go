package admin

import (
	"context"
	"fmt"

	"go.laravel.com/db"

	"app/panel"
)

func NewPanel() *panel.Panel {
	return panel.New("Asaka", "/admin").Register(
		OrdersResource(),
		CustomersResource(),
	)
}

func orderStatuses() []panel.Option {
	return []panel.Option{
		{Value: "pending", Label: "Pending", Color: "amber"},
		{Value: "processing", Label: "Processing", Color: "sky"},
		{Value: "shipped", Label: "Shipped", Color: "indigo"},
		{Value: "completed", Label: "Completed", Color: "emerald"},
		{Value: "cancelled", Label: "Cancelled", Color: "rose"},
	}
}

func OrdersResource() *panel.Resource {
	statuses := orderStatuses()

	return &panel.Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		Icon:          "shopping-cart",
		Group:         "Sales & Operations",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		Columns: []panel.Column{
			panel.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable(),
			panel.BelongsToColumn("customer_id", "Customer", "customers", "company_name").MakeSortable().MakeSearchable(),
			panel.TextColumn("item_summary", "Line Item").MakeSearchable(),
			panel.BadgeColumn("status", "Status", statuses).MakeSortable(),
			panel.MoneyColumn("amount", "Amount").MakeSortable().MakeEditable(),
			panel.DateColumn("due_date", "Due Date").MakeSortable().MakeEditable(),
		},
		Filters: []panel.Filter{
			panel.SelectFilter("status", "Status", statuses),
		},
		Fields: []panel.Field{
			panel.TextInput("order_number", "Order Number").MakeRequired().WithPlaceholder("ORD-2026-10999").InSection("Order Information"),
			panel.BelongsToSelect("customer_id", "Customer", "customers", "company_name").MakeRequired().InSection("Order Information"),
			panel.TextInput("item_summary", "Line Item").MakeRequired().WithPlaceholder("Aluminum Extrusion A-400 (50 pcs)").InSection("Order Information"),
			panel.SelectInput("status", "Status", statuses).MakeRequired().InSection("Order Information"),
			panel.NumberInput("amount", "Amount (USD)").MakeRequired().WithDefault(2400).InSection("Order Information"),
			panel.DateInput("due_date", "Due Date").WithDefault("2026-12-20").InSection("Schedule & Notes"),
			panel.TextareaInput("notes", "Delivery Notes").WithPlaceholder("Dock B receiving, call 24h ahead...").InSection("Schedule & Notes"),
		},
		Stats: func(ctx context.Context) ([]panel.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, activeCount, totalAmount int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(amount), 0) FROM "orders" WHERE "status" != 'cancelled'`).Scan(&totalCount, &totalAmount)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "orders" WHERE "status" IN ('pending', 'processing')`).Scan(&activeCount)
			return []panel.StatCard{
				{Label: "Active Orders", Value: formatCount(totalCount), Description: "Excluding cancelled", Tone: "default"},
				{Label: "In Progress", Value: formatCount(activeCount), Description: "Pending & processing", Tone: "amber"},
				{Label: "Total Pipeline Value", Value: formatUSD(totalAmount), Description: "Live PostgreSQL aggregate", Tone: "emerald"},
			}, nil
		},
	}
}

func CustomersResource() *panel.Resource {
	ranks := []panel.Option{
		{Value: "vip", Label: "Enterprise", Color: "emerald"},
		{Value: "standard", Label: "Standard", Color: "sky"},
		{Value: "lead", Label: "New Lead", Color: "amber"},
	}

	return &panel.Resource{
		Slug:          "customers",
		Table:         "customers",
		Label:         "Customers",
		SingularLabel: "Customer",
		Icon:          "building",
		Group:         "Directory",
		DefaultSort:   "total_sales",
		DefaultDir:    "desc",
		PerPage:       25,
		Columns: []panel.Column{
			panel.TextColumn("company_name", "Company").MakeSortable().MakeSearchable(),
			panel.TextColumn("contact_name", "Contact").MakeSortable().MakeSearchable(),
			panel.TextColumn("email", "Email").MakeSearchable(),
			panel.BadgeColumn("rank", "Tier", ranks).MakeSortable(),
			panel.MoneyColumn("total_sales", "Lifetime Value").MakeSortable(),
		},
		Filters: []panel.Filter{
			panel.SelectFilter("rank", "Tier", ranks),
		},
		Fields: []panel.Field{
			panel.TextInput("company_name", "Company Name").MakeRequired().WithPlaceholder("Northwind Logistics LLC").InSection("Account Details"),
			panel.TextInput("contact_name", "Contact Person").MakeRequired().WithPlaceholder("Sarah Chen").InSection("Account Details"),
			panel.EmailInput("email", "Email Address").MakeRequired().WithPlaceholder("sarah@northwind.example.com").InSection("Account Details"),
			panel.SelectInput("rank", "Customer Tier", ranks).MakeRequired().InSection("Account Details"),
			panel.NumberInput("total_sales", "Lifetime Value (USD)").WithDefault(0).InSection("Billing & Notes"),
			panel.TextareaInput("notes", "Account Notes").WithPlaceholder("Net-30 billing terms...").InSection("Billing & Notes"),
		},
		Relations: []panel.RelationTab{
			{
				Slug:       "orders",
				Label:      "Related Orders",
				Table:      "orders",
				ForeignKey: "customer_id",
				Columns: []panel.Column{
					panel.TextColumn("order_number", "Order #"),
					panel.TextColumn("item_summary", "Line Item"),
					panel.BadgeColumn("status", "Status", orderStatuses()),
					panel.MoneyColumn("amount", "Amount"),
					panel.DateColumn("due_date", "Due Date"),
				},
			},
		},
		Stats: func(ctx context.Context) ([]panel.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, vipCount, salesSum int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(total_sales), 0) FROM "customers"`).Scan(&totalCount, &salesSum)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "customers" WHERE "rank" = 'vip'`).Scan(&vipCount)
			return []panel.StatCard{
				{Label: "Total Customers", Value: formatCount(totalCount), Description: "Active B2B accounts", Tone: "default"},
				{Label: "Enterprise Accounts", Value: formatCount(vipCount), Description: "Priority SLA tier", Tone: "emerald"},
				{Label: "Lifetime Revenue", Value: formatUSD(salesSum), Description: "Across all accounts", Tone: "sky"},
			}, nil
		},
	}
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
