# Business Operations, Governance & Plugins (v0.56.0+)

Asaka v0.56.0 adds a set of server-side primitives built for real-world back-office systems — parent-child order lines, sequential document numbers, accounting period locks, typed settings, chat alerts, partner magic links, staging PII masking, auto-generated ops manuals, CSV prototyping, and a Panel Plugin API.

---

## Quick Reference: Pick the Feature You Need

| What you need | Feature | Entry point |
| --- | --- | --- |
| Save parent + child line items atomically in one transaction | **Atomic `HasManySync`** | `Resource.HasManySyncs` |
| Use UUID / ULID keys across actions, reorder, and relation tabs | **Non-integer primary keys** | `Action.WithRunKeys`, `WithRunFormKeys`, `RelationTab.Model` |
| Auto-generate sequential invoice / estimate numbers | **Document Numbering** | `Resource.Numbering` (`*asaka.DocumentNumbering`) |
| Block edits/deletes on closed accounting months | **Period Closing Lock** | `Resource.PeriodLock` (`*asaka.PeriodLock`) |
| Store typed per-tenant settings with a built-in Settings page | **Typed Settings** | `asaka.RegisterSettings[T]`, `LoadSettings[T]`, `SaveSettings[T]` |
| Send approval & Business Doctor alerts to Slack / Chatwork / LINE | **External Notifiers** | `panel.WithExternalNotifiers(...)` |
| Export Resource × Role permissions for security audits | **Permission Matrix Export** | `GET {prefix}/permissions-matrix?format=markdown\|csv` |
| Let support admins act as a user with mandatory audit trail | **Admin Impersonation** | `panel.WithImpersonation(asaka.ImpersonationConfig{...})` |
| Share one record (view / PDF / confirm) with an external partner | **Magic Links** | `Resource.MagicLink` (`*asaka.MagicLinkConfig`) |
| Dump production data to staging with PII anonymized | **Masked Staging Backup** | `Field.MakeSensitive()`, `GET {prefix}/backup.sql.gz?mask=1` |
| Generate an up-to-date operations manual from your panel | **Operations Manual** | `laravel asaka:manual` / `GET {prefix}/manual.md` |
| Turn a client's spreadsheet into a working resource in seconds | **CSV Prototype Scaffold** | `asaka from-csv <table> <file.csv>` |
| Package reusable resources, pages, widgets, and routes | **Panel Plugin API** | `panel.Plugin(...)` (`asaka.Plugin` / `asaka.RoutePlugin`) |

---

## 1. Atomic Parent-Child Sync (`HasManySync`)

**What it solves:** Keeping normalized child tables (such as `order_items` or `invoice_lines`) in sync with a parent form — inside the same database transaction, with server-side total recalculation and IDOR protection.

### Minimal Example

```go
&asaka.Resource{
	Slug:  "invoices",
	Model: asaka.Model[models.Invoice](),
	Fields: []asaka.Field{
		asaka.TextInput("invoice_number", "Invoice #"),
		asaka.NumberInput("total", "Total").MakeReadOnly(),
		asaka.Repeater("items", "Line Items",
			asaka.TextInput("description", "Description").MakeRequired(),
			asaka.NumberInput("qty", "Qty").MakeRequired(),
			asaka.NumberInput("unit_price", "Unit Price").MakeRequired(),
		),
	},
	HasManySyncs: []asaka.HasManySync{
		{
			Field:       "items",                        // Form/JSON key
			Model:       asaka.Model[models.InvoiceItem](), // Optional: runs child model hooks & events
			ForeignKey:  "invoice_id",
			OrderColumn: "sort_order",                   // Optional: persists 1-based row order
			SoftDeletes: true,                           // Optional: soft-delete omitted rows
			BeforeSync: func(ctx context.Context, parent map[string]any, rows []map[string]any) error {
				var total float64
				for _, row := range rows {
					qty, _ := row["qty"].(float64)
					price, _ := row["unit_price"].(float64)
					line := qty * price
					row["line_total"] = line
					total += line
				}
				parent["total"] = total
				return nil
			},
		},
	},
}
```

### How It Works
- **Atomic transaction:** Inserts new child rows, updates existing rows matching `id`, and deletes (or soft-deletes) omitted rows in the same transaction as the parent create/update.
- **IDOR protection:** Passing a child `id` that belongs to another parent record is rejected with HTTP `422`.
- **Partial update safety:** If a request omits the `items` key completely (for example during a Section Save), existing child rows are left untouched.
- **Automatic hydration:** Child rows are automatically loaded and sorted by `OrderColumn` on View, Edit, and JSON API responses.

---

## 2. UUID / ULID Primary Keys & Relation Optimistic Locking

**What it solves:** Full support for string/UUID/ULID primary keys across row/bulk actions, drag-and-drop reorder, and Relation Manager tabs — plus `_version` conflict checks on related edits.

```go
// Action with string/UUID/ULID keys (works alongside integer keys)
asaka.NewAction("archive", "Archive").
	WithRunKeys(func(ctx context.Context, keys []any) (string, error) {
		for _, k := range keys {
			// k is int64 for integer PKs or string for UUID/ULID PKs
		}
		return "Archived selected records.", nil
	})

// Action with both form data and generic keys
asaka.NewAction("assign", "Assign Owner").
	WithForm(asaka.TextInput("owner_id", "Owner ID").MakeRequired()).
	WithRunFormKeys(func(ctx context.Context, keys []any, data map[string]any) (string, error) {
		return "Owner updated.", nil
	})
```

- **Relation Manager `Model` & `_version`:** Set `Model: asaka.Model[models.OrderItem]()` on a `RelationTab` so creates, updates, and deletes run model hooks/events and enforce `_version` optimistic locking (returning HTTP `409` if another user modified the row first).

---

## 3. Sequential Document Numbering (`Resource.Numbering`)

**What it solves:** Issuing gap-safe, race-free document numbers like `INV-202612-0001` with automatic yearly, monthly, or daily counter resets.

### Minimal Example

```go
&asaka.Resource{
	Slug:  "invoices",
	Model: asaka.Model[models.Invoice](),
	Numbering: &asaka.DocumentNumbering{
		Field:     "invoice_number",         // Column to populate on create
		Prefix:    "INV-",                   // Prepended prefix
		Separator: "-",                      // Between period and sequence (default "-")
		Reset:     asaka.NumberResetMonthly, // Never | Yearly | Monthly | Daily
		Padding:   4,                        // 0001
		StartFrom: 1,                        // Initial counter per period
		DateField: "issued_at",              // Optional: derive reset period from this field
		ReadOnly:  true,                     // Prevent manual override on create/update
	},
}
```

### How It Works
- Counters live in `asaka_sequences` (auto-created across PostgreSQL, MySQL, and SQLite) and are scoped by `(panel, resource, tenant, period)`.
- **Programmatic helpers:**
  - `panel.NextDocumentNumber(ctx, res, tenantKey, refTime)` — allocates and returns the next number.
  - `panel.PreviewDocumentNumber(ctx, res, tenantKey, refTime)` — previews the next number without incrementing.
- **Custom format:** Set `Format: func(prefix, period string, seq int64) string` when you need a non-standard pattern.

---

## 4. Accounting Period Closing Lock (`Resource.PeriodLock`)

**What it solves:** Preventing users from creating, editing, or deleting records dated inside a closed accounting period, while optionally allowing accounting admins to bypass with a full audit log.

### Minimal Example

```go
&asaka.Resource{
	Slug:  "invoices",
	Model: asaka.Model[models.Invoice](),
	PeriodLock: &asaka.PeriodLock{
		DateField: "issued_at",
		ClosedUntil: func(ctx context.Context) (time.Time, error) {
			cfg, err := asaka.LoadSettings[AccountingSettings](ctx, panel, "accounting", "")
			if err != nil || cfg.ClosedUntil == "" {
				return time.Time{}, err
			}
			return time.Parse("2006-01-02", cfg.ClosedUntil)
		},
		CanBypass: func(r *web.Request) bool {
			return isAccountingAdmin(r) // Bypassed writes are recorded in activity_logs
		},
		Message: "This accounting period is closed.",
	},
}
```

### How It Works
- Compares `DateField` against `ClosedUntil` by calendar day (`YYYY-MM-DD`, inclusive).
- Blocks create, update (including moving a date into or out of a closed period), inline edit, and delete with HTTP `422` and error code `period_locked`.
- Exposes `record_meta.period_locked: true` on View/Edit props so the UI can display a lock badge.
- When `CanBypass` returns `true`, the write succeeds and Asaka records a `period_lock_bypass` entry in `activity_logs`.

---

## 5. Typed Tenant-Scoped Settings (`asaka_settings`)

**What it solves:** Persisting typed application or per-tenant configuration structs without writing a custom migration, table, or form handler.

### Minimal Example

```go
type BillingSettings struct {
	CompanyName string `json:"company_name"`
	ClosedUntil string `json:"closed_until"`
	TaxRatePct  int    `json:"tax_rate_pct"`
}

asaka.RegisterSettings(panel, asaka.SettingsConfig[BillingSettings]{
	Slug:     "billing-settings",
	Group:    "billing",
	Title:    "Billing Settings",
	NavGroup: "Settings",
	Defaults: BillingSettings{TaxRatePct: 10},
	FormSchema: []asaka.SchemaNode{
		asaka.TextInput("company_name", "Company Name").MakeRequired(),
		asaka.DatePicker("closed_until", "Period Closed Until"),
		asaka.NumberInput("tax_rate_pct", "Tax Rate (%)"),
	},
})
```

### Programmatic Access
```go
cfg, err := asaka.LoadSettings[BillingSettings](ctx, panel, "billing", tenantKey, BillingSettings{TaxRatePct: 10})
err = asaka.SaveSettings(ctx, panel, "billing", tenantKey, cfg)
```
- Stored as JSON in `asaka_settings`, keyed by `(panel, group_key, tenant_key)`.
- Automatically uses Asaka's Custom Page UI, validation, tenant resolution, and writes `settings_updated` to `activity_logs`.

---

## 6. External Chat Notifications (Slack, Chatwork, LINE)

**What it solves:** Delivering `ApprovalFlow` transitions, `BusinessDoctor` alerts, and custom panel events directly to your team's chat channels.

### Minimal Example

```go
panel.WithExternalNotifiers(
	asaka.SlackWebhook(os.Getenv("SLACK_WEBHOOK_URL")),
	asaka.ChatworkNotifier(os.Getenv("CHATWORK_API_TOKEN"), os.Getenv("CHATWORK_ROOM_ID")),
	asaka.LineMessagingNotifier(os.Getenv("LINE_CHANNEL_ACCESS_TOKEN"), os.Getenv("LINE_GROUP_ID")),
)
```

### Sending Custom Messages
```go
_ = panel.DispatchExternalNotification(ctx, asaka.ExternalMessage{
	Title:   "Nightly Reconciliation Complete",
	Body:    "All 420 invoices matched bank statements.",
	Tone:    "success", // info | success | warning | danger
	URL:     "https://admin.example.com/admin/invoices",
	Channel: "notification",
	Fields:  map[string]string{"Matched": "420", "Anomalies": "0"},
})
```
- Failures in one adapter are logged and returned via `errors.Join` without blocking delivery to the other adapters.
- Implement `asaka.ExternalNotifier` (`Name() string` + `Send(ctx, ExternalMessage) error`) to add custom destinations (Microsoft Teams, Discord, PagerDuty, etc.).

---

## 7. Permission Matrix Export & Audited Impersonation

### Permission Matrix Export
**What it solves:** Producing a clean Resource × Role access table for client reviews and security audits.

- **HTTP Route:** `GET {prefix}/permissions-matrix?format=markdown` (or `format=csv` / `format=json`).
- **Go API:** `matrix, err := panel.BuildPermissionMatrix(ctx)` -> `matrix.Markdown()` / `matrix.CSV()`.
- Reports every registered resource, role abilities (`view`, `create`, `update`, `delete`, `*`), and any fields with conditional `VisibleFor` restrictions.

### Admin Impersonation
**What it solves:** Letting support staff reproduce a user's exact view while guaranteeing every write is attributed to the real administrator in `activity_logs`.

```go
panel.WithImpersonation(asaka.ImpersonationConfig{
	Enabled: true,
	CanImpersonate: func(r *web.Request, targetUserID string) bool {
		return isSuperAdmin(r)
	},
	OnStart: func(r *web.Request, actorID, targetID string) error {
		return nil // optional hook (e.g. switch session user)
	},
	OnStop: func(r *web.Request, actorID, targetID string) error {
		return nil
	},
})
```

- **Routes:** `POST {prefix}/impersonate/{user_id}` to start, `POST {prefix}/impersonate/stop` to return to your own account.
- **Helper:** `actorID, targetID, active := panel.ImpersonatingActor(r)`.
- Both start/stop events and actions performed during impersonation record the real `actor_id` in `activity_logs`.

---

## 8. External Partner Magic Links (`Resource.MagicLink`)

**What it solves:** Sending a customer or vendor a time-limited URL to inspect one specific invoice/estimate, download its PDF, or click **Confirm / Approve** — without creating an admin user account.

### Minimal Example

```go
&asaka.Resource{
	Slug:  "estimates",
	Model: asaka.Model[models.Estimate](),
	MagicLink: &asaka.MagicLinkConfig{
		Enabled:      true,
		TTL:          7 * 24 * time.Hour,
		Fields:       []string{"estimate_number", "customer_name", "total", "status"}, // Explicit allowlist
		AllowPDF:     true,
		AllowActions: []string{"confirm", "decline"},
		OnAction: func(ctx context.Context, recordKey any, action string, data map[string]any) (string, error) {
			// Update estimate status based on action ("confirm" or "decline")
			return "Thank you. Your response has been recorded.", nil
		},
	},
}
```

### Generating & Using Links
```go
url, err := panel.CreateMagicLinkURL(ctx, estimatesRes, estimate.ID, tenantKey, 7*24*time.Hour)
```
- **Routes (no panel login required, verified by HMAC-SHA256 signature + expiry + tenant):**
  - `GET {prefix}/magic/{token}` — returns only the columns listed in `Fields` (never leaks internal columns).
  - `GET {prefix}/magic/{token}/pdf` — downloads the single-record PDF when `AllowPDF: true`.
  - `POST {prefix}/magic/{token}/action` — executes an action listed in `AllowActions` via `OnAction`.
- Signing key uses `config.App.Key` (with `APP_KEY` environment fallback so CLI/background-generated links verify identically in HTTP requests).

---

## 9. PII-Masked Staging Backups (`?mask=1`)

**What it solves:** Copying realistic data from production to staging without exposing real customer emails, phone numbers, or addresses.

```go
&asaka.Resource{
	Slug:  "customers",
	Model: asaka.Model[models.Customer](),
	Fields: []asaka.Field{
		asaka.TextInput("name", "Name").MakeSensitive(),
		asaka.TextInput("email", "Email").MakeSensitive(),
		asaka.TextInput("phone", "Phone").WithMask(func(v any) any {
			return "000-0000-0000"
		}),
	},
}
```

- Enable backups with `panel.WithBackupEnabled(true)`.
- Download an anonymized dump via `GET {prefix}/backup.sql.gz?mask=1`.
- Columns marked `MakeSensitive()` are deterministically masked (for example `redacted_1@example.invalid` for emails); columns with `WithMask(fn)` use your custom anonymizer.

---

## 10. Auto-Generated Operations Manual & CSV Prototyping

### Operations Manual (`asaka:manual`)
Generates a Markdown manual documenting every resource, field, filter, action, approval flow, numbering rule, period lock, and custom page directly from your live Go definitions — so docs never drift out of date.

```bash
# CLI command (prints Markdown to stdout; redirect to a file)
go run . asaka:manual > docs/operations-manual.md
```
- Also available over HTTP (guarded by panel auth) at `GET {prefix}/manual.md`, or in Go via `panel.GenerateManualMarkdown()`.

### CSV Prototype Scaffold (`asaka from-csv`)
Turns a client's CSV export into a ready-to-edit Go migration, model, Asaka resource, and sample seeder in one command:

```bash
# Preview generated files on stdout
go run github.com/qalainau/asaka/cmd/asaka from-csv customers ./customers.csv

# Write files directly into your project
go run github.com/qalainau/asaka/cmd/asaka from-csv customers ./customers.csv --write
```
- Infers column types (`int64`, `float64`, `bool`, `time.Time`, `string`) and matching Asaka field kinds (`number`, `toggle`, `date_picker`, `text`, `email`) from the CSV header and sample rows.
- Also callable programmatically via `asaka.ScaffoldFromCSV(tableName, reader)`.

---

## 11. Panel Plugin API (`Panel.Plugin`)

**What it solves:** Bundling reusable resources, custom pages, widgets, settings, and HTTP routes into a single Go package that installs into any panel with one line.

### Implementing a Plugin

```go
type AuditExportPlugin struct{}

func (AuditExportPlugin) ID() string { return "acme/audit-export" }

func (AuditExportPlugin) Register(p *asaka.Panel) error {
	p.RegisterWidgets(NewAuditSummaryWidget())
	return nil
}

// Optional: implement asaka.RoutePlugin to mount custom routes automatically.
func (AuditExportPlugin) MountRoutes(route *routing.Router, p *asaka.Panel) {
	route.Get(p.Prefix+"/audit-export/csv", func(r *web.Request) *web.Response {
		return web.Text("ok")
	})
}
```

### Registering on a Panel

```go
panel := asaka.New("Admin", "/admin").
	WithBundledUI().
	Plugin(AuditExportPlugin{})
```

- Duplicate plugin IDs are safely ignored (idempotent registration).
- Registration errors (or an empty `ID()`) are surfaced immediately at startup by `Panel.Mount` and `asaka.Package`.
- If a plugin implements `asaka.RoutePlugin`, `MountRoutes` is invoked automatically during `Panel.Mount`.
