# Asaka

[![CI](https://github.com/qalainau/asaka/actions/workflows/ci.yml/badge.svg)](https://github.com/qalainau/asaka/actions/workflows/ci.yml)
[![Nightly compatibility](https://github.com/qalainau/asaka/actions/workflows/compat.yml/badge.svg)](https://github.com/qalainau/asaka/actions/workflows/compat.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/qalainau/asaka.svg)](https://pkg.go.dev/github.com/qalainau/asaka)
[![Laravel for Go v0.7](https://img.shields.io/badge/Laravel%20for%20Go-v0.7-FF2D20)](https://github.com/laravel/go)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](https://opensource.org/licenses/MIT)

**The Go-native Server-Driven Admin for [Laravel Go](https://github.com/laravel/go) + PostgreSQL, MySQL or SQLite + Inertia v3 + React.**

Built for Go from day one — not ported from PHP abstractions. Declare a resource once as a plain Go struct and ship a single ~55 MB binary with goroutine-parallel dashboard widgets, O(1) constant-memory streaming CSV, zero-dependency native PDF export, real-time SSE notifications, and drop-in React extensibility.

**[Live Demo (10,000 PostgreSQL rows)](https://demo.asakago.com/admin)** · **[Website & Docs](https://asakago.com/docs)**

![Asaka Dashboard](docs/dashboard.png)

![Asaka Orders Table](docs/screenshot.png)

## Documentation Guides

| Guide | What it covers |
| --- | --- |
| **[Online Docs (`asakago.com/docs`)](https://asakago.com/docs)** | Full searchable documentation organized by topic (Getting Started, Resources, Auth/RBAC, API, MCP, Workflows, Collaboration). |
| **[Coming from Filament (PHP)](docs/coming-from-filament.md)** | Side-by-side mapping of Filament resources, columns, fields, filters, actions, policies, widgets, and plugins to Asaka. |
| **[Versions, Compatibility & Limits](docs/versions.md)** | Versioning policy, Laravel for Go compatibility table, nightly compatibility checks, and known limits. |
| **[Security Policy](SECURITY.md)** | Private vulnerability reporting and the full table of threats Asaka blocks by default. |
| **[Sign-in Protection](docs/sign-in-protection.md)** | Account limits across IPs, password spraying alerts, TOTP setup and recovery (v0.59). |
| **[Staying on Top of Security Releases](docs/security-updates.md)** | Daily `govulncheck` in CI, checking the deployed binary, Dependabot, which announcements to watch (Go, Laravel for Go, Asaka), how to apply a fix (`toolchain` line, `go get`, npm, redeploy), and the in-panel notice `WithSecurityUpdates` (v0.58+). |
| **[Business Operations, Governance & Plugins (v0.56+)](docs/business-operations-and-plugins.md)** | `HasManySync`, UUID/ULID keys, `DocumentNumbering`, `PeriodLock`, typed `Settings`, Slack/Chatwork/LINE alerts, Permission Matrix export, Impersonation, Magic Links, `?mask=1` staging backups, `asaka:manual`, `asaka from-csv`, and `Panel.Plugin`. |
| **[Enterprise Operations & Governance (v0.55+)](docs/enterprise-operations.md)** | Multi-stage `ApprovalFlow` with delegation, transactional `dry_run=true`, Natural Language Saved Views, Channel-Aware Audit Trace, and declarative `BusinessDoctor`. |
| **[Reactive Forms, Typed Binding & Contracts (v0.53–0.54+)](docs/reactive-forms-and-contracts.md)** | Shared `Expression` AST, typed `FillUsing`/`SubmitUsing`, `lock-resolution`, `saved_without_reload`, stable-key Repeaters, `HiddenSchemaComponent`, and JSON Schema conformance. |

## Why Asaka?

- **Your model's hooks and events run when someone edits in the panel**: Bind a resource to a Laravel for Go model (`Model: asaka.Model[models.Order]()`) and every create, edit, inline edit, delete, bulk delete, soft delete and restore goes through `model.Create` / `model.Update` / `model.Delete`. Your `Creating` / `Updating` / `Deleting` hooks run and your `model.Created` / `Updated` / `Deleted` listeners fire, just as they do for writes in your own handlers. Integer, UUID and ULID primary keys work. See [Models, hooks and events](#models-hooks-and-events) for the writes that do not dispatch events.
- **Built for Go, not ported from PHP**: No trait hierarchies, magic containers, or Livewire compatibility layers — just plain, type-safe Go structs you can read in minutes.
- **Single static binary**: `go build` produces one binary with no PHP-FPM, Node runtime, headless Chromium, or Redis required for core features. The author runs it on a small VPS and has seen roughly 30–55 MB of idle RAM there; this is an observation, not something CI measures.
- **Young, PostgreSQL-first**: First public release 2026-12-03. PostgreSQL is the primary target; MySQL and SQLite are tested in CI for the features listed under [Status](#status-and-tested-databases). Includes `asaka:doctor` schema checks and the `asakatest` helpers. The Playwright E2E suite lives in the separate [asaka-demo](https://github.com/qalainau/asaka-demo) repository and is not run by this repository's CI.
- **Built for AI-assisted development**: Flat Go struct schemas, fast Go rebuilds, an embedded version-matched Agent Skill (`asaka install` / `asaka skill` / `laravel asaka:skill`), `--from-model` Go AST resource generation, startup operator/model validation, 3-DB `asaka:doctor --json`, and one-line `asakatest.VerifyApp` contract checks let coding agents build and self-verify complete panels in one pass.
- **Drop-in React ecosystem**: Declare 90% of your admin in Go, and plug any React component (shadcn/ui, TanStack, Recharts, WarpUI) into fields, widgets, or custom pages in 10 lines via `registerAsakaField` / `registerAsakaWidget`.

## Media Library, User Dashboards, Translations, Shared Tags & Built-in Plugins (v0.65.0+)

- **Media Library (`asaka.MediaField` / `asaka.MediaColumn`)**: Attach files to any record in `asaka_media` with automatic 320 px thumbnails and 1280 px previews generated with Go's standard `image` packages (zero external dependencies, PNG alpha preserved, bounded 192 MB decode budget outside DB transactions), alt text, ordering, sniffed-byte content checks, and HMAC-signed upload tokens scoped to user, panel, resource, and field. Read in Go via `asaka.MediaOf`, `asaka.MediaOfMany`, and `asaka.AddMedia`.
- **Self-Service User Dashboards (`Panel.WithUserDashboards(true)`)**: Let users create personal or tenant-shared dashboards (number cards with previous-period deltas, line charts, bar charts, summary tables — up to 24 widgets per dashboard). Every widget executes the resource's own query with the viewer's `Policy`, `VisibleFor`, and tenant scope, so shared dashboards never leak hidden resources or columns.
- **Content Translations (`Panel.WithContentLocales("en", "ja")` + `Field.MakeTranslatable()`)**: Store per-locale values as JSON (`{"en":"Tea","ja":"お茶"}`) in existing text/JSONB columns with zero data migration for plain strings, required validation on the default locale, and `asaka.Translation(raw, locale, fallback)` / `asaka.MergeTranslation` helpers in Go.
- **Shared Tag Pools (`Field.MakeSharedTags(pool...)` / `asaka.SharedTagsColumn` / `asaka.SharedTagsFilter`)**: Store normalized tags in `asaka_tags` / `asaka_taggables` with tenant isolation, permission-scoped live autocomplete (`GET {prefix}/_tags/{pool}`), and `asaka.TagsOf`.
- **Built-in Operational Plugins (`Panel.Plugin(...)`)**: Add `asaka.HealthPlugin(...)` (DB, storage, production env, Go runtime, custom checks), `asaka.LogViewerPlugin(...)` (searchable log file & ring buffer viewer), and `asaka.CalendarPlugin(...)` (permission-scoped multi-resource date feed) in one line.

## Business Operations, Client-Work Primitives & Plugins (v0.56.0+)

See the full guide with copy-paste Go examples: **[docs/business-operations-and-plugins.md](docs/business-operations-and-plugins.md)**.

- **Atomic `HasManySync` (`Resource.HasManySyncs`)**: Sync normalized child tables inside the parent create/update transaction with optional child `Model` hooks, `OrderColumn`, `BeforeSync` server-side recalculation, `_version` optimistic locking, partial-update preservation, IDOR rejection (`422`), and View/Edit/API hydration.
- **Document Numbering & Period Closing Lock**: Declare `Resource.Numbering` (`asaka_sequences`, yearly/monthly/daily resets, `ReadOnly` guard) and `Resource.PeriodLock` (blocks CUD on closed dates with `422` `period_locked`, sets `record_meta.period_locked`, and audits `CanBypass` overrides).
- **Typed Settings & External Notifications**: Store tenant-scoped settings via `LoadSettings[T]` / `SaveSettings[T]` / `RegisterSettings[T]` (`asaka_settings`), and dispatch `ApprovalFlow` and `BusinessDoctor` alerts to Slack (`SlackWebhook`), Chatwork (`ChatworkNotifier`), and LINE (`LineMessagingNotifier`) via `Panel.WithExternalNotifiers`.
- **Governance, Partner Links & Staging Safety**: Export Resource × Role matrices (`GET {prefix}/permissions-matrix?format=markdown|csv`), audit admin impersonation (`Panel.WithImpersonation`), record authentication audit logs with IP / User-Agent / Request ID (`Panel.WithLoginLogs`), share allowlisted single records via HMAC-signed magic links (`Resource.MagicLink`), anonymize PII in staging dumps (`Field.MakeSensitive()` + `GET {prefix}/backup.sql.gz?mask=1`), generate operations manuals (`laravel asaka:manual` / `GET {prefix}/manual.md`), and scaffold prototypes from client CSVs (`asaka from-csv <table> <file.csv>`).
- **Panel Plugin API (`Panel.Plugin`)**: Register reusable `asaka.Plugin` / `asaka.RoutePlugin` extensions in one call with duplicate-ID protection and automatic route mounting.

## Product Tour & `Panel.WithProductTour`

Call `panel.WithProductTour(asaka.TourConfig{Enabled: true})` to enable a zero-dependency spotlight **Product Tour** that automatically generates permission-aware steps from your panel layout and visible resources (`welcome`, `sidebar`, `tenant-switcher`, `global-search`, `notifications`, `theme`, `resource:create`, `resource:search`). Tune it with `Version`, `DisableAutoStart`, `DisableAutoSteps`, `HideReplayButton`, `Include`/`Exclude`, custom `Steps` (matching IDs override auto steps; `Route` jumps across Inertia pages), and typography options (`TitleFontSizePx`, `BodyFontSizePx`, `MaxWidthPx`). Users can replay anytime from the header compass button or force-start any page with `?tour=1`.

## Theme Editor & `Panel.WithTheme`

Open the built-in **Theme Editor** from the admin header (palette icon) to live-tune primary color, navigation layout, dark mode, RTL direction, and **Form & Table** spacing, padding, typography, and border radius — then copy the generated Go snippet straight into your panel setup. Call `panel.WithTheme(asaka.ThemeCompact())` / `ThemeDefault()` / `ThemeComfortable()`, or pass `asaka.ThemeConfig{...}` to customize form fields and tables together or independently (`TableCellPaddingXPx`, `TableCellPaddingYPx`, `TableFontSizePx`, `TableHeaderFontSizePx`, `TableRadiusPx` / `TableRadiusNone`; omitted table fields inherit the corresponding form tokens).

## Realtime presence, comments & collaborative editing (v0.47)

Call `panel.WithCollaboration(asaka.CollaborationConfig{Presence: true, Comments: true, LiveFields: true})` to enable realtime presence indicators, per-field focus pills, record and custom-page comments (`asaka_comments`, tested on PostgreSQL, MySQL 8.4, and SQLite) with `@mention` autocomplete and `Bell` notifications, non-destructive live form field adoption with inline conflict resolution, and simultaneous 3-way HTML/Markdown rich-text merging (`asaka.MergeCollabText`) — all over Asaka's single `/notifications/stream` SSE connection with zero external WebSocket servers required. Individual resources and custom pages can opt out with `DisablePresence`, `DisableComments`, or `DisableLiveFields`.

## Upload field validation (v0.45)

Starting in v0.45.0, `file_upload` fields enforce `Accept` and `MaxSizeKB` at form save for panel upload URLs (`{prefix}/uploads/<basename>`, as well as legacy `/uploads/asaka/<basename>` URLs) only, closing the gap where a hand-made request could upload a panel-permitted file and persist its URL despite field-specific type or size restrictions. Non-panel URLs remain unchanged, and the upload endpoint keeps its existing panel-wide extension/content checks and 20 MB cap on the client-supplied size limit. `Accept` matches comma-separated extensions, exact MIME types, MIME wildcards, and `*/*` using the extension table without reading files, while `MaxSizeKB` reads storage `Size` metadata or local `stat` (allowing missing or unreadable files while surfacing bad disk configuration errors). Validation runs across resource create/update (including model-backed writes), inline edits, action forms, page submits and page actions, related record create/update, pivot attach, and create-option forms; nested repeater and builder child validation was added in v0.51.0.

Starting in v0.51.0, `belongs_to` and `file_upload` child fields inside repeater rows and builder blocks are validated at save too. Unknown or out-of-scope relation IDs are refused, and panel upload URLs must satisfy the child field's `Accept` and `MaxSizeKB`. Previously, a hand-made request could save any relation ID or any panel-uploaded file in those children. Errors are keyed on the parent field and include the row number, builder block label where applicable, and child label.

## Keyboard and focus

Controls in Asaka operate with `Tab` and `Enter`. Press `Cmd+K` or `Ctrl+K` to open search, use `ArrowUp` and `ArrowDown` to choose a result, and press `Enter` to navigate. Modal dialogs move focus inside when opened, trap `Tab` and `Shift+Tab`, close on `Escape`, and restore focus afterward. In the code editor, `Tab` inserts two spaces; `Shift+Tab` moves focus backward, and `Escape` followed by `Tab` moves focus forward. Menus use plain links and buttons, and pressing `Escape` returns focus to the triggering control. Projects with previously copied pages need to run `asaka install --force` to receive these changes. This overwrites local edits: back them up and reapply them afterward. For a partial re-copy under `resources/js/`, include `components/ActionModal.tsx`, `components/AdminLayout.tsx`, `components/GlobalSearchModal.tsx`, `components/InfolistRenderer.tsx`, `components/NotificationCenter.tsx`, `components/QueryBuilderBar.tsx`, `components/RelationManagerPanel.tsx`, `components/SchemaRenderer.tsx`, `pages/Admin/ResourceIndex.tsx`, `pages/Admin/Auth/AccountForm.tsx`, `pages/Admin/Dashboard.tsx`, `pages/Admin/ResourceEdit.tsx`, `pages/Admin/ResourceView.tsx`, `lib/i18n.ts`, and the new `lib/useDialogFocus.ts`. Both library files are required when copying components or pages.

## Upgrading to v0.60: Laravel for Go v0.4.0

Asaka v0.60 requires Laravel for Go `v0.4.0`. Go uses the highest version any module asks for, so `go get github.com/qalainau/asaka@v0.60.0` also moves your app to `v0.4.0`. Asaka's own code and pages need no changes from you, but your code may: follow Laravel for Go's [upgrade guide](https://github.com/laravel/go-framework/blob/0.x/docs/upgrade.md#v0-4-0). Calls that most often need changing:

- `r.OnFinish` on `*web.Request` is now `r.AfterResponse`.
- Relationship callbacks take a `Where` suffix (`WithWhere`, `HasWhere`), and relationship names move to the last argument. `r.ValidateInInto` is now `r.ValidateIntoBag`.
- `workflow.From(r).Retry(r, id)` is now `workflow.Retry(r, id)`.
- New ULIDs are lowercase. Existing uppercase IDs stay as they are, so check comparisons on case-sensitive databases.
- A custom user provider must implement `FindByEmail`.

## Status and tested databases



Asaka is young: the first public release was on 2026-12-03, so expect rough edges and API changes between minor versions.

**What CI runs** on every push to `main` and every pull request:

- `go vet ./...` and `go test -race ./...` (unit tests; no database is involved).
- Real-database tests (`TestRealDB*` in `asaka/realdb_test.go` and `asaka/realdb_features_test.go`) against **PostgreSQL 16**, **MySQL 8.4**, and **SQLite**, each in its own job. They mount a panel on a real database and drive it over HTTP:
  - list, search, sort, create, update, delete, soft delete and restore, bulk delete, CSV export, CSV import, and database notifications;
  - built-in sign-up, profile update and sign-in (`Accounts` and `Auth`), and opt-in RBAC (the tables are created at runtime, roles are upserted, assignments are idempotent, permissions are enforced);
  - relation managers (list, search, create, update, delete, attach and detach);
  - the query builder (case-insensitive contains, does not contain, number conditions);
  - dashboard widgets that query your tables, and global search (`Cmd+K`);
  - live-form option creation and search, drag-and-drop reorder;
  - PDF export of a searched table, totals of a searched table, and sorting with NULLs last.

  They are skipped unless `ASAKA_TEST_DRIVER` and `ASAKA_TEST_DSN` are set.

**Measured coverage**: as of 2026-12-05, `go test -cover ./asaka/...` reports 59.0% of statements for `asaka` and 97.7% for `asaka/asakatest`, without a database (the real-database tests are skipped). Treat these as a snapshot, not a guarantee.

**Databases**

| Database | Status | Notes |
| --- | --- | --- |
| PostgreSQL | Primary target | Smoke tests in CI (PostgreSQL 16). The author's demo and benchmarks run on PostgreSQL 14. |
| MySQL | Supported (since v0.38) | Real-database tests in CI (MySQL 8.4) cover the features listed above. |
| SQLite | Supported (since v0.38) | Real-database tests in CI cover the features listed above. |

**Not yet run on a real MySQL or SQLite database.** Features that are not in the list above (for example approvals with workflows, queued actions, MCP, the assistant, and charts) have no real-database tests on MySQL or SQLite yet. They use the same dialect layer, but report a problem if you find one. Before v0.38, the Auth and Profile pages, RBAC, relation managers, the query builder, dashboard widgets, global search, option creation, reorder, restore and searched PDF export still used PostgreSQL-only SQL; they now run on all three databases.

**Backup (experimental, opt-in).** `WithBackupEnabled(true)` exposes `GET {prefix}/backup.sql.gz`, a gzipped data-only INSERT dump of your registered resource tables (no schema, sequences, indexes or other tables). Pass `?mask=1` to anonymize columns marked with `Field.MakeSensitive()` or `Field.WithMask(fn)` for safe staging imports. It is not a replacement for `pg_dump` / `mysqldump`. With tenancy configured the dump contains only the current tenant's rows and `SkipTenant` (shared) resources are excluded; with RBAC enabled only the super-admin role can download it. Reads run in one read-only transaction; if anything fails the archive is left truncated and has no `-- Asaka backup complete` line. Its tests run on SQLite only.

**Access control.** Export downloads and per-user jobs (`panel.StartJob`) are visible only to the user and tenant that created them. Users are told apart by `WithNotificationRecipient`, else RBAC `ResolveUserID`, else the built-in Auth user; a panel that cannot tell users apart shares them. Uploaded files are stored per panel under `storage/app/private/asaka/uploads/<panel-id>/` (or `asaka/uploads/<panel-id>/` on a private storage disk) and served at `{prefix}/uploads/{filename}` behind each panel's own auth guard.

## Highlights

- **Go-Native Superpowers**: Built-in `asaka.RuntimeWidget()` (live heap RAM, goroutines, GC pause, uptime at 0 ms SQL cost), **concurrent goroutine widget resolution**, **O(1) constant-memory streaming CSV export** (up to 50k rows via `web.Stream`), and single-binary deployment (`go build`).
- **Built for Real Data Volume**: Measured once by the author on a VPS running **PostgreSQL 14 with 10,000 rows**, at up to **1,000 rows per page**: ~9 ms LEFT JOIN query, ~11 ms full Dashboard aggregation, ~3.9 ms `Cmd+K` global search. These numbers are not produced by CI and are not guaranteed on other hardware or databases. Supports **O(log N) Cursor / Keyset Pagination** (`asaka.PaginationCursor`) and `COUNT(*)`-free `PaginationSimple`, plus `DialectMySQL` and `DialectSQLite` dialects.
- **Zero-External-Daemon Stack**: Real-time **SSE Notifications** (`EventSource`, no polling/Redis required), **Native PDF 1.4 Export** (table reports & single-record sheets with optional TrueType CJK/UTF-8 embedding, no Chromium/wkhtmltopdf), column-mapped async CSV imports (`SAVEPOINT`s), built-in Auth/Profile, opt-in RBAC, per-record Policy, Multi-Panel, and Multi-Tenancy UI.
- **Declarative Schema & All 20 Form Fields**: Familiar declarative model if you know Filament — CRUD tables, dedicated Create/View (Infolists)/Edit pages, Action Modals & Slide-Overs, Soft Deletes, Relation Managers, Clusters, all 20 form fields (`Builder`, `Repeater`, `FileUpload`, `RichEditor`, `MarkdownEditor`, `CodeEditor`, `CustomField`, etc.), and server-driven `live()` reactivity.
- **Global-Ready RTL & Custom i18n**: First-class RTL layout (`Panel.WithRTL(true)` + header LTR/RTL toggle), built-in `en` / `ja` / `ar` dictionaries, and server-side translation overrides.
- **AI assistant in the panel**: Inline resource chats and an optional launcher use the panel's API-enabled resources and actions, with human confirmation for protected actions.
- **Queued actions**: Run row and bulk `Each` actions in a queue job, with progress, status, and cancellation.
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
		Model:         asaka.Model[models.Order](), // the table, key and timestamps come from the model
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

## Live validation (v0.61)

Create and edit forms check a field against the server as soon as the user leaves it, before they press Save. The check runs the same rules as a save: required, formats, `MakeUnique`, period locks, schema locks and `HasManySync` rows. Only the field the user left is reported, and only when its value changed, so tabbing through an empty form shows nothing.

A check never saves. It skips `Hooks.BeforeCreate` / `BeforeUpdate` and the after hooks, document numbering, model events, record history and notifications, because your code there may have side effects; the real save still runs all of them. File fields are not sent and are not required during a check. The check uses Laravel for Go's Precognition headers (`Precognition: true`, `Precognition-Validate-Only`), so authorization, tenant scope and record policies apply as they do on save.

Live validation is on for every resource. Turn it off for one resource:

```go
asaka.Resource{Slug: "orders", DisableLiveValidation: true /* … */}
```

Search boxes, filters, Cmd+K and relation search treat `%` and `_` as plain characters (since v0.61): searching `100%` finds `100% cotton`, not `1000 units`.

## Accounts: sign in, reset, verify, profile

After upgrading from v0.27, run `asaka install --force` to re-copy `resources/js/pages/Admin/Auth/` and `resources/js/components/AdminLayout.tsx` (back up and reapply application customizations). The new Auth pages include `current_password`, required to change email or password in both auth modes; `WithAccounts` requires the new pages and layout.

`asaka.WithAccounts` wires panel authentication, password reset, email verification, and profile management onto Laravel for Go's `auth.Session[U]` web middleware. If matching `auth.Session[U]` middleware is not registered, startup stops immediately. Only one `WithAccounts` panel is supported per `asaka.Package`: a second is refused at startup because password-reset and verification route names are shared. Since v0.36 (Laravel for Go v0.3.0) the user type must implement `auth.Authenticatable` and `auth.MustVerifyEmail` (`HasVerifiedEmail()`, `EmailForVerification()`); verification links are sent only when the users table has an `email_verified_at` column.

```go
// Register auth.Session[models.User] in your application's web middleware.
asaka.WithAccounts[models.User](panel, asaka.Accounts[models.User]{
	RequireVerifiedEmail: true,
	// Optional: omit Register to disable self-registration routes.
	Register: func(ctx context.Context, reg asaka.Registration) (*models.User, error) {
		// reg.Password is validated plaintext; hash it before saving.
		return createUser(ctx, reg)
	},
})

// Recommended: pass asaka.Package(panel) to your app so account routes mount
// after application web routes and preserve existing auth route names.
pkg := asaka.Package(panel)
```

`Register` should return a `*web.InputError` for application validation, for example:

```go
return nil, &web.InputError{Fields: validation.Errors{
    {Field: "email", Messages: []string{"This email is already registered."}},
}}
```

Other callback errors are logged and returned as a generic `422` without database details. Registration validation can disclose whether an email is registered. Names and emails allow up to 255 Unicode characters; passwords allow 8–72 bytes. Login and reset match stored email addresses case-insensitively. Configured user providers still decide who may authenticate. When changing `EmailColumn`, configure the auth provider to use the same login column (for `auth.ModelUsers`, set `Username`).

JSON form submissions receive a `200` response containing `{"redirect":"/target"}` on navigation; fetch callers must navigate to it with a browser GET. Browser form submissions keep HTTP redirects. Login limits use the client network (one IPv4 address or one IPv6 /64). Current-password checks are limited to 5/minute per user. If a verification email fails after registration or profile save, the save succeeds and a translated notice asks the user to resend it.

### User model and authorization

- Your user model must follow the framework fields `ID`, `Email`, `Password`, and `RememberToken`, and implement `MailAddress() mail.Address`. Profile display and updates use `NameColumn`/`EmailColumn` (default `name`/`email`). `EmailVerifiedAt` is optional unless email verification is enabled; models without that column skip verification on profile changes.
- Works alongside `ModelPolicy` for resource authorization.
- With `RequireVerifiedEmail: true`, unverified users are redirected to this panel's verification notice (JSON requests receive `403 Forbidden`). Unauthenticated guests are redirected to login with the intended URL preserved (JSON requests receive `401 Unauthorized`).

### Mounting and routes

Use `asaka.Package(panel)` so account routes mount after application web routes, preserving existing `login`, `password.reset`, `verification.notice`, and `verification.verify` route names. If calling `Mount` manually, call it after registering application authentication routes.

Routes mounted under the panel prefix:

- `GET/POST /login` (`POST` supports `remember`)
- `POST /logout`
- `GET/POST /forgot-password`
- `GET /reset-password/{token}`, `POST /reset-password`
- `GET /email/verify`, `POST /email/verification-notification`, `GET /email/verify/{id}/{hash}`
- `GET/PUT /profile`

Registration routes are mounted only when `Accounts.Register` (`func(context.Context, asaka.Registration) (*models.User, error)`) is provided. `asaka.Registration` passes validated `Name`, `Email`, and plaintext `Password`; the callback must hash `Password` before saving. Registration (as well as legacy registration) may disclose account existence through application validation errors.

### Profile updates, security, and runtime requirements

- **Profile and password changes:** Provide optional `Accounts.UpdateProfile` (`func(context.Context, *models.User, asaka.ProfileChange) error`) to persist `Name` and `Email`. By default, Asaka calls `model.Update` using configurable `NameColumn` and `EmailColumn` (defaulting to `name` and `email`). Both email and password changes require the current password. Changing the email address clears `email_verified_at` and queues a verification email. Password changes use framework `UpdatePassword`, which invalidates other sessions while retaining the current session.
- **Rate limiting and enumeration:** Login reserves token-bucket attempts before authentication: 5 attempts per email + client network and per matched user ID + client network (`rate.PerMinute(5)`), plus 60 attempts per client network (`rate.PerMinute(60)`). Valid credentials clear the framework login counter. Completing sign-in clears the matched-user counter. The network-wide counter continues to count successful logins. Forgot-password, reset-password, registration, and verification actions are throttled separately. Forgot-password always returns a neutral response.
- **Queues, cache, and localization:** Framework default emails are queued—run a queue worker or configure the sync queue, and use a shared cache across servers in multi-instance deployments. Account UI and new server strings are localized in `en`, `ja`, and `ar`.
- **Custom guards and legacy `WithAuth`:** Panels using a custom `WithAuthGuard` can call `panel.WithLogoutURL("/logout")` to render a `POST` logout button; otherwise no logout button is shown. Legacy `WithAuth` is deprecated as of v0.28 and remains functional, with session rotation on login, registration, and logout, login/registration throttling, and current-password checks for email and password changes.

### Tenancy

- `CreateTenant` and the following `ListTenants` membership check run in one database transaction when the application has a database. Database-free callbacks remain supported. Both callbacks must use the context passed to them for database operations; an unlisted tenant or callback error rolls back the creation. External side effects cannot be rolled back.
- `TenantConfig.CanCreate` (`func(*web.Request) bool`) is optional; leaving it `nil` preserves allowing creation whenever `CreateTenant` is supplied.
- Tenant names must be 1–100 Unicode characters.
- A newly created tenant must be returned by `ListTenants` before it can be selected; otherwise selection returns `403`.
- When `ListTenants` returns an empty list, the panel displays a create/invitation page.
- Switching tenants navigates to the current resource's list view and displays translated notifications.


## Sign-in protection: account limits, spraying alerts and two-factor (v0.59)

Panels using `WithAccounts` limit failed passwords across IPs to 20 per account per hour.
Owners can reset their password by email to clear the counter; successful sign-ins also clear it.
Unknown emails receive the same limit message. Existing IP limits remain active.

```go
asaka.WithAccounts(admin, asaka.Accounts[models.User]{
    AccountFailureLimit: 20, // zero = default, negative = disabled
    AccountFailureWindow: time.Hour,
    RequireTwoFactor: true, // optional; session pages only, API/MCP tokens unaffected
    TwoFactorIssuer: "Example Admin", // defaults to panel title
    TwoFactorAllowed: refuseSharedAccounts, // optional: func(ctx, *User) error, e.g. for a shared demo login
})
admin.WithExternalNotifiers(notifier).WithLoginAttackAlerts(asaka.LoginAttackAlerts{
    Window: 10 * time.Minute,
    Failures: 50,
    DistinctAccounts: 10,
    Cooldown: time.Hour,
})
```

Run the package migrations to create `asaka_two_factor`. Users enable TOTP in Profile → Security,
scan the QR code and confirm a code, then save the eight single-use recovery codes.
Password resets keep 2FA enabled. If the authenticator is lost, use a recovery code;
after verifying the owner's identity, an administrator can delete that user's
`asaka_two_factor` row to allow enrollment again.
See [Sign-in protection](docs/sign-in-protection.md) for deployment limits and recovery details.

Signing out of a `WithAccounts` panel signs out only this device. Other devices’ remember cookies keep working. Profile → Security also offers “Sign out of other devices”, requiring the current password. It keeps the current session and invalidates other sessions and remember cookies. Set `Accounts.OtherDevicesAllowed func(context.Context, *U) error` to refuse this action for a shared login; its error message is shown to the user.

**Authentication events (v0.61).** `WithAccounts` dispatches Laravel for Go's auth events, so your listeners see sign-ins to the panel like any other. Laravel for Go dispatches `CredentialsValidated`, `LoggedIn`, `CurrentDeviceLoggedOut`, `PasswordResetLinkSent`, `PasswordReset`, `EmailVerified` and `OtherDevicesLoggedOut`; Asaka adds `LoginFailed` (wrong password, unknown email or wrong two-factor code), `LoginThrottled` (per-IP, per-email and account failure limits) and `Registered`. With two-factor on, `LoggedIn` fires after the code is accepted, not after the password. A listener's error or panic is reported and never blocks sign-in.

```go
laravel.Listen(func(ctx context.Context, e auth.LoginFailed[models.User]) error {
    slog.WarnContext(ctx, "panel sign-in failed", "login", e.Login)
    return nil
}),
```


## System pages

Show what the framework keeps about workflow runs, failed jobs and feature flags (v0.17+). Off by default:

```go
panel.WithSystemPages(asaka.SystemPages{
	Workflows:  true,
	FailedJobs: true,
	Features:   true,
	Authorize: func(r *web.Request, ability string) bool { // required
		return currentUser(r).IsAdmin
	},
	FeatureStore: featureStore, // optional: the same store as FEATURE_STORE, to show stored values
})
```

Each screen and button has its own ability (`system.workflows.cancel`, `system.jobs.payload`, ...). A panel with tenants must say `AcrossTenants: true`, because these pages show every tenant's data (or, for Workflows only, `TenantAttribute: "tenant"` to filter runs by an attribute). Batches and the schedule are not shown: the framework has no function to read them from a request.

## Approvals with workflows

A row action can resume a Laravel for Go workflow that waits for a decision (v0.16+):

```go
RowActions: []asaka.Action{
	asaka.ResumeAction("approve", "Approve",
		func(rec map[string]any) workflow.Token[workflows.Decision] {
			return workflows.DecisionFor(asaka.RecordInt(rec, "id"))
		},
		workflows.Approved,
	).WithTone("emerald").WithConfirm("Approve this order?").
		WithAuthorize(func(r *web.Request, rec map[string]any) bool { return canApprove(r) }),
},
```

The button appears on the record's View and Edit pages only while a run waits for that token. Pressing it checks the tenant, the record policy, `Authorize` and that the run still waits, then calls `workflow.Resume`. Wait for each token once in your workflow (or put `run.ID()` in it): with an asynchronous queue, two quick presses can deliver two values. Production needs `workflow.CreateTables` in a migration and a queue worker.

## Queued CSV import & export

Duplicate queued and background CSV exports for the same owner, tenant, resource, and query are refused with HTTP `409` while an export is running; the active export still delivers its ready notification when done. Requests with a different query are allowed, and the cache guard is released when the export finishes or fails.

Laravel for Go v0.4.0 ends a request when its body stops arriving for 60 seconds. Large CSV uploads on slow connections can be cut off. Raise the limit with `SERVER_BODY_TIMEOUT=300` (seconds), and keep nginx `client_body_timeout` in line. See [limiting connections](https://go.laravel.com/docs/deployment#limiting-connections).

By default the asynchronous CSV import and export run in a goroutine of the web process, so a restart loses them. With `WithQueuedCSV` (v0.18+) they run as jobs of the Laravel for Go queue (`asaka.import_csv`, `asaka.export_csv`):

```go
laravel.Options{
	Packages: []laravel.Package{
		asaka.Package(admin.NewPanel().WithQueuedCSV()), // Package, not Mount
	},
}
```

**What you need**

- `asaka.Package`. `Mount` alone panics, because only a package can register jobs. Use one `asaka.Package` for all panels.
- A queue worker (`queue:work`) on a real connection. On `QUEUE_CONNECTION=sync` the job runs inside the request and the request still answers `202`.
- A storage disk shared by the web servers and the workers, and private. The uploaded CSV (`asaka/imports/<id>.csv`), exports and error-row CSVs (`asaka/exports/<name>`) live there.
- `schedule:run` in cron, for the daily `asaka-csv-cleanup` that deletes files older than 7 days.

| | Goroutine (default) | Queued (`WithQueuedCSV`) |
| --- | --- | --- |
| Survives a restart or deploy | No | Yes, the job waits in the queue |
| Where the CSV and exports live | Local folder `storage/app/private/asaka-exports` | The default storage disk, `asaka/imports` and `asaka/exports` |
| Payload | In memory | Path, mapping and tenant; never the CSV text |
| Failure | Notification only | Notification, and the job fails into `failed_jobs` (retryable) |
| Retry | None | `queue:retry`; a failed import keeps its CSV, a successful one deletes it |
| Attempts and time | One, 2 minutes | One (`Tries: 1`), 2 minutes (`Timeout`) |
| Old files | Stay | Deleted after 7 days by `asaka-csv-cleanup` |
| Download route and its checks | Owner and tenant, else 404 | The same; an older local export is still served |

**Limits**

- The tenant value must be a string or an integer up to `int64` (it travels as text with its kind, so ids above 2^53 are exact). Another type makes the request fail and queues nothing.
- The job has no request. The tenant is restored for the model hooks and the unique-field checks; the logged-in user and other request context values are not.
- A job rejects a changed payload (a path that is not `asaka/imports/<32 hex>.csv`, a tenant column that is not the panel's) and fails permanently without touching storage.
- A notification that cannot be stored after the import committed is logged and is not a job error, so a retry never imports rows twice.

## Uploads on a storage disk

By default the upload route (`POST {prefix}/upload`, used by `FileUploadInput`) writes to a private, panel-scoped local folder (`storage/app/private/asaka/uploads/<panel-id>/`) on the machine that handled the request, so a second web server does not have the file. With `WithUploadDisk` (v0.19+), files go to a Laravel for Go storage disk, such as `s3`:

```go
asaka.New("Admin", "/admin").WithUploadDisk("s3") // a name from config.Filesystems.Disks
```

The file is stored at `asaka/uploads/<panel-id>/<name>` on that disk and returned as `{prefix}/uploads/<name>`. Each panel serves its own `{prefix}/uploads/{filename}` route behind its own auth guard, so a visitor who is not signed in to that panel gets neither the file nor a redirect (and files from one panel cannot be fetched through another panel's route).

| What | Served how | Why |
| --- | --- | --- |
| Images and PDF (png, jpg, jpeg, gif, webp, pdf) on a bucket (S3, Laravel Cloud) | `302` to `Disk.TemporaryURL`, valid for 5 minutes | The bytes go straight from the bucket, not through your app |
| Images and PDF on a local disk | Streamed by the app, no CSP | The framework serves a local disk's temporary URL with a `sandbox` policy, which stops a PDF from showing |
| SVG, CSV, txt, json | Streamed by the app, never redirected, with `attachment`, `Content-Security-Policy: sandbox` and `nosniff` | A bucket cannot send those headers, and an SVG served inline from a bucket could execute scripts; uploaded SVGs are also XML-sanitized |
| A bucket whose `TemporaryURL` fails | Streamed by the app, images and PDF too | There is nothing to redirect to |
| A file not found on the disk (or S3 `403` without `ListBucket`) | Falls back to `storage/app/private/asaka/uploads/<panel-id>/` | Serves files uploaded locally before switching to a disk |

- **Per-panel isolation:** Each panel mounts its own `POST {prefix}/upload` and `GET {prefix}/uploads/{filename}` routes behind its own guard and can configure its own private disk via `WithUploadDisk`.
- **The disk must be private.** A public local disk (`Public: true`, such as the default `public`) serves its files at its mount with no guard and no signature, so `asaka.Package` refuses it. Use `local` or a disk of your own with `Public: false`.
- `asaka.Package` also refuses a disk name that `config.Filesystems.Disks` does not have. With `Mount` there is no config to check, so the first upload or download fails with an error that names `WithUploadDisk`.
- The route takes a form of up to 21 MiB (a file is at most 20 MB, so Asaka's own size check answers `422`); a bigger one gets `413` from the framework, and the upload field shows "the file is too large".
- A temporary URL of a bucket lets whoever holds it fetch the file for 5 minutes.

## Sending to the bell from your notifications

Panels configured with `WithAccounts` or an enabled legacy `WithAuth` default the notification recipient to the signed-in user ID string unless `WithNotificationRecipient` overrides it. Empty-recipient broadcast rows and broadcast SSE events are excluded by default; call `WithBroadcastNotifications()` to opt in. A user's own CSV import/export completion and queued failure messages use the same recipient. Public panels retain their previous behavior. Panels with different user tables share `asaka_notifications` by plain user ID; use `WithNotificationRecipient` to prefix IDs per panel (for example, `"team:1"`) and send notifications to that same prefixed recipient. With `WithBroadcastNotifications()`, marking a broadcast row read marks it read for everyone because the row has one shared `read_at`.

If your application already notifies users with Laravel for Go `notification` (mail, SMS), add the bell as one more channel (v0.20+). `asaka.Package` registers the channel `"asaka"`; there is nothing to configure.

```go
// notifications/invoice_paid.go
func (n InvoicePaid) Messages(ctx context.Context, user *models.User) (notification.Messages, error) {
	return notification.Messages{
		Mail: mails.InvoicePaidEmail{Name: user.Name, InvoiceID: n.Invoice.ID},
		Channels: []any{
			asaka.Bell{
				Title: "Invoice paid",
				Body:  fmt.Sprintf("Invoice #%d", n.Invoice.ID),
				Tone:  "success",
				URL:   fmt.Sprintf("/admin/invoices/%d", n.Invoice.ID), // one action, labelled Label (default "Open")
			},
		},
	}, nil
}

// models/user.go: the same value as the panel's NotificationRecipient
func (u User) AsakaRecipient() string { return strconv.FormatInt(u.ID, 10) }
```

It is stored like `asaka.Notify(...).SendToDatabase(ctx, recipient)`: a row in `asaka_notifications` for that user, and a push to the bell.

- **It never goes to everyone.** In Asaka an empty recipient means "everyone". A user whose `AsakaRecipient()` is `""` gets no bell message. To notify everyone, call `asaka.Notify(...).SendToDatabase(ctx, "")` yourself.
- **Refused before it is sent** (`Bell.Validate`): a blank or over 200 character `Title`, a `Body` over 65535 bytes, a `Label` over 100 characters, text that is not UTF-8 or has a NUL, a `Tone` other than `success`, `warning`, `danger`, `info` (or empty), an `Icon` over 64 characters, and a `URL` that is not empty, a path starting with a single `/`, or `http(s)://` (at most 2048 bytes, no user name, no `.` or `..` segment). `javascript:`, `//host` and whitespace in a URL are refused, because the bell renders the URL as a link.
- **Run `laravel migrate` first.** In a transaction the table is not created for you (MySQL would commit the transaction), so the send fails until `asaka_notifications` exists. Panels without `WithAccounts` or enabled `WithAuth` need `WithNotificationRecipient` to show messages for users: `asaka:doctor` notes a panel without it.
- `Icon` is stored, but the bell does not draw it yet.
- **The live toast needs the web process.** With `notification.Send` in a request (or `QUEUE_CONNECTION=sync`) the user sees the toast at once. From a queue worker the row is stored and appears the next time the user opens the bell or changes page.
- Test it with `notificationtest.New(client)`: `sent.AssertSentTo(user, func(s notificationtest.Sent[notifications.InvoicePaid]) bool { b, ok := s.Message[asaka.Bell](); return ok && b.Tone == "success" })`.

## Models, hooks and events

`Model: asaka.Model[models.Order]()` binds a resource to a [Laravel for Go model](https://github.com/laravel/go). The table name, primary key type and timestamps are read from the struct, so `Table` can be left out (if you set it and it differs, `Register` panics). Without `Model`, a resource keeps writing with plain SQL, exactly as before.

| Panel action | With `Model` | Hook | Event |
| --- | --- | --- | --- |
| Create | `model.Create` | `Creating` | `model.Created` |
| Edit, inline edit | `model.Update` (only changed columns) | `Updating` | `model.Updated` (none when nothing changed) |
| Delete, bulk delete | `model.Delete`, one transaction for the bulk delete | `Deleting` | `model.Deleted` for each row |
| Soft delete, restore | `model.Update` on `deleted_at` | `Updating` | `model.Updated` (not `Deleted`) |
| Force delete | `model.Delete` | `Deleting` | `model.Deleted` |
| CSV import (sync and async) | `model.Create` per row | `Creating` | none by default; set `ImportDispatchesEvents: true` to dispatch `Created` |
| Drag-and-drop reordering | plain SQL | none | none |
| Relation manager create, edit, delete | `model.Create` / `Update` / `Delete` when child has a Resource or `RelationTab.Model` (with optional `_version` optimistic lock) | `Creating` / `Updating` / `Deleting` | `model.Created` / `Updated` / `Deleted` |
| `HasManySync` child rows | `model.Create` / `Update` / `Delete` (or SQL) in the parent's transaction | `Creating` / `Updating` / `Deleting` | `model.Created` / `Updated` / `Deleted` |
| Row and bulk actions | your own function | whatever it calls | whatever it calls |

- Only the columns declared in the resource's `Fields` are written, plus the tenant column. Form values are converted to the struct's field types (`date.Date`, `numeric.Decimal`, `uuid.UUID`, `db.JSON[T]`, pointers for nullable columns); a value that does not convert is a validation error on that field.
- Columns of the model that are not in `Fields` are written by `model.Create` as the struct's zero value (that is how the framework creates models). Tag columns that should keep their database default `db:",default"`, or make them pointers.
- A hook that returns an error stops the write. The panel shows the error above the form (HTTP 422), unless the error has a `StatusCode() int` method, which then decides the status.
- The tenant scope and the record lookup are one query (`model.Query[T]().WhereEq(tenantColumn, tenant).Find(ctx, id)`), so another tenant's id is a 404 on the model path too. Per-record policies run as before.
- With `EnableActivityLog`, edits, deletes and restores write the activity log in the same transaction as the change. If your `activity_logs` table has a `changes` column (text or JSON), each entry also stores the changed columns with their old and new values (`updated_at` is left out).
- Primary keys: integer keys work everywhere. UUID (`uuid.UUID`) and string keys (`db:",uuid"`, `db:",ulid"`) work across CRUD, bulk delete, soft delete, restore, cursor pagination, `ReorderColumn`, `Relations`, `HasManySyncs`, and row/bulk actions using `WithEach`, `WithRunKeys`, or `WithRunFormKeys`. On non-integer models `Register` only panics for `int64`-typed `Hooks` (`AfterCreate`, `BeforeUpdate`, `AfterUpdate`, `BeforeDelete`, `AfterDelete`) or actions using `WithRun` / `WithRunForm`.
- The key column must be named `id` (the framework's default for the `ID` field).
- `asaka:doctor` lists the resources without a `Model` as information, not as errors.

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

`Mount` panics unless the panel has `WithAccounts(...)`, `WithAuthGuard(...)` or an enabled `WithAuth(...)`. For demos and local development only, `WithoutAuth()` mounts the panel publicly (every route, including CRUD, import, bulk delete, uploads and backup, is open to anyone).

### RBAC setup: assigning roles to users

1. Enable RBAC and the built-in Access Control › Roles resource on an authenticated panel:

```go
panel := asaka.New("Admin", "/admin").
    WithAuthGuard(requireAuth).
    WithRBAC(asaka.RBACConfig{RegisterRolesResource: true})
```

`RegisterRolesResource` defaults to `false`; set it to `true` to register the Roles screen.

2. Seed the first super admin before opening the panel. Use the application's existing user ID as a string:

```go
roleID, err := asaka.EnsureRole(ctx, "super_admin", "Owner", nil)
if err != nil {
    return err
}
return asaka.AssignRole(ctx, fmt.Sprint(user.ID), roleID)
```

Without an initial role assignment, all users receive 403 responses for resource access.

3. Add the built-in Roles relation tab to the application's User resource:

```go
panel.Register(&asaka.Resource{
    Slug: "users", Table: "users", Label: "Users", SingularLabel: "User",
    Columns: []asaka.Column{
        asaka.TextColumn("name", "Name"),
        asaka.TextColumn("email", "Email"),
    },
    HasViewPage: true,
    Relations: []asaka.RelationTab{asaka.UserRolesTab()},
})
```

The Roles tab on user detail and edit screens lists, attaches, and detaches roles. Assignment user IDs are stored as strings, including when the users table uses integer IDs.

4. The parent resource's permissions, record policies, and tenant scope still apply. Listing assignments requires parent view access. Attaching and detaching also require parent update access and either the configured super admin role or an explicit `"roles": {"update": true}` grant (`"roles": {"*": true}` also grants update). Resource `"*"` grants do not authorize role management. Attachable options require parent view access and the same role management permission. Only super admins may attach or detach the configured super admin role; other role managers never see it in attachable options. The final super admin assignment cannot be removed (422). When `RegisterRolesResource` is enabled, the configured super admin role cannot be deleted and its role key cannot be changed (422); its label and permissions remain editable. `SuperAdminRole` defaults to `"super_admin"`.

A resource using `UserRolesTab()` requires `WithRBAC`; both `Mount` and `asaka.Package` reject a panel missing it at startup.

Treat a role with `"roles": {"update": true}` as an administrator: it can assign any role except super_admin to anyone and change role permissions.

## Editing permissions with the matrix

The built-in Roles form uses `PermissionMatrixInput(name, label string)` (default `{}`) to render a checkbox table of every resource on the current panel, grouped by navigation group. The table has five columns: **View** (`view`), **Create** (`create`), **Update** (`update`), **Delete** (`delete`), and **All (\*)** (`*`).

- **Wildcard row and inheritance:** The first row, **All resources (\*)**, excludes the `roles` resource. Cells inherited from a wildcard are checked and disabled.
- **Table / JSON toggle:** Switches between the checkbox table and raw JSON editing using the same JSON object string.
- **Saving and cross-panel slugs:** Only `true` grants are saved. Unknown resource slugs from other panels are retained unless edited.
- **System pages:** When `WithSystemPages` is on, Workflows, Failed jobs and Feature flags get their own rows under System, with their extra abilities (`cancel`, `retry`, `forget`, `payload`, `update`) as checkboxes. The All resources row does not cover them, matching the server.
- **Validation and storage:** The server accepts only `view`, `create`, `update`, `delete`, and `*` as ability keys (plus the system page abilities on `system.*` slugs) and rejects unknown ability keys. Unknown resource slugs are allowed so roles can be shared across panels. Empty input is normalized to `{}`. Database storage in `permissions_json` is unchanged.

## Using your app's policies

If your application already has `auth.Ability` policies for a model (the ones you call with `auth.Can` in handlers), use them as the Policy of the Resource (v0.21+) instead of writing the rule again over a `map[string]any`:

```go
&asaka.Resource{
	Slug:  "orders",
	Model: asaka.Model[models.Order](),
	Policy: asaka.ModelPolicy(asaka.Abilities[models.Order, models.User]{
		ViewAny: policies.ViewAnyOrder, // func() auth.Ability[models.User]
		View:    policies.ViewOrder,    // func(*models.Order) auth.Ability[models.User]
		Create:  policies.CreateOrder,
		Update:  policies.UpdateOrder,
		Delete:  policies.DeleteOrder,
	}),
}
```

| `Abilities` field | `Policy` field | Asked for |
| --- | --- | --- |
| `ViewAny` | `CanView` | the list, exports, every page of the Resource |
| `View` | `CanViewRecord` | the view page and PDF of a record, `can_view` of a row |
| `Create` | `CanCreate` | the create page, create, CSV import |
| `Update` | `CanUpdateRecord` | the edit page, update, inline edit, restore, `can_update` of a row |
| `Delete` | `CanDeleteRecord` | delete, bulk delete, permanent delete, `can_delete` of a row |

- A `nil` field allows the action. `ModelPolicy` returns a plain `Policy`, so you can still set the other fields of it, and the roles of `WithRBAC` and an Action's `Authorize` still have to allow too.
- **The panel reads every column of the model** for the rows it asks about (list, view, edit, delete, bulk delete, restore), builds the `*models.Order` once per row from the values as the database returned them (JSON, bytes, times with their zone and `""` are exact; an encrypted column is decrypted), without another query, and removes those columns before it sends the row or gives it to an Action's callbacks. So `policies.UpdateOrder` can read `order.UserID` although the table does not show it.
- **Everything but an allow denies.** A denial, an error from `auth.Can` that is not a denial (it is logged), a panic in an ability (logged), a row that cannot be turned into a model, and a guest (an `auth.Ability` never runs for a visitor who is not logged in, so a `WithoutAuth()` panel with no `auth.Session` denies all).
- A bulk delete, a row or bulk Action, or a reorder that includes one row the policy refuses is refused as a whole (`403`), and nothing is changed. A relation manager follows its parent: `View` for reading, `Update` for writing; since v0.26 a write to a table that is also a Resource of the panel needs that Resource's policy too. An ability that denies with `auth.DenyAsNotFound()` answers `404` on the record's pages.
- **`View` does not filter the list.** It guards the view page, the record's PDF and, since v0.26, the rows Cmd+K shows. To hide rows from the list, the counts and the exports, give the policy a `Scope` (v0.26, [below](#who-sees-which-rows-and-fields)).
- **Use the framework's auth.** `ModelPolicy` runs `auth.Can`, which sees the users of `auth.Session` (or a request guard), not the ones of Asaka's own `WithAuth(...)`: such a panel is refused at startup (`Mount` panics, `asaka.Package` errors). Use `WithAccounts` or `WithAuthGuard` with `auth.Session`.
- To decide for guests, as a public demo does, write the abilities as `auth.GuestAbility` and use `asaka.GuestAbilities[models.Order, models.User]` (the same fields). A Resource uses one of the two types; to put an `Ability` among them, wrap it in a function that returns `auth.Allow(false)` for a `nil` user and calls it otherwise.
- The Resource must have `Model: asaka.Model[T]()` of the same `T`. `Mount` panics and `asaka.Package` stops the application for a `ModelPolicy` with no `Model` or with another one.
- An ability that queries the database runs once per row of the list.
- Test it as your own handlers: `client.ActingAs(&user).Get("/admin/orders")`.

## Cmd+K through your search engine

Cmd+K (v0.22+) matches the `Searchable` columns of each Resource with `ILIKE`, which cannot use an index and ranks nothing (newest first). If your application already makes the model searchable with the framework's `search` package, let Cmd+K use it, with the engine's ranking and, on an engine that keeps an index, its speed:

```go
&asaka.Resource{
	Slug:         "orders",
	Model:        asaka.Model[models.Order](),
	GlobalSearch: asaka.SearchEngine, // the default is asaka.SearchColumns
}
```

It needs the same things as `search.Query[models.Order](q)` in your own handlers: `search` tags on the model (`search:"text,weight=3"`), the model in `Searchable` of `bootstrap/app.go`, and the engine you chose with `SEARCH_ENGINE` (`database`, the default, runs on PostgreSQL, MySQL, MariaDB and SQLite, but it also scans the table with `LIKE` unless a field is `fulltext`, and ignores `weight`; Meilisearch, Typesense and Turbopuffer keep an index that you create with `search:index`).

- **Asaka's SQL has the last word.** The engine only returns keys (`search.Query[T](q)` with `Limit(20)`, best match first). Asaka reads those rows again with its own query: `id IN (...)`, the tenant and the soft delete filter, as the list does, and shows the first 5 in the engine's order. A stale index, or an engine that ignores a filter, cannot show another tenant's row or a deleted one. `Policy.CanView` still decides if the Resource is searched at all.
- **A tenant-scoped panel needs a filterable tenant column.** The engine is asked `WhereEq(tenantColumn, tenant)`, so the top 20 are the tenant's own. The model's tenant field needs `search:"filterable"`; without it, `Mount` panics and `asaka.Package` stops the application (it also does for `SearchEngine` with no `Model`). A Resource with `SkipTenant` is not asked to filter.
- **If the engine fails** (Meilisearch is down, the model is not in `Searchable`, the tenant cannot be given to the engine, it takes more than 2 seconds), or if none of the 20 keys is a row that can be shown (a stale index whose top keys are deleted rows), that Resource is searched with its columns as before, and the rest of Cmd+K is not stopped. The error is logged once per Resource and process, not on every keystroke. An engine that finds nothing shows nothing, and so does `SEARCH_ENGINE=discard`, which finds nothing and has no fallback.
- **What the engine does not know, Cmd+K does not find.** A row that `SearchIndexed` leaves out (drafts) is not found, and neither is a relation's label (a column that shows the customer's name is not searched, as it is with `SearchColumns`). For a Resource with `SoftDeletes`, have `SearchIndexed` return `q.WhereNull("deleted_at")`, so that deleted rows do not fill the 20 keys.
- **The tenant is given in the type of its field.** The tenant of `WithTenancy` is a string; the engine is asked for the field's type (an `int64` column gets an `int64`), and a tenant that does not fit makes that Resource fall back. A model with a `SearchDocument` takes its tags (and its `filterable` tenant) from the document struct.
- Only Cmd+K changes. The search box of a list, the exports and `SearchColumns` Resources work as before. Rows that your app writes outside the model (raw SQL, a muted import) are not in a dedicated engine's index until you `search:import`; the `database` engine always sees the table.
- Test it with the `database` engine, as the framework's testing guide says.

## Bulk actions: selecting everything and per-record results

Since v0.24 a list can select every row that it matches, and a bulk delete or action says what happened to each row.

- **Select all N matching.** Select the rows of the page and a link offers "Select all N matching" (N is the server's count). The request then does not carry ids: it carries `{"selection":{"mode":"all","query":{...},"except":[...]}}`, and the server reads the rows again with the list's own filters (tenant, soft deletes, filters, tab, search). A row unchecked after that goes into `except`. The picked-rows form is `{"selection":{"mode":"ids","ids":[...]}}`; the older `{"ids":[...]}` still works. The body cannot widen the selection: the tenant and the soft delete rule are not read from it. Ids may be numbers or strings (a uuid key).
- **A limit.** At most 10,000 rows per run; `panel.WithBulkLimit(n)` or `Resource.BulkLimit` changes it. More is a 422 and nothing runs.
- **What happened to each row.** Each row is `done`, `rejected` (the policy, `Action.Authorize` or `asaka.Reject` refused it), `failed` or `skipped` (not found, or not run). After the run the list shows a banner with the counts and the first 100 refused or failed rows with their reason. A reason is the text of `auth.Deny("...")` from your `ModelPolicy` ability, or "You do not have permission."
- **`Run` and bulk delete stay all-or-nothing.** If one selected row is refused, nothing is changed; the banner names the row and offers "Continue without the refused rows", which sends the request again with those rows in `except`. The response is a redirect with the result (it used to be 403).
- **`WithEach` goes row by row.** A refused row is skipped and the rest go on:

```go
asaka.NewAction("confirm_sla", "Check SLA").WithEach(
	func(ctx context.Context, rec map[string]any, data map[string]any) error {
		if rec["status"] == "shipped" {
			return asaka.Reject("Already shipped") // rejected: shown with this reason
		}
		return db.Transaction(ctx, func(ctx context.Context) error { // the transaction is yours
			_, err := db.Table("orders").WhereEq("id", rec["id"]).Update(ctx, db.Values{"sla_checked": true})
			return err // any other error: failed ("failed" on screen, the error in the log)
		})
	},
).StopOnFailure() // optional: skip the rows after the first failure
```

- The rows of the result are kept in your application's cache (`go.laravel.com/cache`, `CACHE_STORE`) for 15 minutes, tied to the session (the session cookie cannot hold them). With the `discard` store, or a `memory` store that another instance does not share, the banner shows the counts only and says that the list of rows is gone, and "Continue without the refused rows" is not offered. The button is also not offered after a full reload (the request it resends is kept in memory, never in storage) or when more than 1,000 rows were refused.
- `Action.WithBulkLimit(n)` gives one action its own limit (a read-only action may take 10,000 while bulk delete keeps the Resource's smaller one).
- If more rows match than the list showed when you selected them, the server answers 409 ("The list changed since you selected it; review and try again") and runs nothing.
- A row of another tenant, a missing row and a row that an ability hides with `auth.DenyAsNotFound()` are "skipped: not found" and the other rows still run, so the result does not say that they exist; a row that is soft deleted already is "skipped: already deleted". A header action takes no selection.
- A bulk run reads and checks the rows 500 at a time (10,000 rows are about 21 `SELECT`s).

## Do not overwrite with stale data

Since v0.25 the edit page hands out the version of the record (`recordVersion`, a hash of the whole row) and the form sends it back with the save. If someone else saved the record in between, the save is refused with `409`, nothing is written (no hook, no event, no activity entry), and the screen keeps your input:

- The banner says what changed (the fields and their current values, never a password or a hidden field) and offers "Reload (discard my changes)" and "Save mine anyway" (it saves again with the new version).
- An inline edit of a cell sends the value that the cell showed (`expected`); if the stored value is another, the cell goes back to the current value with a message.
- The edit page of a record that another person saves while you have it open shows "Someone else saved this record." with "Reload their changes" and "Keep editing". It rides the notifications stream (`?watch=<resource>/<id>`, one connection per tab); a watch that is not allowed is ignored, and only people who can edit the record, in its tenant, receive the event. It works inside one server process; the 409 works across servers.
- The compare and the write are one transaction with the row locked (`FOR UPDATE`; SQLite's driver already opens every transaction with `BEGIN IMMEDIATE`), so two saves at the same moment never both succeed: one is a 409.
- A body without `_version` (your own forms, scripts, the old API) saves as before. `Resource.LastWriteWins: true` turns the check off for a Resource.
- `BeforeUpdate` can run for a save that a concurrent save refuses at the last moment: keep side effects out of it (`AfterUpdate` runs only after the write).
- The version is an HMAC of the row with `APP_KEY` (changing the key refuses the forms that are open once). On the table path it is made from the list's own read, so a timestamp counts to the second; a Model Resource has the model's precision.
- Bulk, row and header actions carry no version: the server reads the rows again and decides on the current state.
- The create and edit forms ask before you leave with unsaved changes (links, visits, reloading and closing the tab).

```go
&asaka.Resource{Slug: "notes", Table: "notes", LastWriteWins: true /* the last save wins, as before v0.25 */}
```

## Who sees which rows and fields

Since v0.26 the rows a user may read are decided once, in the query, and the fields a user may read or change are decided once, on the Resource, and every way out of the panel follows them.

**Rows: a policy scope.** Give `Abilities` (or `GuestAbilities`) a `Scope`, written as a scope of your model:

```go
Policy: asaka.ModelPolicy(asaka.Abilities[models.Order, models.User]{
	ViewAny: policies.ViewAnyOrder,
	Update:  policies.UpdateOrder,
	Scope: func(ctx context.Context, u *models.User, q *model.Builder[models.Order]) *model.Builder[models.Order] {
		if u.IsManager {
			return q
		}
		return q.WhereEq("owner_id", u.ID)
	},
}),
```

- It applies to the list and its counts, summaries and groups, tab and navigation counts, bulk selections (picked ids and "select all"), Cmd+K (columns and search engine), CSV (also queued) and PDF exports, the view, edit and PDF of one record, relation lists, the options of selects and relation pickers (the scope of the Resource that owns the options' table), attach, and backup.
- It applies to writes too: update, inline edit, delete, bulk delete, restore, permanent delete, reorder and relation writes. A record outside the scope is a `404`, so it cannot be changed, and the answer does not say it exists.
- It does not apply to creating (nothing is read) or to the unique check of a field (a value taken by a row outside the scope is still taken; leaving it out would make the database refuse the insert instead).
- A visitor who is not logged in sees no rows with `Abilities`; `GuestAbilities` calls the scope with a `nil` user. A scope that panics or returns `nil` shows no rows (it is logged).
- Asaka turns the scope into SQL with the framework's `ToSQL` and adds `"id" IN (SELECT "id" FROM (...))`, so `WhereHas`, joins and raw clauses work. A queued CSV export carries that SQL and its values in the job: a value of a type it cannot carry (other than numbers, text, booleans, times, bytes and `nil`) refuses the export with a message instead of exporting without the scope.
- A `belongs_to` value that a save sets or changes must be a row the user may see in the target Resource (its tenant and scope), or the save is a `422`; the label of a row outside it is not shown, searched or sorted on. A target in the trash still counts and still shows its label.
- When several Resources share a table, their scopes are all applied (options, attach, backup). Pick the one a relation tab writes through with `RelationTab.Resource`.

**Fields: `VisibleFor` and `EditableFor`.**

```go
asaka.MoneyColumn("cost", "Cost").VisibleFor(asaka.Allows(policies.ViewOrderCost)),
asaka.NumberInput("cost", "Cost").VisibleFor(asaka.Allows(policies.ViewOrderCost)).EditableFor(asaka.Allows(policies.EditOrderCost)),
```

- A field hidden from a user is in no exit: the list (column, values, summaries), the view page, the forms, CSV, PDF, Cmd+K, bulk results, the `409` of a stale save, `/live` updates, relation tabs and backup. Searching, sorting, filtering and grouping by it are ignored, so its value cannot be guessed from an order or a count. A name hidden on the column, the field or the infolist entry is hidden on all three. The version of a stale check leaves hidden columns out.
- A field the user may not edit is shown read only. A save that changes it is a `422` on that field ("You may not change this field."); a save that leaves it out or sends the same value goes through. On create, any value is a `422` (an empty value or the field's default counts as not sent). An inline edit is a `403`. A CSV import that maps such a column is refused before any row is written; a hidden column is treated as a column that does not exist.
- Cmd+K does not ask the search engine for a Resource when the user may not see a field that the engine indexes as text; it searches the visible columns instead, so the engine cannot tell whether a hidden field holds a word.
- `asaka.Allows` turns an `auth.Ability` of your app into the check; any `func(*web.Request) bool` works too.

**Tenants fail closed.** With `WithTenancy` or `WithTenantScope`, a request whose tenant is not known reads no rows and may not write (`403`), where before v0.26 it saw every tenant. `WithTenancy` picks the first of `ListTenants` for a session that has none, and checks once per request that the session's tenant is still in the list. A resolver that means "every tenant" returns `asaka.AllTenants`.

**Writes and your application's rules.** Every way the panel writes, and what runs on it:

| Write | Model hooks and events | Policy | Tenant and scope | Stale check | Activity |
| --- | --- | --- | --- | --- | --- |
| Create | `Creating`/`Created`, `BeforeCreate`/`AfterCreate` | `Create` | tenant set | — | yes |
| Replicate (v0.27) | as a create | `Create`, and the source row must be readable | tenant set | — | yes, names the source |
| Update, inline edit | `Updating`/`Updated`, `BeforeUpdate`/`AfterUpdate` | `Update` of the row | both | yes | yes |
| Save one section (v0.27) | as an update, with the section's fields only | `Update` of the row | both | yes, on the whole row | yes |
| Delete, bulk delete | `Deleting`/`Deleted` (soft delete: `Deleting`, then `Updating`/`Updated`) and `BeforeDelete`/`AfterDelete` | `Delete` of each row | both | — | yes |
| Restore | `Updating`/`Updated` | `Update` of the row | both | — | yes |
| Permanent delete (only a row in the trash) | `Deleting`/`Deleted`, `BeforeDelete`/`AfterDelete` | `Delete` of the row | both | — | yes |
| Reorder | — | `Update` of each row | both | — | yes |
| Relation tab: create, update, delete, dissociate | the child Resource's, when its table is a Resource | the tab's `Can*`, the parent's `Update` and the child Resource's policy | the child's | — | yes |
| Attach, detach | — | the tab's `CanAttach`/`CanDetach` and the parent's `Update` | the attached row must be visible | — | yes |
| Create an option from a select | the target Resource's | `Create` of the target, and `Create` or `Update` of the form's screen | the target's | — | yes |
| CSV import (sync and queued) | `Creating`/`Created`; events muted unless `ImportDispatchesEvents` | `Create` | tenant set | — | yes |
| Actions | your code | `Update` of each row and the action's `Authorize` | both | — | yes |

- Without a `Model` the same paths write with SQL and run the Resource's `Hooks`; the framework's model hooks and events need a `Model`.
- The framework has no soft delete: a soft delete is an update of `deleted_at`, so Asaka calls the model's `Deleting(ctx)` first (an error refuses it), and the framework then runs `Updating`/`Updated`. `Deleted` is not dispatched.
- `activity_logs.changes` keeps every changed column, hidden ones too; Asaka does not show it, so filter it if your app does.
- Asaka has no nested resources: a relation tab is a tab of the parent's page. If its child table is also a Resource, that Resource lists its rows without a parent, as any Resource does.
- A relation tab of `has_many` can now unlink a child without deleting it: `CanDissociate` sets the foreign key to `NULL` (the model's field must be nullable, or startup fails). Delete and dissociate are separate permissions.

## Replicate a record

Give a Resource `Replicate` and its rows (and the View and Edit pages) get a "Replicate" action. It opens the create page filled with the values of the row; the user changes what they want and saves. The save is the ordinary create (the policy, hooks, events, `belongs_to` checks, tenant and unique checks), so nothing is written behind the user's back and a unique field such as an order number stops the save until it is changed.

```go
&asaka.Resource{
	Slug: "orders", Model: asaka.Model[models.Order](),
	Replicate: &asaka.Replication{
		Exclude: []string{"paid_at"},                       // not copied
		Mutate: func(ctx context.Context, v map[string]any) { // change what the form starts with
			v["status"] = "draft"
			v["number"] = ""
		},
		Relations: func(ctx context.Context, from, to any) error { // copy the lines
			return copyLines(ctx, from.(int64), to.(int64))
		},
	},
	RowActions: []asaka.Action{asaka.ReplicateAction()}, // optional: choose where it stands
}
```

- The action is shown to a user who may create and may read the row (tenant, scope and `View`). The create page (`GET /orders/create?replicate=12`) asks again: a row that is missing or outside the tenant or scope is a `404`, one that `View` refuses is a `403` (or a `404` for `auth.DenyAsNotFound()`), and a user who may not create gets `403`.
- Only fields the user may see **and** edit are copied. The key, the timestamps, the tenant column, `Exclude`, fields hidden by `VisibleFor`, not editable ones (`EditableFor`), password fields and `SkipSave` fields are not. `Mutate` runs after that, and sees only what was copied.
- The form sends `_replicate_of`; the server reads the source again (a source the user may not read is a `403` and nothing is created), creates the row, and calls `Relations(ctx, fromKey, newKey)` **in the same transaction**: an error saves neither the row nor the lines (the message is shown on the form). The activity entry says "Created Order #5 (Replicated from #12)".
- `Relations` gets the keys as the Resource has them (`int64` for a Resource without a `Model`, the model's key type otherwise).
- A Resource that places `ReplicateAction()` without `Replicate` stops the application at startup.
- An app that copied Asaka's pages (`asaka install`) needs the new `ResourceCreate.tsx` (it starts the form from the `initial_values` prop, shows "Copy of Order #12" and sends `_replicate_of`).

## Totals and groups cover every matching row

- The row under the table is the total of **every row that matches** the search, filters and tab, not of the page. It says so: "Total of 1,996 matching" (with cursor pagination, "Total of all matching").
- With `?group=column`, each group's header shows "12 on this page · 1,996 in all" and the group's aggregates of the columns that have `SummarizeSum`/`Avg`/`Count`/`Range`. They come from one `GROUP BY` query over the same rows as the list (tenant, scope, search, filters, tab, trash), only for the groups that are on the page, and are sent as the `group_summaries` prop: `{"<group key>": {"count": 1996, "values": {"amount": 300}, "ranges": {"qty": {"min": 1, "max": 9}}}}`. A group with no value (`NULL` or `""`) has the key `__empty__`. A column the user may not see (`VisibleFor`) is in neither the footer nor a group, and cannot be grouped on. The cursor list has no grouping.
- The range of a column is still the text in `summaries` (`"1 – 9"`); the new `summary_details` prop has the numbers (`{"qty": {"min": 1, "max": 9}}`) and the bundled page writes them in the language of the page. A page of your own can keep reading `summaries`.

## Save one section

A `Section` of a form can have its own save button, on the edit page (the create page ignores it):

```go
FormSchema: asaka.Schema(
	asaka.Section("Details", asaka.TextInput("title", "Title").Node()),
	asaka.Section("Pricing", asaka.NumberInput("price", "Price").Node()).WithSaveButton(), // key "pricing"
	asaka.Section("Shipping", asaka.TextInput("carrier", "Carrier").Node()).WithSaveButton().WithKey("ship"),
)
```

- The button sends only that section's fields with `_section: "<key>"` and the usual `_version`/`_original` to the ordinary update. The key is the label as a slug unless `WithKey` sets one; two sections with a save button in one form may not share a key (startup fails).
- The server validates and writes **only** the fields of the section; other submitted fields are ignored and other columns are untouched. Everything else is as a full save: `Update` of the row, scope and tenant, not editable fields (`422`), `belongs_to` and unique checks (for those fields), `BeforeUpdate` (its payload has only the section's fields), model hooks and events, the activity entry, and the stale check on the **whole row**: a change anywhere since the form opened is a `409` with the usual body, even when it is in another section.
- A section save writes only the section's fields: a value that `BeforeUpdate` returns for another column is not written (a full save writes it).
- The answer is JSON, not a redirect: `{"version": "<new version>", "values": {"price": 120}, "record": {...}}`. `values` holds the section's fields as the edit page shows them (passwords and hidden-type fields are left out); `record` holds every field the user may see, as the edit page props do (a field hidden with `VisibleFor` is never in it). The page adopts the new version, the saved values, and the stored values of every field the user has not edited (so a value changed by another save or a hook outside the section is not written back by the next full save). It keeps what was typed in the other sections (the unsaved-changes warning stays for them) and shows a toast; if a field that the user edited outside the section was also changed in the database, the page keeps the old version, so the next full save gets the `409` and its stale banner. When the save moved the row out of the user's Scope (a `ModelPolicy` `Scope`), the row is saved all the same: the answer is `200` with `{"version": "", "values": {}, "record": null, "out_of_scope": true}`, a flash message is set, and the page goes back to the list. On `409` it shows the stale banner (its "Save mine anyway" saves the section again); on `422` it shows the field errors.
- An unknown key, a section without the button, or a section that VisibleFor emptied is a `422`.
- Conditions (`RequiredWhen`, `VisibleWhen`) are evaluated on the page and, since v0.37, on the server against the submitted values: a field the condition makes required must be filled, and a field `VisibleWhen` hides is not required. A section save applies them exactly as a full save does.

## Languages, number and date formats

The bundled UI shows English and Japanese (and Arabic, right to left) out of the box, and any other language you give it with `WithTranslations`. Set the default and the list the switcher offers:

```go
panel.WithLocale("ja").WithAvailableLocales("ja", "en", "ar")
panel.WithLabelTranslations("ja", map[string]string{"Orders": "受注一覧", "Order": "受注"}) // your resource, column and field labels
panel.WithTranslations("ja", map[string]string{"flashCreated": "{label}を登録しました。"})   // Asaka's own words, on the screen and on the server
```

- **The server knows the language on screen.** The UI writes an `asaka_lang` cookie (path = the panel prefix, `SameSite=Lax`, one year) when it loads and when the language changes. `asaka.Locale(ctx)` returns the cookie's value when it is one of the panel's locales (`WithAvailableLocales`, or the defaults plus every language with a translation), and the panel's default otherwise. It works for the `*web.Request` that an action, a Stat or a custom page gets, and for any context made from it; anywhere else it returns `"en"`. Use it to write your own flash or Stat value:

  ```go
  Run: func(ctx context.Context, ids []int64) (string, error) {
      if asaka.Locale(ctx) == "ja" {
          return "請求書を送りました。", nil
      }
      return "Invoices sent.", nil
  },
  ```

  The browser writes the cookie, so `EncryptCookies` discards it; Asaka reads the raw `Cookie` header and you do not need `Except: []string{"asaka_lang"}`.
  The very first page a browser opens is answered before the cookie exists, so a text the server writes on that page (a Stat value, a flash) is in the panel's default language; from the next request on it follows the switcher.
- **Asaka's server texts are translated** into English, Japanese and Arabic: the flashes and notifications of create, update, delete, restore, actions, bulk runs and imports; validation messages (the field's label goes through `WithLabelTranslations`); the `409` and `422` texts; bulk reasons (their `code` stays); the bell notifications of CSV import and export; the system pages; sign in, register and profile; and the PDF (headings, "Generated ...", "Page n / m", "N records", the truncated note, Yes/No and the date format). `WithTranslations` overrides any of them on the server with the same map the screen reads. The keys are camelCase (`flashCreated`, `stale`, `valRequired`, `bulkLimit`, `pdfFooter`, ...; see `asaka/i18n_messages.go`), and `{label}`, `{id}` and the like are replaced. The order of lookup is your map for the language, Asaka's text for it, your English map, Asaka's English. A language with a region (`ja-JP`) is read as itself, then as its base language (`ja`), before English. The server and the screen read one table, so a key that both use means the same on both; where the server's text needs a count the key is its own: the server's bulk summary uses `bulkDoneCount`, `bulkFailedCount` and `bulkSkippedCount`, and its queued import and export flashes use `importQueuedFlash` and `exportQueuedFlash` (v0.27.0; `bulkDone`, `bulkFailed`, `bulkSkipped`, `importQueued` and `exportQueued` are the screen's words only, so an override written for the server under the old names has to move).
- **Queued CSV jobs** write their notification in the language on screen when the work was queued (`ImportCSV.Locale`, `ExportCSV.Locale`). A job queued by an earlier version has none and uses the panel's default.
- **PDF fonts.** The built-in PDF fonts hold no Japanese or Arabic. Without `WithPDFFont` (or `WithPDFFontFile`) a report in such a language keeps its fixed texts in English; with a font they are translated. Arabic, Hebrew, Persian and Urdu keep them in English even with a font: the PDF writer does no shaping or bidi, so right-to-left text would be unjoined and reversed. (Your own data is printed as it is.)
- **The activity log stays English.** Its `summary` is written into the database when the action happens ("Updated Order #12"), so it does not follow the reader's language.
- **Numbers, money and dates are written by the browser** with `Intl`, in the language of the page (`useFormat()` in `lib/format.ts`). A money column shows USD unless you say otherwise:

  ```go
  asaka.MoneyColumn("amount", "Amount").WithCurrency("JPY")  // ¥12,345; EUR gives €12,345 in English
  ```

  A date column that holds `2026-12-06` is a calendar date and is never moved by a time zone; a date and time is shown in the browser's time zone with the zone named. `Column.Prefix` and `Suffix`, when set, replace the currency symbol as before. The server sends the times of the system pages and the bell as RFC 3339 (`2026-12-06T09:30:00Z`) and the page shows them in the visitor's time zone; the table's own date columns come back as they are in the database.
- Generic live search placeholders and resource search hints no longer refer to demo counts or orders.
- **Your own labels** (infolist entries, sections and tabs, widget headings, Stat labels and descriptions, action labels, relation tabs, notification titles) go through `WithLabelTranslations`; a label with no translation is shown as written. The library keeps only the words Asaka itself writes; your Orders and Customers are yours to translate.

## Serving Asaka's own UI (no Node)

By default, `asaka install` configures the zero-Node **bundled UI** path (`WithBundledUI()`), writes the version-matched `.agents/skills/asaka/SKILL.md`, and copies no React/TypeScript files into `resources/js/`. (Pass `asaka install --publish-ui` if you want to copy Asaka's 20 Core React/TypeScript files into `resources/js/` and build them with your own Vite; running `asaka install --force` in an app that already copied `resources/js/pages/Admin/Dashboard.tsx` continues updating those copied files.) With `WithBundledUI()`, the panel serves its screens from the bundle inside Asaka (`/vendor/asaka/asaka.js` and `asaka.css`, built from `asaka/stubs`), so an upgrade is `go get` and the application needs no Node for Asaka's screens:

```go
asaka.Package(admin.NewPanel().WithBundledUI())
```

Nothing is copied, `npm run build` is not needed for the panel, and the panel does not load your `/build/` assets. A panel without `WithBundledUI` works as before.

**Your own fields, widgets and pages.** `asaka install --extensions` writes `vite.asaka.ts` and `resources/js/asaka-extensions.ts` (and copies no UI files). Add the plugin and the entry to `vite.config.ts` (`plugins: [asaka(), ...]`, and `resources/js/asaka-extensions.ts` in the `input` of the laravel plugin), then:

```go
admin.NewPanel().WithBundledUI(asaka.UIExtensions("resources/js/asaka-extensions.ts"))
```

The page loads Asaka's bundle first (it sets `window.Asaka`), then your entry, then a small script that starts Asaka, so every registration is done before the first render (the bundle never starts by itself when you declare extensions). In the entry call `Asaka.registerAsakaField`, `registerAsakaWidget` and `registerAsakaPage(name, component)`. `react`, `react-dom`, `react/jsx-runtime` and `@inertiajs/react` come from `window.Asaka` (the plugin redirects them for the entry and for every file it imports, also lazily or from `node_modules`), so there is one React on the page and hooks work in any file of your extension. If you register after an `await`, pass the promise to `Asaka.ready(...)`. The entry is looked up in your Vite manifest at startup: outside debug mode an entry that a manifest lacks stops the application with an error naming it; with no build at all it only logs a warning, and the panel loads no extension until you build.

**Your Inertia settings.** The panel runs an `inertia.Middleware` of its own: it removes the one of your application from the panel's routes (a middleware in `m.Global` cannot be removed, and the panel's then runs inside it). The framework offers no way to read your middleware's state, so hand it over:

```go
admin.NewPanel().WithBundledUI(asaka.UIInertia(inertia.Middleware{
	Share:          share,   // your shared props reach Asaka's pages
	Version:        version, // optional: your own version function
	EncryptHistory: true,
}))
```

Asaka copies your value (`Share`, `EncryptHistory`, `PreserveBigIntegers`, `AllErrors`, `RootID`, ...) and sets its own `RootView`, `ErrorPage` (Asaka's error page, in English, Japanese and Arabic) and `Version`: your `Version` function, or the hash of your Vite manifest, followed by the hash of Asaka's bundle, so a `go get` that brings a new bundle makes open pages reload (no 409 loop, and no stale bundle). Without `UIInertia` the defaults apply and your `Share` props do not reach Asaka's pages. The pages are not server-side rendered. The scripts and styles carry your CSP nonce (`cspNonce`).


**What you lose.**
- **Editing Asaka's page files.** They are inside the module. To change one, use `asaka install --publish-ui` (copy the files into `resources/js/`, build them with your Vite).
- **Tailwind classes of your own in extensions.** Asaka's CSS holds only the classes its pages use, so a new class in your extension has no style. Style extensions with a CSS file of your own (imported from the extension entry).
- **Colors.** Asaka's CSS reads the Tailwind palette through CSS variables, so you can override them from your own CSS (imported by your extension entry): `--color-slate-50`..`950`, `--color-cyan-50`..`950` (the default accent), `--color-emerald-*`, `--color-rose-*`, `--color-amber-*`, `--color-sky-*` (all `50`..`950`), `--color-indigo-` and `--color-violet-` (`300`, `500`, `600`, `700`), `--color-gray-` (`50`, `200`, `300`, `400`, `700`, `900`), `--color-white`, `--color-black`, and `--font-sans`. A color that the bundle does not use is not in its CSS: a new color you add to your own `@theme` does not reach Asaka's pages.
- **Translations added to your own `resources/js/lib/i18n.ts`.** The bundle has Asaka's own en, ja and ar messages only. Translate your resource, column, field and group labels from Go with `panel.WithLabelTranslations("ja", map[string]string{...})`, and give each Resource a `Group` (an empty one shows as General).
- **Hot reload of Asaka's pages.** Only your extension entry reloads in development.
- **Your own root view and `ErrorPage`.** The panel uses Asaka's (`resources/views/vendor/asaka/root.html` overrides the root view).

**Behind a proxy that terminates TLS** (nginx, a load balancer), list it in `m.TrustedProxies` (Laravel for Go's *Trusting proxies*). The panel links `/vendor/asaka/asaka.js` with an absolute URL built from the request, so without it the page asks for `http://…` and an HTTPS browser blocks the bundle. Login throttling also requires trusted proxies in `m.TrustedProxies` behind nginx or a load balancer: without them, all users can share the proxy IP (`127.0.0.1`), so 60 attempts per client network per minute can block everyone. Once forwarded hosts are trusted, also list every host the binary serves in `middleware.TrustHosts`.

The bundle is 662 kB of JavaScript (178 kB gzip) and 81 kB of CSS (12.5 kB gzip), about 0.73 MB embedded in every binary that lists `WithBundledUI` (the files are embedded in the module either way). To replace a file of the bundle, put your copy in `public/vendor/asaka/`: it overrides the embedded file and survives `go get` upgrades (so check it after one: it also hides the new bundle's file). To change the root view, `resources/views/vendor/asaka/root.html`. Maintainers: `cd asaka/ui && npm ci && npm run build:asaka-ui` (or `npm --prefix asaka/ui run build:asaka-ui`), then commit `asaka/ui/dist` (a Go test fails when it is older than `asaka/stubs`).

## Prerequisites

- **Go 1.27+**
- **Node.js 22+**
- **PostgreSQL**, **MySQL 8.4** or **SQLite** (see [Status](#status-and-tested-databases))

## Quick Start

### A. Add to an existing Laravel Go app

```bash
go get github.com/qalainau/asaka
go run github.com/qalainau/asaka/cmd/asaka install
```

`asaka install` writes `.agents/skills/asaka/SKILL.md` (matched to your installed Asaka version) and, when `go.mod` is present, scaffolds `admin/panel.go` (`WithBundledUI()`) and `tests/feature/admin_contract_test.go` (`asakatest.VerifyApp`) without copying any frontend files.

*(Optional — published UI files)*: If you want to copy and edit Asaka's 20 React/TypeScript pages in `resources/js/`, run `go run github.com/qalainau/asaka/cmd/asaka install --publish-ui`, `npm install lucide-react`, ensure `@custom-variant dark (&:where(.dark, .dark *));` is in `resources/css/app.css`, and omit `WithBundledUI()`.

1. Build the panel and list it in `Packages` in `bootstrap/app.go`:

```go
import "github.com/qalainau/asaka/asaka"

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			asaka.Package(admin.Panel), // several panels: asaka.Package(admin.Panel, ops.Panel)
		},
		// ...
	}
}

// admin/panel.go
var Panel = NewPanel()

func NewPanel() *asaka.Panel {
	p := asaka.New("Admin", "/admin").
		WithBundledUI().
		WithStrictModelColumns(true).
		Register(OrdersResource())
	asaka.WithAccounts[models.User](p, asaka.Accounts[models.User]{Profile: true}) // or p.WithAuthGuard(requireAuth)
	return p
}
```

The package mounts the panel's routes, adds the migrations of Asaka's own tables (`asaka_notifications`, `asaka_roles`, `asaka_user_roles`, `asaka_action_runs`, `asaka_saved_views`) and registers the `asaka:doctor` and `asaka:skill` commands. If there is no panel, two panels share a prefix, a panel has no access control, a public (`WithoutAuth()`) panel is listed before a guarded one, or a resource uses an unknown condition operator (`Condition.Op`), `PageMode`, `TableLayout`, or `RelationTab.Type` (or an unknown model column when `WithStrictModelColumns(true)` is set), the application refuses to start with an error naming the problem. A resource whose `Model` the panel cannot serve still panics in `Panel.Register`, when the panel is built.

`activity_logs` stays your application's table: create it in your own migration (columns `id`, `resource_slug`, `record_id`, `action`, `summary`, `created_at`, and optionally `changes`).

If you mounted the panel inside a route group with extra middleware (an IP allowlist, your own auth) and used `WithoutAuth()` because the group protected it, the package path does not have that group: give the panel its own guard (`WithAuthGuard`) before you switch.

2. Run `laravel migrate` (the migrations skip Asaka tables that already exist) and open `/admin` (if you used `--publish-ui` or `--extensions`, also run `npm run build` or `npm run dev`).

The older way still works: call `panel.Mount(route)` in `routes/web.go` instead of listing the package (`asaka install --mount` prints those steps). `Mount` panics where the package returns an error, and creates its tables at runtime.

Pass `--force` to `asaka install` to update `.agents/skills/asaka/SKILL.md` (and overwrite published UI files in apps that previously copied `resources/js/pages/Admin/`).

### CLI Generators, Agent Skill & Schema Doctor

```bash
# Default zero-Node install (WithBundledUI + version-matched SKILL.md + admin/panel.go + contract test)
go run github.com/qalainau/asaka/cmd/asaka install
# Copy the 20 Core React/TypeScript UI stubs into resources/js/ only when customizing internal pages
go run github.com/qalainau/asaka/cmd/asaka install --publish-ui [--force]
# Write or refresh the version-matched consumer SKILL.md anytime
go run github.com/qalainau/asaka/cmd/asaka skill --force   # or: go run . asaka:skill

# Generate a Model[T]() resource directly from Go structs in models/ (auto-detected when models/ exists)
go run github.com/qalainau/asaka/cmd/asaka make:resource Invoice --from-model
# Or introspect live PostgreSQL, MySQL, or SQLite tables (auto-binds Model[T]() if matching Go model exists)
go run github.com/qalainau/asaka/cmd/asaka make:resource Invoice --from-db --table=invoices
go run github.com/qalainau/asaka/cmd/asaka make:page GeneralSettings
go run github.com/qalainau/asaka/cmd/asaka make:widget RevenueTrend --type=chart
go run github.com/qalainau/asaka/cmd/asaka make:relation-manager Customer Order

# Verify all registered resources & Model[T]() columns against PostgreSQL, MySQL, or SQLite
go run . asaka:doctor
go run . asaka:doctor --json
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

`asakatest.LiveCheck(client, method, path, field, payload)` sends a Precognition request for one field and returns the framework's `*webtest.Response`. `AssertLiveValid(t, client, method, path, field, payload)` requires 204 and `Precognition-Success`. `AssertLiveInvalid` takes the same arguments and requires 422 with an error on exactly that field. `AssertIndexRows(t, client, path, n)` checks the current Inertia index page's record count.

```bash
# Go unit tests, asakatest helpers, CLI tests, and embedded stub verification
go test -race ./...
```

Use `github.com/qalainau/asaka/asaka/asakatest` to assert panel registration, route wiring, and policy enforcement in Go tests without booting a full server.

## Security update notice in the panel (v0.58)

Turn it on for the people who run the system, typically the customer's administrators after handover:

```go
admin.WithSecurityUpdates(asaka.SecurityUpdates{
    Authorize: func(r *web.Request) bool { return isAdministrator(r) }, // required
    // OnlyWhenAffected: true, // show nothing in the panel while no vulnerability is known
})
```

What authorized users see:

| State | In the panel |
| --- | --- |
| No known vulnerabilities | A small green "No known vulnerabilities" in the top bar (hover for the check time). Hidden with `OnlyWhenAffected: true`. |
| Vulnerabilities found | An amber banner on every page, "2 known vulnerabilities in this build · See how to fix". |
| The check failed | A grey "Couldn't check for vulnerabilities" in the top bar; the last successful findings stay listed. Hidden with `OnlyWhenAffected: true`. |

The banner links to `{prefix}/system/security`: the Go and Asaka versions of the running binary, each advisory (ID, CVE aliases, module, installed and fixed version), the command that fixes it (`go get toolchain@go1.27.5`, `go get golang.org/x/net@v0.64.0`), a newer Asaka release if there is one, and **Check now** (once a minute). The page stays available with `OnlyWhenAffected: true`.

How it works:

- **Off by default.** Nothing is fetched unless you call `WithSecurityUpdates`.
- **Nothing about your app is sent.** The binary's own build information (`runtime/debug.ReadBuildInfo`) is compared with public files: the [Go vulnerability database](https://pkg.go.dev/vuln/) index, the advisories that match a module in the binary, and `proxy.golang.org`'s latest Asaka version.
- **No work at startup.** A check starts in the background when an authorized user opens a panel page and the last check is older than `Interval` (24 hours by default). Requests never wait for it.
- **Who sees it**: users for whom `Authorize` returns true and, on an RBAC panel, whose role has `system.security` → `view` (a row in the permission matrix).
- **`laravel asaka:doctor`** runs the same check and reports each finding as an error with its fix command, so a deploy script can stop on it. An unreachable database is a note, not an error.
- **It does not update anything.** A Go binary is fixed by rebuilding and redeploying it.
- **Module versions, not reachability.** The list comes from the versions in the binary, so it can include code your app never calls. Run `govulncheck` in CI for the precise answer.

`Interval`, `DatabaseURL`, `ProxyURL` (mirrors or air-gapped copies), `HTTPClient` and `BuildInfo` (tests) can be set.

## Security updates

Asaka's CI runs `govulncheck` on every push and once a day, and Dependabot watches the Go modules, the UI's npm packages and the GitHub Actions. Your app needs the same checks of its own: the `toolchain` line in Asaka's `go.mod` does not apply to your module, and a Go binary keeps the standard library it was built with until you rebuild it. See **[Staying on Top of Security Releases](docs/security-updates.md)** for the workflow to copy and the announcements to watch.

## Project Structure

- `asaka/` — Core server-driven panel package (schema, CRUD/JOIN/inline handlers, global search, dashboard metrics, policy/guard, RBAC, multi-tenant scoping, native PDF/CSV exports, SSE notifications, unit tests).
- `asaka/asakatest/` — Testing helpers for asserting panel registration, routes, and policies.
- `asaka/stubs/` — Embedded React/TypeScript UI stubs installed by `cmd/asaka install` (the single source of the pages).
- `asaka/ui/` — Vite config and entry that build the stubs into `asaka/ui/dist`, the bundle served at `/vendor/asaka/` by `WithBundledUI` (`cd asaka/ui && npm ci && npm run build:asaka-ui`).
- `cmd/asaka/` — CLI installer & code generators (`install`, `make:resource`, `make:page`, `make:widget`, `make:relation-manager`).
- `.agents/skills/asaka/` — Official Agent Skill for AI coding assistants.

## License

MIT

---

Built in Asaka, Japan.

## JSON API

Asaka v0.30 can expose selected resources and actions over a stateless JSON API alongside the web UI. Nothing is exposed by default: opt in per resource with `API: true` and per action with `.WithAPI()`.

### Setup

Configure `WithAPI` on the panel and register the panel through `asaka.Package(panel)`—not `Mount`—so the framework mounts the API routes on `app.API` with the `/api` prefix and stateless middleware:

```go
// appAuthGuard and approveOrders are existing application functions.
panel := asaka.New("Admin", "/admin").
	WithAuthGuard(appAuthGuard).
	WithAPI(asaka.APIConfig{
		Guard:     auth.Via(apitokens.User),
		PerMinute: 60,
	}).
	Register(&asaka.Resource{
		Slug:  "orders",
		Table: "orders",
		API:   true,
		Columns: []asaka.Column{
			asaka.TextColumn("status", "Status"),
		},
		BulkActions: []asaka.Action{
			asaka.NewAction("approve", "Approve").WithAPI().WithRun(approveOrders),
		},
	})

// Register panel with the application using asaka.Package(panel).
```

- `APIConfig.Guard` is required and must be a stateless request guard supplied by your application (for example `auth.Via(apitokens.User)`). The guard returns a user pointer or `nil`; Asaka does not issue or store API tokens.
- `APIConfig.Prefix` is optional and relative to `/api`. It defaults to the panel prefix (`/admin` -> `/api/admin`).
- `APIConfig.PerMinute` sets the per-user rate limit (defaults to `60` requests/minute/user).
- Failed request-guard authentication has a separate normal limit of 60 failures per minute per IP and panel prefix. Valid credentials bypass this normal failure limit. A hard ceiling counts every guard failure, including failures over the normal limit: after 600 failures within a one-minute window starting at the first failure, every request from that IP receives `429` before the guard runs, until the window ends. These responses include the actual remaining wait in `Retry-After`. Guard 4xx errors return generic `401` JSON and count as failures; internal errors (5xx) are logged and return generic `500` JSON without counting. Tokens must be long random values; rate limits do not make short or predictable tokens safe.
- Behind a reverse proxy, configure the framework's `m.TrustedProxies` so `r.IP()` resolves the client IP through trusted proxies.
- Legacy `WithAuth` cannot be combined with `WithAPI`; startup returns an error. Use `WithAccounts` or `WithAuthGuard` for the panel and supply a separate stateless API guard.

### Endpoints

With the panel prefix `/admin`:

- `GET /api/admin/` — Discovery document listing the caller's viewable API resources, their fields (`name`, `type`, `searchable`, `sortable`, `filterable`), and API-enabled actions (`name`, `header`, `fields`).
- `GET /api/admin/orders` — List records. Supports `limit` / `per_page` (capped at `100`), offset pagination (`page`), cursor pagination (`pagination=cursor`, returning `next_cursor`), and the same `search`, `filter_*`, and `sort` / `dir` query parameters as the UI.
- `GET /api/admin/orders/1` — Fetch a single record.
- `POST /api/admin/orders/actions/approve` — Run an API-enabled action with `{"ids":[1],"data":{}}`. Header actions omit `ids` (`{"data":{}}`).

There are no CRUD write endpoints (create, update, or delete); state changes go through explicit API actions.

```bash
export API_TOKEN="your-bearer-token"

# Discover resources and actions
curl -H "Authorization: Bearer $API_TOKEN" \
  https://example.com/api/admin/

# List records (cursor pagination, optional tenant header)
curl -H "Authorization: Bearer $API_TOKEN" \
  -H "X-Asaka-Tenant: acme" \
  "https://example.com/api/admin/orders?pagination=cursor&limit=25&filter_status=pending&sort=id&dir=desc"

# Fetch one record
curl -H "Authorization: Bearer $API_TOKEN" \
  https://example.com/api/admin/orders/1

# Run a row/bulk action (omit "ids" for header actions)
curl -X POST \
  -H "Authorization: Bearer $API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"ids":[1],"data":{}}' \
  https://example.com/api/admin/orders/actions/approve
```

### Auth, Tenancy, and Visibility

- **Stateless auth only:** API routes run without session or CSRF middleware. Browser cookies alone do not authenticate requests.
- **Panel gate:** After request authentication, the API also runs `WithAuthGuard` and the `WithAccounts` verification check. Write shared gates with `auth.Check(r)` / `auth.User[User](r)`, using the application's user type. Reading `r.Session()` panics on these stateless requests; Asaka logs the gate panic and returns generic `403` JSON without a redirect or panic details. A gate denial also returns generic `403` JSON.
- **Tenancy:** When panel tenancy is enabled, pass an optional `X-Asaka-Tenant` header. Asaka checks membership against the authenticated user's tenants and defaults to the user's first tenant when the header is omitted.
- **Authorization and field filtering:** Resource policies, query scopes, per-record checks, and `VisibleFor` are enforced. Hidden fields, `password` fields, fields with non-empty `HiddenOn`, and columns with `ToggledHiddenByDefault` are excluded from responses and filters.
  For example, `asaka.TextInput("internal_note", "Internal note").MakeHiddenOn("edit")` is omitted from API output even when its column appears in the UI list.

### Data Format and Errors

Record payloads contain raw values rather than UI-formatted strings: timestamps are serialized as RFC 3339 strings, and money columns are serialized as `{"amount": ..., "currency": "..."}`.

Common error status codes:

- `401` — Unauthenticated request (missing or rejected token).
- `403` — Policy denial, invalid or unauthorized tenant, or unavailable header action.
- `404` — Unknown resource, record, or action not enabled with `.WithAPI()`.
- `422` — Validation failure with per-field `errors`. Only the API rejects invalid `page` values: non-numbers report `must be a number`, values above 1000000 (including integer overflow) report `at most 1000000`, and zero or negative pages report `must be at least 1`. The UI falls back to page 1 for non-numbers and clamps large pages to 1000000 (or uses page 1 on parse overflow).
- `429` — Per-user rate limit exceeded (`APIConfig.PerMinute`, default `60`/min/user), or a per-IP failed-guard limit exceeded (the normal failure allowance or the hard ceiling that blocks all requests before authentication).
- `500` — Internal request-guard error (logged; generic JSON without error details).

### Actions and Typed Input

API actions return the v0.24 bulk-banner JSON structure: summary counts (`done`, `rejected`, `failed`, `skipped`) plus per-record `entries` containing `status`, `reason`, and `code`. API action responses never emit flash messages, toasts, or redirects.

API actions skip rows denied by `CanViewRecord` as `not_found`, like nonexistent rows. UI bulk actions retain their existing update/delete permission checks and can execute when `CanViewRecord` denies viewing. Result labels for unviewable rows are blank, including bulk-delete refusals; existing restore/force-delete permission checks are unchanged.

Regular API actions execute synchronously (`200`). For queued-action `202` responses and status URLs, see [Background actions](#background-actions-v033). Workflow `ResumeAction` actions can also be exposed with `.WithAPI()`; replicate links/actions are not exposed.

To share typed, validated form input between UI and API actions, wrap an action with `asaka.ActionInput[T]`. `ActionInput` requires a `Form` (checked at package startup). Field values are decoded into `T` using standard `json` struct tags; undecodable values return `422` with field errors:

```go
type ApproveInput struct {
	Reason string `json:"reason"`
}

approveAction := asaka.ActionInput(
	asaka.NewAction("approve", "Approve").
		WithAPI().
		WithForm(asaka.TextInput("reason", "Reason").MakeRequired().Node()),
	func(ctx context.Context, ids []int64, in ApproveInput) (string, error) {
		return approveWithReason(ctx, ids, in.Reason)
	},
)
```

## MCP (v0.31+)

Asaka exposes an optional Model Context Protocol (MCP) server per panel, built on the official MCP Go SDK (`v1.9`) using stateless Streamable HTTP with JSON responses (no SSE streams and no server-side MCP sessions). JSON-RPC batches are refused with HTTP 400 before reaching the SDK.

### Enabling MCP

Call `Panel.WithMCP` **after** `WithAPI` on a panel using `asaka.Package`:

```go
panel := asaka.New("Admin", "/admin").
	WithAPI(asaka.APIConfig{Guard: auth.Via(apitokens.User)}).
	WithMCP(asaka.MCPConfig{
		Name:         "Admin",
		Instructions: "Read before changing records.",
	})
```

Enabling MCP mounts the endpoint at `/api/admin/mcp` (under the panel's API prefix). It shares the full REST API security stack:

- API authentication guard
- Panel access gate
- Stateless session refusal (cookie-based sessions are rejected)
- Tenant membership enforcement via `X-Asaka-Tenant`
- API rate limits

### Tools and Schemas

Only resources and actions opted in with `API: true` are registered as MCP tools. Tool names follow `<resource>_list`, `<resource>_get`, and `<resource>_<action>` — for example `orders_list`, `orders_get`, and `orders_approve`.

- **`list` tools** support search, filters, sorting, and `page`/`cursor` pagination (maximum page size `100`).
- **Input and output schemas** are generated from resource `describe` metadata and `Form` / `ActionInput` definitions.
- **Tool annotations** advertise `title`, `readOnlyHint`, `destructiveHint`, `idempotentHint` (via `Action.WithIdempotent()`), and `openWorldHint: false`.
- **Searchable Tool Catalogs**: set `MCPConfig.CatalogMode: true` or `CatalogMinTools: N` (with optional `MaxCatalogCalls`) to collapse large tool sets into `search_tools` and `execute_tools` while keeping full permissions, tenant isolation, optimistic locking, and confirmations.
- **Resources & Templates**: every MCP panel automatically exposes `asaka://panel/schema`, `asaka://schema/{slug}`, and `asaka://resources/{slug}/{id}` scoped to the authenticated user and tenant.
- **Prompts**: declare reusable business-rule or workflow prompts on `MCPConfig.Prompts` or `Resource.MCPPrompts` (static `{{arg}}` templates or dynamic `Build` callbacks).
- **Server Composition**: call `panel.RegisterMCP(r, server)` to attach Asaka's request-scoped tools, resources, templates, and prompts onto an existing `*mcp.Server` alongside your application's custom tools.
- **Testing**: use `asakatest.NewMCPPanel(t, panel)` (or `asakatest.NewMCP(t, handler, endpoint)`) for fluent `.WithToken(...).CallTool(...).AssertOK().AssertStructuredPath(...)` assertions.

### Connecting a Client

Register the server with Claude Code:

```sh
claude mcp add --transport http admin https://example.com/api/admin/mcp --header "Authorization: Bearer <token>"
```

Or query `tools/list` directly with `curl`:

```sh
curl -sS -X POST https://example.com/api/admin/mcp \
  -H "Authorization: Bearer <token>" \
  -H "Accept: application/json, text/event-stream" \
  -H "Content-Type: application/json" \
  -H "MCP-Protocol-Version: 2025-06-18" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Include `-H "X-Asaka-Tenant: <tenant>"` when calling a multi-tenant panel.

### Optimistic Concurrency (`_version` and `versions`)

Every record returned by `list` and `get` includes a `_version` field. The version hashes the API-visible output together with `updated_at` when available; hidden fields are excluded from the output hash.

- **REST API actions**: the `versions` map is optional; when provided, every supplied ID is validated.
- **MCP record actions**: `versions` is **required** for all target `ids`.
- **MCP header actions** (actions with no `ids`): `versions` is not required.

For versioned REST API and MCP record actions, the server locks and rereads the target rows, checks versions, and runs the synchronous action in the same database transaction (`FOR UPDATE` on PostgreSQL/MySQL; a plain transaction on SQLite). Action callbacks must use the supplied context for database work to join this transaction; writes on independent connections and external side effects are outside it. Each row’s version recheck and `Each` callback run in a savepoint: a failed row rolls back while successful rows commit. A failed whole-batch `Run` rolls back its savepoint; deadlock or serialization failures abort the whole call. Rows stay locked while `Each` runs: avoid slow external services and writes to the same rows from another connection. Jobs dispatched inside the callback can run before commit.

If any target row has changed since it was read, the affected row is rejected with error code `stale`. Callers should reread the affected record(s) and reconsider before retrying.

### Two-Step Confirmation (`RequiresConfirmation`)

Actions marked with `RequiresConfirmation` use a two-step flow over MCP:

1. **First call**: executes nothing and returns the target rows (`label` and `version`), the submitted `data`, and a confirmation token.
2. **Second call**: repeat the call with the exact same `ids`, `versions`, `data`, and confirmation token within **10 minutes**.

Confirmation tokens are single-use and signed with HMAC-SHA256 using a purpose key derived as `HMAC(APP_KEY, "asaka:mcp-confirm")`. They bind the action, user, tenant, and expiry. Changed inputs, expired or tampered tokens, and reused tokens are refused. The framework cache stores each consumed MAC until expiry. Startup rejects `CACHE_STORE=discard` (including discard in failover stores) when the MCP panel has confirmation actions. The memory store is single-process only; multiple instances need a shared atomic store such as database or Redis. Custom stores that always accept `Add` are refused when consuming a token.

Confirmation is an agent-safety step, not a security boundary: the same bearer token can call the REST action directly without MCP confirmation.

### Responses and Errors

- Successful tool calls return API-shaped `structuredContent` paired with a short text `content` summary.
- Domain, validation, authorization, `stale`, and confirmation errors return a tool result with `isError: true`.
- Calling an unknown tool returns a JSON-RPC protocol error.

## AI assistant in the panel (v0.32+)

Add `WithAssistant` to enable an assistant for the panel. Put `asaka.Assistant` in a form for an inline chat, or `asaka.AssistantEntry` in an infolist; `Launcher: true` adds a panel-wide launcher. The assistant uses the same tools as MCP for resources and actions marked `API: true`. It does not require `WithAPI`.

```go
panel := asaka.New("Admin", "/admin").
	WithAssistant(asaka.AssistantConfig{Model: anthropic.Model{}, Launcher: true}).
	Register(&asaka.Resource{
		Slug: "orders", Label: "Orders", SingularLabel: "Order", API: true,
		InfolistSchema: asaka.Infolist(asaka.AssistantEntry("Ask about this order").Node()),
	})
```

For a `RequiresConfirmation` action, the assistant shows a review card and waits for a person to confirm or cancel in the UI. The confirmation token stays in browser memory until the confirm request; model-supplied `confirmation` values are stripped and cannot authorize execution.

Assistant requests are limited to 10 per minute by default, with an optional `PerDay` limit for the whole panel (all users together, for example as a cost cap) and a default maximum of 8 model/tool steps per turn. Each model call times out after 60 seconds and a turn after 4 minutes; request bodies are capped at 512 KiB. The transcript is held by the browser and submitted with each turn. Use a shared atomic cache store for limits; startup rejects the `discard` store. Startup also requires a model and at least one `API: true` resource.

When a tool returns a table, the chat can request more rows or search results through `POST {prefix}/assistant/page`. This runs only the user's offered `<resource>_list` tool, without another model call, and uses a separate rate-limit bucket.

Implement `asaka.AssistantModel` to use another provider. Its `Respond(context.Context, asaka.AssistantRequest) (asaka.AssistantReply, error)` method receives system instructions, the transcript, and available tools, then returns text and/or tool calls. `asaka/anthropic.Model` uses the official Anthropic Go SDK, defaults to `claude-opus-5-5`, and enables server-side refusal fallback unless `NoFallback` is set. Set `ANTHROPIC_API_KEY` for this adapter.

`ResumeAction` can be published with `.WithAPI()` for API/MCP use. API `get` includes eligible actions in `_actions`; this metadata is excluded from `_version`, omitted for trashed records, and includes eligible single-record bulk actions. The API `describe` endpoint reports `resume: true`. API resume statuses are `done`, `not_waiting`, `already_decided`, and `stale`. `Disabled` is honored. The stale check rereads the row immediately before resume, without a row lock because workflow resume is applied after commit.

## Background actions (v0.33+)

Duplicate queued actions for the same action, pending records, owner, and tenant are refused while an identical run is queued or running. In the UI, duplicate submissions show a flash/danger notification; over the API, they return HTTP `409` with the existing run. Completed, failed, and cancelled runs do not block new submissions, and form data is excluded from duplicate matching.

`WithQueue()` runs a row or bulk action's `Each` callback in a queue job. For example:

```go
asaka.NewAction("check_sla", "Check SLA").WithEach(checkSLA).WithQueue().WithAPI()
```

At acceptance, Asaka checks permissions, policies, `Authorize`, `Visible` and `Disabled`, and supplied versions. It stores pending row keys in `asaka_action_runs` and dispatches `asaka.run_action`. In the job, Asaka restores the tenant, rereads each row under a row lock, checks `Visible` and `Disabled` again, then runs that row in a savepoint. The job does not recheck versions, and the logged-in user is not available in `Each`. Progress is saved every 50 rows; cancellation is checked between rows. Completion sends a bell notification to the notification recipient. A scheduled task fails runs stuck in `running` beyond the job timeout plus 5 minutes, or `queued` for over 24 hours.

| Checked at acceptance | Checked in the job |
| --- | --- |
| Permissions, policies, `Authorize`, `Visible` / `Disabled`, and supplied versions | Restored tenant, row reread under lock, and `Visible` / `Disabled` again; versions are not rechecked |

The UI shows a flash message. With `WithAPI()`, the action returns `202` with `{run:{id,status,total,status_url}}`. MCP reports `status: queued` and provides `action_runs_get` / `action_runs_cancel` when a queued action is exposed with `WithAPI()`. The assistant shows a `run` card with progress and a Stop control.

Use `asaka.Package(panel)` to register the job and `asaka_action_runs` migration; `Mount` does not support queued actions. In production, run a queue worker with `queue:work`. With `QUEUE_CONNECTION=sync`, the job runs inside the request, though the API response is still `202`.

The panel status and cancel endpoints are `{prefix}/action-runs/{id}` and `{prefix}/action-runs/{id}/cancel`. The API status and cancel endpoints are `/api/<panel>/action-runs/{id}` and `/api/<panel>/action-runs/{id}/cancel`. MCP clients use the tools above.

## Charts (v0.34+)

`ChartWidget` draws nine types: `asaka.ChartLine`, `ChartBar`, `ChartArea`, `ChartPie`, `ChartDoughnut`, `ChartScatter`, `ChartBubble`, `ChartRadar` and `ChartPolarArea` (`""` is bar). An unknown type stops the panel at startup with an error naming the widget.

```go
asaka.ChartWidget("delivery", "Order value vs delivery days", asaka.ChartScatter,
    func(ctx context.Context, _ map[string]string) (asaka.ChartData, error) {
        return asaka.ChartData{
            XLabel: "Order value (USD)", YLabel: "Days",
            Datasets: []asaka.ChartDataset{{Label: "Orders", Points: []asaka.ChartPoint{
                {X: 1250, Y: 7, Label: "ORD-001"},
            }}},
        }, nil
    })
```

- **Data**: line, bar, area, pie, doughnut, radar and polar area read `Data` against `Labels`; scatter and bubble read `Points` (`R` is the bubble size in data units). `XLabel`/`YLabel` name the axes.
- **Several series**: bar draws grouped bars, line/area/radar/scatter/bubble one colour per dataset, with a text legend. Pie, doughnut and polar area use the first dataset.
- **Negative values and gaps**: bar, line and area grow from a zero line. A NaN or ±Inf value is sent as `null` (a gap in line/area, "—" in the table; radar draws 0) and a point with a non-finite X or Y is dropped, so one bad number never breaks the page.
- **Accessible**: every chart is an SVG with `role="img"` and a localized summary, marks have tooltips, and **Show data** opens the same numbers as a table (keyboard reachable, row and column headers).
- **Generator**: `asaka make:widget Delivery --type=chart --chart=scatter`.
- The drawing lives in `components/ChartView.tsx` (`ChartView({chart, chartType, title})`) for your own pages.

## Widgets in the assistant chat (v0.35+)

The assistant can show your widgets (stats, charts, tables, your own React widgets) in the conversation. You choose which ones; the data is read by your resolver and never passes through the model.

```go
period := asaka.SelectFilter("period", "Period", []asaka.Option{
    {Value: "1", Label: "Last 24 hours"}, {Value: "7", Label: "Last 7 days"},
})
panel.WithAssistant(asaka.AssistantConfig{
    Model:  model,
    Charts: true, // offer show_chart
    Widgets: []asaka.Widget{
        asaka.ChartWidget("revenue", "Revenue by product", asaka.ChartBar, revenueByProduct).
            WithFilters(period).
            WithVisible(func(ctx context.Context) bool { return canSeeRevenue(ctx) }),
    },
})
```

- **Tools**: each widget becomes the tool `widget_<id>`; its input is one enum per filter. Filters must be select filters with options; tool and filter names are checked at startup (a bad name would make the provider refuse every request).
- **What the model sees**: only `{"shown": id, "heading": …, "filters": …}` — not the numbers, so it can say what it showed but cannot comment on figures it was not given. Errors are generic.
- **Changing a filter** in the card calls `POST {prefix}/assistant/widget {tool, input}`: no model call, its own rate bucket, 404 for a hidden widget, 422 for a value not in the options.
- **`WithVisible(func(ctx) bool)`** hides a widget everywhere: dashboards, resource header/footer, pages, the assistant's tool list and the refresh. A panic in it counts as hidden.
- **`show_chart`** (`Charts: true`) draws a chart from numbers already in the conversation (≤ 100 labels, ≤ 8 datasets, ≤ 500 points, finite numbers). The card says it is not live data.
- **`CustomWidget(id, heading, kind, resolve)`** sends the resolver's value as `data` to the React component registered with `registerAsakaWidget(kind, Component)`, on dashboards and in the chat. A value that cannot be encoded as JSON drops that widget's data instead of failing the page.
- The launcher keeps the transcript in `sessionStorage` per panel and tenant, without widget data; a shown widget is fetched again when the page reloads.

## Your own pages inside the admin layout (v0.36+)

A page your app renders itself (its own route and Inertia component inside `AdminLayout`) gets the props every panel page shares from `panel.PageProps(r)`: `panel`, `nav`, `flash`, `notifications` and, with `WithAssistant`, the assistant launcher. Add the page's own props to the map:

```go
route.Get("/admin/reports/pivot", panel.WithGuard(func(r *web.Request) *web.Response {
    props := panel.PageProps(r)
    props["widgets"] = widgets
    return inertia.Render("Admin/ReportsPivot", props)
}))
```

Wrap the route in `panel.WithGuard`, as above: the props include navigation counts and the tenant list, and the guard also applies the user's language and the tenant picker. Add your props as new top-level keys (do not change nested values, which can be the panel's own state, and do not use `asaka`, which carries the assistant). Without `PageProps` the page still renders, but the assistant launcher, flash messages and notifications queued for the next page (toasts) are missing there. `panel.PanelMeta(r)` still returns only the `panel` prop.

## Form contract checks (v0.41+)

The form contract is a JSON manifest of the pages and fields visible to the signed-in user. Enable it before mounting the panel:

```go
panel.WithContract(asaka.ContractConfig{
    Enabled:       os.Getenv("ASAKA_CONTRACT") == "1",
    FormScenarios: true, // optional scenarios that never submit
})
```

`GET {prefix}/_contract/manifest.json` uses the panel guard. With `APP_ENV=production`, it is off unless `AllowInProduction` is set. The JSON version is `"3"`; the checker accepts `"1"`, `"2"` and `"3"`; routes include `field_validation` with `cases`, `form`, `asaka_form` and a `hash` of the schema. Create, edit and custom-page contracts describe declarative fields, constraints, `VisibleWhen`/`RequiredWhen`/`DisabledWhen`, tab and wizard reveal steps, wizard order, and action cancel/confirm states. Closures are not exported; resolver option values for the initial form state are exported.

Use the one-line helper in a Laravel for Go feature test (`client := tests.New(t)`), or `asakatest.New` for a standalone panel:

```go
// Recommended in Laravel for Go apps: temporarily enables the manifest (even after
// tests.New(t) mounted the app), runs panel.Doctor(ctx) on PostgreSQL/MySQL/SQLite,
// checks the form contract, and cleans up any *_contract.* test uploads:
func TestAdminPanelContract(t *testing.T) {
    client := tests.New(t)
    asakatest.VerifyApp(t, admin.Panel, client,
        asakatest.ContractWrites(),
        asakatest.ContractSavedViewsBrowser(),
    )
}

// Standalone panel without a full Laravel for Go app:
func TestForms(t *testing.T) {
    panel := newPanel()
    asakatest.New(t, panel).CheckContract()
}
```

Run it with `go test ./...`. Pass `asakatest.WithoutDoctor()` to `VerifyApp` if a test intentionally runs without matching database tables. `asakatest.New` enables the manifest if the panel has no contract configuration. For an application mounted elsewhere with a custom HTTP runner, pass its request transport to `asakatest.CheckContract(t, panel, serve)`.

Run once for each role. `ContractAs` applies a cookie or header to every request; its role name is used only for failure messages and subtest names:

```go
h := asakatest.New(t, panel)
h.CheckContract(asakatest.ContractAs("clerk", func(r *http.Request) {
    r.AddCookie(clerkCookie) // the application's test session cookie
}))
```

What `CheckContract` checks, for the role it runs as:

- **Definitions**: an unknown condition operator, a condition on a field that is not in the form, duplicate wizard or tab keys, and declared rules the validator does not enforce are failures.
- **The server refuses what the screen refuses**: on create forms, edit forms and custom pages with a form it sends requests with a required field left empty, with `RequiredWhen` on and off, with a hidden required field, and with a number outside its min/max, and reads the validation errors. Every request is built to be refused, so nothing is saved. A create page the role may not use must answer `403` to both GET and POST.
- **Nothing hidden leaks**: a field hidden from the role must not be in the props of the create, edit and view pages (form or infolist schema, record, state) or in the record history (`{prefix}/{slug}/{id}/history`).
- **Read-only fields stay as they are** (opt-in with `asakatest.ContractWrites()`, because it saves): on each edit form it saves the record's own values with every read-only field changed, reads the record again, and fails if a read-only value changed. If the app refuses that save for another reason, the check logs a coverage gap.

- **Valid creates** (`ContractWrites()`): sends one create with sample values for each allowed create form. Select samples use listed options; fields marked `not_editable` are left out, and the state follows the field conditions. Field types with no sample (repeaters, custom fields and the like) are sent as the form first shows them, as a browser would. A 2xx or redirect passes; a 422 logs the refused fields and messages as a coverage gap because custom rules, unique values and relations cannot be derived from the contract. Other statuses, including 5xx, fail.
- **Hidden actions are refused** (`ContractWrites()`): posts every handler action the identity is not offered, for row, header and bulk scopes. Row and bulk actions use the sample id; header actions use no record. A 403 or 404 passes, and so does a redirect whose `X-Asaka-Done` header is `0`: a row or bulk action answers a web request with a redirect to the list, and since v0.43 that header says how many records it ran on. URL actions are left out, and so is a resume action with no run waiting (a press is answered with a notice).
- **Offered actions run** (`ContractActions(skip ...string)`): runs every offered handler action once, after all other checks in that call, with samples for its form. A 422 is a coverage gap; 403 and 5xx fail. Skip actions that change the identity or remove the sample, for example `ContractActions("view_as_clerk", "view_as_manager", "delete")`. This option writes even without `ContractWrites()`. Mail, HTTP calls and other effects outside the database are not undone when the test rolls back.
- **Saved view ownership** (`ContractSavedViews(other func(*http.Request))`): for every viewable resource with saved views enabled, creates a private view and a shared view. The second identity must see only the shared view and must be refused PUT and DELETE on both; the owner's view must stay unchanged. The owner deletes both views. `other` prepares requests as a different identity in the same tenant, instead of the `ContractAs` callback. A `SavedViewsConfig.Owner` that does not tell the identities apart fails. This option also writes on its own.

With no write options the check saves nothing. Edit, view, row and bulk action, and history checks need a record the role can read, so seed one in the test. When a probe cannot be kept invalid (no other required field to leave empty), or an action has no sample record, it is logged as a coverage gap and not sent. The manifest includes field samples and initial state, handler action names, scopes, endpoints and whether they are offered, and the saved views endpoint for resources the identity may view. Not covered: custom business rules or external side effects being correct, skipped actions, and, in the browser scenarios, the fields listed under `asaka_form.unsupported`.


### Reactive fields and nested uploads (v0.51)

Manifest version `3` adds form `live_endpoint` and the field metadata below. These scenarios use existing step actions; no new step action is required.

- **Async relation search:** On resource create/edit forms, `belongs_to` async search publishes `search_endpoint` and `search_sample` (`query`, `value`, `label`). The Go checker requests that query and requires the sample ID in the returned options. `ContractWrites()` includes the sampled relation in valid creates and the nonexistent-ID probe. `<form>-<field>-search` opens the control, searches, waits for the sample, selects it, and checks the value.
- **Resolver options:** Fields publish `options_from: "resolver"` and option values resolved for the form's initial state. The Go checker posts that state to `live_endpoint` and compares the returned option values and order. The ordinary choose scenario waits for the option/control before choosing. Resource create and edit pages now resolve `OptionsResolver` options on page load: field defaults are overlaid with replica values on create or the record after `BeforeFill` on edit. Successful results are sent in `relation_options`, which the schema renderer uses before field-defined options; resolver errors leave the existing options unchanged. Previously, resolver-only lists could stay empty until a live field changed.
- **Live hooks:** Fields with `AfterStateUpdated` publish `live_update`. The checker posts the field sample to `live_endpoint` and requires an `updates` object whose keys all name fields in the form. `<form>-<field>-live` waits for `data-asaka-live` to reach at least 1 and checks that `data-asaka-live-error` is absent. Building the manifest never calls `AfterStateUpdated`; running the checker does call it through the live endpoint.
- **Custom rendering:** `<form>-<field>-renders` checks that the custom field wrapper is visible, has nonempty text, and no `data-asaka-custom-missing` fallback exists. Custom field values and interaction remain unchecked (`custom_value_unknown`).
- **Nested uploads:** Repeater/builder fields publish `children` for child uploads, including `block_type` for builder children, `row_sample`, `accept`, `max_size_kb`, `upload_endpoint`, `upload_file`, and `upload_reject_file`. After a successful sample create, `ContractWrites()` probes an outside-`Accept` child upload (must return 422) and a valid row. Nested child uploads have no browser scenario and no oversize probe.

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

### Header actions (v0.44)

Resource header actions evaluate `Visible` and `Disabled` callbacks with a `nil` record.

- **Hidden actions** are omitted from the rendered page and return HTTP `403` on `POST`.
- **Disabled actions** render with a disabled button and return HTTP `403` on `POST`.

**Migration:** Callbacks shared between header actions and row actions must handle a `nil` record safely before dereferencing it.

### Relations and uploads (v0.44)

- `belongs_to` fields sample one record ID permitted by the active tenant and scope.
- `ContractWrites` submits nonexistent ID `2147483000` and expects HTTP `422`.
- Browser scenarios select from preloaded relation options or exercise async search on resource create/edit forms.
- Recorded relation gaps: `belongs_to_no_record` (no accessible record available to sample) and `belongs_to_async_search_no_endpoint` (page/action forms have no search endpoint).

- **Manifest fields:** `upload_endpoint`, `accept`, `max_size_kb`, `upload_file` (`{name, mime, base64}`), and `upload_gap`.
- **`ContractWrites` flow:** Before allowed `create` requests, `ContractWrites` sends a multipart `POST` with a tiny PNG, TXT, CSV, or PDF file matching `Accept` for each editable, available upload field, then uses the returned URL/path as the sample value (or as an array when multiple uploads are enabled).
- **Disk cleanup:** Uploaded files remain on the upload disk after runs. Callers performing cleanup (or using `asakatest.VerifyApp`, which cleans them up automatically) should remove only newly created `*_contract.png`, `*_contract.txt`, `*_contract.csv`, and `*_contract.pdf` files. Files uploaded during browser runs also remain on disk.

At form save (v0.46+), Asaka enforces each `file_upload` field's `Accept` and `MaxSizeKB` rules whenever the submitted value is a panel upload URL (`/uploads/asaka/<basename>`). Other URLs are left unchanged, and the upload endpoint behavior is unchanged (panel-wide extension and content checks plus a client-supplied size limit capped at 20 MB).

- **`Accept` matching:** Evaluates comma-separated extensions, exact MIME types, MIME wildcards, and `*/*` against the extension table with no file reads.
- **`MaxSizeKB` checking:** Uses storage `Size` metadata or local `stat`. Missing or unreadable files are allowed, while bad disk configuration errors surface.
- **Coverage:** Applies to resource create and update (including model-backed writes), inline edits, action forms, page submits and page actions, related record create and update, pivot attach, and create-option forms. Nested repeater and builder child uploads are checked from v0.51.0, along with child `belongs_to` fields. Errors are keyed on the parent field with the row number, builder block label where applicable, and child label.
- **Contract probes (v0.46+):** After a valid upload and create, `ContractWrites` probes save-time `file_upload` enforcement using outside-`Accept` samples (built-in `png`, `txt`, `csv`, and `pdf`) and oversized files of `MaxSizeKB + 1` KB when `0 < limit <= 1024`, sending a larger size allowance on the upload request so form-save rejection is exercised. Manifest version `3` also includes `upload_reject_file` and `upload_oversize_file` (`name`, `mime`, `base64`). Upload gap reporting adds `upload_accept_no_outside_sample`, `upload_max_size_no_sample`, and `upload_max_size_too_large_to_probe`, and removes `upload_accept_not_enforced` and `upload_max_size_not_enforced`.
- **Other upload gaps:** `uploads_disabled`, `upload_endpoint_unavailable`, and `file_upload_no_sample`.

```go
// Imports: os, path/filepath, strings, testing.
func cleanupContractUploads(t *testing.T, uploadDir string) {
    t.Helper()
    before, err := os.ReadDir(uploadDir)
    if err != nil && !os.IsNotExist(err) {
        t.Fatal(err)
    }
    existing := make(map[string]bool, len(before))
    for _, file := range before {
        existing[file.Name()] = true
    }
    t.Cleanup(func() {
        after, err := os.ReadDir(uploadDir)
        if os.IsNotExist(err) {
            return
        }
        if err != nil {
            t.Error(err)
            return
        }
        for _, file := range after {
            if file.IsDir() || existing[file.Name()] {
                continue
            }
            for _, ext := range []string{"png", "txt", "csv", "pdf"} {
                if strings.HasSuffix(file.Name(), "_contract."+ext) {
                    if err := os.Remove(filepath.Join(uploadDir, file.Name())); err != nil {
                        t.Error(err)
                    }
                    break
                }
            }
        }
    })
}

// Before CheckContract(..., asakatest.ContractWrites()). A Go test runs in its package's folder,
// so give the upload folder as seen from there (here the test is in tests/feature).
cleanupContractUploads(t, "../../storage/app/private/asaka/uploads")
```

- `<route>-upload-<field>` steps call `setInputFiles` and then wait via the generated `wait_fn` until `data-asaka-uploaded-file` is present.
- Generated scenarios never submit the record form, but executing the upload step still writes the uploaded file to the upload disk.

With `FormScenarios: true` the manifest also lists generated `form_scenario` routes, each a path and a list of steps for a browser. Scenarios flip conditions, check required and disabled states, check that typed values survive hiding and reopening, walk wizards, cancel action dialogs, and open tabs to check the fields visible to that role.

Generated `form_scenario` routes exercise interactive fields through the `runContractSteps` flow. Each scenario starts with `page.goto` and never submits the form. `<route>-choose-<field>` exercises static native and searchable selects, with multi-select picking two options and then removing one; static searchable selects and multi-selects can also drive visible and required scenarios when both condition states can be reached. `<route>-rows-<field>` adds one `repeater`, `builder`, or `key_value` row, checks the count, fills the first plain input if present, removes the added row, and checks the original count. `<route>-edit-<field>` fills `rich_editor`, `markdown_editor`, and `code_editor` fields and checks the text.

Asaka does not ship a browser runner: copy the step runner below into a Playwright spec (import `expect`, `test` and `type Page` from `@playwright/test`):

```ts
async function runContractSteps(
    page: Page,
    steps: { action: string; selector?: string; value?: string; name?: string; file?: { name: string; mime: string; base64: string } }[],
) {
    for (const step of steps) {
        const target = page.locator(step.selector || 'html').first(); // a selector means its first match, as querySelector does
        switch (step.action) {
            case 'click':
                await target.click();
                break;
            case 'fill':
                await target.fill(step.value ?? '');
                break;
            case 'upload':
                await page.locator(step.selector!).setInputFiles({
                    name: step.file!.name,
                    mimeType: step.file!.mime,
                    buffer: Buffer.from(step.file!.base64, 'base64'),
                });
                break;
            case 'select':
                await target.selectOption(step.value ?? '');
                break;
            case 'wait_visible':
                await expect(target).toBeVisible();
                break;
            case 'wait_hidden':
                await expect(target).toBeHidden();
                break;
            case 'wait_fn':
                await page.waitForFunction(step.value!);
                break;
            case 'assert_value':
                await expect(target).toHaveValue(step.value ?? '');
                break;
            case 'assert_disabled':
                await expect(target).toBeDisabled();
                break;
            case 'assert_eval':
                expect(await page.evaluate(step.value!)).toBeTruthy();
                break;
            case 'scroll':
                if (step.selector) await target.scrollIntoViewIfNeeded();
                else
                    await page.evaluate(
                        (where) => window.scrollTo(0, where === 'top' ? 0 : document.documentElement.scrollHeight),
                        step.value,
                    );
                break;
            case 'snap':
                break;
            case 'assert_no_overflow':
                expect(
                    await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
                ).toBeTruthy();
                break;
            default:
                throw new Error(`Unknown contract step: ${step.action}`);
        }
    }
}
```

A spec that runs every scenario for the signed-in visitor:

```ts
test('form contract', async ({ page }) => {
    test.setTimeout(300_000);
    const response = await page.request.get('/admin/_contract/manifest.json');
    test.skip(response.status() === 404, 'the contract manifest is off');
    const scenarios = (await response.json()).routes.filter((r: { kind: string }) => r.kind === 'form_scenario');
    const failures: string[] = [];
    for (const scenario of scenarios) {
        try {
            await page.goto(scenario.path);
            await runContractSteps(page, scenario.steps);
        } catch (err) {
            failures.push(`${scenario.name}: ${String(err).split('\n')[0]}`);
        }
    }
    expect(failures).toEqual([]);
});
```

`page.request` shares the page's cookies, so sign in (or switch role) on the page first and the manifest is that role's.

Fields and layouts not covered are listed in `asaka_form.unsupported`, with reasons. Several cases remain uncovered or stay reported as gaps. Static selects with no options remain `empty_options` coverage gaps. Row bounds that prevent safe add and remove stay `row_bounds` gaps, and builders without blocks or multi-selects with fewer than two options also remain gaps. Editors only have dedicated edit scenarios, while wizard-return and action-cancel continue using native editable fields. Coverage still excludes custom field values and interaction, collapsed sections and unavailable conditions, callback business logic, and external effects. Page and action forms have no live/search endpoint; nested child uploads have no browser scenario or oversize probe. A save does not refuse values that a resolver does not offer. Relation and upload gaps are described above. Except for the definition errors above, these are logged as coverage gaps. The checks do not cover unsupported behaviour. Use declarative condition operators (`==`, `!=`, `in`, `not_in`, `truthy`, `falsy`, `>`, `<`, `>=`, `<=`); an unknown operator such as `=` is treated as always true and reported as `unknown_condition_op`. The server enforces `RequiredWhen`, and a field hidden by `VisibleWhen` is not required.

These scenarios rely on stable `data-asaka-*` attributes. Select controls expose `data-asaka-trigger`, `data-asaka-search`, `data-asaka-option="<value>"`, `data-asaka-search-option="<value>"` for async results, and `data-asaka-remove-value="<value>"`, while the field wrapper exposes `data-asaka-value` as a single string or a JSON string array. Collection controls expose `data-asaka-add-row`, `data-asaka-row`, and `data-asaka-remove-row`, and editors and file inputs expose `data-asaka-editor` and `data-asaka-file-input`.

Stable hooks for other tests are `data-asaka-form`, `data-asaka-field="<name>"`, `data-asaka-error="<name>"`, `data-asaka-wizard`, `data-asaka-step`, `data-asaka-tab` and input `name`. Projects with copied pages need `asaka install --force` to get the current hooks.

## Saved views (v0.39+)

A list's search, filters, sort, tab, group, page size and hidden columns can be saved under a name and opened again with one click from the **Views** menu next to **Columns**. A view can be shared with the team and one view per person and resource can be their default.

```go
panel.WithSavedViews(asaka.SavedViewsConfig{Enabled: true})
```

- Views are stored in `asaka_saved_views` (created by the package migration, or on first use).
- **Owner**: by default the same identity as background actions and exports (`WithNotificationRecipient`, else RBAC `ResolveUserID`, else the built-in Auth user). `SavedViewsConfig.Owner` sets a different identity for views only, for example a hash of the session id when everyone shares one recipient. When the panel can tell users apart and the owner is empty, the menu is empty and saving is `403`; a panel that cannot tell users apart shares one owner.
- **Who sees what**: your own views, and views others shared, in the same panel, resource and tenant. Only the owner can overwrite, rename or delete a view. Every route needs the resource's view permission (the list's policy and RBAC).
- **What is saved**: only parameters the list reads (`search`, `sort`, `dir`, `tab`, `group`, `per_page`, `filter_*` of the resource's filters) and toggleable columns. Unknown keys, and sorts, tabs, groups, filters or columns the resource no longer has, are dropped when a view is saved and again when it is read.
- **Default view**: opening the list with no query string at all redirects (`302`) to your default view. Any query string, such as `?page=1`, opens the list as it is.
- Routes (JSON): `GET` and `POST {prefix}/{slug}/views`, `PUT` and `DELETE {prefix}/{slug}/views/{id}`. Names are 1–100 characters and unique per owner and resource; one owner may keep 50 views per resource (`422` otherwise). The list's Inertia props carry `saved_views` and `active_view` (from `?view=<id>`). The JSON API and MCP do not use views.
- If the views cannot be read (for example the table cannot be created), the list still opens with an empty menu.
- Projects with copied pages need `asaka install --force` (or copy `pages/Admin/ResourceIndex.tsx`, the new `components/SavedViewsMenu.tsx` and `lib/i18n.ts`).

## Record history and restore (v0.40+)

The view page of a record can list its history and put a change back:

```go
panel.EnableActivityLog = true
panel.WithRecordHistory(true)
```

- It works for resources with a `Model`, when `activity_logs` has a `changes` column (the old and new value of each changed column are already written there on edits). Without these the routes are `404` and the page shows nothing; `asaka:doctor` notes a missing `changes` column.
- `GET {prefix}/{slug}/{id}/history?page=N` lists the record's entries, newest first, 20 at a time, with each changed column as label, old and new value. Columns the viewer may not see (`VisibleFor`, hidden, not in `Fields`) are left out. It needs the same permissions as the view page. Resources with a non-integer key (UUID, ULID, string) have no history: their entries have no `record_id`, so the section and the routes are not there.
- **Restore to before this change** (`POST {prefix}/{slug}/{id}/history/{entry}/restore`) puts back the old values of an update entry:
  - only columns in `Fields` that the user may edit; files, relations, repeaters, builders and similar fields are skipped and listed with a reason;
  - if a column changed again after the entry, the answer is `409` with the conflicting columns and nothing is written; the page then offers **Restore anyway** (`force`). Values are compared as stored, so a value the database writes back in another form (for example JSON in a text field that PostgreSQL reformats) can show as changed; **Restore anyway** applies it;
  - the record version the page opened with is checked as for any save (`409` when someone saved in between), also on resources with `LastWriteWins`;
  - the write is a normal update of those columns: validation, type conversion, the update policy, hooks, model events, tenant scope, and a new activity entry (`history_restored`, "Restored Order #12 to before entry #N", with its own changes). Entries that are not updates (create, delete, restore) cannot be restored (`422`).
- Values are shown as they were stored (no currency or date formatting), and the summaries stay in English, as the activity log does.
- Projects with copied pages need `asaka install --force` (or copy `pages/Admin/ResourceView.tsx`, `pages/Admin/ResourceEdit.tsx`, the new `components/RecordHistory.tsx` and `lib/i18n.ts`).

## AI-assisted development (v0.45+)

Asaka is designed so coding agents (Claude Code, Codex, Antigravity, Cursor) can build and verify complete admin panels in Go without touching React/TypeScript files:

1. **Embedded version-matched Agent Skill (`asaka.ConsumerSkill()`)**:
   - `go run github.com/qalainau/asaka/cmd/asaka install` writes `.agents/skills/asaka/SKILL.md` directly from the Asaka Go module pinned in `go.mod`, so the agent's instructions never drift behind your installed Asaka version.
   - Refresh the skill after upgrading Asaka with `go run github.com/qalainau/asaka/cmd/asaka skill --force` or `go run . asaka:skill`.
2. **Zero-TSX default install (`WithBundledUI()`)**:
   - In a new project, `asaka install` copies **no** React/TypeScript files. When `go.mod` is present, it scaffolds `admin/panel.go` (`WithBundledUI()` + `WithStrictModelColumns(true)`) and `tests/feature/admin_contract_test.go` (`asakatest.VerifyApp`).
   - Pass `--publish-ui` only when you want to copy and customize Asaka's 20 Core React/TypeScript pages under `resources/js/`.
3. **Model AST & 3-DB resource generation**:
   - `go run github.com/qalainau/asaka/cmd/asaka make:resource Order --from-model` parses Go structs in `models/` (auto-detected when `models/` exists) — reading `db:",default"`, `db:"-"`, pointer nullability, `date.Date`, `db.JSON[...]`, `TableName()`, and sibling `*_id` foreign keys — and emits `Model: asaka.Model[models.Order]()`.
   - `make:resource Order --from-db` introspects PostgreSQL, MySQL, or SQLite tables and binds `Model[T]()` automatically when a matching Go model exists.
4. **Typed constants & zero-second startup checks**:
   - Use exported constants for condition operators (`asaka.OpEq`, `OpNotEq`, `OpIn`, `OpNotIn`, `OpGt`, `OpLt`, `OpGte`, `OpLte`, `OpTruthy`, `OpFalsy`), page modes (`PageModeModal`, `PageModePage`, `PageModeSlideOver`), table layouts (`TableLayoutTable`, `TableLayoutGrid`, `TableLayoutSplit`), and relation types (`RelationHasMany`, `RelationHasOne`, `RelationBelongsToMany`). `asaka.Package` rejects unknown operators (such as `"="` instead of `"=="`) and invalid enum values at startup.
   - `panel.ValidateModels()` checks every column, saved field, filter, reorder column, default sort, and table group on `Model[T]()` resources against the Go struct without a database connection (including edit-distance typo suggestions). Call `panel.WithStrictModelColumns(true)` to enforce this check at application startup.
5. **3-DB `asaka:doctor [--json]` & one-line `asakatest.VerifyApp`**:
   - `go run . asaka:doctor` (and `asaka:doctor --json`) validates live database schemas on PostgreSQL, MySQL, and SQLite alongside `ValidateModels()`.
   - `asakatest.VerifyApp(t, admin.Panel, client, asakatest.ContractWrites())` runs `Doctor` + `CheckContract` against a standard Laravel for Go `tests.New(t)` client in one line.
6. **CSV Prototype Scaffolding & Auto-Generated Operations Manual (v0.56+)**:
   - `go run github.com/qalainau/asaka/cmd/asaka from-csv <table> <file.csv> [--write]` infers column types from a client CSV and generates a migration, Go model, Asaka resource, and sample seeder.
   - `go run . asaka:manual` (and `GET {prefix}/manual.md`) outputs a Markdown operations manual directly from your live panel definitions.

---

## Reactive `Expression` AST & Typed Form Binding (v0.53.0+)

See the full guide: [docs/reactive-forms-and-contracts.md](docs/reactive-forms-and-contracts.md).

- **Shared Server/Browser `Expression` AST**: Declare dynamic `hidden_when`, `disabled_expr`, `required_expr`, and `label_expr` rules using 12 JSON AST operators (`state`, `value`, `eq`, `in`, `gt`, `lt`, `filled`, `not`, `all`, `any`, `if`, `switch`). The browser evaluates them immediately with zero round-trips, and the server re-evaluates the exact same AST on submit—ignoring tampered values for hidden or disabled fields.
- **Typed `FillUsing` / `SubmitUsing` + `null` convention**: Bind custom pages (`asaka.FillUsing[T]`, `asaka.SubmitUsing[T]`, `asaka.PageFillUsing`, `asaka.PageSubmitUsing`) and action modals (`asaka.ActionFillUsing`, `asaka.ActionSubmitUsing`) directly to Go structs. Empty string inputs (`""`) normalize to `null` and map to `nil` pointers (`*string`, `*int64`, `*bool`), while invalid non-empty values return HTTP `422`.
- **Protocol Safety Valves**:
  - **`lock-resolution`**: Circular protection dependencies (`circular_dependency`) and rules referencing hidden controllers (`hidden_controller`) are rejected with HTTP `422` (`"code": "lock_resolution"`). On the browser, user edits stay intact when a controller locks and later unlocks a field.
  - **`saved_without_reload: true`**: When a Custom Page or Section Save writes successfully but reloading the latest state fails, the server returns `200 {"saved": true, "saved_without_reload": true, ...}` and the UI blocks duplicate submissions with a reload banner.
- **TypeScript Contract -> JSON Schema Conformance Suite**: `contract/types.ts` compiles to `contract/contract.schema.json` (`npm run contract:schema`), validated alongside shared JSON conformance fixtures under `contract/conformance/` by both Go (`go test ./asaka -run TestConformance`) and Node (`npm --prefix asaka/ui test`).

---

## Stable-Key Repeaters, `HiddenSchemaComponent` & A11y (v0.54.0+)

See [docs/reactive-forms-and-contracts.md](docs/reactive-forms-and-contracts.md) for details.

- **Repeater stable item keys & granular operations**: Repeater rows use stable `_key` identifiers instead of array indexes, emit keyed validation errors (`<field>.<item_key>.<subfield>`) that never drift across mutations, and support server-validated `add`, `add` with `after`, `delete`, `duplicate`, and `reorder` operations (`MakeAddable`, `MakeDeletable`, `MakeDuplicable`, `MakeReorderable`, `WithMinItems`, `WithMaxItems`).
- **`HiddenSchemaComponent` placeholders & partial `nodes` re-render**: Hidden components emit zero-leakage `{"type", "key", "hidden": true, "props": {}}` placeholders, and `POST {prefix}/{slug}/live` returns a `nodes` patch map so the browser replaces only changed nodes without re-rendering untouched subtrees.
- **A11y & UX refinements**: Automatic focus on the first invalid field after HTTP `422` (including keyed repeater subfields), pluralized screen-reader live announcements (`zero`/`one`/`other`) for select search counts, and `:label`-templated `aria-label` attributes on search, clear, and remove controls.

---

## Enterprise Operations: Approvals, Dry-run, Safe AI Views, Channel Audit & Business Doctor (v0.55.0+)

See the full guide with Go examples: [docs/enterprise-operations.md](docs/enterprise-operations.md).

1. **Multi-Stage Approval Flow (`Resource.Approval`)**:
   - Declarative conditional steps (`ApprovalStep.When` / `WhenFunc`), `submit` / `approve` / `reject` / `send_back` / `cancel` transitions, optional required rejection reasons, and delegated approval (`Delegates` -> records `delegated: true` and `on_behalf_of` in the audit trail).
   - Unified across the bundled UI (`ApprovalPanel.tsx`), HTTP API (`GET/POST {prefix}/{slug}/{id}/approval/{op}`), and MCP tools (`{slug}_approval_status`, `{slug}_approval_action`).
2. **Transactional Dry-run (`dry_run=true`)**:
   - Supported across Header/Row/Bulk Actions, CSV Import, and MCP write tools. Executes full validation, authorization, hooks, and SQL inside a database transaction that always rolls back, returning a structured `DryRunReport` (`target_count`, `will_create`, `will_update`, `will_delete`, `refused_count`, `error_count`, `diffs`, `errors`). `ActionModal.tsx` includes a **Preview (Dry-run)** button before execution.
3. **Natural Language -> Safe Saved View JSON (`POST {prefix}/{slug}/views/ai`)**:
   - Translates EN/JA natural language prompts into typed filter/sort/group/tab/summary queries without ever generating raw SQL. Every field, option value, and sort column is allowlist-validated against the current user's `VisibleFor` permissions; built directly into `SavedViewsMenu.tsx`.
4. **Channel-Aware Audit Trace & Declarative Business Doctor**:
   - Automatically records `channel` (`ui` | `api` | `mcp` | `csv_import` | `job` | `approval`), `source_detail`, `request_id`, `actor_id`, and `actor_name` in `activity_logs`, with `?channel=` filtering and channel filter pills in `RecordHistory.tsx`.
   - Register declarative `BusinessRule` checks on Resources (`Resource.BusinessRules`) or Panels (`panel.WithBusinessRules(...)`) to detect domain anomalies (with automatic tenant & soft-delete scoping) via `GET/POST {prefix}/business-doctor`, scheduled `panel.RunBusinessDoctor(ctx)`, notifications, and `asaka:doctor`.

---

## Business Operations, Governance & Plugins (v0.56.0+)

See the full guide with copy-paste Go examples: [docs/business-operations-and-plugins.md](docs/business-operations-and-plugins.md).

- **Data Modeling**: Atomic `HasManySync` (`Resource.HasManySyncs`), UUID/ULID key support (`WithRunKeys` / `WithRunFormKeys`), and `RelationTab.Model` with `_version` optimistic locking.
- **Back-Office Primitives**: `Resource.Numbering` (`asaka_sequences`), `Resource.PeriodLock` (blocks closed-date CUD with `422` `period_locked` + `CanBypass` audit), typed tenant-scoped `RegisterSettings[T]` (`asaka_settings`), and `Panel.WithExternalNotifiers` (Slack, Chatwork, LINE).
- **Governance & Delivery**: `GET {prefix}/permissions-matrix?format=markdown|csv`, audited `Panel.WithImpersonation`, `Panel.WithLoginLogs` (`asaka_login_logs` with IP/User-Agent/Request ID + `PruneLoginLogs`), HMAC-signed `Resource.MagicLink`, PII-masked staging dumps (`?mask=1` + `Field.MakeSensitive`), `laravel asaka:manual`, `asaka from-csv`, and `Panel.Plugin` / `RoutePlugin`.
