# Asaka

**A server-driven admin panel framework prototype for [Laravel Go](https://github.com/laravel/go) + PostgreSQL + Inertia v3 + React.**

Declare a resource once in Go — get a complete, blazing-fast admin screen with live search, filters, sorting, stats overview, centered create/edit modals, inline optimistic status toggling, bulk actions, and UTF-8 CSV export without writing a single line of per-resource React.

**[Live Demo (10,000 PostgreSQL rows)](https://go-admin.warpui.com/admin/orders)**

![Asaka Screenshot](docs/screenshot.png)

## Why Asaka?

Laravel Go brings Laravel's conventions to Go's `net/http`, goroutines, and PostgreSQL, with **sub-second rebuilds** and **single-binary deployment**. Asaka explores what a server-driven, Filament-inspired admin panel looks like when paired with Laravel Go and Inertia React:

- **One Go struct → full React CRUD**: Define columns, filters, form fields, and live SQL stat cards in ~40 lines of Go (`panel.Resource`).
- **Built for real data volume**: Tested with **10,000 PostgreSQL rows** and up to **1,000 rows per page** rendered smoothly (~6 ms server query + aggregation on a standard VPS).
- **Zero-latency UX**: Live debounced search, click-any-row edit modal, and one-click optimistic inline badge updates backed by `PATCH /admin/{slug}/{id}/inline`.
- **Single binary**: Compiles with `go build` into a self-contained binary alongside Vite+ assets.

## Defining a Resource

```go
func OrdersResource() *panel.Resource {
	statuses := []panel.Option{
		{Value: "pending", Label: "Pending", Color: "amber"},
		{Value: "processing", Label: "Processing", Color: "sky"},
		{Value: "shipped", Label: "Shipped", Color: "indigo"},
		{Value: "completed", Label: "Completed", Color: "emerald"},
		{Value: "cancelled", Label: "Cancelled", Color: "rose"},
	}

	return &panel.Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		Icon:          "shopping-cart",
		Group:         "Sales & Operations",
		PerPage:       25,
		Columns: []panel.Column{
			panel.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable(),
			panel.TextColumn("customer_name", "Customer").MakeSortable().MakeSearchable(),
			panel.TextColumn("item_summary", "Line Item").MakeSearchable(),
			panel.BadgeColumn("status", "Status", statuses).MakeSortable(),
			panel.MoneyColumn("amount", "Amount").MakeSortable(),
			panel.DateColumn("due_date", "Due Date").MakeSortable(),
		},
		Filters: []panel.Filter{
			panel.SelectFilter("status", "Status", statuses),
		},
		Fields: []panel.Field{
			panel.TextInput("order_number", "Order Number").MakeRequired(),
			panel.TextInput("customer_name", "Customer Name").MakeRequired(),
			panel.TextInput("item_summary", "Line Item").MakeRequired(),
			panel.SelectInput("status", "Status", statuses).MakeRequired(),
			panel.NumberInput("amount", "Amount (USD)").MakeRequired(),
			panel.DateInput("due_date", "Due Date"),
			panel.TextareaInput("notes", "Delivery Notes"),
		},
	}
}
```

Register resources in one line:

```go
panel.New("Asaka", "/admin").Register(
	OrdersResource(),
	CustomersResource(),
).Mount(route)
```

## Quick Start

```bash
git clone https://github.com/qalainau/asaka.git
cd asaka
cp .env.example .env
# Point DATABASE_URL in .env to your PostgreSQL database

npm install && npm run build
go build -o app .
./app migrate --seed
./app
```

Open `http://127.0.0.1:8080/admin/orders`.

## Project Structure

- `panel/` — Server-driven resource schema, generic CRUD handlers, PostgreSQL `ILIKE` search, inline `PATCH`, bulk delete, and CSV export.
- `admin/resources.go` — Example `Orders` and `Customers` resource declarations.
- `resources/js/pages/Admin/ResourceIndex.tsx` — Single generic Inertia React + Tailwind v4 admin UI.
- `database/migrations/` & `database/seeders/` — Schema and 10,000-row PostgreSQL seeder.

## License

MIT

---

Built in Asaka, Japan.
