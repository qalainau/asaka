---
name: asaka
description: Builds and customizes server-driven admin panels using Asaka (Filament-inspired admin panel for Laravel Go + PostgreSQL + Inertia React). Use when defining Resources, Columns, Filters, Form Schemas (all 20 fields), Infolists, Action Modals, Relation Managers, Widgets, Custom Pages, Clusters, Notifications, Auth, Multi-Panel, Multi-Tenancy, CLI generators, or syncing embedded UI stubs.
---

# Asaka — Server-Driven Admin Panel for Laravel Go

Import package `github.com/qalainau/asaka/asaka` (and `github.com/qalainau/asaka/asaka/asakatest` for tests). Asaka compiles Go struct definitions into full CRUD, Inertia React pages, reactivity endpoints, relation managers, actions, and widgets over PostgreSQL.

---

## 1. Quick Setup & Mounting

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
	RegisterClusters(asaka.Cluster{Slug: "settings", Label: "Settings", Icon: "settings"}).
	Register(OrdersResource(), ProductsResource()).
	RegisterPages(ReportsPage()).
	RegisterWidgets(RevenueStatsWidget(), SalesChartWidget())

panel.Mount(route)
```

Additional `Panel` fields: `Guard func(*web.Request) *web.Response`, `TenantResolver func(context.Context) (any, bool)`, `NotificationRecipient func(*web.Request) string`, `DashboardFilters []Filter`, `DashboardPollSec int`, `CollapsibleNavGroups bool`, `EnableActivityLog bool`. Use `panel.CurrentUser(r)` and `panel.SelectedTenantID(r)` inside custom handlers or callbacks.

---

## 2. Resource Definition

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

// Persistent database notification (auto-creates asaka_notifications table)
_ = asaka.Notify("Export ready").
	Info().
	WithAction("Download", "/exports/orders.csv", true).
	SendToDatabase(ctx, recipientID) // "" for panel-wide
```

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
- `asaka.ChartWidget(id, heading, chartType, func(ctx context.Context, filters map[string]string) (asaka.ChartData, error))` — `chartType`: `"line"`, `"bar"`, `"doughnut"`, `"pie"`, `"area"`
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

## 8. CLI Generators, Testing, CSRF & Stub Parity

### CLI Generators (`cmd/asaka`)

```bash
go run ./cmd/asaka install [--force]
go run ./cmd/asaka make:resource <Name> [--table=...] [--dir=admin] [--force]
go run ./cmd/asaka make:page <Name> [--dir=admin] [--force]
go run ./cmd/asaka make:widget <Name> [--type=stats|chart|table] [--dir=admin] [--force]
go run ./cmd/asaka make:relation-manager <Resource> <Relation> [--dir=admin] [--force]
```

### Testing with `asakatest`

```go
h := asakatest.New(t, panel) // mounts panel onto isolated router & checks route conflicts
h.AssertResourceRegistered("orders")
h.AssertPageRegistered("general-settings")
h.AssertWidgetRegistered("revenue-stats")
h.AssertRouteRegistered("POST", "/admin/orders/actions/{action}")
h.AssertStatus(rec, http.StatusOK)
h.AssertForbidden(rec)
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

### Embedded UI Stubs Byte-Parity Rule

`asaka/stubs/` embeds the 19 Core React/TypeScript files installed by `asaka install`. Whenever you edit any Asaka Core UI file under `resources/js/` (listed in `asaka/stubs/embed.go`), you MUST mirror the exact same change to the matching file under `asaka/stubs/` and verify byte-for-byte parity:

```bash
go test ./asaka/stubs
```
