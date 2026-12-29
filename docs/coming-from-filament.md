# Coming from Filament (PHP)

If you have built admin panels with Filament (v3–v5), Asaka follows the same mental model — resources with tables, filters, tabs, forms, infolists, actions, relation managers, widgets, and policies — written in idiomatic Go on top of Laravel for Go and Inertia v3 + React.

## Resource Definition

| Filament (PHP) | Asaka (Go) |
| --- | --- |
| `class OrderResource extends Resource` | `&asaka.Resource{Slug: "orders", Model: asaka.Model[models.Order]()}` |
| `protected static ?string $navigationIcon` | `Icon: "shopping-cart"` |
| `protected static ?string $navigationGroup` | `Group: "Sales"` |
| `protected static ?string $cluster` | `Cluster: "settings"` + `Panel.WithCluster(...)` |
| `SoftDeletingScope` | `SoftDeletes: true` (or derived from model) |
| `php artisan make:filament-resource Order` | `go run github.com/qalainau/asaka/cmd/asaka make:resource Order --from-model` |

## Table Columns

| Filament (PHP) | Asaka (Go) |
| --- | --- |
| `TextColumn::make('name')->sortable()->searchable()` | `asaka.TextColumn("name", "Name").MakeSortable().MakeSearchable()` |
| `TextColumn::make('customer.name')` | `asaka.BelongsToColumn("customer_id", "Customer", "customers", "name")` |
| `TextColumn::make('status')->badge()->color(...)` | `asaka.BadgeColumn("status", "Status", statuses)` |
| `TextColumn::make('amount')->money('USD')` | `asaka.MoneyColumn("amount", "Amount").WithCurrency("USD")` |
| `TextColumn::make('created_at')->date()` | `asaka.DateColumn("created_at", "Created")` |
| `IconColumn::make('active')->boolean()` | `asaka.BooleanColumn("active", "Active")` |
| `ImageColumn::make('avatar')->circular()` | `asaka.ImageColumn("avatar", "Avatar").MakeCircular()` |
| `ToggleColumn::make('published')` | `asaka.ToggleColumn("published", "Published")` |
| `SelectColumn::make('status')` | `asaka.SelectColumn("status", "Status", statuses)` |
| `TextInputColumn::make('title')` | `asaka.TextInputColumn("title", "Title")` |
| `->summarize(Sum::make())` | `.WithSummarize("sum")` (`sum`, `avg`, `count`, `range`) |
| `->toggleable(isToggledHiddenByDefault: true)` | `.MakeToggleable(true)` |
| `->visible(fn () => ...)` | `.VisibleFor(func(r *web.Request) bool { ... })` |
| Spatie Media Library column | `asaka.MediaColumn("photos", "Photos")` |
| Spatie Tags column | `asaka.SharedTagsColumn("tags", "Tags")` |

## Form Fields & Validation

| Filament (PHP) | Asaka (Go) |
| --- | --- |
| `TextInput::make('name')->required()->maxLength(160)` | `asaka.TextInput("name", "Name").MakeRequired().WithMaxLength(160)` |
| `TextInput::make('email')->email()->unique()` | `asaka.EmailInput("email", "Email").MakeRequired().MakeUnique()` |
| `Select::make('status')->options(...)` | `asaka.SelectInput("status", "Status", statuses)` |
| `Select::make('customer_id')->relationship(...)` | `asaka.BelongsToSelect("customer_id", "Customer", "customers", "name")` |
| `Textarea` / `RichEditor` / `MarkdownEditor` | `asaka.Textarea` / `asaka.RichEditorInput` / `asaka.MarkdownEditorInput` |
| `Toggle` / `Checkbox` / `Radio` / `DatePicker` | `asaka.ToggleInput` / `asaka.CheckboxInput` / `asaka.RadioInput` / `asaka.DateInput` |
| `TagsInput` (column) / Spatie Tags (shared pool) | `asaka.TagsInput("tags", "Tags")` / `.MakeSharedTags("pool")` |
| `FileUpload::make('doc')->acceptedFileTypes(...)` | `asaka.FileUploadInput("doc", "Document").WithAccept(".pdf").WithMaxSizeKB(5120)` |
| Spatie Media Library (`->collection('photos')`) | `asaka.MediaField("photos", "Photos").MakeImage().WithMaxFiles(8)` |
| `Repeater::make('items')->schema([...])` | `asaka.RepeaterInput("items", "Items", ...)` (+ `HasManySync` for normalized tables) |
| `Builder::make('blocks')->blocks([...])` | `asaka.BuilderInput("blocks", "Blocks", ...)` |
| `->live()` + server-side reactivity | `.MakeLive()` + `Resource.Reactivity` + built-in Precognition live validation |
| Spatie Translatable (`->translatable()`) | `Panel.WithContentLocales("en", "ja")` + `field.MakeTranslatable()` |
| `Section::make(...)` / `Tabs` / `Wizard` | `asaka.Section(...)` / `asaka.Tabs(...)` / `asaka.Wizard(...)` in `FormSchema` |

## Filters, Tabs, Actions & Relations

| Filament (PHP) | Asaka (Go) |
| --- | --- |
| `SelectFilter::make('status')` | `asaka.SelectFilter("status", "Status", statuses)` |
| `TernaryFilter::make('active')` | `asaka.TernaryFilter("active", "Active")` |
| `TrashedFilter::make()` | `asaka.TrashedFilter()` |
| `QueryBuilder::make()` | `asaka.QueryBuilderFilter(...)` |
| List page `getTabs()` | `Resource.Tabs: []asaka.TableTab{...}` |
| Header / Row / Bulk Actions | `Resource.HeaderActions` / `RowActions` / `BulkActions` (plus `.Queued()` for background jobs) |
| `RelationManager` | `Resource.Relations: []asaka.Relation{...}` |
| `Infolist` (View page) | `Resource.InfolistSchema` |

## Authorization, Tenancy, Dashboards & Plugins

| Filament (PHP) | Asaka (Go) |
| --- | --- |
| `Policy` (`viewAny`, `create`, `update`, `delete`) | `asaka.ModelPolicy(asaka.Abilities[Model, User]{...})` or `asaka.Policy{...}` |
| Spatie Permission / Shield | Built-in opt-in RBAC (`Panel.WithRBAC(...)`) + Permission Matrix export |
| Multi-Tenancy (`->tenant(Team::class)`) | `Panel.WithTenancy(asaka.TenantConfig{...})` |
| `StatsOverviewWidget` / `ChartWidget` / `TableWidget` | `asaka.StatWidget` / `asaka.ChartWidget` / `asaka.TableWidget` (run concurrently via goroutines) |
| Self-service user dashboards | `Panel.WithUserDashboards(true)` |
| Plugins (`->plugins([...])`) | `Panel.Plugin(asaka.HealthPlugin(...), asaka.LogViewerPlugin(...), asaka.CalendarPlugin(...))` |
| Livewire / Blade custom view | Inertia v3 React (`registerAsakaField` / `registerAsakaWidget` / custom Inertia pages) |

## Key Architectural Differences

1. **Compiled Go structs instead of PHP class hierarchies.** Startup validation (`asaka.Package`, `asaka:doctor`, `asakatest.VerifyApp`) catches mismatched columns, models, and contracts before deployment.
2. **Inertia v3 + React instead of Livewire.** Use `WithBundledUI()` for zero-Node single-binary deployments, or `asaka install` to customize React pages directly in your app.
3. **Go-native server features included out of the box.** Single-connection SSE notifications and collaboration, constant-memory streaming CSV, native PDF 1.4 export, document numbering, period closing locks, and multi-stage approval workflows require no external Node, PHP, or Chromium processes.
