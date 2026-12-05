# Asaka

[![CI](https://github.com/qalainau/asaka/actions/workflows/ci.yml/badge.svg)](https://github.com/qalainau/asaka/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/qalainau/asaka.svg)](https://pkg.go.dev/github.com/qalainau/asaka)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](https://opensource.org/licenses/MIT)

**The Go-native Server-Driven Admin for [Laravel Go](https://github.com/laravel/go) + PostgreSQL (MySQL and SQLite are experimental) + Inertia v3 + React.**

Built for Go from day one — not ported from PHP abstractions. Declare a resource once as a plain Go struct and ship a single ~55 MB binary with goroutine-parallel dashboard widgets, O(1) constant-memory streaming CSV, zero-dependency native PDF export, real-time SSE notifications, and drop-in React extensibility.

**[Live Demo (10,000 PostgreSQL rows)](https://demo.asakago.com/admin)** · **[Website & Docs](https://asakago.com/docs)**

![Asaka Dashboard](docs/dashboard.png)

![Asaka Orders Table](docs/screenshot.png)

## Why Asaka?

- **Built for Go, not ported from PHP**: No trait hierarchies, magic containers, or Livewire compatibility layers — just plain, type-safe Go structs you can read in minutes.
- **Single static binary**: `go build` produces one binary with no PHP-FPM, Node runtime, headless Chromium, or Redis required for core features. The author runs it on a small VPS and has seen roughly 30–55 MB of idle RAM there; this is an observation, not something CI measures.
- **Young, PostgreSQL-first**: First public release 2026-12-03. PostgreSQL is the primary target; MySQL and SQLite are **experimental** (see [Status](#status-and-tested-databases)). Includes `asaka:doctor` schema checks and the `asakatest` helpers. The Playwright E2E suite lives in the separate [asaka-demo](https://github.com/qalainau/asaka-demo) repository and is not run by this repository's CI.
- **Built for AI-assisted development**: Flat Go struct schemas, fast Go rebuilds, and a bundled Agent Skill (`.agents/skills/asaka`) let coding agents scaffold complete resources accurately.
- **Drop-in React ecosystem**: Declare 90% of your admin in Go, and plug any React component (shadcn/ui, TanStack, Recharts, WarpUI) into fields, widgets, or custom pages in 10 lines via `registerAsakaField` / `registerAsakaWidget`.

## Status and tested databases

Asaka is young: the first public release was on 2026-12-03, so expect rough edges and API changes between minor versions.

**What CI runs** on every push to `main` and every pull request:

- `go vet ./...` and `go test -race ./...` (unit tests; no database is involved).
- Real-database smoke tests (`TestRealDB` in `asaka/realdb_test.go`) against **PostgreSQL 16**, **MySQL 8.4**, and **SQLite**, each in its own job. They mount a panel on a real database and drive it over HTTP: list, search, sort, create, update, delete, soft delete, bulk delete, CSV export, CSV import, and database notifications. They are skipped unless `ASAKA_TEST_DRIVER` and `ASAKA_TEST_DSN` are set.

**Measured coverage**: as of 2026-12-05, `go test -cover ./asaka/...` reports 59.0% of statements for `asaka` and 97.7% for `asaka/asakatest`, without a database (the real-database tests are skipped). Treat these as a snapshot, not a guarantee.

**Databases**

| Database | Status | Notes |
| --- | --- | --- |
| PostgreSQL | Primary target | Smoke tests in CI (PostgreSQL 16). The author's demo and benchmarks run on PostgreSQL 14. |
| MySQL | **Experimental** | Smoke tests in CI (MySQL 8.4) cover only the features listed above. |
| SQLite | **Experimental** | Smoke tests in CI cover only the features listed above. |

**Known unsupported or untested on MySQL and SQLite.** These features are not covered by the smoke tests, and their SQL is still written for PostgreSQL (`RETURNING`, `unnest`, `to_regclass`, `ILIKE`, `NULLS LAST`), so expect failures until they are ported and tested:

- Built-in Auth and Profile pages, and opt-in RBAC tables
- Relation managers
- Async CSV export and import jobs
- Query builder
- Dashboard widgets that query your tables and global search (`Cmd+K`)
- Live-form option creation, drag-and-drop reorder, and restoring soft-deleted rows
- PDF export with search

Running anything beyond the smoke-tested features on MySQL or SQLite is at your own risk. Bug reports with the failing SQL are welcome.

**Backup (experimental, opt-in).** `WithBackupEnabled(true)` exposes `GET {prefix}/backup.sql.gz`, a gzipped data-only INSERT dump of your registered resource tables (no schema, sequences, indexes or other tables). It is not a replacement for `pg_dump` / `mysqldump`. With tenancy configured the dump contains only the current tenant's rows and `SkipTenant` (shared) resources are excluded; with RBAC enabled only the super-admin role can download it. Reads run in one read-only transaction; if anything fails the archive is left truncated and has no `-- Asaka backup complete` line. Its tests run on SQLite only.

**Access control.** Export downloads and per-user jobs (`panel.StartJob`) are visible only to the user and tenant that created them. Users are told apart by `WithNotificationRecipient`, else RBAC `ResolveUserID`, else the built-in Auth user; a panel that cannot tell users apart shares them. Uploaded files are public to anyone who has the (unguessable) URL, and fully public if your web server serves `public/` directly.

## Highlights

- **Go-Native Superpowers**: Built-in `asaka.RuntimeWidget()` (live heap RAM, goroutines, GC pause, uptime at 0 ms SQL cost), **concurrent goroutine widget resolution**, **O(1) constant-memory streaming CSV export** (up to 50k rows via `web.Stream`), and single-binary deployment (`go build`).
- **Built for Real Data Volume**: Measured once by the author on a VPS running **PostgreSQL 14 with 10,000 rows**, at up to **1,000 rows per page**: ~9 ms LEFT JOIN query, ~11 ms full Dashboard aggregation, ~3.9 ms `Cmd+K` global search. These numbers are not produced by CI and are not guaranteed on other hardware or databases. Supports **O(log N) Cursor / Keyset Pagination** (`asaka.PaginationCursor`) and `COUNT(*)`-free `PaginationSimple`, plus experimental `DialectMySQL` and `DialectSQLite` dialects.
- **Zero-External-Daemon Stack**: Real-time **SSE Notifications** (`EventSource`, no polling/Redis required), **Native PDF 1.4 Export** (table reports & single-record sheets with optional TrueType CJK/UTF-8 embedding, no Chromium/wkhtmltopdf), column-mapped async CSV imports (`SAVEPOINT`s), built-in Auth/Profile, opt-in RBAC, per-record Policy, Multi-Panel, and Multi-Tenancy UI.
- **Declarative Schema & All 20 Form Fields**: Familiar declarative model if you know Filament — CRUD tables, dedicated Create/View (Infolists)/Edit pages, Action Modals & Slide-Overs, Soft Deletes, Relation Managers, Clusters, all 20 form fields (`Builder`, `Repeater`, `FileUpload`, `RichEditor`, `MarkdownEditor`, `CodeEditor`, `CustomField`, etc.), and server-driven `live()` reactivity.
- **Global-Ready RTL & Custom i18n**: First-class RTL layout (`Panel.WithRTL(true)` + header LTR/RTL toggle), built-in `en` / `ja` / `ar` dictionaries, and server-side translation overrides.
- **Drop-in React Extensibility**: Register any custom React field (`registerAsakaField`) or dashboard widget (`registerAsakaWidget`) in 10 lines without touching Asaka core.

## Defining a Resource

```go
func OrdersResource() *asaka.Resource {
	statuses := []asaka.Option{
		{Value: "pending", Label: "Pending", Color: "amber"},
		{Value: "processing", Label: "Processing", Color: "sky"},
		{Value: "shipped", Label: "Shipped", Color: "indigo"},
		{Value: "completed", Label: "Completed", Color: "emerald"},
		{Value: "cancelled", Label: "Cancelled", Color: "rose"},
	}

	return &asaka.Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		Icon:          "shopping-cart",
		Group:         "Sales & Operations",
		PerPage:       25,
		Columns: []asaka.Column{
			asaka.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable(),
			asaka.BelongsToColumn("customer_id", "Customer", "customers", "company_name").MakeSortable().MakeSearchable(),
			asaka.TextColumn("item_summary", "Line Item").MakeSearchable(),
			asaka.BadgeColumn("status", "Status", statuses).MakeSortable(),
			asaka.MoneyColumn("amount", "Amount").MakeSortable().MakeEditable(),
			asaka.DateColumn("due_date", "Due Date").MakeSortable().MakeEditable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("status", "Status", statuses),
		},
		Fields: []asaka.Field{
			asaka.TextInput("order_number", "Order Number").MakeRequired().MakeUnique().InSection("Order Information"),
			asaka.BelongsToSelect("customer_id", "Customer", "customers", "company_name").MakeRequired().InSection("Order Information"),
			asaka.TextInput("item_summary", "Line Item").MakeRequired().InSection("Order Information"),
			asaka.SelectInput("status", "Status", statuses).MakeRequired().InSection("Order Information"),
			asaka.NumberInput("amount", "Amount (USD)").MakeRequired().WithMin(1).InSection("Schedule & Notes"),
			asaka.DateInput("due_date", "Due Date").InSection("Schedule & Notes"),
			asaka.TextareaInput("notes", "Delivery Notes").InSection("Schedule & Notes"),
		},
	}
}
```

Register resources (with optional auth guard, opt-in RBAC, SQLite dialect, and multi-tenant scoping):

```go
p := asaka.New("Asaka", "/admin").
	WithAuthGuard(requireAuth). // or .WithAuth(asaka.AuthConfig{...}); Mount panics without one of them
	// Optional: .WithTenantScope("tenant_id", resolveTenant)
	// Optional: .WithPDFRenderer(customPDFRenderer)
	// Optional: .WithNotificationRecipient(func(r *web.Request) string { ... })
	// Optional: .WithRBAC(asaka.RBACConfig{Enabled: true, RegisterRolesResource: true})
	// Optional: .WithRTL(true)
	// Optional: .WithLocale("ar").WithTranslations("fr", map[string]string{"dashboard": "Tableau de bord"})
	// Optional: .WithDialect(asaka.DialectMySQL) // or asaka.DialectSQLite
	// Optional: .WithPDFFontFile("/path/to/NotoSansJP-Regular.ttf") // or .WithPDFFont(ttfBytes) for UTF-8/CJK PDFs
	Register(
		OrdersResource(),
		CustomersResource(),
	)
p.Mount(route)
```

`Mount` panics unless the panel has `WithAuthGuard(...)` or an enabled `WithAuth(...)`. For demos and local development only, `WithoutAuth()` mounts the panel publicly (every route, including CRUD, import, bulk delete, uploads and backup, is open to anyone).

## Prerequisites

- **Go 1.27+**
- **Node.js 22+**
- **PostgreSQL** (MySQL and SQLite are experimental, see [Status](#status-and-tested-databases))

## Quick Start

### A. Add to an existing Laravel Go app

```bash
go get github.com/qalainau/asaka
go run github.com/qalainau/asaka/cmd/asaka install
npm install lucide-react
```

1. Enable class-based dark mode in `resources/css/app.css`:

```css
@custom-variant dark (&:where(.dark, .dark *));
```

2. Register your resources and mount the panel in `routes/web.go`:

```go
import "github.com/qalainau/asaka/asaka"

asaka.New("Admin", "/admin").
	WithAuthGuard(requireAuth). // or .WithAuth(asaka.AuthConfig{...})
	Register(OrdersResource()).
	Mount(route)
```

3. Build your frontend assets (`npm run build` or `npm run dev`) and open `/admin`.

Pass `--force` to `asaka install` to overwrite existing UI files when upgrading.

### CLI Generators & Schema Doctor

```bash
go run github.com/qalainau/asaka/cmd/asaka install --force
go run github.com/qalainau/asaka/cmd/asaka make:resource Invoice
go run github.com/qalainau/asaka/cmd/asaka make:resource Invoice --from-db --table=invoices
go run github.com/qalainau/asaka/cmd/asaka make:page GeneralSettings
go run github.com/qalainau/asaka/cmd/asaka make:widget RevenueTrend --type=chart
go run github.com/qalainau/asaka/cmd/asaka make:relation-manager Customer Order

# Verify all registered resources against your live PostgreSQL schema
go run . asaka:doctor
```

### B. Try the standalone 10,000-row demo locally

The full runnable demo application (10,000 PostgreSQL rows, Dashboard, Orders, Customers, Activity Logs, CSV/PDF exports, SSE notifications, and Playwright E2E suite) lives in its own repository: **[qalainau/asaka-demo](https://github.com/qalainau/asaka-demo)**.

```bash
git clone https://github.com/qalainau/asaka-demo.git
cd asaka-demo
cp .env.example .env
# Point DATABASE_URL in .env to your PostgreSQL database

npm install && npm run build
go run . migrate --seed
go run .
```

Open `http://127.0.0.1:8000/admin`.

## Testing

```bash
# Go unit tests, asakatest helpers, CLI tests, and embedded stub verification
go test -race ./...
```

Use `github.com/qalainau/asaka/asaka/asakatest` to assert panel registration, route wiring, and policy enforcement in Go tests without booting a full server.

## Project Structure

- `asaka/` — Core server-driven panel package (schema, CRUD/JOIN/inline handlers, global search, dashboard metrics, policy/guard, RBAC, multi-tenant scoping, native PDF/CSV exports, SSE notifications, unit tests).
- `asaka/asakatest/` — Testing helpers for asserting panel registration, routes, and policies.
- `asaka/stubs/` — Embedded React/TypeScript UI stubs installed by `cmd/asaka install`.
- `cmd/asaka/` — CLI installer & code generators (`install`, `make:resource`, `make:page`, `make:widget`, `make:relation-manager`).
- `.agents/skills/asaka/` — Official Agent Skill for AI coding assistants.

## License

MIT

---

Built in Asaka, Japan.
