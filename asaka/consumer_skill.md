---
name: asaka
description: Builds server-driven admin panels in Laravel for Go applications using Asaka (PostgreSQL, MySQL, SQLite + bundled Inertia React UI). Use whenever creating or modifying admin panels, Resources, Columns, Filters, Form Schemas, Infolists, Actions, Relation Managers, Widgets, Custom Pages, RBAC, Tenancy, JSON API, MCP, AI Assistant, or running Asaka contract & schema tests.
---

# Asaka — Application Developer Skill (Laravel for Go)

Import `github.com/qalainau/asaka/asaka` (and `github.com/qalainau/asaka/asaka/asakatest` in tests).

---

## 1. Canonical 4-Step Workflow

1. **Install & wire package** (`bootstrap/app.go`):
   - Run `go run github.com/qalainau/asaka/cmd/asaka install` to write `.agents/skills/asaka/SKILL.md`, `admin/panel.go` (using `WithBundledUI()`), and `tests/feature/admin_contract_test.go`.
   - Register `Packages: []laravel.Package{asaka.Package(admin.Panel)}` in `bootstrap/app.go`, then run `laravel migrate`.
   - **Never** copy UI TSX stubs unless customizing Asaka's internal layout (`--publish-ui`). **Never** use legacy `panel.Mount(route)` or deprecated `WithAuth`.
2. **Generate resources from Go models**:
   ```bash
   go run github.com/qalainau/asaka/cmd/asaka make:resource Order --from-model
   # Or introspect live DB (PostgreSQL / MySQL / SQLite):
   go run github.com/qalainau/asaka/cmd/asaka make:resource Order --from-db
   ```
3. **Bind to `models/` & `policies/`**:
   - Always set `Model: asaka.Model[models.Order]()` (omit `Table`; Asaka derives table, PK, timestamps, and validates every column/field/filter name at startup).
   - Reuse `auth.Ability` policies via `Policy: asaka.ModelPolicy(asaka.Abilities[models.Order, models.User]{...})`.
4. **Verify in 1 command (`go test ./...`)**:
   - Keep a contract + schema doctor test in `tests/feature/admin_contract_test.go`:
     ```go
     func TestAdminPanelContract(t *testing.T) {
         client := tests.New(t)
         // Seed 1 sample row per resource if testing edit/view/actions, then:
         asakatest.VerifyApp(t, admin.Panel, client, asakatest.ContractWrites())
     }
     ```
   - `VerifyApp` runs `panel.Doctor(ctx)` (PostgreSQL / MySQL / SQLite) plus `CheckContract` (invalid inputs, `RequiredWhen`, role-hidden props leaks, read-only field tampering, and unoffered action refusal).

---

## 2. Panel Setup (`admin/panel.go`)

```go
package admin

import (
	"github.com/qalainau/asaka/asaka"
	"yourapp/models"
)

var Panel = NewPanel()

func NewPanel() *asaka.Panel {
	p := asaka.New("Admin", "/admin").
		WithBundledUI(). // Serves embedded UI from /vendor/asaka/ (zero Node/TSX files needed)
		WithPrimaryColor("indigo"). // cyan, indigo, emerald, amber, rose, violet, slate
		Register(OrdersResource(), CustomersResource()).
		RegisterWidgets(RevenueStatsWidget())

	// Use Laravel for Go session auth (requires auth.Session[models.User]{} in web middleware):
	asaka.WithAccounts[models.User](p, asaka.Accounts[models.User]{
		AllowRegistration: false,
		Profile:           true,
	})
	return p
}
```

- **Custom auth guard instead of built-in login**: `p.WithAuthGuard(func(r *web.Request) *web.Response { ... })`. (`p.WithoutAuth()` is for local/public demos only.)
- **Dialect**: `p.WithDialect(asaka.DialectPostgres)` (default), `asaka.DialectMySQL`, or `asaka.DialectSQLite`.
- **Multi-tenancy**: `p.WithTenancy("tenant_id", asaka.TenantConfig{Label: "Workspace", ListTenants: ...})` or `p.WithTenantScope("tenant_id", resolver)`. Tenants fail closed when unresolved.
- **User role assignments**: add `asaka.UserRolesTab()` to the User Resource's `Relations` and seed the first super admin with `EnsureRole` / `AssignRole`. Requires `WithRBAC`; only super admins or explicit `roles.update` managers may attach/detach, and only super admins may change super admin assignments (the last assignment is protected).
- **Opt-in RBAC**: `p.WithRBAC(asaka.RBACConfig{Enabled: true, SuperAdminRole: "super_admin", RegisterRolesResource: true})`.
- **Authentication audit logs**: `p.WithLoginLogs(asaka.LoginLogConfig{RegisterResource: true})` records `login_succeeded`, `login_failed`, `login_rate_limited`, `logout`, and `password_reset` into `asaka_login_logs` (managed by `asaka.Package`) with `ip_address`, `user_agent`, `request_id`, `email`, `user_id`, and `reason` (never passwords), mounts the read-only `Access Control › Login Logs` resource, supports `OnEvent` hooks and `RecordLoginLog` for custom guards, and prunes old rows via `p.PruneLoginLogs(ctx, olderThan)`.
- **Saved views & record history**: `p.WithSavedViews(asaka.SavedViewsConfig{Enabled: true})`, `p.EnableActivityLog = true`, `p.WithRecordHistory(true)` (needs `activity_logs.changes` column).
- **Realtime collaboration (presence, comments, live editing)**: `p.WithCollaboration(asaka.CollaborationConfig{Presence: true, Comments: true, LiveFields: true})` (adds `asaka_comments` via `asaka.Package`; optional `Viewer`, `Directory`, `CanComment`, `CanDeleteComment` hooks; per-resource/page opt-outs `DisablePresence`, `DisableComments`, `DisableLiveFields`).
- **Queued CSV & private uploads**: `p.WithQueuedCSV()`, `p.WithUploadDisk("s3")` (disk must be private, never `Public: true`).

---

## 3. Resource, Columns, Filters & Model Policy

```go
func OrdersResource() *asaka.Resource {
	return &asaka.Resource{
		Slug:          "orders",
		Model:         asaka.Model[models.Order](),
		Label:         "Orders",
		SingularLabel: "Order",
		Icon:          "shopping-cart",
		Group:         "Sales",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PageMode:      asaka.PageModePage, // PageModeModal (default), PageModePage, PageModeSlideOver
		HasViewPage:   true,
		SoftDeletes:   true, // requires deleted_at on Model
		Policy: asaka.ModelPolicy(asaka.Abilities[models.Order, models.User]{
			ViewAny: policies.CanViewOrders,
			View:    policies.CanViewOrder,
			Create:  policies.CanCreateOrder,
			Update:  policies.CanUpdateOrder,
			Delete:  policies.CanDeleteOrder,
			// Optional row-level read narrowing applied across all lists/exports/joins/Cmd+K:
			// Scope: func(ctx context.Context, u *models.User, q *model.Builder[models.Order]) *model.Builder[models.Order] { ... },
		}),
		Columns: []asaka.Column{
			asaka.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable().MakeCopyable(),
			asaka.BelongsToColumn("customer_id", "Customer", "customers", "name").MakeSortable().MakeSearchable(),
			asaka.BadgeColumn("status", "Status", statusOptions).MakeSortable(),
			asaka.MoneyColumn("total_cents", "Total").WithCurrency("JPY").MakeSortable().SummarizeSum(),
			asaka.DateColumn("created_at", "Created").MakeSortable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("status", "Status", statusOptions),
			asaka.DateRangeFilter("created_at", "Created"),
			asaka.NumberRangeFilter("total_cents", "Total"),
			asaka.TernaryFilter("is_paid", "Paid", "Paid", "Unpaid"),
		},
		FormSchema: asaka.Schema(
			asaka.Section("Order Details",
				asaka.TextInput("order_number", "Order #").MakeRequired().MakeUnique().Node(),
				asaka.BelongsToSelect("customer_id", "Customer", "customers", "name").MakeAsyncSearch().MakeRequired().Node(),
				asaka.SelectInput("status", "Status", statusOptions).WithDefault("pending").MakeRequired().Node(),
				asaka.NumberInput("total_cents", "Total").WithMin(0).MakeRequired().Node(),
				asaka.TextareaInput("cancel_reason", "Cancel Reason").Node().
					VisibleWhen("status", asaka.OpEq, "cancelled").
					RequiredWhen("status", asaka.OpEq, "cancelled"),
			).WithColumns(2),
		),
		RowActions:  []asaka.Action{approveOrderAction()},
		Relations:   []asaka.RelationTab{orderItemsRelation()},
	}
}
```

### Column Constructors & Modifiers
- Constructors: `TextColumn`, `BadgeColumn(name, label, options)`, `MoneyColumn`, `DateColumn`, `BelongsToColumn(fk, label, relTable, relLabelCol)`, `IconColumn`, `BooleanColumn`, `ImageColumn`, `ColorColumn`, `ToggleColumn`, `CheckboxColumn`, `SelectColumn`, `TextInputColumn`.
- Modifiers: `.MakeSortable()`, `.MakeSearchable()`, `.MakeEditable()`, `.MakeCopyable()`, `.MakeToggleable(hiddenByDefault...)`, `.WithCurrency("JPY")`, `.WithPrefix(p)`, `.WithSuffix(s)`, `.WithLimit(n)`, `.SummarizeSum()`, `.SummarizeAvg()`, `.SummarizeCount()`, `.SummarizeRange()`, `.VisibleFor(func(*web.Request) bool)`.

---

## 4. Form Fields, Layouts, Conditions & Infolists

- **Layouts**: `Section(label, children...).WithColumns(n).MakeCollapsible()`, `Grid(cols, children...)`, `Tabs(Tab(label, children...)...)`, `Wizard(WizardStep(label, children...)...)`, `Split(main, aside)`, `Fieldset(label, children...)`, `Callout(label, text, tone)`.
- **Fields** (always end with `.Node()` inside `Schema(...)`):
  - Text/Number: `TextInput`, `EmailInput`, `NumberInput`, `PasswordInput`, `TextareaInput`, `HiddenInput`
  - Date/Time: `DateInput` (pair with `date.Date` on models), `DateTimeInput`, `TimeInput`
  - Choice: `SelectInput`, `BelongsToSelect`, `RadioInput`, `ToggleButtonsInput`, `CheckboxListInput`
  - Controls: `CheckboxInput`, `ToggleInput`, `ColorPickerInput`, `SliderInput`
  - Rich/Structured: `FileUploadInput`, `RichEditorInput`, `MarkdownEditorInput`, `CodeEditorInput`, `TagsInput`, `KeyValueInput`, `Repeater(name, label, subFields...).AsTable()`, `BuilderInput(name, label, Block(...)...)`, `CustomField(name, label, componentName)`
- **Field Permissions**: `.VisibleFor(fn)` hides on form, table, infolist, CSV, PDF, API, and history; `.EditableFor(fn)` enforces read-only on both UI and server (422 if tampered).
- **Condition Operators (`asaka.ConditionOp`)**:
  - `asaka.OpEq` (`"=="`), `asaka.OpNotEq` (`"!="`), `asaka.OpIn` (`"in"`), `asaka.OpNotIn` (`"not_in"`), `asaka.OpGt` (`">"`), `asaka.OpLt` (`"<"`), `asaka.OpGte` (`">="`), `asaka.OpLte` (`"<="`), `asaka.OpTruthy` (`"truthy"`), `asaka.OpFalsy` (`"falsy"`).
- **Infolists**: `Infolist(InfoSection(label, TextEntry(name, label).Node(), BadgeEntry(...).Node(), MoneyEntry(...).Node(), DateEntry(...).Node()))`. Omitting `InfolistSchema` with `HasViewPage: true` auto-synthesizes one.

---

## 5. Typed Actions, Relations, Widgets, API / MCP & Assistant

### Typed Action (`asaka.ActionInput[T]`)
```go
type ApproveInput struct {
	Note string `json:"note"`
}

func approveOrderAction() asaka.Action {
	a := asaka.NewAction("approve", "Approve").
		WithIcon("check").
		WithTone("emerald").
		WithModal("Approve Order", "Add an approval note.", "Approve").
		WithForm(asaka.TextareaInput("note", "Note").MakeRequired().Node()).
		WithVisible(func(rec map[string]any) bool {
			return rec != nil && rec["status"] == "pending" // check rec != nil if shared with HeaderActions
		}).
		WithAPI() // opt-in for REST API, MCP, and AI Assistant
	return asaka.ActionInput[ApproveInput](a, func(ctx context.Context, ids []int64, in ApproveInput) (string, error) {
		// update records using ctx...
		return "Approved.", nil
	})
}
```
- **Per-row / Background actions**: `.WithEach(func(ctx context.Context, rec map[string]any) error { ... })` (return `asaka.Reject("reason")` for business refusal) and optional `.WithQueue()` for background queue execution.
- **Workflow approval**: `asaka.ResumeAction(name, label, tokenFn, value)`.

### Relation Managers (`Resource.Relations`)
- `asaka.RelationTab{Slug: "items", Label: "Items", Type: asaka.RelationHasMany, Table: "order_items", ForeignKey: "order_id", Columns: ..., FormSchema: ..., CanCreate: true, CanUpdate: true, CanDelete: true}` (`RelationHasMany`, `RelationHasOne`, `RelationBelongsToMany`).

### Widgets & Custom Pages
- `asaka.StatsWidget(id, heading, fn)`, `asaka.ChartWidget(id, heading, asaka.ChartLine, fn)` (`ChartLine`, `ChartBar`, `ChartArea`, `ChartPie`, `ChartDoughnut`, `ChartScatter`, `ChartBubble`, `ChartRadar`, `ChartPolarArea`), `asaka.TableWidget(id, heading, cols, fn)`.
- Custom page: `&asaka.Page{Slug: "settings", Title: "Settings", FormSchema: ..., LoadState: ..., OnSubmit: ...}`.
- App's own Inertia page inside `AdminLayout`: wrap route in `panel.WithGuard` and start props from `props := panel.PageProps(r)`.

### JSON API, MCP & AI Assistant
- `Resource.API = true` + `Action.WithAPI()` (optional `.WithIdempotent()`) exposes safe read + named-action tools with `OutputSchema` and `ToolAnnotations` (never raw CRUD writes).
- `panel.WithAPI(asaka.APIConfig{Guard: auth.Via(tokenGuard), Prefix: "/admin"})` → `.WithMCP(asaka.MCPConfig{Name: "app-admin", CatalogMode: true, CatalogMinTools: 20, Prompts: ...})`.
- MCP also auto-exposes `asaka://panel/schema`, `asaka://schema/{slug}`, `asaka://resources/{slug}/{id}`, and `Resource.MCPPrompts`; compose onto a custom `*mcp.Server` via `panel.RegisterMCP(r, server)` and test with `asakatest.NewMCPPanel(t, panel)`.
- `panel.WithAssistant(asaka.AssistantConfig{Model: &anthropic.Model{}, Launcher: true})`.

### Custom React Components (Without Copying UI Stubs)
- Run `go run github.com/qalainau/asaka/cmd/asaka install --extensions` and configure `panel.WithBundledUI(asaka.UIExtensions("resources/js/asaka-extensions.ts"))`, then register components with `window.Asaka.registerAsakaField` / `registerAsakaWidget` / `registerAsakaPage`.

---

### Contract checks and nested validation (v0.51)

Manifest version `"3"` (checker accepts `"1"`, `"2"`, `"3"`) adds form `live_endpoint`, field `search_endpoint`, `search_sample` (`query`, `value`, `label`), `options_from: "resolver"`, `live_update`, and child upload `children` metadata.

- **Async relation search:** On resource create/edit forms, `belongs_to` async search publishes `search_endpoint` and `search_sample` (`query`, `value`, `label`). The Go checker requests that query and requires the sample ID in the returned options. `ContractWrites()` includes the sampled relation in valid creates and the nonexistent-ID probe. `<form>-<field>-search` opens the control, searches, waits for the sample, selects it, and checks the value.
- **Resolver options:** Fields publish `options_from: "resolver"` and option values resolved for the form's initial state. The Go checker posts that state to `live_endpoint` and compares the returned option values and order. The ordinary choose scenario waits for the option/control before choosing. Resource create and edit pages now resolve `OptionsResolver` options on page load: field defaults are overlaid with replica values on create or the record after `BeforeFill` on edit. Successful results are sent in `relation_options`, which the schema renderer uses before field-defined options; resolver errors leave the existing options unchanged. Previously, resolver-only lists could stay empty until a live field changed.
- **Live hooks:** Fields with `AfterStateUpdated` publish `live_update`. The checker posts the field sample to `live_endpoint` and requires an `updates` object whose keys all name fields in the form. `<form>-<field>-live` waits for `data-asaka-live` to reach at least 1 and checks that `data-asaka-live-error` is absent. Building the manifest never calls `AfterStateUpdated`; running the checker does call it through the live endpoint.
- **Custom rendering:** `<form>-<field>-renders` checks that the custom field wrapper is visible, has nonempty text, and no `data-asaka-custom-missing` fallback exists. Custom field values and interaction remain unchecked (`custom_value_unknown`).
- **Nested uploads:** Repeater/builder fields publish `children` for child uploads, including `block_type` for builder children, `row_sample`, `accept`, `max_size_kb`, `upload_endpoint`, `upload_file`, and `upload_reject_file`. After a successful sample create, `ContractWrites()` probes an outside-`Accept` child upload (must return 422) and a valid row. Nested child uploads have no browser scenario and no oversize probe.

Starting in v0.51.0, `belongs_to` and `file_upload` child fields inside repeater rows and builder blocks are validated at save too. Unknown or out-of-scope relation IDs are refused, and panel upload URLs must satisfy the child field's `Accept` and `MaxSizeKB`. Previously, a hand-made request could save any relation ID or any panel-uploaded file in those children. Errors are keyed on the parent field and include the row number, builder block label where applicable, and child label.

| Gap | Meaning |
| --- | --- |
| `belongs_to_async_search_no_endpoint` | Async search has no endpoint on a page or action form. |
| `options_resolver_empty_at_start` | The initial resolver result is empty or the resolver returned an error. |
| `options_resolver_no_live_endpoint` | A page or action form has no live endpoint for resolver checks. |
| `after_state_updated_no_sample` | No sample is available to exercise the hook. |
| `after_state_updated_no_live_endpoint` | A page or action form has no live endpoint for the hook. |
| `custom_value_unknown` | Rendering is checked, but custom values and interaction are not. |
| `nested_file_upload_browser` | Child upload save probes exist, but no browser scenario exists. |

These replace the blanket gaps `belongs_to_async_search`, `options_resolver`, `after_state_updated`, and `custom`. Page and action forms publish no live/search endpoint and log the corresponding gaps. Saving a form does not refuse a value merely because its resolver does not offer it.

Stable hooks added: `data-asaka-search-option`, `data-asaka-custom-missing`, `data-asaka-live`, `data-asaka-live-error`. No new step actions.

---

## 6. Common AI Pitfalls to Avoid

1. **DB defaults on Go Models**: `Model[T]()` writes zero values for non-form fields on create unless tagged `db:"col_name,default"`. Always add `,default` to DB-defaulted columns on your model struct.
2. **Never use `"="` in conditions**: Use `asaka.OpEq` (`"=="`). `asaka.Package` rejects invalid condition operators at startup.
3. **Date columns across DBs**: Use Laravel for Go's `date.Date` (not `time.Time`) for pure `DATE` columns so SQLite/MySQL/PostgreSQL comparisons match.
4. **HeaderAction nil record**: `HeaderActions` invoke `Visible` and `Disabled` with `rec == nil`. Guard against `nil` if sharing callbacks with `RowActions`.
5. **Diagnostics**: Run `go run . asaka:doctor` (or `asaka:doctor --json`) to check live DB schema parity on PostgreSQL, MySQL, or SQLite alongside declarative `BusinessRule` checks.
6. **Inertia props**: Always use `snake_case` for all Inertia page prop keys (top-level and nested).

---

## 7. Reactive Expressions, Typed Forms, Approvals, Dry-run & Governance (v0.53.0–v0.55.0)

- **Shared `Expression` AST**: Use `asaka.ExprState`, `ExprValue`, `ExprEq`, `ExprIn`, `ExprGt`, `ExprLt`, `ExprFilled`, `ExprNot`, `ExprAll`, `ExprAny`, `ExprIf`, `ExprSwitch` with `.HiddenWhen(expr)`, `.DisabledWhenExpr(expr)`, `.RequiredWhenExpr(expr)`, `.LabelWhenExpr(expr)`. Evaluated identically in browser and server; circular protection rules or hidden controllers return `422` (`code: "lock_resolution"`).
- **Typed `FillUsing` / `SubmitUsing`**: Use `asaka.FillUsing[T]` / `asaka.SubmitUsing[T]` (and `PageFillUsing`, `PageSubmitUsing`, `ActionFillUsing`, `ActionSubmitUsing`) for struct-bound custom pages and action modals. Empty string `""` normalizes to `null` (`nil` pointer for `*string`, `*int64`, etc.).
- **Repeater stable keys & operations**: Configure `MakeAddable`, `MakeDeletable`, `MakeDuplicable`, `MakeReorderable`, `WithMinItems`, `WithMaxItems`; subfield validation errors are keyed as `<field>.<item_key>.<subfield>`.
- **Multi-stage `ApprovalFlow`**: Set `Resource.Approval` with conditional `ApprovalStep` (`When` / `WhenFunc`), `Approvers`, `Delegates`, and callbacks (`OnApproved`, `OnRejected`, `OnCancelled`). Exposed uniformly via `ApprovalPanel.tsx`, `GET/POST {prefix}/{slug}/{id}/approval/{op}`, and MCP `{slug}_approval_status` / `{slug}_approval_action`.
- **Transactional Dry-run**: Pass `dry_run=true` to Actions, Bulk Actions, CSV Import, or MCP write tools to run inside a rolled-back transaction and receive a structured `DryRunReport`.
- **Safe AI Saved Views**: `POST {prefix}/{slug}/views/ai` converts EN/JA natural language into allowlist-sanitized `StructuredViewQuery` JSON (zero raw SQL).
- **Channel Audit Trace & Business Doctor**: Record history automatically tracks `channel` (`ui`, `api`, `mcp`, `csv_import`, `job`, `approval`), `source_detail`, `request_id`, and actor (`GET /{slug}/{id}/history?channel=mcp`). Declare `Resource.BusinessRules` or `panel.WithBusinessRules(...)` for tenant-scoped anomaly detection via `GET/POST {prefix}/business-doctor`, `panel.RunBusinessDoctor(ctx)`, and `asaka:doctor`.

- The built-in Roles form uses `PermissionMatrixInput(name, label string)` (default `{}`) to render a checkbox table of every resource on the current panel, grouped by navigation group.

---

## 8. Business Operations, Client-Work Primitives & Plugins

- **Atomic `HasManySync` (`Resource.HasManySyncs`)**: Persist normalized child tables (e.g. `order_items`) inside the parent Resource's create/update transaction. Supports child `Model` hooks/events, `OrderColumn`, `SoftDeletes`, `BeforeSync(ctx, parentValues, rows)` server-side subtotal/tax/total recalculation, parent `_version` optimistic locking, partial-update preservation (omitted key keeps children), IDOR child-ID rejection (`422`), and automatic View/Edit/API hydration.
- **UUID / ULID Keys Everywhere**: Non-integer models support `ReorderColumn`, `Relations`, `HasManySyncs`, and row/bulk actions using `WithEach`, `WithRunKeys`, or `WithRunFormKeys`. Only `int64`-typed legacy `Hooks` and `WithRun` / `WithRunForm` are rejected at registration.
- **Relation Manager `Model` & Optimistic Lock**: Set `RelationTab.Model` to run model hooks/events without registering a top-level child Resource. Relation list/create/update endpoints return `_version`, and `PUT` with stale `_version` returns `409 Conflict` (`code: "stale"`).
- **Document Numbering (`Resource.Numbering`)**: Transaction-locked sequential numbers (`asaka_sequences`) with `Prefix`, `Reset` (`never`/`yearly`/`monthly`/`daily`), `Padding`, `DateField`, `ReadOnly` tamper protection, `Panel.NextDocumentNumber`, and `Panel.PreviewDocumentNumber`.
- **Period Closing Lock (`Resource.PeriodLock`)**: Blocks create, update (including backdating into closed periods), inline update, and delete with `422` (`code: "period_locked"`), sets `record_meta.period_locked`, and supports audited `CanBypass` admin overrides.
- **Typed Settings (`LoadSettings[T]` / `SaveSettings[T]` / `RegisterSettings[T]`)**: Tenant-aware `asaka_settings` store with declarative Settings pages and `settings_updated` audit logs.
- **External Notification Adapters (`Panel.WithExternalNotifiers`)**: Zero-dependency `SlackWebhook`, `ChatworkNotifier`, and `LineMessagingNotifier` adapters automatically dispatched on `ApprovalFlow` transitions and `BusinessDoctor` alerts.
- **Permission Matrix & Impersonation**: `Panel.BuildPermissionMatrix` (`GET {prefix}/permissions-matrix?format=markdown|csv`) and `Panel.WithImpersonation` (`POST {prefix}/impersonate` & `/impersonate/stop`, `Panel.ImpersonatingActor`) with `impersonate_started` / `impersonate_stopped` audit logs.
- **External Partner Magic Links (`Resource.MagicLink`)**: Stateless HMAC-SHA256 signed single-record URLs (`Panel.CreateMagicLinkURL`) exposing allowlisted `Fields`, optional `/pdf`, and allowlisted `POST /action` without a panel login.
- **PII-Masked Staging Backups**: Tag fields with `.MakeSensitive()` or `.WithMask(fn)` and download `GET {prefix}/backup.sql.gz?mask=1`.
- **Operations Manual & CSV Prototype Scaffold**: `laravel asaka:manual [--out=docs/manual.md]` / `GET {prefix}/manual.md` and `asaka from-csv <table> <file.csv> [--out=.] [--force]` (`asaka.ScaffoldFromCSV`).
- **Panel Plugin API (`Panel.Plugin`)**: Implement `asaka.Plugin` (and optional `asaka.RoutePlugin`) to bundle resources, pages, settings, widgets, and routes into a single `panel.Plugin(...)` call.

### Security update notice (v0.58+)

Use `panel.WithSecurityUpdates(asaka.SecurityUpdates{Authorize: func(r *web.Request) bool { return isAdministrator(r) }})` to check the running binary against the Go vulnerability database. RBAC needs `system.security.view`. `OnlyWhenAffected` hides healthy notices; `/system/security` stays available. Checks are asynchronous on authorized visits; doctor checks synchronously. Rebuild and redeploy after fixes; use govulncheck in CI for reachability.

### Sign-in protection (v0.59)
`Accounts.AccountFailureLimit` defaults to 20 failures across IPs per hour; zero uses defaults, negative disables it. `AccountFailureWindow` sets the window. Password reset and successful login clear the counter.
`WithLoginAttackAlerts(LoginAttackAlerts{Window, Failures, DistinctAccounts, Cooldown})` requires external notifiers and detects panel-wide spraying in process memory.
`Accounts.RequireTwoFactor` requires confirmed TOTP for panel sessions, with setup at Profile → Security. API/MCP tokens are unaffected. `TwoFactorIssuer` defaults to panel title.
Run package migrations for `asaka_two_factor`. Password reset preserves 2FA; use a single-use recovery code or ask an administrator to verify identity and delete the user's 2FA row.
