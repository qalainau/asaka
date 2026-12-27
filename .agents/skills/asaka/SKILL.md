---
name: asaka
description: Builds and customizes server-driven admin panels using Asaka (Filament-inspired admin panel for Laravel Go + PostgreSQL/SQLite + Inertia React). Use when defining Resources, Columns, Filters, Form Schemas (all 20 fields), Infolists, Action Modals, Relation Managers, Widgets, Custom Pages, Clusters, Real-time SSE Notifications, Async CSV Import/Export, Opt-in RBAC, Auth, Multi-Panel, Multi-Tenancy, SQLite Dialect, CLI generators (`--from-db`, `asaka:doctor`), Testing (`asakatest` / Playwright E2E), or syncing embedded UI stubs.
---

# Asaka — Server-Driven Admin Panel for Laravel Go

Import package `github.com/qalainau/asaka/asaka` (and `github.com/qalainau/asaka/asaka/asakatest` for tests). Asaka compiles Go struct definitions into full CRUD, Inertia React pages, reactivity endpoints, relation managers, actions, and widgets over PostgreSQL.

---

## 1. Quick Setup & Mounting

**v0.15+: install as a package (preferred).** In `bootstrap/app.go`: `Packages: []laravel.Package{asaka.Package(admin.NewPanel())}`, then `laravel migrate`. Do not also call `Mount` for the same panel. The package returns startup errors (no access control, duplicate prefix, a `WithoutAuth()` panel before a guarded one) instead of panicking, adds migrations for the `asaka_*` tables and `asaka:doctor`. `activity_logs` stays the app's own migration. `panel.Mount(route)` in `routes/web.go` remains the older way.

Build and mount a `*asaka.Panel` in `routes/web.go` (or a dedicated `admin` package):

```go
panel := asaka.New("Admin", "/admin").
	WithPrimaryColor("indigo"). // cyan (default), indigo, emerald, amber, rose, violet, slate
	WithBrandLogo("/logo.svg").
	WithTopNavigation(false).
	WithAuth(asaka.AuthConfig{
		EnableRegistration: true,
		EnableProfile:      true,
		Table:              "users", // defaults: users / name / email / password
		// Optional custom hooks (otherwise bcrypt against Table):
		// Authenticate: func(ctx context.Context, email, password string) (*asaka.AuthUser, error)
		// LoadUser:     func(ctx context.Context, id int64) (*asaka.AuthUser, error)
	}).
	WithTenancy("tenant_id", asaka.TenantConfig{
		Label: "Workspace",
		ListTenants: func(ctx context.Context) ([]asaka.TenantOption, error) {
			return []asaka.TenantOption{{ID: "1", Name: "Acme"}}, nil
		},
		CreateTenant: func(ctx context.Context, name string) (*asaka.TenantOption, error) {
			return &asaka.TenantOption{ID: "2", Name: name}, nil
		},
	}).
	WithSiblingPanels(asaka.PanelLink{ID: "portal", Title: "Portal", Prefix: "/portal", Color: "emerald"}).
	WithRBAC(asaka.RBACConfig{
		Enabled:               true,          // default OFF (zero DB queries / zero overhead)
		SuperAdminRole:        "super_admin", // bypasses all resource/ability checks
		RegisterRolesResource: true,          // auto-registers Roles CRUD resource
		// ResolveUserID: func(r *web.Request) string { ... } // defaults to Auth CurrentUser ID
	}).
	WithDialect(asaka.DialectPostgres). // or asaka.DialectSQLite for local dev / lightweight tests
	WithPDFFontFile("/path/to/NotoSansJP-Regular.ttf"). // or WithPDFFont(ttfBytes) for UTF-8/CJK PDF exports
	RegisterClusters(asaka.Cluster{Slug: "settings", Label: "Settings", Icon: "settings"}).
	Register(OrdersResource(), ProductsResource()).
	RegisterPages(ReportsPage()).
	RegisterWidgets(RevenueStatsWidget(), SalesChartWidget())

panel.Mount(route)
```

Access control is required: `Mount` panics unless the panel has `WithAuthGuard(func(*web.Request) *web.Response)` or an enabled `WithAuth(...)`; `WithoutAuth()` mounts it publicly (demos/local only). Related builders: `WithTenantScope(column, func(context.Context) (any, bool))`, `WithNotificationRecipient(func(*web.Request) string)`, `WithPDFRenderer(...)`.

Additional `Panel` fields: `AsyncRunner func(context.Context, func(context.Context))` (override background execution for async CSV jobs/tests), `PDFFontPath` / `PDFFontBytes` / `PDFFontBoldPath` / `PDFFontBoldBytes`, `DashboardFilters []Filter`, `DashboardPollSec int`, `CollapsibleNavGroups bool`, `EnableActivityLog bool`. Use `panel.CurrentUser(r)` and `panel.SelectedTenantID(r)` inside custom handlers or callbacks.

### Native PDF Export (`export.pdf` & `{id}/pdf`)

Every registered resource automatically exposes two policy-, tenancy-, filter-, search-, tab-, and sort-aware PDF endpoints:
- `GET {prefix}/{slug}/export.pdf` — A4 Landscape multi-page table report (up to 1,000 rows; append `?download=1` for `Content-Disposition: attachment`).
- `GET {prefix}/{slug}/{id}/pdf` — A4 Portrait single-record detail sheet (respects `AllowsView`, `AllowsViewRecord`, tenancy, and BelongsTo joins).
- **Zero-config default**: pure-Go PDF 1.4 engine (Helvetica / WinAnsi) with no external dependencies.
- **Multilingual UTF-8 / Japanese / CJK**: call `panel.WithPDFFont(ttfBytes)` or `panel.WithPDFFontFile(path)` (and optionally set `PDFFontBoldBytes` / `PDFFontBoldPath`) to embed a TrueType font with automatic glyph subsetting via `gopdf`.
- **Custom templates**: call `panel.WithPDFRenderer(fn)` to completely override PDF bytes for table reports (`single=false`) or single records (`single=true`).

### Unified `AdminLayout`

All Asaka Inertia pages (`Dashboard`, `ResourceIndex`, `ResourceCreate`, `ResourceView`, `ResourceEdit`, `CustomPage`) share a single unified shell component (`resources/js/components/AdminLayout.tsx`) that provides the sidebar/top-nav, panel switcher, tenant switcher, `Cmd+K` global search trigger, EN/JA i18n toggle, dark-mode toggle, and real-time `NotificationCenter` bell drawer.

### Opt-in RBAC (`WithRBAC`)

When `RBACConfig.Enabled` is `false` (default), Asaka runs zero RBAC queries and adds zero latency. When enabled:
- Auto-creates `asaka_roles` and `asaka_user_roles` tables on first use.
- Evaluates `asaka.RolePermissions` (`map[resourceSlug]map[ability]bool`, supporting `"*"` wildcards for resources and `"view"` / `"create"` / `"update"` / `"delete"` / `"*"` abilities).
- Users with `SuperAdminRole` (default `"super_admin"`) bypass all checks.
- Set `RegisterRolesResource: true` to expose a built-in Roles management UI in the panel.

### Authentication Audit Logs (`WithLoginLogs`)

Call `panel.WithLoginLogs(asaka.LoginLogConfig{RegisterResource: true})` to record `login_succeeded`, `login_failed`, `login_rate_limited`, `logout`, and `password_reset` events into `asaka_login_logs` (migrated by `asaka.Package`) with `ip_address`, `user_agent`, `request_id`, `email`, `user_id`, and `reason`. Pass `OnEvent` for external alerts/SIEM, call `panel.RecordLoginLog(r, entry)` from custom guards, and call `panel.PruneLoginLogs(ctx, olderThan)` to purge old rows.

### SQLite Dialect (`WithDialect`)

Default dialect is `asaka.DialectPostgres`. Call `panel.WithDialect(asaka.DialectSQLite)` for zero-setup local development or fast SQLite-backed tests; Asaka automatically rewrites PostgreSQL constructs (`ILIKE`, `BIGSERIAL`, `TIMESTAMPTZ`, `JSONB`, `NOW()`, `::text` / `::float8` / `::jsonb` casts) to SQLite-compatible SQL.

---

## 2. Resource Definition

### System pages (v0.17+)

`panel.WithSystemPages(asaka.SystemPages{Workflows: true, FailedJobs: true, Features: true, Authorize: func(r, ability) bool {...}})`. `Authorize` is required and is asked per ability (`system.workflows.view|cancel|retry`, `system.jobs.view|retry|forget|payload`, `system.features.view|update`). Tenant panels need `AcrossTenants: true` (or `TenantAttribute` for Workflows only). Never grant `system.jobs.payload` on public panels.

### Approve button that resumes a workflow (v0.16+)

`asaka.ResumeAction(name, label, func(rec) workflow.Token[T] { ... }, value)` in `RowActions`. Build the token from the record (use `asaka.RecordInt(rec, "id")`), never from request input. It shows only on View/Edit pages while `workflow.WaitingFor` is true; not in `BulkActions`/`HeaderActions` (Register panics). Add `.WithAuthorize(...)` for who may approve. In the workflow, `WaitFor` each token once.

### Bind to a model (v0.14+, preferred when the app has a model)

```go
&asaka.Resource{
	Slug:  "orders",
	Model: asaka.Model[models.Order](), // Table, key type and timestamps come from the model; omit Table
	// Columns, Fields, Filters ... as below
}
```

- Panel writes then go through `model.Create` / `model.Update` / `model.Delete`: the model's `Creating` / `Updating` / `Deleting` hooks run and `model.Created` / `Updated` / `Deleted` listeners fire. Put side effects (emails, slugs, search sync) in model hooks and listeners, not in `Resource.Hooks`.
- Soft delete / restore dispatch `Updated` (they write `deleted_at`). CSV import mutes events by default (`ImportDispatchesEvents: true` to dispatch). Reordering and relation-manager writes stay plain SQL with no hooks or events.
- UUID / ULID keys work, but then do not use `Resource.Hooks` with ids, `RowActions`, `BulkActions`, `Relations` or `ReorderColumn` (`Register` panics). The key column must be `id`.
- Only `Fields` columns (plus the tenant column) are written. Other model columns are written as zero values on create: tag DB-defaulted columns `db:",default"`.
- A model hook error shows above the form (422 `errors._form`); give the error `StatusCode() int` to choose another status.

### Table-only resource

Declare a resource with `*asaka.Resource`:

```go
&asaka.Resource{
	Slug:            "orders",
	Table:           "orders",
	Label:           "Orders",
	SingularLabel:   "Order",
	Icon:            "shopping-cart", // Lucide icon key
	Group:           "Sales",
	Cluster:         "",              // Optional Cluster.Slug
	NavigationSort:  10,
	NavigationBadge: func(ctx context.Context) (string, string) { return "4", "amber" },
	DefaultSort:     "id",
	DefaultDir:      "desc",
	PerPage:         25,
	PageMode:        "page",          // "modal" (default), "page", "slideover"
	HasViewPage:     true,
	SoftDeletes:     true,            // filters deleted_at IS NULL; adds trashed filter + restore/force-delete
	ReorderColumn:   "sort_order",    // enables drag-and-drop row reordering
	TableLayout:     "table",         // "table" (default), "grid", "split"
	PollIntervalSec: 0,
	SkipTenant:      false,           // true bypasses panel tenant scoping
	Policy: asaka.Policy{
		CanView:         func(r *web.Request) bool { return true },
		CanCreate:       func(r *web.Request) bool { return true },
		CanUpdate:       func(r *web.Request) bool { return true },
		CanDelete:       func(r *web.Request) bool { return true },
		CanViewRecord:   func(r *web.Request, rec map[string]any) bool { return true },
		CanUpdateRecord: func(r *web.Request, rec map[string]any) bool { return rec["status"] != "locked" },
		CanDeleteRecord: func(r *web.Request, rec map[string]any) bool { return rec["status"] == "draft" },
	},
	Hooks: asaka.ResourceHooks{
		BeforeFill:   func(ctx context.Context, rec map[string]any) map[string]any { return rec },
		BeforeCreate: func(ctx context.Context, data map[string]any) (map[string]any, error) { return data, nil },
		AfterCreate:  func(ctx context.Context, id int64, data map[string]any) error { return nil },
		BeforeUpdate: func(ctx context.Context, id int64, data map[string]any) (map[string]any, error) { return data, nil },
		AfterUpdate:  func(ctx context.Context, id int64, data map[string]any) error { return nil },
		BeforeDelete: func(ctx context.Context, id int64) error { return nil },
		AfterDelete:  func(ctx context.Context, id int64) error { return nil },
	},
	Columns:        []asaka.Column{ /* ... */ },
	Filters:        []asaka.Filter{ /* ... */ },
	Tabs:           []asaka.TableTab{{Key: "open", Label: "Open", BadgeColor: "sky", WhereSQL: `"status" = $1`, WhereArgs: []any{"open"}}},
	Groups:         []asaka.TableGroup{{Column: "status", Label: "Status", Collapsible: true}},
	FormSchema:     asaka.Schema( /* ... */ ),
	InfolistSchema: asaka.Infolist( /* ... */ ),
	HeaderActions:  []asaka.Action{ /* ... */ },
	RowActions:     []asaka.Action{ /* ... */ },
	BulkActions:    []asaka.Action{ /* ... */ },
	Relations:      []asaka.RelationTab{ /* ... */ },
	HeaderWidgets:  []asaka.Widget{ /* ... */ },
	FooterWidgets:  []asaka.Widget{ /* ... */ },
}
```

### Columns

| Constructor | Notes |
| --- | --- |
| `TextColumn(name, label)` | Plain text |
| `BadgeColumn(name, label, options)` | Colored pill from `[]Option{{Value, Label, Color}}` |
| `MoneyColumn(name, label)` | Right-aligned currency |
| `DateColumn(name, label)` | Formatted date/timestamp |
| `BelongsToColumn(name, label, relTable, relLabelCol)` | Resolves FK label |
| `IconColumn(name, label)` / `BooleanColumn(name, label)` | Centered icon / boolean |
| `ImageColumn(name, label)` / `ColorColumn(name, label)` | Thumbnail (`.MakeCircular()`) / color swatch |
| `ToggleColumn(name, label)` / `CheckboxColumn(name, label)` | Inline-editable boolean |
| `SelectColumn(name, label, options)` / `TextInputColumn(name, label)` | Inline-editable select / text |

Column modifiers: `.MakeSortable()`, `.MakeSearchable()`, `.MakeEditable()`, `.MakeCopyable()`, `.MakeToggleable(hiddenByDefault ...bool)`, `.WithDescriptionCol(col)`, `.WithPrefix(p)`, `.WithSuffix(s)`, `.WithLimit(n)`, `.MakeWrap()`, `.WithTooltip(t)`, `.WithPlaceholder(p)`, `.WithURLCol(col)`, `.MakeCircular()`, `.SummarizeSum()`, `.SummarizeAvg()`, `.SummarizeCount()`, `.SummarizeRange()`.

### Filters

- `SelectFilter(name, label, options)`
- `DateRangeFilter(name, label)`
- `NumberRangeFilter(name, label)`
- `TernaryFilter(name, label, trueLabel, falseLabel)`
- `CustomFilter(name, label, whereSQL, args...)`

---

## 3. Forms & Schemas

Compose `Resource.FormSchema` with `asaka.Schema(...)` and wrap each `Field` with `.Node()` (or `asaka.FieldNode(f)`).

### Layout Nodes

- `Section(label, children...)` — `.WithDescription(d)`, `.WithColumns(n)`, `.WithIcon(i)`, `.MakeCollapsible()`, `.MakeCollapsed()`, `.MakeAside()`
- `Tabs(Tab(label, children...)...)`
- `Grid(cols, children...)`
- `Wizard(WizardStep(label, children...)...)`
- `Split(children...)` — 2-column main + sidebar split
- `Fieldset(label, children...)`
- `Callout(label, content, tone)` — `tone`: `info`, `success`, `warning`, `danger`
- `PlaceholderNode(label, content)`

### Conditional Reactivity (Client-Side)

Attach to any `SchemaNode` (container or field):
- `.VisibleWhen(field, op, val)` / `.VisibleWhenIn(field, values...)`
- `.RequiredWhen(field, op, val)`
- `.DisabledWhen(field, op, val)`

Operators (`Condition.Op`): `"=="`, `"!="`, `"in"`, `"not_in"`, `">"`, `"<"`, `">="`, `"<="`, `"truthy"`, `"falsy"`.

### All Form Field Constructors

- **Text & Numbers**: `TextInput(name, label)`, `EmailInput(name, label)`, `NumberInput(name, label)`, `PasswordInput(name, label)`, `TextareaInput(name, label)`, `HiddenInput(name)`
- **Date & Time**: `DateInput(name, label)`, `DateTimeInput(name, label)`, `TimeInput(name, label)`
- **Selection**: `SelectInput(name, label, options)`, `BelongsToSelect(name, label, relTable, relLabelCol)`, `RadioInput(name, label, options)`, `ToggleButtonsInput(name, label, options)`, `CheckboxListInput(name, label, options)`
- **Booleans & Controls**: `CheckboxInput(name, label)`, `ToggleInput(name, label)`, `ColorPickerInput(name, label)`, `SliderInput(name, label)`
- **Rich & Structured**: `FileUploadInput(name, label)`, `RichEditorInput(name, label)`, `MarkdownEditorInput(name, label)`, `CodeEditorInput(name, label)`, `TagsInput(name, label)`, `KeyValueInput(name, label)`, `Repeater(name, label, subFields...)`, `BuilderInput(name, label, Block(type, label, fields...)...)`, `CustomField(name, label, componentName)`

Common `Field` modifiers: `.MakeRequired()`, `.MakeUnique()`, `.MakeSearchable()`, `.MakeMultiple()`, `.MakeInline()`, `.MakeSpanFull()`, `.WithColumns(n)`, `.WithMin(n)`, `.WithMax(n)`, `.WithStep(s)`, `.WithDefault(v)`, `.WithPlaceholder(p)`, `.WithHelperText(t)`, `.WithHint(h)`, `.WithPrefix(p)`, `.WithSuffix(s)`, `.WithAccept(a)`, `.WithMaxSizeKB(kb)`, `.WithSuggestions(items...)`, `.WithKeyLabel(l)`, `.WithValueLabel(l)`, `.WithLanguage(lang)`, `.WithAddLabel(l)`, `.WithValidator(func(val any) string)`, `.MakeDisabled()`, `.MakeReadOnly()`, `.MakeDehydrated(save bool)`, `.MakeHiddenOn("create"|"edit")`.

### Live Reactivity, Async Search & Inline Option Creation

```go
asaka.BelongsToSelect("customer_id", "Customer", "customers", "name").
	MakeAsyncSearch().
	WithCreateOptionForm(
		asaka.TextInput("name", "Name").MakeRequired().Node(),
		asaka.EmailInput("email", "Email").MakeRequired().Node(),
	).
	MakeLive(250).
	WithAfterStateUpdated(func(ctx context.Context, state map[string]any, set func(string, any)) {
		set("billing_email", "auto@example.com")
	}).
	Node()

asaka.SelectInput("city", "City", nil).
	WithOptionsResolver(func(ctx context.Context, state map[string]any) ([]asaka.Option, error) {
		return loadCitiesForCountry(ctx, state["country"])
	}).
	Node()
```

---

## 4. Infolists

Set `HasViewPage: true` and `Resource.InfolistSchema` (if omitted, `EffectiveInfolist()` auto-synthesizes one from `Columns` and `EffectiveFields()`).

- **Layouts**: `Infolist(nodes...)`, `InfoSplit(children...)`, `InfoSection(label, children...)`, `InfoTabs(InfoTab(label, children...)...)`, `InfoGrid(cols, children...)`, `InfoFieldset(label, children...)`.
  - Node modifiers: `.WithDescription(d)`, `.WithIcon(i)`, `.WithColumns(n)`, `.MakeCollapsible()`, `.MakeCollapsed()`, `.MakeAside()`, `.VisibleWhen(field, op, val)`.
- **Entries** (wrap with `.Node()` or `EntryNode(e)`):
  - `TextEntry(name, label)`, `BadgeEntry(name, label, options)`, `IconEntry(name, label)`, `BooleanEntry(name, label)`, `ImageEntry(name, label)`, `ColorEntry(name, label)`, `MoneyEntry(name, label)`, `DateEntry(name, label)`, `KeyValueEntry(name, label)`, `CodeEntry(name, label)`, `RepeatableEntry(name, label, subEntries...)`.
  - Entry modifiers: `.MakeCopyable()`, `.MakeBadge()`, `.WithColor(c)`, `.WithIcon(i)`, `.WithLimit(n)`, `.WithPlaceholder(p)`, `.WithPrefix(p)`, `.WithSuffix(s)`, `.MakeSpanFull()`, `.WithLanguage(lang)`, `.MakeCircular()`, `.WithSize(px)`, `.WithURL(u, openInNewTab)`.

---

## 5. Actions & Notifications

### Actions

Attach to `Resource.HeaderActions`, `RowActions`, `BulkActions`, or `Page.HeaderActions`:

```go
asaka.NewAction("approve", "Approve").
	WithIcon("check").
	WithTone("emerald"). // default, emerald, sky, amber, rose
	WithModal("Approve Order", "Optionally add a note.", "Approve").
	AsSlideOver().       // optional: render modal as slide-over drawer
	WithForm(
		asaka.TextareaInput("note", "Internal Note").MakeRequired().Node(),
	).
	WithVisible(func(rec map[string]any) bool { return rec["status"] == "pending" }).
	WithDisabled(func(rec map[string]any) bool { return false }).
	WithRunForm(func(ctx context.Context, ids []int64, data map[string]any) (string, error) {
		return fmt.Sprintf("Approved %d order(s).", len(ids)), nil
	})
```

For actions without a form, use `.WithConfirm("Are you sure?")` and `.WithRun(func(ctx context.Context, ids []int64) (string, error))`. For link actions, use `.WithURL(u, openInNewTab...)` or `.WithURLFunc(func(rec map[string]any) string, openInNewTab...)`. Group actions under a dropdown with `.WithGroup("More")`.

Resource header actions evaluate `Visible` and `Disabled` callbacks with a `nil` record.

- **Hidden actions** are omitted from the rendered page and return HTTP `403` on `POST`.
- **Disabled actions** render with a disabled button and return HTTP `403` on `POST`.

**Migration:** Callbacks shared between header actions and row actions must handle a `nil` record safely before dereferencing it.

### Stale data on save (v0.25+)
- The edit page's `recordVersion` and the `_version` of a save are a hash of the whole row read the way a save reads it (`readRecordRow` for the table path: `SELECT base.*` with the tenant; `binding.versionOf` for a Model: snapshot of every column). The version is `hashRow(ctx, row)` (HMAC with the app key, bytes as bytes). Never use `updated_at`, and never compute the version from the form's values or from the page's joined record: the edit page and the save must read the same way (`hashRow` drops the `__ap*` columns).
- A write that carries `_version` (or an inline `expected`) must lock the row, read it again, compare, and write in the same transaction: `readRecordRow(ctx, tc, res, key, true)` for the table path (`FOR UPDATE`; on SQLite do NOT add a no-op `UPDATE` to take the lock: AFTER UPDATE triggers fire on it and change the version, and the framework's driver already uses `BEGIN IMMEDIATE`), `binding.update(..., guard)` for a Model (`findLocked`, then the guard before `model.Update`). Resolve the tenant before the transaction (`tenantCondOf(r, res)`) and pass it in: inside it the context is not a `*web.Request`. The early `precheckVersion` only keeps hooks from running for a save that is already stale; it is not the decision.
- Stale is a `*staleError` returned from the transaction and answered as `409` `{"code":"stale","message","version","changed":[{"field","label","current"}]}`; `changed` lists fields the edit form shows (`Field.showsOnEdit`: not password, not hidden) and never a hook, event or activity entry for a refused save. Tenant (404) and policy (403) answer first.
- Bulk, row and header actions get no version (they read the rows again). Relation managers carry no version. `Resource.LastWriteWins` turns it off. A body without `_version` is unchanged: keep it that way.
- The saved-record event (`defaultRecordHub`) rides the notifications stream with `?watch=<slug>/<id>` (`watchFromRequest` ignores a watch that is not allowed; never answer 403/404 from the stream, it must not leak and must not kill the bell); do not open a second long-lived connection per tab (HTTP/1.1 allows about six per host). Publish after the write, only if someone listens (`publishSaved`).

### Read scope, field permissions and write paths (v0.26+)

- **One place for rows.** Every query that reads or writes rows of a Resource adds `p.appendReadWhere(ctx, res, alias, ...)` (tenant + `Abilities.Scope`), never `appendTenantWhere` alone. The scope is `alias."id" IN (SELECT "id" FROM (<ToSQL>) AS __asaka_scope)`; on the Model path `recordScope` carries it and `binding.query` applies `q.Scope`. Not on creates and not in `buildCheckUniqueQuery` (a unique check with an unknown tenant checks all rows, never `1=0`). A new query path that forgets it is a leak: add it to the per-exit tests in `read_scope_test.go`.
- **Tenants fail closed.** `tenantState` returns unresolved when `TenantColumn` is set and no tenant is known: reads add `1 = 0`, writes are 403. Only `(asaka.AllTenants, true)` from a resolver means unscoped. Inside `db.Transaction` or a goroutine the ctx is not a `*web.Request`: carry the tenant with `p.withRequestTenant(ctx, r)` before you leave the request, or the code silently takes the unresolved path.
- **Fields.** Handlers work on `p.requestResource(r, res)` (`res.forRequest(r)`): a copy without the columns, fields and infolist entries hidden for that user (a name hidden on any of the three is hidden on all), with `NotEditable` set. Build every exit (props, CSV, PDF, Cmd+K, bulk labels, 409 `changed`, `/live`, relation tabs, backup) from that copy; never from `res`. Search, sort, filter and group on a hidden name are dropped. Saves call `refuseNotEditable` / `refuseNotEditableCreate` (422, compared after type conversion; empty or default on create counts as absent); a hidden field in a body is dropped as unknown. The stale version excludes hidden columns.
- **Relation labels.** `buildJoinSQL(dialect, joins, gates)` puts the target's tenant and scope into the LEFT JOIN `ON`; gate args are numbered first (`$1..$k`) and the WHERE starts after them (SQLite numbers `$n` by first appearance). Count and summary queries join only when search needs it and renumber. Rebase SQL with the quote-aware `rebaseSQLFor(dialect, ...)`. Cursor pages sort a relation label as `COALESCE(label, '')`. A queued export or import carries the gates (SQL + type-tagged args) because the job has no user.
- **belongs_to values.** `belongsToErrors` checks a set or changed key against the target's tenant and scope (no trash condition); an unchanged key is not checked. Imports cache per (field, value).
- **Writes go through the owner of the table.** A relation tab whose table is a panel Resource (its owner for a self-table tab, `RelationTab.Resource`, or the first match) writes through that Resource: its record policy, Model, `Hooks`, tenant, scope and soft delete, plus the tab's `Can*` and the parent's update. A tab with fields that are not model columns writes with SQL only after `relatedRawGuard`. Create-option goes through the target Resource (`_screen` decides Create or Update; absent means either). Force delete needs a trashed row and checks before any hook. A Model soft delete calls `Deleting(ctx)` first. Keep the write-path table in the README true when you add a path.

### Keyboard and dialog focus (v0.29+)

- Every modal uses `useDialogFocus` (`stubs/lib/useDialogFocus.ts`): focus moves inside on open, Tab and Shift+Tab stay inside, Escape closes, focus returns to the opener. A menu item that opens a dialog closes its menu, and focus returns to the menu's button. Popovers (`usePopoverFocus`) handle Escape only when focus is inside them (or on the page body after a click inside). Do not attach Escape handlers to `document` without that check.
- Clickable things are `<button type="button">` or links, never `div` with `onClick`. Do not add `role="tab"`, `role="menu"` or `role="listbox"` without the full keyboard pattern; plain buttons with `aria-pressed` / `aria-current` / `aria-expanded` are the default. Cmd+K is the one combobox: `aria-controls` only while its listbox is rendered, options only inside it.
- Every field widget has a name: native inputs get `id` for `<label htmlFor>`, custom widgets get `aria-labelledby` pointing at the label. An accessible name must contain the visible text (axe `label-content-name-mismatch`). The code editor's Tab indents; Escape then Tab leaves.
- The demo's e2e runs axe (serious and critical, `color-contrast` off). Keep it at zero.

### Accounts, tenants and per-user notifications (v0.28+)

- **`asaka.WithAccounts[U](panel, asaka.Accounts[U]{...})`** is the sign-in path: it sits on the framework's `auth.Session[U]` (startup fails without it in the web middleware) and uses `auth.Validate`, `Login`, `Logout`, `SendResetLink`, `ResetPassword`, `SendVerificationLink`, `VerifyEmail` and `UpdatePassword`. Do not write a second login with raw SQL; the old `WithAuth` is deprecated and only kept working. One `WithAccounts` panel per `Package` (the framework's reset and verification route names are global). Since v0.36 `U` must implement `auth.Authenticatable` and `auth.MustVerifyEmail`; verification links need an `email_verified_at` column.
- **Rate limits** are reserved before the password check (`rate.Attempt`): 5/min per email+network and per found user id+network, 60/min per network (IPv4 address or IPv6 /64). Valid credentials clear the framework email limit. Completed sign-in clears the matched-user limit and retains the network limit; never key a limit on the user id alone (anyone could lock the user out). Behind nginx or a load balancer the app must trust the proxy (`m.TrustedProxies`), or every visitor shares one IP.
- **Answers that tell nothing**: one failure text for unknown email and wrong password; forgot-password answers the same for any address; every hash error (non-bcrypt hashes included) is a failed sign-in, only a DB error is 500. Emails compare case-insensitively.
- **JSON clients get `200 {"redirect": url}`**, not a 302, on every account and tenant form (fetch replays a 302 to a PUT with the same method and body). Browser form posts keep the 302. The bundled pages navigate with `router.visit` or `window.location`; never `?redirect=` from the client: the target is the panel prefix or the framework's intended URL.
- **Profile**: changing the email or the password needs `current_password` (throttled per user); a new email clears `email_verified_at` only when the model has that column and sends a link; the password goes through `auth.UpdatePassword` (other sessions end).
- **Tenants**: `TenantConfig.CanCreate` is checked on the server; `CreateTenant` runs in a transaction with the `ListTenants` check, and a tenant the user is not listed in is rolled back (403). Callbacks must use the ctx they get.
- **Notifications on signed-in panels** (`WithAccounts` or enabled `WithAuth`) go to the signed-in user's id unless `WithNotificationRecipient` says otherwise; rows with an empty recipient are hidden and cannot be deleted there unless `WithBroadcastNotifications()`. Panels with different user tables need a prefixed recipient (`"team:1"`). Queued jobs store the recipient at enqueue.
- **Uploads route**: `/uploads/asaka/{file}` is shared and served with the first panel's guard. A guarded panel may follow a public one only when it has no upload fields (no `file_upload`, `custom` field or custom page component); that panel gets no `POST {prefix}/upload`.

### Replicate, group totals, section save and languages (v0.27+)

- **Replicate is not a write path.** `Resource.Replicate` opens the create page filled from the source (`create?replicate=key`); the save is the ordinary create with `_replicate_of`. Both entry points load the source through `replicaSource` (tenant, scope, `CanViewRecord`, and the replicate action's `Authorize` and `Visible` on the record as the user sees it). Prefill only fields the user may see and edit; `Relations` runs in the create's `db.Transaction`. Do not add a server-side copy that skips the create path.
- **Group totals** come from one `GROUP BY` over the list's own FROM/JOIN/WHERE, for the group keys on the page only. NULL and `""` are one group (`__empty__`). Sum, avg and range only for numeric columns (`kindOfColumn`, cached per table and column; SQLite by type affinity). A failing group query is logged and the list still renders. Never aggregate a hidden column.
- **Section save** restricts validation and writes to the section's fields (a copy of the Resource with those fields only); everything else (policies, scope, tenant, `refuseNotEditable`, belongs_to, unique, hooks, events, activity, the stale check on the whole row) is the ordinary update. The answer carries `record` (every visible field) so the page refreshes the other sections and keeps the old version when a field the user changed was also changed in the database.
- **Languages.** `asaka.Locale(ctx)` is the `asaka_lang` cookie (read from the raw header; `EncryptCookies` drops it) if it is an available locale, else the panel default; regions fall back to the base language. Server texts go through the panel's translator (`p.tr(r)`), with `WithTranslations` overrides; a key shared with the UI must keep the same `{placeholders}` (`i18n_keys_test.go`). Queued jobs carry the locale captured at enqueue. Send UI-facing timestamps as RFC 3339 and format on the screen with `useFormat()`; never hard-code `en-US` or `$` in stubs. The first page a browser loads is rendered before the cookie exists, so server-made texts on it use the panel default.

### Bulk selection and results (v0.24+)

- A bulk body is `{"selection":{"mode":"ids","ids":[...],"except":[...]}}` or `{"selection":{"mode":"all","query":{...},"except":[...]}}` (the old top-level `ids` still works). In `all` the server reads the keys again with `buildListFilter`, the same function as the list, so tenant, soft deletes, filters, tab and search apply; never trust a count, a tenant or ids from the body, and never copy the list SQL: change `buildListFilter`. Ids are numbers or strings, read as the Resource's key type; an id that is no key is skipped as not found.
- Limit: `Panel.WithBulkLimit(n)` (default 10,000) or `Resource.BulkLimit`; over it is a 422 with `code: "bulk_limit"`. Do not hard-code row limits in the library.
- Results: the result's rows go to `go.laravel.com/cache` (token in the `bulk_result` flash, bound to the session, ids as strings, refused ids capped at 1,000); the screen's `request_id` is echoed so "continue" matches its request; `selection.expected_max` makes the server answer 409 when the list grew; `Action.WithBulkLimit` overrides the limit; a header action ignores any selection. Every bulk run builds `bulkRun` entries (`done`, `rejected`, `failed`, `skipped`, reason, code) and ends in `finish`, which sets the notification, the `flash` message and the `bulk_result` flash (counts + token; the rows are in `Panel.bulkResults`, in memory). Read and check rows with `loadBulkRecords` in chunks of 500, never one query per row. A policy refusal takes the `auth.Deny` text (`policyDenyMsg`) or the default; `DenyAsNotFound` and missing rows are `skipped` ("not found"), never `rejected`.
- `Run`, `RunWithForm` and bulk delete are all-or-nothing (a refused row stops the run and the rest are `skipped`, "blocked"); `WithEach` is per record (`nil` done, `asaka.Reject` rejected, other error failed with a generic reason and a log line, `StopOnFailure` skips the rest). `WithEach` gets the record map, never an id, so it can work for any key type. Asaka opens no transaction around `WithEach`.
- The list banner (`BulkResultBanner` in `ResourceIndex.tsx`) shows each status with an icon and a word, and "Continue without the refused rows" resends the request with `refused_ids` added to `except`. Bulk requests use `fetch` with `redirect: 'manual'` so the flash is still there for the reload.

### Notifications

```go
// Session toast (rendered on next Inertia response)
asaka.Notify("Order approved").
	Success(). // Success(), Warning(), Danger(), Info()
	WithBody("Invoice #1042 queued.").
	WithIcon("check-circle").
	WithDuration(5000). // or .Persistent()
	WithAction("View", "/admin/orders/42").
	Send(r)

// Persistent database notification (auto-creates asaka_notifications table & pushes via SSE)
_ = asaka.Notify("Export ready").
	Info().
	WithAction("Download", "/admin/exports/orders.csv", true).
	SendToDatabase(ctx, recipientID) // "" for panel-wide
```

### Real-Time SSE Notifications

- Endpoint: `GET {prefix}/notifications/stream` (`Content-Type: text/event-stream`, 25s keep-alive `: ping`, emits `event: notification`).
- `SendToDatabase(...)` publishes directly to the in-process notification hub so `NotificationCenter.tsx` (`EventSource`) displays a live toast and updates the unread bell badge immediately without polling.

### Async CSV Export & Import

- **Async CSV Export** (`POST {prefix}/{slug}/export-async`): Runs a background export (up to 100,000 rows, preserving active filters, search, and tenant scope), writes the file to `storage/app/private/asaka-exports/`, and sends a database/SSE notification containing a download link (`GET {prefix}/exports/{filename}`). The UI displays an **Async CSV** button when `meta.total > 1000`.
- **Async CSV Import** (`POST {prefix}/{slug}/import-async`): Supports an interactive **column-mapping UI** in the Import CSV modal and processes up to 50,000 rows (10 MB max body) using per-row PostgreSQL `SAVEPOINT`s so invalid rows never abort valid rows. Sends a database/SSE notification with imported/failed counts and, if any rows fail, a downloadable error-row CSV link (`GET {prefix}/exports/{filename}`).
- Set `panel.AsyncRunner` to delegate async export/import jobs to a custom queue worker or run them synchronously in tests.
- **Queued CSV (v0.18+)**: `panel.WithQueuedCSV()` runs the two jobs above as queue jobs `asaka.import_csv` / `asaka.export_csv` (`asaka.ImportCSV`, `asaka.ExportCSV`). Rules:
  - Install the panel with `asaka.Package(...)`, never `Mount` (it panics "WithQueuedCSV needs asaka.Package"), and use one `asaka.Package` per application (list every panel in it).
  - It needs a queue worker, a private storage disk shared by web and worker (`asaka/imports/<32 hex>.csv`, `asaka/exports/<name>` + `<name>.owner.json`), and `schedule:run` for the daily `asaka-csv-cleanup` (files older than 7 days). On `sync` the request still answers `202`.
  - The job carries the storage path, never the CSV text; `Tries: 1`, `Timeout: 2m`. A failed import returns the error (into `failed_jobs`, retryable) and keeps its CSV; a success deletes it. A notification failure after the commit is only logged.
  - The tenant resolver must return a string or an integer type (up to `int64`); anything else fails the request. Tenancy is restored in the job; the logged-in user and other request context values are not. Do not write code for hooks that depend on them.
  - Do not edit or build `ImportCSV` / `ExportCSV` by hand: a job whose path or tenant column does not match fails permanently.
- **Uploads on a disk (v0.19+)**: `panel.WithUploadDisk("s3")` keeps files from `POST {prefix}/upload` on that storage disk (`asaka/uploads/<name>`). The returned URL stays `/uploads/asaka/<name>`; never invent another URL shape. Rules:
  - Serving stays on the guarded route. Images and PDF of a bucket disk (S3, Cloud) answer `302` to `Disk.TemporaryURL` (5 minutes); a local disk is always streamed (its mount would add a CSP `sandbox` that breaks PDFs). SVG, CSV, txt and json are never redirected: the app streams them with `attachment`, CSP `sandbox` and `nosniff`. Do not "optimise" an SVG into a redirect or a public bucket URL.
  - The disk must be private: a public local disk (`Public: true`, e.g. `public`) is refused at startup by `asaka.Package`, because its mount serves files with no guard.
  - A file that is not on the disk is read from the old `public/uploads/asaka`. Do not remove that fallback.
  - One disk per application (all panels share the first panel's uploads route). `asaka.Package` errors at startup for an unknown disk name or two different disks; `Mount` cannot check, so prefer `Package`.
  - In tests use `laraveltest.FakeDisk("<name>")`: it turns every disk, S3 too, into a local one, so nothing redirects in a test; the redirect decision is `uploadDiskPolicy`.
- **Bell from the app's notifications (v0.20+)**: to show an application notification (Laravel for Go `notification`) in the bell, add `asaka.Bell{Title, Body, Tone, Icon, URL, Label}` to `notification.Messages.Channels` and give the notifiable `AsakaRecipient() string` (`asaka.BellNotifiable`, the same value as `WithNotificationRecipient`). `asaka.Package` registers the channel `"asaka"` (not `Mount`). Rules:
  - Never call `SendToDatabase(ctx, "")` or build a broadcast to make a user's bell message work: an empty `AsakaRecipient()` must stay "skip this user" (in Asaka an empty recipient means everyone). Do not rename the channel `"asaka"` (queued jobs store it).
  - Do not loosen `Bell.Validate`: Title 1-200 chars, Tone `success|warning|danger|info|""`, Icon at most 64, URL empty / single-`/` path / `http(s)://` with a host. `javascript:`, `//host`, backslash and whitespace stay refused, because the bell renders the URL as `<a href>`.
  - `Bell.Validate` also refuses a blank Title, Body over 65535 bytes, Label over 100, non-UTF-8 or NUL text, URL over 2048 bytes, user names in the URL and `.`/`..` segments. Keep it.
  - A panel without `WithNotificationRecipient` shows only messages for everyone (the live toast too, since v0.20): a user's Bell needs it. Run `laravel migrate` before sending in a transaction: the table is not created there. `Icon` is stored but not drawn by the bell.
  - The live toast only appears when the message is sent in the web process (`notification.Send` in a request, or `sync` queue). From a queue worker only the row is stored; do not promise a toast.
  - Test with `notificationtest.New(client)` and `s.Message[asaka.Bell]()`; the fake validates and stores nothing.
- **App policies as the Resource Policy (v0.21+)**: when the app already has `auth.Ability` policies for a model, use `Policy: asaka.ModelPolicy(asaka.Abilities[models.Order, models.User]{ViewAny, View, Create, Update, Delete})` (fields: `func() auth.Ability[U]` for ViewAny and Create, `func(*T) auth.Ability[U]` for the others; nil allows) instead of rewriting the rule over `map[string]any`. It returns a plain `Policy` (ViewAny to `CanView`, View to `CanViewRecord`, Create to `CanCreate`, Update to `CanUpdateRecord`, Delete to `CanDeleteRecord`). Rules:
  - The Resource needs `Model: asaka.Model[T]()` of the same `T`; `Mount` panics and `asaka.Package` errors for no Model or another type. Use `asaka.GuestAbilities[T, U]` (same fields, `auth.GuestAbility[U]`) for abilities that decide for guests, as in a public demo; one Resource uses one of the two types (convert an Ability with `auth.GuestAbility[U](...)` to mix, and check for a nil user).
  - Everything but a plain allow is a deny: a denial, an `auth.Can` error (logged), a panic (logged; a request with no authentication, such as a `WithoutAuth` panel, panics in `auth.Can`), a guest and an Ability for a guest. Do not turn an error into an allow.
  - The `*T` is built from the row without a query. For a Resource with a `ModelPolicy` the list, view, edit, delete, bulk delete and restore rows are read with every column of the model (`selectColumnsForPolicy`, under the aliases `__ap<N>`, raw values: `queryRowsAsMaps` keeps them as scanned), and the aliases are removed before the row goes to the browser or to an Action callback (`stripPolicyColumns`, `withoutPolicyColumns`). Do not select fewer columns, do not build the model from the display values of the list (JSON, bytes, zones and `""` would change), and do not send the aliases: a column that is missing is an error that denies, never a zero value. The model is built once per row (cached in the row under `__apBuilt`).
  - RBAC (`WithRBAC`) and `Action.Authorize` still apply as well (AND). A bulk delete with one refused row does nothing and is a redirect with a result (v0.24; it was 403), as for any Policy; the reason is the ability's `auth.Deny("...")` text. Restore uses `CanUpdateRecord` and permanent delete `CanDeleteRecord`; row and bulk actions, reorder and relation managers (parent: view to read, update to write) check the record policy too, for every Resource that sets record callbacks. `auth.DenyAsNotFound()` answers 404 on a record's pages (`Resource.denied`). `View` is not a list filter (v0.26: Cmd+K drops rows it refuses); rows are narrowed by `Abilities.Scope` (see "Read scope, field permissions and write paths"). `ModelPolicy` with Asaka's own `WithAuth` is refused at startup: use `WithAuthGuard` + `auth.Session`.
  - Test with `client.ActingAs(&user)` (`ActingAs((*models.User)(nil))` is a guest).
- **Cmd+K through the framework's search (v0.22+)**: `Resource.GlobalSearch: asaka.SearchEngine` (default `asaka.SearchColumns`, the ILIKE of the Searchable columns) asks `search.Query[T](q)` for keys. Rules:
  - It needs `Model: asaka.Model[T]()`, `search` tags on `T` (or on its `SearchDocument` struct: `searchTagged`), `T{}` in `laravel.Options.Searchable` and, for a panel with a tenant column, `search:"filterable"` on the tenant field; `Mount` panics and `asaka.Package` errors for no Model or a tenant field that is not filterable (`modelSearchErrors`). Do not drop that check: an engine that cannot filter returns the top keys of all tenants.
  - The engine gets `WhereEq(tenantColumn, tenant)` and `Limit(20)` and only gives keys (`binding.searchKeys`), inside its own 2 s deadline (`globalSearchEngineTimeout`; do not share the request's, or the fallback has no time left). The tenant is converted to the Go type of the tagged field (`searchValue`: the tenancy mode's tenant is a string and Turbopuffer compares types); if it cannot be converted the search errors. The rows are read again by `searchWithEngine` with `id IN (...)`, `appendTenantWhere` and the soft delete filter, then sorted in the engine's order and cut to 5. Never show a row from the engine's answer without that SQL, and never remove the tenant or soft delete filter from it: the engine may be stale or wrong.
  - Fall back to the ILIKE of that Resource, not to nothing, when the engine returns an error, when the model is not in `Searchable` (that is an error; only an application with no search panics, and `searchKeys` returns that panic with its stack as an error), and when the engine returned keys but none is a row left (`errEngineKeysGone`). The error is logged once per Resource and process (`logEngineFailure`), not per keystroke. A list's search box is unchanged. `SEARCH_ENGINE=discard` finds nothing and there is no fallback for it.
  - Cmd+K with an engine does not find rows that `SearchIndexed` excludes, nor a relation's label. A `SoftDeletes` Resource should have `SearchIndexed` with `WhereNull("deleted_at")`.
  - The ILIKE SQL of Cmd+K goes through `p.Dialect.RewriteSQLWithArgs` (it used to run raw, so it found nothing on SQLite and MySQL). Test with a `search.Engine` registered in `laravel.Options.SearchEngines` and `SEARCH_ENGINE`, or the `database` engine.
- **Serve Asaka's own UI (v0.23+)**: `panel.WithBundledUI(opts...)` makes the panel serve its pages from the bundle inside the module (`/vendor/asaka/asaka.js` and `asaka.css`, embedded from `asaka/ui/dist`, built from `asaka/stubs`) with Asaka's root view `asaka::root`, so the app copies no page files and needs no Node for them. Rules:
  - It needs `asaka.Package` (`Mount` panics). A panel without it is unchanged, and `asaka install` (copy the stubs) stays the way to change a page file. Do not tell a user who edits Asaka's pages to use it.
  - The panel removes the app's `inertia.Middleware` from its routes (`Without`, by type) and runs its own (`panelInertia`, a distinct type, so `Without` keeps it). `asaka.UIInertia(inertia.Middleware{...})` hands it the app's settings (`Share`, `EncryptHistory`, ...; `RootView`/`ErrorPage` are Asaka's, `Admin/Error`); `Version` is the app's (or the Vite manifest hash) + the bundle hash. Without `UIInertia` the app's `Share` does not reach the pages. Never read the outer middleware's state with reflection. Bundled requests call `inertia.WithoutSSR`; scripts and styles carry `cspNonce`.
  - `asaka.UIExtensions("resources/js/asaka-extensions.ts")` loads the app's own Vite entry after Asaka's bundle; the bundle starts only when the root view's `window.Asaka.__start()` script (after the extension tags) runs, so registrations come first (`Asaka.registerAsakaField`, `registerAsakaWidget`, `registerAsakaPage(name, component)`, `Asaka.ready(promise)` after an `await`). `asaka install --extensions` writes `vite.asaka.ts` (react, react-dom, jsx-runtime and `@inertiajs/react` from `window.Asaka` for the entry and everything it imports) and the entry stub, and copies no pages. Outside debug mode an entry that an existing manifest lacks makes `asaka.Package` return an error; no manifest only warns.
  - Extensions: no Tailwind classes of their own (the bundle's CSS has only the classes of Asaka's pages): use a CSS file of their own, or override the `--color-*` variables the bundle reads (README, "Serving Asaka's own UI").
  - Maintainers: after any change in `asaka/stubs`, `asaka/ui/src` or `asaka/ui/package-lock.json` run `cd asaka/ui && npm ci && npm run build:asaka-ui` and commit `asaka/ui/dist`; `TestUIBundleMatchesTheStubs` fails when `asaka-ui.json` does not match. Never edit `dist` by hand.

---

## 6. Relation Managers

Add `asaka.RelationTab` entries to `Resource.Relations`. Supported `Type` values: `"has_many"` (default), `"has_one"`, `"belongs_to_many"`.

```go
// HasMany / HasOne
asaka.RelationTab{
	Slug:       "items",
	Label:      "Line Items",
	Type:       "has_many", // or "has_one"
	Table:      "order_items",
	ForeignKey: "order_id",
	Columns:    []asaka.Column{asaka.TextColumn("sku", "SKU"), asaka.MoneyColumn("price", "Price")},
	FormSchema: asaka.Schema(asaka.TextInput("sku", "SKU").MakeRequired().Node()),
	CanCreate:  true,
	CanUpdate:  true,
	CanDelete:  true,
}

// BelongsToMany with Attach / Detach + Pivot fields
asaka.RelationTab{
	Slug:            "tags",
	Label:           "Tags",
	Type:            "belongs_to_many",
	Table:           "tags",
	PivotTable:      "order_tag",
	ParentPivotKey:  "order_id",
	RelatedPivotKey: "tag_id",
	TitleColumn:     "name",
	Columns:         []asaka.Column{asaka.TextColumn("name", "Tag")},
	PivotFields:     []asaka.Field{asaka.TextInput("note", "Pivot Note")},
	CanAttach:       true,
	CanDetach:       true,
}
```

---

## 7. Widgets, Custom Pages & Clusters

### Widgets

Register on `panel.RegisterWidgets(...)`, `Resource.HeaderWidgets`, `Resource.FooterWidgets`, or `Page.Widgets`:

- `asaka.StatsWidget(id, heading, func(ctx context.Context, filters map[string]string) ([]asaka.WidgetStat, error))` — `WidgetStat{Label, Value, Description, Trend, TrendUp, Tone, Icon, URL, Sparkline}`
- `asaka.ChartWidget(id, heading, chartType, func(ctx context.Context, filters map[string]string) (asaka.ChartData, error))` — `chartType`: `asaka.ChartLine`, `ChartBar`, `ChartArea`, `ChartPie`, `ChartDoughnut`, `ChartScatter`, `ChartBubble`, `ChartRadar`, `ChartPolarArea` (v0.34+; see "Charts (v0.34+)")
- `asaka.TableWidget(id, heading, columns, func(ctx context.Context, filters map[string]string) ([]map[string]any, error))`
- Modifiers: `.WithDescription(d)`, `.WithColumnSpan(1|2)`, `.WithSort(n)`, `.WithPolling(sec)`, `.WithAction(label, url)`.

### Custom Pages & Clusters

```go
panel.RegisterClusters(asaka.Cluster{
	Slug: "settings", Label: "Settings", Icon: "settings", Group: "System", Sort: 100,
})

panel.RegisterPages(&asaka.Page{
	Slug:        "general-settings",
	Title:       "General Settings",
	Icon:        "sliders",
	Cluster:     "settings", // renders inside cluster sub-nav; routes at <prefix>/pages/<slug>
	SubmitLabel: "Save settings",
	FormSchema:  asaka.Schema(asaka.TextInput("site_name", "Site Name").MakeRequired().Node()),
	CanAccess:   func(r *web.Request) bool { return true },
	LoadState:   func(ctx context.Context) (map[string]any, error) { return map[string]any{"site_name": "Asaka"}, nil },
	OnSubmit:    func(ctx context.Context, data map[string]any) (string, error) { return "Settings saved.", nil },
	// Optional: Component (defaults to "Admin/CustomPage"), InfolistSchema, HeaderActions, Widgets
})
```

---

### Form contract checks (v0.41+)

`panel.WithContract(asaka.ContractConfig{Enabled: os.Getenv("ASAKA_CONTRACT") == "1", FormScenarios: true})` serves `GET {prefix}/_contract/manifest.json`, behind the guard and per signed-in role. Off in production unless `AllowInProduction`. JSON version `"3"` (checker accepts `"1"`, `"2"` and `"3"`) includes `field_validation.cases`, `form`, `asaka_form`, schema hashes and optional non-submitting `form_scenario` routes. It describes declarative constraints, conditions, tabs, wizards and action cancel/confirm states.

Use `asakatest.New(t, panel).CheckContract()` in Go tests. `CheckContract` reports definition errors (`unknown_condition_op`, `condition_unavailable`, `duplicate_wizard_key`, `duplicate_tabs_key`, failed `field_validation`), runs shared invalid probes (empty `required`, `required_when` yes/no, hidden `required`, `number` bounds) across `resource_create`, `resource_edit`, and `page`, and checks denied create `GET`/`POST` requests for `403`. `ContractAs(role, prepare)` applies `prepare` to every request; the role name only labels results. Checks verify that role-hidden field names are excluded from form/infolist schemas, record/state payloads, `resource_view` (using the same resource's edit or create contract, or logging a gap), and view sample history `GET` changed columns/keys (skipping `404`).

By default, `CheckContract` saves nothing, requires an independent invalid `required` field for optional probes (logging a gap otherwise), and may require a database. Opt-in options that write: `ContractWrites()` runs the edit `/readonly` subtest (saves current values with changed scalar `not_editable` fields and re-reads them), sends one valid sample create per allowed create form (2xx/redirect passes, 422 is a logged gap, 5xx fails), and posts every handler action the identity is not offered (must be 403, 404, or a redirect with `X-Asaka-Done: 0`). `ContractActions(skip ...string)` runs every offered handler action once after the other checks (skip actions that change the identity or remove the sample; mail and HTTP effects are not rolled back). `ContractSavedViews(other func(*http.Request))` checks with a second identity that private views stay private and only the owner can change or delete a view (v0.43+). Since v0.43 `Visible` and `Disabled` are enforced for row actions on web requests too, not only for the API.

For the browser, the README has a self-contained Playwright step runner and spec that run the generated `form_scenario` routes for the signed-in role. `FormScenarios` also emits `<route>-choose-<field>` for static native, searchable, and multi selects (multi picks two, then removes one), `<route>-rows-<field>` for repeater, builder, and `key_value` fields (add, check, fill the first plain input, remove, check), and `<route>-edit-<field>` for rich, markdown, and code editors (fill and check). Static choices can drive visible and required scenarios. The runner needs the `upload` step shown in the README; each scenario starts with `page.goto` and never submits. Gaps remain for custom values and interaction, page/action live and search endpoints, nested upload browser scenarios, collapsed or unavailable layouts, empty options, fewer than two multi options, builders without blocks, and row bounds that prevent a safe add or remove.

- `belongs_to` fields sample one record ID permitted by the active tenant and scope.
- `ContractWrites` submits nonexistent ID `2147483000` and expects HTTP `422`.
- Browser scenarios select from preloaded relation options or exercise resource create/edit async search.
- Recorded relation gaps: `belongs_to_no_record` (no accessible record available to sample) and `belongs_to_async_search_no_endpoint` (page/action forms have no search endpoint).

- **Manifest fields:** `upload_endpoint`, `accept`, `max_size_kb`, `upload_file` (`{name, mime, base64}`), and `upload_gap`.
- **`ContractWrites` flow:** Before allowed `create` requests, `ContractWrites` sends a multipart `POST` with a tiny PNG, TXT, CSV, or PDF file matching `Accept` for each editable, available upload field, then uses the returned URL/path as the sample value (or as an array when multiple uploads are enabled).
- **Disk cleanup:** Uploaded files remain on the upload disk after runs. Callers performing cleanup should remove only newly created `*_contract.png`, `*_contract.txt`, `*_contract.csv`, and `*_contract.pdf` files. Files uploaded during browser runs also remain on disk.
- `ContractWrites` (manifest version `3`, probes added in v0.46) probes outside-`Accept` (`png`/`txt`/`csv`/`pdf`) and oversized (`MaxSizeKB + 1` KB when `0 < limit <= 1024`, uploading with a larger size allowance) saves, adds `upload_reject_file` and `upload_oversize_file` (`name`/`mime`/`base64`), logs every uploaded URL, stores `contract.<ext>` as `*_contract.<ext>` for cleanup, removes `upload_accept_not_enforced` and `upload_max_size_not_enforced`, and reports `upload_accept_no_outside_sample`, `upload_max_size_no_sample`, and `upload_max_size_too_large_to_probe`.
- **Other upload gaps:** `uploads_disabled`, `upload_endpoint_unavailable`, and `file_upload_no_sample`.

- Upload steps call `setInputFiles` and then wait via the generated `wait_fn` until `data-asaka-uploaded-file` is present.
- Generated scenarios never submit the record form, but executing the upload step still writes the uploaded file to the upload disk.

`asaka_form.unsupported` lists coverage gaps. `unknown_condition_op`, `condition_unavailable`, `duplicate_wizard_key` and `duplicate_tabs_key` fail the Go check; other reasons are logged. Conditions support `==`, `!=`, `in`, `not_in`, `truthy`, `falsy`, `>`, `<`, `>=`, `<=`; an unknown operator such as `=` is always true and reported. The server enforces `RequiredWhen`; hidden fields are not required. Use stable `data-asaka-form`, `data-asaka-field`, `data-asaka-error`, `data-asaka-wizard`, `data-asaka-step`, `data-asaka-tab`, `data-asaka-trigger`, `data-asaka-search`, `data-asaka-option`, `data-asaka-value`, `data-asaka-add-row`, `data-asaka-row`, `data-asaka-remove-row`, `data-asaka-editor` and input `name` hooks. Update copied pages with `asaka install --force`.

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

## 8. CLI Generators, Schema Doctor, Testing, CSRF & Stub Parity

### CLI Generators (`cmd/asaka`) & `asaka:doctor`

```bash
# Default zero-TSX setup (WithBundledUI + version-matched SKILL.md + admin/panel.go + contract test):
go run ./cmd/asaka install [--force]
# Copy the 20 Core React/TypeScript UI files into resources/js/ only when customizing internal UI:
go run ./cmd/asaka install --publish-ui [--force]
# Write/update the version-matched consumer SKILL.md explicitly:
go run ./cmd/asaka skill [--force] # or: laravel asaka:skill

# Generate a Model[T]() resource directly from Go structs in models/ (auto-detected when models/ exists):
go run ./cmd/asaka make:resource <Name> [--from-model] [--model-dir=models] [--dir=admin] [--force]
# Or introspect live PostgreSQL, MySQL, or SQLite tables:
go run ./cmd/asaka make:resource <Name> --from-db [--table=...] [--dsn=...] [--dir=admin] [--force]
go run ./cmd/asaka make:page <Name> [--dir=admin] [--force]
go run ./cmd/asaka make:widget <Name> [--type=stats|chart|table] [--dir=admin] [--force]
go run ./cmd/asaka make:relation-manager <Resource> <Relation> [--dir=admin] [--force]

# Verify registered resources, columns, fields, filters, relations, soft-deletes,
# reorder, tenancy columns, and Model[T]() bindings against PostgreSQL, MySQL, or SQLite:
go run . asaka:doctor [--json] # or: laravel asaka:doctor [--json]
```

- `--from-model` parses Go model structs in `models/` (respecting `db:",default"`, `db:"-"`, pointers, `date.Date`, `db.JSON[...]`, `TableName()`, and sibling `*_id` foreign keys) to emit `Model: asaka.Model[models.<Name>]()`.
- `--from-db` introspects PostgreSQL, MySQL, or SQLite tables, column types, constraints, and foreign keys (`DATABASE_URL` / `.env` or `--dsn`) and binds `Model[T]()` automatically when a matching Go model exists.
- `asaka:doctor` calls `panel.Doctor(ctx)` (on PostgreSQL, MySQL, or SQLite) plus `panel.ValidateModels()`, prints a formatted report (or JSON with `--json`), and exits non-zero if any `"error"` severity mismatches are found.
- Typed constants (`asaka.OpEq`, `OpNotEq`, `OpIn`, `OpNotIn`, `OpGt`, `OpLt`, `OpGte`, `OpLte`, `OpTruthy`, `OpFalsy`, `PageModeModal`, `PageModePage`, `PageModeSlideOver`, `TableLayoutTable`, `TableLayoutGrid`, `TableLayoutSplit`, `RelationHasMany`, `RelationHasOne`, `RelationBelongsToMany`) are validated at `asaka.Package` startup; `panel.WithStrictModelColumns(true)` also enforces `Model[T]()` column parity at startup.
- In Laravel for Go application feature tests (`client := tests.New(t)`), call `asakatest.VerifyApp(t, admin.Panel, client, asakatest.ContractWrites())` to run `panel.Doctor` + `CheckContract` (with automatic temporary `WithContract` enablement, `ContractSavedViewsBrowser()`, and `*_contract.*` upload cleanup) in a single line.

### Testing (`asakatest`, PostgreSQL Feature Tests & Playwright E2E)

```go
h := asakatest.New(t, panel) // mounts panel onto isolated router & checks route conflicts
h.AssertResourceRegistered("orders")
h.AssertPageRegistered("general-settings")
h.AssertWidgetRegistered("revenue-stats")
h.AssertRouteRegistered("POST", "/admin/orders/actions/{action}")
h.AssertStatus(rec, http.StatusOK)
h.AssertForbidden(rec)
```

```bash
# Unit, stub-parity, and PostgreSQL feature tests
go test ./...

# Lightweight Playwright E2E smoke tests (defaults to http://127.0.0.1:8000)
E2E_BASE_URL=http://127.0.0.1:8000 npm run test:e2e
```

### Frontend CSRF Helper (`asakaHeaders`)

All custom `fetch(...)` calls from React admin components MUST include CSRF headers from `resources/js/lib/csrf.ts`:

```ts
import { asakaHeaders } from '@/lib/csrf';

await fetch('/admin/orders/1/inline', {
    method: 'PATCH',
    headers: asakaHeaders(), // sets Accept, X-Requested-With, X-XSRF-TOKEN, Content-Type: application/json
    body: JSON.stringify(payload),
});
// For multipart/FormData uploads, pass asakaHeaders(false) to omit Content-Type.
```

### v0.10–v0.11 Go-Native & Global Features

- **Cursor / Simple Pagination**: Set `Resource.PaginationMode = asaka.PaginationCursor` (O(log N) keyset seek, no `COUNT(*)`, no `OFFSET`) or `asaka.PaginationSimple` (`LIMIT+1` without `COUNT(*)`).
- **MySQL / SQLite / PostgreSQL Dialects**: `panel.WithDialect(asaka.DialectMySQL)` (backticks, `?` placeholder expansion, `CAST AS CHAR/DOUBLE`) or `asaka.DialectSQLite`.
- **RTL & Custom i18n**: `panel.WithRTL(true)`, `panel.WithLocale("ar")`, `panel.WithAvailableLocales("en", "ja", "ar", "fr")`, `panel.WithTranslations("fr", ...)`, `panel.WithLabelTranslations("fr", ...)`.
- **Compact Table Repeater (WarpWorks / Filament 4 style)**: Call `.AsTable()` (or `.MakeCompact()`) on `asaka.Repeater(...)` and optional `.WithWidth("7.5rem")` on sub-fields.
- **Go-Native Runtime Telemetry & Concurrency**: Register `asaka.RuntimeWidget()` for live Heap RAM / Goroutines / GC Pause / Uptime (0ms SQL). All widgets resolve concurrently in goroutines; `export.csv` streams `*sql.Rows` directly in O(1) memory (up to 50k rows).
- **Live Theme Customizer**: Built into `AdminLayout.tsx` header palette popover (7 primary colors, Sidebar/Top Nav toggle, Dark/Light, LTR/RTL, live Go code preview).

### v0.12 Go-Native Superpowers & React Plugin Registry

- **Observability & Server-Timing**: `panel.WithServerTiming(true)` adds `Server-Timing: asaka;dur=...` headers and sidebar goroutine/telemetry links. `panel.WithDBStats(sqlDB.Stats)` enables `panel.DBPoolWidget()`, `GET {prefix}/health` (JSON), and `GET {prefix}/metrics` (Prometheus format).
- **In-Process Cancellable Jobs (Zero Redis)**: `panel.StartJob(r, name, fn)` runs a per-user job (only its owner and tenant can see, stream or cancel it); `panel.Jobs().Start(ctx, name, fn)` runs a system job visible to every panel user. Both run goroutine jobs with live SSE progress (`GET {prefix}/jobs/{id}/stream`), immediate `context.Context` cancellation (`POST {prefix}/jobs/{id}/cancel`), and `panel.JobsWidget()`.
- **Streaming `.sql.gz` Backup (experimental)**: `panel.WithBackupEnabled(true)` enables `GET {prefix}/backup.sql.gz`, a data-only INSERT dump of resource tables (no schema; not a `pg_dump` replacement). Tenant-scoped, super-admin only under RBAC.
- **Zero-Config SQLite CLI**: `asaka serve --sqlite=./app.db --port=8090` launches an instant SQLite admin UI + CSV/JSON endpoints.
- **Drop-in React Registry**: Register custom fields via `registerAsakaField(name, Comp)` (`SchemaRenderer.tsx`) and custom widgets via `registerAsakaWidget(type, Comp)` (`WidgetRenderer.tsx`).

### Embedded UI Stubs Byte-Parity Rule

`asaka/stubs/` embeds the 20 Core React/TypeScript files installed by `asaka install`. Whenever you edit any Asaka Core UI file under `resources/js/` (listed in `asaka/stubs/embed.go`), you MUST mirror the exact same change to the matching file under `asaka/stubs/` and verify byte-for-byte parity:

```bash
go test ./asaka/stubs
```

### JSON API (v0.30+)

- **Registration**: Enable via `WithAPI(APIConfig{Guard: auth.Via(appGuard), PerMinute: 60, Prefix: "/admin"})` with `asaka.Package` only; `Prefix` is relative to the framework `/api` group (discovery at `GET /api/admin/`).
- **Explicit opt-in**: Expose only resources with `Resource.API = true` and actions with `Action.WithAPI` or `Action.API = true`. Unmarked endpoints return `404`; no CRUD writes.
- **Stateless auth**: Auth is application-owned via `auth.Via`. Asaka issues no tokens, runs no session or CSRF middleware, and never accepts panel cookies.
- **Panel gate**: API requests also run `WithAuthGuard` and the `WithAccounts` verification check after authentication. Use `auth.Check(r)` / `auth.User[User](r)` in shared gates. Reading `r.Session()` panics without a session; gate panics are logged and return generic `403` JSON. Gate denials also return `403` without redirects. Legacy `WithAuth` plus `WithAPI` is rejected at startup; use `WithAccounts` or `WithAuthGuard` and a separate stateless API guard.
- **Failed-guard limits**: The normal allowance is 60 failures/minute/IP/panel prefix; valid credentials bypass it. The hard ceiling counts all failures, including those over the normal allowance: after 600 failures in a one-minute window starting with the first failure, every request receives `429` before the guard runs until the window ends. `Retry-After` reports the actual remaining wait. Guard 4xx errors return generic `401` JSON and count as failures; internal errors (5xx) are logged and return generic `500` JSON without counting. Tokens must be long random values. Configure `m.TrustedProxies` behind a reverse proxy.
- **Bulk visibility**: API actions skip rows denied by `CanViewRecord` as `not_found`. UI bulk actions keep their update/delete permissions and can execute unviewable rows; their result labels are blank, including refused bulk deletes. Existing restore/force-delete permission checks are unchanged.
- **Page validation**: Only API lists return `422` for invalid `page` (`must be a number` for non-numbers, `at most 1000000` above the cap including integer overflow, and `must be at least 1` for zero or negative pages). UI lists use page 1 for non-numbers, clamp large pages to 1000000, and use page 1 on parse overflow.
- **HiddenOn example**: `TextInput("internal_note", "Internal note").MakeHiddenOn("edit")` is omitted from API output even if its column appears in the UI list.
- **Tenant & scope safety**: Check `X-Asaka-Tenant` membership via `ListTenants` (defaulting to the first). Never trust body tenant or IDs—re-read IDs under `Scope`.
- **Shared behavior**: Reuse panel policies, `Scope`, visibility (hidden/password, non-empty `HiddenOn`, and `ToggledHiddenByDefault` omitted), form validation, and bulk JSON results without flash messages. Cursor/page pagination is capped at 100.
- **Typed actions**: A `Form` is required (package startup validation); decoding errors return `422` field errors. Share UI/API handlers with `ActionInput[T](action, func(context.Context, []int64, T) (string, error))`.
- **Unsupported**: Actions execute synchronously (`200`); v0.30 has no queued-action `202` or status URL. Queued actions and replicate links are unsupported over the API.

### MCP (v0.31+)

- **Setup**: Call `Panel.WithMCP(asaka.MCPConfig{Name: "...", Instructions: "..."})` **after** `WithAPI`. Requires `asaka.Package`. Mounts at `/api/<panel>/mcp` (e.g. `/api/admin/mcp`).
- **Exposure**: Only resources and actions with `API: true` become tools (`<resource>_list`, `<resource>_get`, `<resource>_<action>`). `list` supports search, filters, sorting, and `page`/`cursor` pagination (max `100`). Schemas come from `describe` and `Form`/`ActionInput`, with `readOnlyHint` and `destructiveHint`.
- **Transport & Auth**: Official MCP Go SDK v1.9 stateless Streamable HTTP returning JSON (no SSE, no sessions). Requests must send `Accept: application/json, text/event-stream`, `Content-Type: application/json`, and `MCP-Protocol-Version: 2025-06-18`. Shares the API guard, panel gate, stateless session refusal, `X-Asaka-Tenant` membership check, and rate limits. JSON-RPC batches are refused with HTTP 400 before the SDK, even without a protocol-version header. Each tool call has separate API request state.
- **Optimistic Concurrency**: `list` and `get` return `_version` (a hash of API-visible output plus `updated_at` when available; no hidden fields in the output hash). REST API `versions` is optional (validating every supplied ID); MCP record actions require `versions` for all `ids`, while header actions (no `ids`) require none. Versioned record actions lock and reread rows, check versions, and run synchronous callbacks in one transaction (`FOR UPDATE` on PostgreSQL/MySQL; a plain transaction on SQLite). Callbacks must use the supplied context; independent connections and external effects are outside it. Mismatches fail with code `stale` — reread and reconsider before retrying.
- **Confirmation (`RequiresConfirmation`)**: First MCP call executes nothing and returns target row `label`/`version`, `data`, and a single-use HMAC-SHA256 confirmation token (bound to action, user, tenant, and a 10-minute expiry using the purpose key `HMAC(APP_KEY, "asaka:mcp-confirm")`). Repeat with the exact `ids`, `versions`, `data`, and token within 10 minutes; changed inputs or expired/tampered/consumed tokens are refused. Consumed MACs stay in the framework cache until expiry; use a shared atomic store across processes. This is an agent-safety step, not a security boundary: the same bearer token can invoke the REST action directly. Startup validates handlers and resolves schemas; only type definitions reachable from visible form fields are published.
- **Responses & Errors**: Tool calls return API-shaped `structuredContent` plus short text `content`. Tool failures return `isError: true`; unknown tools return a JSON-RPC protocol error.
- **Transaction failures**: Versioned `Each` actions recheck each row and run its callback in a savepoint; failed rows roll back while successful rows commit. Failed whole-batch `Run` handlers roll back their savepoint. Deadlocks and serialization conflicts abort the whole call. Rows stay locked during `Each`: avoid slow external services and writes to the same rows from another connection. Dispatched jobs can run before commit.
- **Confirmation cache**: Startup rejects `CACHE_STORE=discard` (including discard in failover stores) for MCP panels with confirmation actions. Memory is single-process only; multiple instances require a shared atomic store such as database or Redis. Custom stores that always accept `Add` fail closed when consuming a token.
- **Request/schema checks**: MCP bodies are capped at 1 MiB before whitespace scanning. List/get and action schemas are resolved at startup; request-time resolution failures never silently omit tools.

### AI assistant (v0.32+)

- **Setup**: `panel.WithAssistant(asaka.AssistantConfig{Model, Title, Instructions, Launcher, PerMinute, PerDay, MaxSteps})`. Place it inline with `asaka.Assistant(label)` (form node) or `asaka.AssistantEntry(label).Node()` (infolist; alone in a section it renders as one card); `Launcher: true` adds a floating chat button on every panel page. Assistant nodes without `WithAssistant` fail at startup.
- **Tools**: The same tools as MCP (`<resource>_list`, `<resource>_get`, `<resource>_<action>`), only for `API: true` resources and `.WithAPI()` actions. `WithAPI`/`WithMCP` are not required. Tools run as the signed-in panel user (session, tenant, policies, gate).
- **Endpoints**: `POST {prefix}/assistant` (`{message, context?: {resource, id}, transcript?}` → `{items}`) and `POST {prefix}/assistant/confirm` (`{tool, input, confirmation}` → `{item}` event with `status` done/stale/forbidden/failed/not_waiting/already_decided). The browser holds the transcript; `display` (table/read/confirm/result) never reaches the model. Bodies ≤ 512 KiB (413 JSON `too_large`).
- **Confirmation**: For `RequiresConfirmation` actions the model only gets "shown to the user"; the token goes to the UI card and is spent only by a person pressing the button. Model-supplied `confirmation` is stripped. Same HMAC/single-use/expiry/version rules as MCP.
- **Limits**: `PerMinute` (default 10) per user (IP when anonymous), confirm has its own bucket; `PerDay` is the total for the whole panel, all users together — a cost cap (0 = unlimited); `MaxSteps` model calls per turn (default 8). 60 s per model call, 4 min per turn. Startup refuses `CACHE_STORE=discard`, a nil model, and a panel without an `API: true` resource.
- **Model**: Implement `asaka.AssistantModel` (`Respond(ctx, AssistantRequest) (AssistantReply, error)`; return provider data in `Raw` to have it passed back on later turns; the Anthropic adapter replays it only when its tool_use ids/names match `ToolCalls`, else rebuilds the blocks). `asaka/anthropic.Model{APIKey, Model, MaxTokens, Effort, NoFallback}` uses the official Go SDK (default `claude-opus-5-5`, server-side refusal fallback on unless `NoFallback`; key from `ANTHROPIC_API_KEY` when `APIKey` is empty).
- **ResumeAction over API/MCP**: `asaka.ResumeAction(...).WithAPI()` (row action, exactly one id). API statuses `done` (200), `not_waiting` / `already_decided` / `stale` (409); `Disabled`, `Visible`, `Authorize` and policies apply. `get` adds `_actions` (actions runnable on that record now; excluded from `_version`; none for trashed records). The stale check rereads right before resume (not under a row lock: workflow resume is applied after commit).

### Background actions (v0.33+)

- **Setup**: `asaka.NewAction(name, label).WithEach(fn).WithQueue()` (row or bulk; `.WithAPI()` to expose it). Needs `asaka.Package` (job `asaka.run_action`, table `asaka_action_runs`, scheduled sweeper) and a queue worker in production; `QUEUE_CONNECTION=sync` runs it inside the request. Startup refuses WithQueue without `Each`, on ResumeAction/replicate/header actions, and with `Mount`.
- **When things are checked**: at acceptance (the press): session/API auth, policies, `Authorize`, `Visible`/`Disabled`, API versions, confirmation. In the job, per row: reread with a row lock in the restored tenant (gone/trashed → skipped), `Visible`/`Disabled` again (→ rejected), `Each` in a savepoint. Versions are not rechecked in the job. The logged-in user is not restored — `Each` must not need it.
- **Responses**: UI flash ("Started …") and a bell notification to the panel's notification recipient when it finishes; API `202 {run:{id,status,total,status_url}}`; MCP `status: queued` + `run_id`; assistant `run` card (progress, Stop, result).
- **Status/cancel**: `GET {prefix}/action-runs/{id}` + `POST …/cancel` (session), `/api/<panel>/action-runs/{id}` (API), MCP `action_runs_get` / `action_runs_cancel` (registered only when a queued action has `WithAPI()`). Owner and tenant must match (else 404). Cancel stops between rows; done rows stay done. Statuses queued/running/done/failed/cancelled; runs stuck running past timeout+5 min or queued 24 h are failed by the sweeper.
- **Chat-table paging**: the assistant's table card pages and searches via `POST {prefix}/assistant/page {tool,input}` — only the user's `<resource>_list` tools, no model call, own rate bucket.
- **Owner change**: on panels without their own accounts, the owner of exports/jobs/runs falls back to the framework `auth.ID` (per user behind an app guard).

### Charts (v0.34+)

- Nine types (constants above); an unknown `chartType` panics at Mount / fails `asaka.Package` startup.
- Scatter/bubble: `ChartDataset.Points []asaka.ChartPoint{X, Y, R, Label}` (R = bubble size, data units); the other types use `Data` aligned with `ChartData.Labels`. `ChartData.XLabel`/`YLabel` are axis titles.
- Several datasets: grouped bars; one series per dataset in line/area/radar/scatter/bubble; pie/doughnut/polarArea use the first dataset.
- NaN/±Inf become JSON `null` (gaps; radar draws 0); points with non-finite X/Y are dropped; negative/non-finite R → 0. Don't pre-filter for the page's sake.
- Every chart has `role="img"` + summary and a **Show data** table; no extra work needed for accessibility.
- `make:widget <Name> --type=chart --chart=<type>`. Reuse the drawing with `ChartView` from `components/ChartView.tsx`.

### Widgets in the assistant chat (v0.35+)

- `AssistantConfig.Widgets []asaka.Widget` → tools `widget_<id>`; `AssistantConfig.Charts` → `show_chart` (model-drawn, marked not live).
- `Widget.WithFilters(asaka.SelectFilter(...))` only (non-select filters fail startup). IDs/filter names: ASCII letters, digits, `_`, `-` (filters also `.`), tool name ≤ 64 chars.
- The model receives only `{"shown","heading","filters"}`; never put figures in the heading. Tell the model in `Instructions` not to invent numbers.
- Refresh: `POST {prefix}/assistant/widget {tool,input}` (no model call; bucket "widget").
- `Widget.WithVisible(func(ctx) bool)` applies to dashboards, resource widgets, pages and the assistant.
- `asaka.CustomWidget(id, heading, kind, resolve)` → payload `data` for `registerAsakaWidget(kind, Component)`; kinds `stats`, `chart`, `table` are reserved.

### Your own pages inside AdminLayout (v0.36+)

- An app route that renders its own Inertia page inside `AdminLayout` starts from `props := panel.PageProps(r)` (shared `panel`, `nav`, `flash`, `notifications`, and `asaka.assistant` with `WithAssistant`), then adds its own top-level keys (not `asaka`; never mutate nested values). Only inside `panel.WithGuard` (nav counts and tenant list are in the props). Without it the assistant launcher, flash and queued toasts are missing on that page. `PanelMeta(r)` gives only `panel`.

### Upload validation (v0.46+)

- `file_upload` `Accept` and `MaxSizeKB` are enforced at form save for `/uploads/asaka/<basename>` panel upload URLs only; other URLs are unchanged, and the upload endpoint keeps panel-wide extension/content checks and a client-supplied size limit capped at 20 MB.
- `Accept` matches comma-separated extensions, exact MIME types, MIME wildcards, and `*/*` via the extension table (no file reads). `MaxSizeKB` reads storage `Size` metadata or local `stat`; missing/unreadable files are allowed, while bad disk configuration errors surface.
- Covers resource create/update (including model-backed writes), inline edits, action forms, page submits/page actions, related record create/update, pivot attach, and create-option forms. Nested repeater/builder child uploads are not checked (matching `belongs_to` coverage).

### Realtime presence, comments & collaborative editing (v0.47+)

- **Setup**: `panel.WithCollaboration(asaka.CollaborationConfig{Presence: true, Comments: true, LiveFields: true, Viewer, Directory, CanComment, CanDeleteComment})`. Everything multiplexes over the existing single `/notifications/stream?watch=<target>&client=<client>` SSE connection (zero external WebSocket daemons).
- **Targets & opt-outs**: Works on record detail (`ResourceView`), record edit (`ResourceEdit`), and custom pages (`CustomPage`, target `page:<slug>`). Opt out individually via `DisablePresence`, `DisableComments`, and `DisableLiveFields` on `Resource` or `Page`.
- **Presence & field focus**: `POST {prefix}/_collab/presence` (`{target, client, mode, field}`) and `/_collab/presence/leave`. Rooms are isolated by `(panel, target, tenant)`; read-only viewers are clamped to `view`; `VisibleFor`-hidden field names are stripped per subscriber; `/notifications/stream` never changes its initial `: connected` bytes for invalid targets.
- **Comments & `@mentions`**: `asaka_comments` is migrated by `asaka.Package` across PostgreSQL, MySQL 8.4, and SQLite (`GET/POST {prefix}/_collab/comments`, `PUT/DELETE {prefix}/_collab/comments/{id}`). Only the author (or `CanDeleteComment`) may edit/delete. `@mentions` send `Bell` notifications with a direct record/page action link; multi-tenant panels never auto-list global user tables unless `Directory` is provided.
- **Live fields & rich-text 3-way merge**: On remote save, watching edit pages fetch caller-scoped `GET {prefix}/_collab/state` (`AllowsViewRecord`, `BeforeFill`, `VisibleFor`), auto-adopting untouched fields with an `Updated live` badge and advancing `_version`, while offering inline **Use remote** / **Keep mine** conflict buttons on dirty fields. `RichEditorInput` and `MarkdownEditorInput` sync concurrent keystrokes via `GET/POST {prefix}/_collab/doc` using HTML-tag-aware 3-way token merging (`asaka.MergeCollabText`) and server-side HTML sanitization.

### Theme Editor & `Panel.WithTheme`

- **Setup**: `panel.WithTheme(asaka.ThemeCompact())` / `ThemeDefault()` / `ThemeComfortable()` or `panel.WithTheme(asaka.ThemeConfig{FieldGapPx, FieldPaddingXPx, FieldPaddingYPx, FieldFontSizePx, LabelFontSizePx, FieldRadiusPx, FieldRadiusNone, TableCellPaddingXPx, TableCellPaddingYPx, TableFontSizePx, TableHeaderFontSizePx, TableRadiusPx, TableRadiusNone})`.
- **Shared vs. independent tables**: Omitted `Table*` fields inherit the corresponding form field tokens (`--asaka-table-px`, `--asaka-table-py`, `--asaka-table-font-size`, `--asaka-table-header-font-size`, `--asaka-table-radius`). The header Theme Editor provides **Form** / **Table** tabs with a **Same as Form** toggle and exports a matching Go snippet.

### Inertia Prop Naming Convention (v0.50+)

- All Inertia page props (both top-level and nested keys) must use `snake_case`. Never introduce camelCase prop keys.
