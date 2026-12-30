# Changelog

All notable changes to **Asaka** (`github.com/qalainau/asaka`) are documented in this file.

## [v0.65.3] - 2026-12-31

### Security
- Updated `github.com/jackc/pgx/v5` from `v5.13.0` to `v5.14.1` (and indirect `github.com/jackc/puddle/v2` to `v2.2.4`), which fixes GHSA-w722-7wvf-5whx (`sslmode=verify-ca` without a root certificate accepted a certificate for any host name), GHSA-m6r9-8553-h4xj (SQL injection in simple protocol queries through continued `E''` string literals), GHSA-xj8m-whmx-jxhc (SQL injection in simple protocol queries through unquoted identifiers), and GHSA-6h54-xp68-7vc5 (row injection through oversized `CopyFrom` fields).

### Changed
- Dependency updates: `github.com/signintech/gopdf` `v0.41.0`, `lucide-react` `1.96.0`, `@vitejs/plugin-react` `6.4.0`, and `vite` `8.4.6`. The embedded UI bundle is rebuilt.

## [v0.65.2] - 2026-12-30

### Fixed
- `Resource.FooterWidgets` now render below the list. The list page received them but never drew them; the view, create and edit pages already did.
- A column, infolist entry or form control that receives a plain JSON object shows it as JSON instead of `[object Object]`.

### Changed
- New stub `lib/string.ts` (`valueToString`), imported by the admin components. Apps that keep copied stubs get it with `asaka install --force`; the stubs are also reformatted, so expect a large diff.
- CI runs the UI tests (`npm test --prefix asaka/ui`).

## [v0.65.1] - 2026-12-30

### Security
- Updated the indirect OpenTelemetry modules (`go.opentelemetry.io/otel` and its OTLP trace exporters) from `v1.47.0` to `v1.48.0`, which fixes GHSA-g3pw-h497-xqr9 (malformed exporter headers can disclose credentials in application logs), GHSA-fjhj-hvgg-j937 (OTLP retry budget bypass can block exports), and GHSA-49pp-h3pg-v763 (malformed HTTP input can cause loss of unrelated spans in an export batch).

## [v0.65.0] - 2026-12-30

### Added
- **Media Library** (`asaka.MediaField`, `asaka.MediaColumn`, `asaka.MediaOf`, `asaka.MediaOfMany`, `asaka.AddMedia`, `asaka_media` migration): attaches files with zero-dependency Go `image` thumbnail (320 px) and preview (1280 px) generation outside DB transactions, bounded 192 MB decode memory budget, sniffed-byte content checks, alt text, ordering, and HMAC-signed upload tokens scoped to user/panel/resource/field.
- **Self-Service User Dashboards** (`Panel.WithUserDashboards(true)`, `asaka.CreateUserDashboard`, `asaka_user_dashboards` migration, `Admin/UserDashboards.tsx`): users build and optionally share stat/line/bar/table dashboards from resources they can view; every widget evaluates under the viewer's own `Policy`, `VisibleFor`, and tenant scope.
- **Content Translations** (`Panel.WithContentLocales(...)`, `Field.MakeTranslatable()`, `Column.MakeTranslatable()`, `asaka.Translation`, `asaka.ParseTranslations`, `asaka.MergeTranslation`): per-locale JSON storage with zero migration for existing plain strings and startup validation against `MakeUnique()`.
- **Shared Tag Pools** (`Field.MakeSharedTags(pool...)`, `asaka.SharedTagsColumn`, `asaka.SharedTagsFilter`, `asaka.TagsOf`, `asaka.SyncSharedTags`, `asaka_tags` / `asaka_taggables` migrations): normalized cross-resource tag pools with tenant- and permission-scoped autocomplete (`GET {prefix}/_tags/{pool}`).
- **Built-in Operational Plugins** (`asaka.HealthPlugin`, `asaka.LogViewerPlugin`, `asaka.CalendarPlugin`): one-line `Panel.Plugin(...)` extensions for system health diagnostics, searchable warnings/errors log viewing, and permission-scoped multi-resource calendars.
- **CI, Security & Docs**: `SECURITY.md`, `docs/coming-from-filament.md`, `docs/versions.md`, nightly Laravel for Go compatibility workflow (`.github/workflows/compat.yml` + `scripts/compat.sh`), exported Go API diff gate (`scripts/apidiff.sh` + CI `api` job), `gofmt` / `go mod tidy -diff` / `npm audit` gates, and `FuzzListParameters` fuzzing in CI.

## [v0.64.1] - 2026-12-30

### Fixed
- The MCP server reports version `0.64.1` (v0.64.0 still reported `0.63.0`).

### Changed
- Dependency updates: `github.com/anthropics/anthropic-sdk-go/v2` `v2.27.0`, `github.com/signintech/gopdf` `v0.40.0`, `golang.org/x/crypto` `v0.62.0`, `golang.org/x/mod` `v0.44.0` (and indirect `golang.org/x/net` `v0.65.0`), `@inertiajs/react` `3.12.0`, `lucide-react` `1.94.0`, `@types/react` `19.3.4`, and `vite` `8.4.4`. The embedded UI bundle is rebuilt.

## [v0.64.0] - 2026-12-27

### Changed
- Requires Laravel for Go `v0.7.0` (was `v0.4.0`). Updated notification examples (`Messages(ctx context.Context, user)` signature) and proxy documentation (`m.TrustedProxies`) for Laravel for Go `v0.7.0`.
- Sign-in, registration and two-factor completion now call `auth.LoginWithTwoFactor` and redirect to Laravel for Go's `two-factor.challenge` route when framework-level two-factor authentication is required.
- Signing out other devices now calls `auth.LogoutOtherDevices` directly instead of checking the password and re-saving it via `auth.UpdatePassword`.
- Login, API guard and auth-log rate limits now key on `r.IPNetwork()` instead of `r.IP()`, and `WithAccounts` login honors 429 throttling responses returned by `auth.Validate`.

## [v0.63.0] - 2026-12-17

### Added
- Duplicate refusal for queued actions and background CSV exports while matching work is already queued or running.
- New fingerprint migration for duplicate detection; run migrations when upgrading to v0.63.0.
- Asaka guards against duplicates before creating work, because queue `Unique` silently drops duplicates and leaves clients waiting for nonexistent work.

## [v0.62.0] - 2026-12-17

### Added
- Profile action to sign out of other devices with the current password, plus the `Accounts.OtherDevicesAllowed` hook for shared logins.
- `asakatest.LiveCheck`, `AssertLiveValid`, `AssertLiveInvalid` and `AssertIndexRows` helpers.

### Changed
- Signing out keeps other devices' remember cookies working.

### Docs
- Explain `SERVER_BODY_TIMEOUT` for CSV uploads over slow connections.

## [v0.61.0] - 2026-12-17

### Added
- **Live validation** on create and edit forms (Laravel for Go Precognition). Leaving a changed field checks it against the server's rules (required, formats, unique, period and schema locks, `HasManySync` rows) and shows that field's error before Save. A check never saves and never runs hooks, numbering, model events, history or notifications. On by default; `Resource.DisableLiveValidation` turns it off. New resource prop `live_validation`.
- `WithAccounts` dispatches Laravel for Go auth events that its own steps skipped: `LoginFailed` (wrong password, unknown email, wrong two-factor code), `LoginThrottled` (IP, email and account failure limits) and `Registered`. Listener errors and panics are reported and do not block sign-in.

### Fixed
- Search, filters (contains, starts with, ends with, not contains), Cmd+K, relation search, exports and PDFs treated `%` and `_` in the search text as wildcards. They now match literally on PostgreSQL, MySQL and SQLite.
- The two-factor account limit returns `Retry-After`, and a cache failure there is reported as an error instead of a 429.

## [v0.60.3] - 2026-12-17

### Fixed
- The two-factor challenge (second sign-in step) said "The code or current password is invalid" although it has no password field. It now says "The code is invalid or has already been used." (new key `authTwoFactorCodeInvalid`, en/ja/ar). Checked in a browser: enabling with a QR code, the challenge, a wrong code, a reused code and a recovery code.

## [v0.60.2] - 2026-12-17

### Fixed
- `asaka install` (published UI in `resources/js/`) did not write four files added in v0.58 and v0.59: `components/SecurityNotice.tsx`, `pages/Admin/SecurityUpdates.tsx`, `pages/Admin/Auth/TwoFactorChallenge.tsx` and `pages/Admin/Auth/TwoFactorSettings.tsx`. After `asaka install --force` the copied `AdminLayout.tsx` and `Profile.tsx` imported files that were not there, so `npm run build` failed, and the two-factor pages were missing. The installer now embeds the whole `pages`, `components` and `lib` folders, and tests check that every stub file is installed and every `@/` or relative import resolves. Apps using the bundled UI (`WithBundledUI`) were not affected.
- If your app copies the UI, run `go run github.com/qalainau/asaka/cmd/asaka@v0.60.2 install --force` and `npm install qrcode-generator`.

## [v0.60.1] - 2026-12-17

### Fixed
- The MCP server reports version `0.60.1` (v0.60.0 still reported `0.59.0`).

### Added
- README section [Upgrading to v0.60](README.md#upgrading-to-v060-laravel-for-go-v040) listing the Laravel for Go v0.4.0 changes your own code may need.
- CI rebuilds the UI bundle on Dependabot's UI dependency pull requests and starts their checks, so they no longer fail the bundle check.

## [v0.60.0] - 2026-12-17

### Changed
- Requires Laravel for Go `v0.4.0` (was `v0.3.0`). **Breaking for your app's own code:** upgrading Asaka moves your module to `v0.4.0` too, so follow Laravel for Go's [upgrade guide](https://github.com/laravel/go-framework/blob/0.x/docs/upgrade.md#v0-4-0) (`r.OnFinish` → `r.AfterResponse`, relationship `Where` callbacks and names, lowercase ULIDs, `FindByEmail` for custom user providers). See [Upgrading to v0.60](README.md#upgrading-to-v060-laravel-for-go-v040). Asaka's pages, routes and migrations are unchanged.
- Workflow retries on the system pages use `workflow.Retry`; per-request tenant cleanup uses `r.AfterResponse`.
- Dependency updates: `golang.org/x/crypto` 0.61.0, `pgx` 5.13.0, `anthropic-sdk-go` 2.21.0, `modelcontextprotocol/go-sdk` 1.9.1, `gopdf` 0.39.1, `lucide-react` 1.91.0, `vite`; GitHub Actions `checkout`, `setup-go` and `setup-node` v7. The UI bundle is rebuilt.

## [v0.59.0] - 2026-12-16

### Added
- Cross-IP account failure limits with password-reset recovery, and opt-in password spraying alerts through external notifiers.
- TOTP two-factor enrollment with QR codes, replay protection, eight hashed single-use recovery codes, and optional required enrollment for account panel sessions.
- New package migration `2026_12_16_000002_create_asaka_two_factor_table`; run migrations when upgrading. Secrets use Laravel for Go encryption.
- `Accounts.TwoFactorAllowed` can refuse confirming two-factor for some users (such as a shared demo login).
- Sign-in protection guide covering configuration, recovery and deployment limits.

### Changed
- Account login now uses `auth.Validate` + `auth.Login` so a correct password can lead to the two-factor challenge instead of a session.
- Security updates page: no empty findings table when there is nothing to fix; "—" for unknown versions.

## [v0.58.0] - 2026-12-16

### Added

- **Security update notice (`Panel.WithSecurityUpdates`)**: Off by default. Compares the running binary's Go version and module versions (`runtime/debug.ReadBuildInfo`) with the public Go vulnerability database and shows authorized users a green "No known vulnerabilities" indicator, an amber banner when vulnerabilities are found, or a grey indicator when the check failed (`OnlyWhenAffected: true` shows only the banner). `{prefix}/system/security` lists each advisory with its fix command (`go get toolchain@go…` / `go get <module>@<fixed>`), a newer Asaka release, and **Check now**. Checks run in the background on authorized visits at most once per `Interval` (24h); nothing about the app is sent. RBAC permission `system.security` → `view`. `asaka:doctor` reports findings as errors with fix commands.
- CI runs `govulncheck` daily and Dependabot watches Go modules, the UI's npm packages and GitHub Actions; new guide [Staying on Top of Security Releases](docs/security-updates.md).

## [v0.57.0] - 2026-12-16

### Added
- **Authentication Audit Logs (`Panel.WithLoginLogs` / `asaka_login_logs`)**: Automatically records login successes, failures, rate-limited attempts (with per-IP log write capping), logouts, and password resets across `WithAccounts` and `WithAuth`, capturing `ip_address`, `user_agent`, `request_id`, `email`, `user_id`, `reason`, `panel`, and `created_at` (never passwords). Includes `2026_12_16_000001_create_asaka_login_logs_table` in `asaka.Package`, `RecordLoginLog`, `PruneLoginLogs`, `OnEvent` hook, and the read-only `BuildLoginLogsResource()` (`RegisterResource: true`).

## [v0.56.1] - 2026-12-15

### Fixed
- Included `components/CodeEditorField.tsx` and `components/PermissionMatrixField.tsx` in `asaka/stubs/embed.go` so `asaka install --publish-ui` and `asaka install --force` copy all components imported by `SchemaRenderer.tsx` and `InfolistRenderer.tsx`.

## [v0.56.0] - 2026-12-15

### Added
- **Panel Plugin API (`Panel.Plugin` / `asaka.Plugin` / `asaka.RoutePlugin`)**: Single-call plugin registration with duplicate-ID protection, startup error collection, and automatic route mounting inside `Panel.Mount`.
- The built-in Roles form uses `PermissionMatrixInput(name, label string)` (default `{}`) to render a checkbox table of every resource on the current panel, grouped by navigation group.
- **MCP Enhancements (`RegisterMCP`, Tool Catalogs, Resources, Prompts, `asakatest.NewMCPPanel`)**:
  - Added `Panel.RegisterMCP(r, server)` so applications can compose Asaka's request-scoped MCP tools, resources, templates, and prompts onto an existing `*mcp.Server`.
  - Added Searchable Tool Catalogs (`MCPConfig.CatalogMode`, `CatalogMinTools`, `MaxCatalogCalls`) collapsing large tool sets into `search_tools` and `execute_tools`.
  - Auto-exposed permission- and tenant-scoped MCP Resources and Resource Templates (`asaka://panel/schema`, `asaka://schema/{slug}`, `asaka://resources/{slug}/{id}`).
  - Added `OutputSchema` and enriched `ToolAnnotations` (`Title`, `OpenWorldHint: false`, `Action.WithIdempotent()`) across MCP tools, plus declarative MCP Prompts (`MCPConfig.Prompts`, `Resource.MCPPrompts`) with startup validation.
  - Added fluent MCP test helpers in `asakatest` (`NewMCPPanel`, `NewMCP`, `CallTool`, `AssertOK`, `AssertStructuredPath`, `ReadResource`, `GetPrompt`).
- `asaka.UserRolesTab()` adds secure user role assignment management to User detail and edit screens, including super admin protection and string pivot keys. The Team demo includes Members and seeded Owner/Editor roles.
- **Permission Matrix & Audited Impersonation**: Added `Panel.BuildPermissionMatrix` (`GET {prefix}/permissions-matrix` in JSON / Markdown / CSV) and `Panel.WithImpersonation` (`POST {prefix}/impersonate` & `/impersonate/stop`, `Panel.ImpersonatingActor`) with mandatory authorization and `impersonate_started` / `impersonate_stopped` audit logs.
- **External Partner Magic Links (`Resource.MagicLink`)**: Added stateless HMAC-SHA256 signed single-record URLs (`Panel.CreateMagicLinkToken` / `CreateMagicLinkURL`) exposing allowlisted fields (`GET {prefix}/magic/{token}`), optional single-record PDF downloads (`/pdf`), and allowlisted external partner actions (`POST /action`) with expiration and audit logging.
- **PII-Masked Staging Backups (`Field.MakeSensitive` / `Field.WithMask`)**: Added `?mask=1` support to `GET {prefix}/backup.sql.gz` so sensitive fields (email, phone, custom maskers) are deterministically anonymized while streaming SQL inserts.
- **Operations Manual & CSV Prototype Scaffold**: Added `Panel.GenerateManualMarkdown` (`GET {prefix}/manual.md`) and `ScaffoldFromCSV` to infer column types from client CSV exports and generate Migration, Model, Asaka Resource, and Seeder Go source files.
- **Document Numbering (`Resource.Numbering`)**: Transaction-locked sequential document numbering (`asaka_sequences`) with prefix/separator/padding, `never`/`yearly`/`monthly`/`daily` resets, custom `DateField` and `Format`, `ReadOnly` tamper protection, `Panel.NextDocumentNumber`, and `Panel.PreviewDocumentNumber`.
- **Period Closing Lock (`Resource.PeriodLock`)**: Declarative monthly/fiscal period lock enforcing `422` (`code: "period_locked"`) across create, update (including backdating into closed periods), inline update, and delete, with `record_meta.period_locked` UI flags, optional `CanBypass` admin overrides, and `period_lock_blocked` / `period_lock_bypassed` audit log entries.
- **Typed Settings Store & Page (`LoadSettings[T]` / `SaveSettings[T]` / `RegisterSettings[T]`)**: Tenant-aware `asaka_settings` store with declarative typed Settings pages built on `CustomPage` + `PageFillUsing`/`PageSubmitUsing` and automatic `settings_updated` audit logging.
- **External Notification Adapters (`Panel.WithExternalNotifiers`)**: Zero-dependency Slack Incoming Webhook (`SlackWebhook`), Chatwork API v2 (`ChatworkNotifier`), and LINE Messaging API (`LineMessagingNotifier`) adapters with automatic dispatch from `ApprovalFlow` transitions and `BusinessDoctor` alerts.
- **Atomic `HasManySync` (`Resource.HasManySyncs`)**: Synchronizes normalized child tables (INSERT, UPDATE, DELETE/SoftDelete, `OrderColumn` ordering, and `BeforeSync` server-side subtotal/tax/total recalculation) inside the parent Resource's create/update transaction with optimistic locking (`_version`), child `Model` hook/event support, partial-update preservation, IDOR ownership rejection (`422`), and automatic View/Edit/API hydration.
- **UUID / ULID Key Support Across Actions, Reorder, and Relations**: Added key-agnostic `Action.WithRunKeys` / `Action.WithRunFormKeys` (including Dry-run support), enabled `WithEach` / `WithRunKeys` / `WithRunFormKeys`, `ReorderColumn`, and `Relations` (`has_many` / `has_one` / `belongs_to_many`) on non-integer (UUID/ULID) models while keeping registration guards only for `int64`-specific hooks and `WithRun`/`WithRunForm`.
- **Relation Manager Direct `Model` Binding & Optimistic Locking**: Added `RelationTab.Model` so relation tabs can run model hooks/events without registering a separate top-level Resource, emitted `_version` on relation list/create/update responses, and enforced `409 Conflict` stale checks on relation updates when `_version` is supplied.

### Fixed
- Relation tabs now show the server's reason when a delete or detach is refused (for example, removing the last super admin role) instead of leaving the row in place silently. `UserRolesTab()` no longer offers roles the user already holds.
- Corrected the `RBACConfig.RegisterRolesResource` comment: registering Access Control › Roles is opt-in and defaults to false.

## [v0.55.1] - 2026-12-14

### Documentation
- Added comprehensive guides `docs/reactive-forms-and-contracts.md` and `docs/enterprise-operations.md` covering v0.53.0–v0.55.0 features (`Expression` AST, typed `FillUsing`/`SubmitUsing` + `null` convention, `lock-resolution`, `saved_without_reload`, stable-key Repeaters, `HiddenSchemaComponent` + `nodes`, A11y, `ApprovalFlow`, transactional `dry_run=true`, safe AI Saved Views, Channel Audit Trace, and declarative Business Doctor).
- Updated `README.md` and the embedded Agent Skill (`asaka.ConsumerSkill()`) so Go module consumers receive the latest documentation and agent guidance.

## [v0.55.0] - 2026-12-14

### Added
- **Multi-stage Approval Flow (`ApprovalFlow`)**: Declarative multi-stage approvals on Resources with conditional step branching (`Expression` / `WhenFunc`), `submit` / `approve` / `reject` / `send_back` / `cancel` transitions, required rejection reasons, and delegated approval (`delegated`, `on_behalf_of`) audited consistently across UI (`ApprovalPanel.tsx`), HTTP API (`/{slug}/{id}/approval/{op}`), and MCP tools (`{slug}_approval_status`, `{slug}_approval_action`).
- **Transactional Dry-run (`dry_run=true`)**: Shared dry-run support across Header/Row/Bulk Actions, CSV Import, and MCP write tools. Runs real validation, authorization, hooks, and SQL inside a database transaction that always rolls back, returning a structured `DryRunReport` (`target_count`, `will_create`, `will_update`, `will_delete`, `refused_count`, `error_count`, `diffs`, `errors`) with a built-in "Preview (Dry-run)" flow in `ActionModal.tsx`.
- **Natural Language -> Safe Saved View JSON (`POST /{slug}/views/ai`)**: Generates structured, allowlist-sanitized filter/sort/group/tab/summary queries from natural language prompts (EN/JA, with LLM or deterministic fallback) without ever producing raw SQL; rejects unauthorized or `VisibleFor`-hidden columns and integrates with `SavedViewsMenu.tsx` for immediate apply & save.
- **Channel-Aware Audit Trace & Declarative Business Doctor**:
  - Automatically records ingress provenance (`channel`: `ui` | `api` | `mcp` | `csv_import` | `job` | `approval`, `source_detail`, `request_id`, `actor_id`, `actor_name`) in `activity_logs` and adds `?channel=` filtering + channel filter pills in `RecordHistory.tsx`.
  - Adds declarative `BusinessRule` checks on Resources and Panels (`Panel.RunBusinessDoctor`, `GET/POST {prefix}/business-doctor`, optional notifications, and `asaka:doctor` CLI integration) with automatic tenant scoping, soft-delete filtering, and direct record links.

## [v0.54.0] - 2026-12-14

### Added
- **Repeater Stable Item Keys & Server-Validated Operations**: Repeater items now use stable per-item keys (`_key`) with granular operations (`add`, `add` with `after`, `delete`, `duplicate`, `reorder`) re-validated on the server (`addable`, `deletable`, `duplicable`, `reorderable`, `min_items`, `max_items`). Subfield validation errors are keyed as `<field>.<item_key>.<subfield>` so row insertions, deletions, and reorders never shift error bindings.
- **`HiddenSchemaComponent` Placeholders & Partial `nodes` Re-render**: Hidden schema components (by permissions or `hidden_when`) emit zero-leakage `{"type", "key", "hidden": true, "props": {}}` placeholders that preserve tree positions without exposing props, values, or children. Live form updates return a `nodes` patch map so the frontend swaps only changed nodes while preserving untouched node references.
- **A11y & UX Refinements**:
  - Automatic focus on the first validation error field after HTTP 422 responses across Create, Edit, Custom Page, and Action Modal forms (including keyed repeater subfields).
  - Pluralized search result count live announcements (`zero`/`one`/`other`) and `:label`-templated `aria-label` attributes on SearchableSelect / MultiSelect search, clear, and remove controls.
- **Contract & Conformance Expansion**: Extended `contract/types.ts` and regenerated `contract/contract.schema.json` (20 definitions) with `RepeaterOperation`, `RepeaterState`, `RepeaterOperationErrorResponse`, `HiddenSchemaComponent`, and `LiveUpdateResponse`, plus shared conformance fixtures (`repeater_operations.json`, `hidden_and_nodes.json`).

## [v0.53.0] - 2026-12-14

### Added
- **Shared Server/Browser `Expression` AST**: Added a JSON AST (`asaka.Expression` and `asaka/stubs/lib/expression.ts`) with 12 operators (`state`, `value`, `eq`, `in`, `gt`, `lt`, `filled`, `not`, `all`, `any`, `if`, `switch`) for zero-roundtrip client-side reactivity (`hidden_when`, `disabled_expr`, `required_expr`, `label_expr`) with matching server-side re-evaluation that ignores tampered inputs for hidden or disabled fields.
- **Typed `FillUsing` / `SubmitUsing` with `null` convention**: Added generic `FillUsing[T]`, `SubmitUsing[T]`, `PageFillUsing[T]`, `PageSubmitUsing[T]`, `ActionFillUsing[T]`, and `ActionSubmitUsing[T]` helpers for binding custom pages and action modals directly to Go structs; empty string inputs (`""`) normalize to `null` and map to `nil` pointers (`*string`, `*int64`, etc.).
- **TypeScript Contract -> JSON Schema & Conformance Suite**: Added `contract/types.ts`, `npm run contract:schema` (`contract/generate-schema.mjs` -> `contract/contract.schema.json`), language-agnostic JSON fixtures under `contract/conformance/`, and Go + Node conformance test suites (`asaka/conformance_test.go`, `asaka/ui/scripts/expression-conformance.test.mjs`).
- **Protocol Safety Valves (`saved_without_reload` & `lock-resolution`)**:
  - Custom page and section saves return `200 {"saved": true, "saved_without_reload": true, ...}` when a write succeeds but post-save state reload fails; the bundled UI blocks double submission and prompts the user to reload.
  - `ResolveSchemaLocks` rejects circular protection dependencies (`circular_dependency`) and rules referencing hidden controllers (`hidden_controller`) with `422 {"code": "lock_resolution", ...}`, while browser forms preserve user edits across lock/unlock cycles.

## [v0.52.1] - 2026-12-13

### Fixed
- Fixed `2026_12_13_000002_add_panel_to_asaka_notifications` migration on PostgreSQL: check `information_schema.columns` (and `pragma_table_info` on SQLite) before running `ALTER TABLE ... ADD COLUMN IF NOT EXISTS "panel"` so an existing table without the `panel` column never aborts the migration transaction (`SQLSTATE 25P02`).

## [v0.52.0] - 2026-12-13

### Breaking
- **Isolated upload URLs and storage per panel outside `public/`**: uploads are now served per panel at `{prefix}/uploads/{filename}` (wrapped with that panel's own guard) instead of the shared `/uploads/asaka/{filename}` route, and default local storage moved from `public/uploads/asaka/` to `storage/app/private/asaka/uploads/<panel-id>/` (and `asaka/uploads/<panel-id>/` on `WithUploadDisk`). Previously, a public panel mounted before an authenticated panel could serve the authenticated panel's uploads without authentication, and static web servers serving `public/` could bypass upload security headers.

### Security
- **Dashboard scoping**: `handleDashboard` now queries `orders`/`customers` summary aggregates only when both resources are registered on the current panel, permitted by `Policy.CanView`, free of per-record `CanViewRecord`/hidden-field restrictions, and scoped via `appendReadWhere` (tenancy, `ReadScope`, `SoftDeletes`). Fallback KPIs also filter by `Policy.AllowsView`.
- **RBAC wildcard escalation**: stripped the `"*"` resource wildcard when checking RBAC permissions for the built-in `roles` resource so wildcard roles cannot modify `asaka_roles` to escalate to `super_admin`.
- **Upload & SVG hardening**: added XML token validation for `.svg` uploads (rejecting `<script>`, `<foreignObject>`, `<animate>`, `on*` event handlers, active URI schemes, and `DOCTYPE`/`ENTITY` declarations).
- **Notification & SSE isolation**: `WithAuthGuard` panels now resolve `auth.ID(r)` and disable broadcast notifications by default; added a `panel` column (`2026_12_13_000002_add_panel_to_asaka_notifications`) and per-panel SSE hub scoping; omitted raw comment text from `@mention` notifications; validated `Notification.WithAction` and `InfolistEntry.WithURL` URLs.
- **Per-record policy enforcement**: enforced `Policy.CanViewRecord` in synchronous CSV/PDF exports, refused async CSV exports on `CanViewRecord` resources, and excluded `CanViewRecord` tables from `backup.sql.gz`.
- **Mass assignment & DoS hardening**: enforced `ReadOnly`, `Disabled`, `SkipSave`, and `HiddenOn("edit")` on inline updates and form saves; passed `"create"` to sync CSV import; added JSON/CSV body size limits, bulk `selection.except` ceiling, in-process async CSV concurrency semaphore (429) and stale local file cleanup, and opt-in `Resource.RequireVersion` for strict optimistic locking.
- **Additional hardening**: fail-closed `Tenancy.ListTenants == nil` on tenant switch, target-table tenant scoping for relation options on `SkipTenant` resources, custom page `InfolistSchema` `VisibleFor` and navigation `CanAccess` filtering, soft-deleted row update guard, CSV leading-whitespace/newline formula neutralization, Presence `viewer.ID` ownership binding, Anthropic raw content block allowlist, `ResourceCreate.tsx` CSRF headers, frontend action URL validation, and `asaka serve` `Host` header validation + generator name validation.
- **Runtime metadata**: omitted `goroutines` and `backup_enabled` from `panelMeta` on unauthenticated screens.
- Rebuilt embedded UI bundle (`asaka/ui/dist`) and updated the MCP server version to `0.52.0`.

## [v0.51.0] - 2026-12-13

### Fixed
- **Closed a server validation hole in repeater rows and builder blocks: a hand-made request could previously save any relation ID or any panel-uploaded file in child fields.** Child `belongs_to` fields now refuse unknown or out-of-scope IDs, and child `file_upload` fields enforce `Accept` and `MaxSizeKB` for panel upload URLs. Errors are keyed on the parent field with the row number, builder block label where applicable, and child label.
- Resource create and edit pages now resolve `OptionsResolver` options on page load: field defaults are overlaid with replica values on create or the record after `BeforeFill` on edit. Successful results are sent in `relation_options`, which the schema renderer uses before field-defined options; resolver errors leave the existing options unchanged. Previously, resolver-only lists could stay empty until a live field changed.

### Added
- Resource create/edit contract checks for async `belongs_to` search (`search_endpoint`, `search_sample`) and initial `OptionsResolver` options (`options_from: "resolver"`), plus live `AfterStateUpdated` checks through `live_endpoint`. Live updates must name fields in the form; manifest generation never calls the hook.
- Browser scenarios `<form>-<field>-search`, `<form>-<field>-live`, and `<form>-<field>-renders` for async search, live completion without errors, and custom rendering without the missing-component fallback. Resolver choose scenarios wait for the option/control. Added `data-asaka-search-option`, `data-asaka-custom-missing`, `data-asaka-live`, and `data-asaka-live-error`; no new step actions.
- Nested upload metadata (`children`, `block_type`, `row_sample`, upload constraints and samples) and `ContractWrites()` child outside-`Accept` rejection and valid-row probes.
- Demo (`demo.asakago.com`): Form Showcase examples for title-to-slug updates, async customer search, country-to-city options, and checklist evidence uploads; Actions page examples for Freeze / Unfreeze Deploys (`WithVisible`) and Deploy Now (`WithDisabled`).

### Changed
- Manifest version is now `"3"`; the checker accepts `"1"`, `"2"`, and `"3"`.
- Replaced blanket gaps `belongs_to_async_search`, `options_resolver`, `after_state_updated`, and `custom` with `belongs_to_async_search_no_endpoint`, `options_resolver_empty_at_start`, `options_resolver_no_live_endpoint`, `after_state_updated_no_sample`, `after_state_updated_no_live_endpoint`, `custom_value_unknown`, and `nested_file_upload_browser`.
- Custom values and interaction remain unchecked. Page/action forms have no live/search endpoint; nested child uploads have no browser scenario or oversize probe. Saving does not reject a value just because its resolver does not offer it.
- Rebuilt embedded UI bundle (`asaka/ui/dist`) and updated the MCP server version to `0.51.0`.

## [v0.50.0] - 2026-12-13

### Breaking
- **Standardized all Inertia page prop names to `snake_case`** (no compatibility aliases). Previously, index/dashboard and CRUD pages mixed camelCase and `snake_case` keys. Renamed props:
  - `panelTitle` → `panel_title` (`Admin/Dashboard`, `Admin/ResourceIndex`)
  - `relationOptions` → `relation_options` (`Admin/ResourceIndex`)
  - `headerWidgets` → `header_widgets` (`Admin/ResourceIndex`)
  - `footerWidgets` → `footer_widgets` (`Admin/ResourceIndex`)
  - `recordMeta` → `record_meta` (`Admin/ResourceIndex`)
  - `serverMs` → `server_ms` (`Admin/Dashboard`, `Admin/ResourceIndex`)
  - `bulkResult` → `bulk_result` (`Admin/ResourceIndex`)
  - `statusBreakdown` → `status_breakdown` (`Admin/Dashboard`)
  - `topCustomers` → `top_customers` (`Admin/Dashboard`)
  - `recentOrders` → `recent_orders` (`Admin/Dashboard`)
  - `dashboardFilters` → `dashboard_filters` (`Admin/Dashboard`)
  - `activeFilters` → `active_filters` (`Admin/Dashboard`)
  - `pollIntervalSec` → `poll_interval_sec` (`Admin/Dashboard`)
  - `recordHistory` → `record_history` (`Admin/ResourceView`, `Admin/ResourceEdit`)
  - `recordVersion` → `record_version` (`Admin/ResourceView`, `Admin/ResourceEdit`)
  - `gaId` → `ga_id` (`Admin/Dashboard`, `Admin/ResourceIndex`)

### Changed
- Rebuilt embedded `WithBundledUI` bundle (`asaka/ui/dist`) and updated embedded UI stubs (`Dashboard.tsx`, `ResourceIndex.tsx`, `ResourceView.tsx`, `ResourceEdit.tsx`) and `asakatest` contract checks to use the new `snake_case` prop names.
- Updated MCP server version to `0.50.0`.

## [v0.49.0] - 2026-12-13

### Added
- **Built-in Product Tour (`Panel.WithProductTour(TourConfig)`):** Zero-dependency spotlight product tour built into `AdminLayout` that automatically generates permission-aware steps (`welcome`, `sidebar`, `tenant-switcher`, `global-search`, `notifications`, `theme`, `resource:create`, `resource:search`) from the panel layout and visible resources, with `Version`-scoped `localStorage` completion, header compass replay button, `?tour=1` direct link trigger, `Include`/`Exclude`, custom `Steps` override/append and cross-page Inertia `Route` jumps, and configurable typography (`TitleFontSizePx`, `BodyFontSizePx`, `MaxWidthPx`).

### Changed
- Embedded UI stubs now include `components/ProductTour.tsx` (36 stub files), rebuilt embedded `WithBundledUI` bundle (`asaka/ui/dist`), and updated MCP server version to `0.49.0`.

## [v0.48.1] - 2026-12-13

### Added
- **Table Styling in Theme Editor & `Panel.WithTheme(ThemeConfig)`:** Added optional table theme fields (`TableCellPaddingXPx`, `TableCellPaddingYPx`, `TableFontSizePx`, `TableHeaderFontSizePx`, `TableRadiusPx`, `TableRadiusNone`) that inherit the corresponding form field tokens by default and can be overridden independently.
- **Form / Table Tabs & Same-as-Form Toggle:** The header Theme Editor now includes **Form** and **Table** tabs with a **Same as Form** sync toggle, per-tab preset application when unlinked, live CSS variables (`--asaka-table-px`, `--asaka-table-py`, `--asaka-table-font-size`, `--asaka-table-header-font-size`, `--asaka-table-radius`) across `ResourceIndex`, `RelationManagerPanel`, `WidgetRenderer`, `Dashboard`, and `SystemPage`, and copyable Go snippets covering both shared and split configurations.

### Changed
- Rebuilt embedded `WithBundledUI` bundle (`asaka/ui/dist`) and updated MCP server version to `0.48.1`.

## [v0.48.0] - 2026-12-13

### Added
- **Live Form Field Theme Editor (`Panel.WithTheme(ThemeConfig)`):** Built-in panel theme configuration and interactive header Theme Editor for tuning field vertical spacing (`--asaka-field-gap`, `4px–48px` applied consistently across `Section`, `Grid`, `Tabs`, `Tab`, `Split`, `Repeater`, and `Builder` containers), horizontal/vertical input padding, label and input font sizes, and border radius in real time, with one-click copyable Go (`WithTheme`) and CSS variable snippets.
- **`panel.server_label`:** Servers running on another runtime can override the runtime label shown in the server timing badge (default `"Go + PG"`).

### Fixed
- Preserve success flash toasts on resource creation (`ResourceCreate`) and custom page form submissions (`CustomPage`) by setting `redirect: 'manual'` on `fetch` saves so the server redirect's flash session survives until Inertia navigation/reload.
- Modal and slideover forms (`ResourceIndex`) now submit via `fetch` like the dedicated create and edit pages, rendering `422` / `409` server validation errors inline under the fields instead of opening Inertia's full-screen error modal.

### Changed
- Rebuilt embedded `WithBundledUI` bundle (`asaka/ui/dist`) and updated MCP server version to `0.48.0`.

## [v0.47.0] - 2026-12-13

### Added
- **Realtime presence & field-level focus (`CollaborationConfig.Presence`):** `Panel.WithCollaboration` displays active collaborators viewing or editing record detail (`ResourceView`), record edit (`ResourceEdit`), and custom pages (`CustomPage`), plus live per-field focus badges over Asaka's existing single `/notifications/stream` SSE connection with zero external WebSocket daemons. Presence rooms are isolated by `(panel, target, tenant)`, clamp read-only viewers to `view` mode, strip `VisibleFor`-hidden field names per subscriber, preserve the anti-oracle stream invariant of `/notifications/stream`, and clean up immediately on SSE disconnect or `pagehide`.
- **Record & custom-page comments with `@mentions` (`CollaborationConfig.Comments`):** Adds `asaka_comments` to `asaka.Package` migrations (tested across PostgreSQL, MySQL 8.4, and SQLite) with live SSE create/update/delete synchronization, owner-only edits and deletes (`CanDeleteComment` moderator hook), `@mention` keyboard autocomplete, persistent `Bell` notifications with direct record/page action links, and multi-tenant directory isolation.
- **Live collaborative form & rich-text editing (`CollaborationConfig.LiveFields`):** Watching edit tabs fetch caller-scoped `GET {prefix}/_collab/state` on remote saves (`AllowsViewRecord`, `BeforeFill`, and `VisibleFor` enforced), automatically adopting untouched fields with an `Updated live` badge and advancing `_version` while preserving dirty inputs with inline one-click **Use remote** / **Keep mine** conflict resolution. `RichEditorInput` and `MarkdownEditorInput` sync concurrent keystrokes live via `POST {prefix}/_collab/doc` using a zero-dependency, HTML-tag-aware 3-way token merge (`asaka.MergeCollabText`) with server-side HTML sanitization and selection-preserving DOM updates. Individual resources and pages can opt out via `DisablePresence`, `DisableComments`, and `DisableLiveFields`.

### Fixed
- Fixed `asaka/ui` `form-contract.test.mjs` isolated `FieldNodeView` harness so `FIELD_INPUT_CLASS` / `FIELD_LABEL_CLASS` style constants are bound in both test scopes.

### Changed
- Embedded UI stubs now include `components/Collaboration.tsx` (35 stub files), and MCP server version is `0.47.0`.

## [v0.46.0] - 2026-12-13

### Fixed
- **Enforce `file_upload` `Accept` and `MaxSizeKB` at form save for panel upload URLs only:** Previously, a hand-made request could upload any panel-permitted file and save its `/uploads/asaka/<basename>` URL even when it violated a field's type or size restrictions. Form saves now validate `Accept` and `MaxSizeKB` for `/uploads/asaka/<basename>` URLs only, leaving other URLs unchanged. `Accept` matches comma-separated extensions, exact MIME types, MIME wildcards, and `*/*` against the extension table without reading files. `MaxSizeKB` checks storage `Size` metadata or local `stat`, allowing missing or unreadable files while surfacing bad disk configuration errors. Enforcement covers resource create and update (including model-backed writes), inline edits, action forms, page submits and page actions, related record create and update, pivot attach, and create-option forms; nested repeater and builder child uploads are not checked, matching `belongs_to` validation coverage. Upload endpoint behavior is unchanged, retaining panel-wide extension/content checks and the client-supplied size limit capped at 20 MB.

### Added
- **`ContractWrites` upload enforcement probes:** After a valid upload and create, `ContractWrites` now probes outside-`Accept` uploads using built-in `png`, `txt`, `csv`, and `pdf` samples and probes oversized uploads at `MaxSizeKB + 1` KB when `0 < MaxSizeKB <= 1024`, sending a larger size allowance on the upload request so save-time validation is tested. Manifest version stays `2` and adds `upload_reject_file` and `upload_oversize_file` (`name`, `mime`, and `base64`, matching `upload_file`). Added gaps `upload_accept_no_outside_sample`, `upload_max_size_no_sample`, and `upload_max_size_too_large_to_probe`, and removed `upload_accept_not_enforced` and `upload_max_size_not_enforced`. Every successful uploaded URL is logged, and `contract.<ext>` probe files are stored as `*_contract.<ext>` for existing cleanup.

### Changed
- Updated MCP server version to `0.46.0`.

## [v0.45.0] - 2026-12-13

### Added
- **Embedded application-developer Agent Skill (`asaka.ConsumerSkill()` / `asaka skill` / `laravel asaka:skill`):** Ships a slim, version-matched `.agents/skills/asaka/SKILL.md` inside the Go module and writes it automatically during `asaka install`.
- **Go model AST & 3-DB resource generators (`make:resource --from-model` & `--from-db`):** `asaka make:resource <Name> --from-model` (auto-detected when `models/` contains `<Name>`) parses Go structs in `models/` (respecting `db:",default"`, `db:"-"`, pointers, `date.Date`, `db.JSON[...]`, `TableName()`, `SoftDeletes`, and sibling `*_id` foreign keys) and emits `Model: asaka.Model[models.<Name>]()`. `--from-db` now introspects MySQL and SQLite in addition to PostgreSQL, binding `Model[T]()` automatically when a matching Go model exists.
- **Typed constants & startup / model column validation:** Exported constants for condition operators (`OpEq`, `OpNotEq`, `OpIn`, `OpNotIn`, `OpGt`, `OpLt`, `OpGte`, `OpLte`, `OpTruthy`, `OpFalsy`), page modes (`PageModeModal`, `PageModePage`, `PageModeSlideOver`), table layouts (`TableLayoutTable`, `TableLayoutGrid`, `TableLayoutSplit`), relation types (`RelationHasMany`, `RelationHasOne`, `RelationBelongsToMany`), and callout tones. `asaka.Package` rejects unknown condition operators (such as `"="` instead of `"=="`) and invalid enum values at startup. Added `Panel.ValidateModels()` (zero-DB model column check with edit-distance typo suggestions) and `Panel.WithStrictModelColumns(true)`.
- **3-DB `asaka:doctor` & `--json` output:** `Panel.Doctor(ctx)` and `asaka:doctor` now validate live schemas on **PostgreSQL**, **MySQL**, and **SQLite** (alongside `ValidateModels()`), with structured JSON output via `asaka:doctor --json`.
- **One-line `asakatest.VerifyApp` helper:** `asakatest.VerifyApp(t, admin.Panel, client, ...)` verifies a panel against a standard Laravel for Go `tests.New(t)` client in a single call — temporarily enabling the contract manifest (even after `tests.New(t)` mounted the app), running `panel.Doctor(ctx)` (`WithoutDoctor()` to skip), isolating `ContractSavedViewsBrowser()` / `ContractSavedViews(nil)` in `client.NewBrowser()`, and cleaning up `*_contract.*` test uploads.

### Changed
- **`asaka install` now defaults to `WithBundledUI()` (zero copied UI files):** In a fresh project without `resources/js/pages/Admin/Dashboard.tsx`, `asaka install` copies no React/TypeScript files, installs `.agents/skills/asaka/SKILL.md`, and scaffolds `admin/panel.go` (`WithBundledUI()`) plus `tests/feature/admin_contract_test.go` when `go.mod` is present. Pass `asaka install --publish-ui` to copy Asaka's 20 Core React/TypeScript files into `resources/js/`; existing apps that already copied `Dashboard.tsx` continue updating their published UI stubs on `asaka install --force`.
- Updated MCP server version to `0.45.0`.

## [v0.44.0] - 2026-12-13

### Added
- `belongs_to` contract coverage: samples one tenant- and scope-allowed record ID, sends nonexistent ID `2147483000` in `ContractWrites` expecting HTTP `422`, selects preloaded non-async relations in browser scenarios, supports multi-value `belongs_to` with one sampled candidate, and logs `belongs_to_no_record` and `belongs_to_async_search` gaps.
- File upload contract coverage: manifest fields `upload_endpoint`, `accept`, `max_size_kb`, `upload_file` (`{name, mime, base64}`), and `upload_gap`; `ContractWrites` multipart `POST` of tiny PNG/TXT/CSV/PDF samples matching `Accept` for editable available fields before allowed creates; browser `setInputFiles` step with `wait_fn` waiting for `data-asaka-uploaded-file`; and upload gaps (`upload_accept_not_enforced`, `upload_max_size_not_enforced`, `uploads_disabled`, `upload_endpoint_unavailable`, `file_upload_no_sample`).

### Changed
- **Resource header actions now evaluate `Visible` and `Disabled` callbacks with a `nil` record:** hidden actions are omitted from the page and return HTTP `403` on `POST`; disabled actions render disabled buttons and return HTTP `403` on `POST`. Migration: callbacks shared between header and row actions must handle a `nil` record. The API and MCP already refused such an action; the page and a plain web request now agree with them. A custom page's hidden header action is left off the page and answers `404`.
- Updated contract manifest schema to version `2`; the checker accepts versions `1` and `2`.
- Updated MCP server version to `0.44.0`.

## [v0.43.1] - 2026-12-12

### Fixed
- A create or save that left out a `CustomField` wrote an empty string, which an integer column refuses (HTTP 500). A custom field that is left out now takes its `WithDefault` value. Found by the valid-create check.
- A resume action pressed from the web took its record id only as a number; text (`"ids": ["12"]`) was answered "Select exactly one record." It now takes both, like every other action.
- MCP implementation version now reports `0.43.1`.

## [v0.43.0] - 2026-12-12

### Added
- `ContractWrites()` sends one valid sample create per allowed resource form and posts every row, header and bulk handler action the identity is not offered and fails unless it is refused (403, 404, or a redirect with `X-Asaka-Done: 0`). A refused sample create (422) logs the fields and messages as a coverage gap; server errors fail.
- `asakatest.ContractActions(skip ...string)` runs offered handler actions once, with form samples, after the other checks. Skip actions that change the identity or remove the sample. Mail, HTTP and other external effects survive a database rollback.
- `asakatest.ContractSavedViews(other func(*http.Request))` checks private/shared visibility and owner-only updates and deletes, checks the owner's view stays unchanged, and removes the test views. An owner resolver that gives both identities the same owner fails explicitly.
- The manifest includes field samples and initial values, handler action scopes, endpoints and offered flags, and saved view endpoints for resources the identity may view.
- `<route>-choose-<field>` exercises static native and searchable selects, with multi-select picking two options and then removing one; static searchable selects and multi-selects can also drive visible and required scenarios when both condition states can be reached.
- `<route>-rows-<field>` adds one `repeater`, `builder`, or `key_value` row, checks the count, fills the first plain input if present, removes the added row, and checks the original count.
- `<route>-edit-<field>` fills `rich_editor`, `markdown_editor`, and `code_editor` fields and checks the text. Each scenario starts with `page.goto` and never submits the form.
- These scenarios rely on stable `data-asaka-*` attributes. Select controls expose `data-asaka-trigger`, `data-asaka-search`, `data-asaka-option="<value>"`, and `data-asaka-remove-value="<value>"`, while the field wrapper exposes `data-asaka-value` as a single string or a JSON string array. Collection controls expose `data-asaka-add-row`, `data-asaka-row`, and `data-asaka-remove-row`, and editors and file inputs expose `data-asaka-editor` and `data-asaka-file-input`.
- MCP implementation version now reports `0.43.0`.

### Fixed
- **A row action hidden or disabled for a record still ran when its URL was posted by hand.** `Visible` and `Disabled` were checked for API requests and queued actions, but a plain web request checked only the policy and `Authorize`. They are now checked for every request; such a record is refused like a policy refusal (the redirect's result names it, and nothing runs). Found by the new hidden-action check.
- A row or bulk action's redirect now carries `X-Asaka-Done: <n>`, the number of records it ran on, so a client without the session can tell that nothing ran.

## [v0.42.0] - 2026-12-12

### Added
- `asakatest.CheckContract` now sends its invalid requests (required left empty, `RequiredWhen` on and off, a hidden required field, a number outside min/max) to edit forms and to custom pages with a form, not only to create forms. Every request is built to be refused, so nothing is saved.
- It checks the view page and the record history (`{prefix}/{slug}/{id}/history`) for fields hidden from the role, as it already did for create and edit pages.
- `asakatest.ContractWrites()` (opt-in, because it saves): on each edit form it saves the record's own values with every read-only field (`EditableFor`, `NotEditable`) changed, then reads the record again and fails if a read-only value changed. A save the app refuses for another reason is logged as a coverage gap.
- MCP implementation version now reports `0.42.0`.

### Fixed
- The contract manifest looked for each resource's sample record through the connection pool, so inside a transaction (a test that rolls back) it found none and left out the edit and view routes. It now uses the request's connection.
- `CheckContract` sent "required left empty" by leaving the key out. The server fills a missing key with the field's default, so a required select with a default looked unenforced. The value is now sent empty.

## [v0.41.0] - 2026-12-12

The Loupe CLI is no longer developed, so the manifest Asaka served for it is now Asaka's own form contract, checked with `go test` and Playwright.

### Breaking
- `LoupeConfig`, `LoupePersona`, `LoupeCookie` and `Panel.WithLoupe` are now `ContractConfig`, `ContractPersona`, `ContractCookie` and `Panel.WithContract`. There are no compatibility aliases.
- The manifest URL is now `{prefix}/_contract/manifest.json`; the old URL is removed. The demo enables it with `ASAKA_CONTRACT=1`.
- The manifest's `laravel_cases` key is now `cases`. Its JSON version stays `"1"`.

### Added
- `asakatest.CheckContract` and `Harness.CheckContract` check form definitions, invalid create requests and hidden fields in Inertia props. `ContractAs` prepares each request for a role; `asakatest.New` enables an unconfigured manifest before mounting.
- The README has a Playwright step runner and spec that run the generated form scenarios for the signed-in role. No scenario submits a form.
- README section **Form contract checks** replaces **Visual tests with Loupe**. The MCP server reports `0.41.0`.

## [v0.40.1] - 2026-12-12

### Security
- `golang.org/x/net` v0.62.0 → v0.64.0 (GO-2026-7051, GO-2026-7052) and `golang.org/x/crypto` v0.59.0 → v0.60.0, which it needs.
- `go.mod` names `toolchain go1.27.5`, so Asaka's own builds and CI use the standard library with the fixes for GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and GO-2026-7052. The `go` line stays `1.27`: build your app with Go 1.27.5 or later to get the same fixes.
- MCP implementation version now reports `0.40.1`.

## [v0.40.0] - 2026-12-11

### Added
- Record history and restore: `Panel.WithRecordHistory(true)` adds a **History** section to the view page of resources with a `Model` (needs `EnableActivityLog` and an `activity_logs.changes` column). It lists the record's changes, newest first, without columns the viewer may not see, and **Restore to before this change** puts back the old values of an update through the normal save path (validation, update policy, hooks, model events, tenant, stale check, a new `history_restored` activity entry). Only columns the user may edit are restored; columns changed again since are a `409` until **Restore anyway**. Routes: `GET {prefix}/{slug}/{id}/history`, `POST {prefix}/{slug}/{id}/history/{entry}/restore`. Tested on PostgreSQL, MySQL and SQLite.
- `asaka:doctor` notes `WithRecordHistory` without a `changes` column.
- MCP implementation version now reports `0.40.0`.

## [v0.39.0] - 2026-12-11

### Added
- Saved views: `Panel.WithSavedViews(asaka.SavedViewsConfig{Enabled: true})` adds a **Views** menu to every list. Save the current search, filters, sort, tab, group, page size and hidden columns under a name, open it again, overwrite, rename or delete it, share it with the team, and make one view your default (a list opened with no query string goes to it). Views are per panel, resource and tenant; only the owner changes a view; every route needs the resource's view permission. `SavedViewsConfig.Owner` names the owner for views only. Stored in `asaka_saved_views` (package migration, or created on first use) on PostgreSQL, MySQL and SQLite.
- MCP implementation version now reports `0.39.0`.

## [v0.38.0] - 2026-12-11

### Fixed
- MySQL and SQLite: the built-in Auth and Profile pages, opt-in RBAC, relation managers, the query builder, dashboard widgets that query your tables, global search (`Cmd+K`), live-form option creation, drag-and-drop reorder, restoring soft-deleted rows and PDF export with search no longer use PostgreSQL-only SQL.
  - RBAC creates `asaka_roles` and `asaka_user_roles` at runtime with the DDL of your database (before, only PostgreSQL's), checks for them without `to_regclass`, and upserts roles with `ON DUPLICATE KEY UPDATE` on MySQL.
  - Case-insensitive search in relation managers, the query builder, CSV export with filters, option search and the dashboard uses the dialect's `ILIKE` (`LOWER(...) LIKE LOWER(...)` on MySQL and SQLite). The query builder's "does not contain" works the same way.
  - Table totals cast with the dialect instead of `::float8`, and sorting by a relation label or grouping puts NULLs last on MySQL too (`Dialect.OrderNullsLast`).
  - The demo dashboard finds its `orders` and `customers` tables on MySQL and SQLite.

### Added
- Real-database tests for all of the above (`asaka/realdb_features_test.go`), run in CI on PostgreSQL 16, MySQL 8.4 and SQLite. MySQL and SQLite are no longer marked experimental for the features the tests cover; see Status in the README for what is not yet tested.
- MCP implementation version now reports `0.38.0`.

## [v0.37.2] - 2026-12-11

### Fixed
- Placeholder text in form fields, filters and search boxes meets WCAG AA in light and dark mode: `placeholder:text-slate-500` with `dark:placeholder:text-slate-400` on every field, instead of Tailwind's default (half-transparent current text colour, about 4:1 in light and 2:1 in dark). Stubs already copied into an app are not changed; the same classes can be added there.
- MCP implementation version now reports `0.37.2`.

## [v0.37.1] - 2026-12-11

### Fixed

- Colour contrast in the bundled admin UI and the published stubs now meets WCAG AA (4.5:1) in light and dark mode: secondary text, table headers, navigation group labels, footer links, the language and direction toggles, keyboard hints, badges, the white text on primary (cyan) buttons and on the sky, amber and emerald action buttons and avatar initials, which now use one shade darker (`cyan-700`, `sky-700`, `amber-700`, `emerald-700`), and hover colours in dark mode, which no longer turn text dark on a dark background. Muted text no longer relies on opacity. The look is otherwise unchanged. Stubs already copied into an app are not changed; the same class changes can be applied there.
- MCP implementation version now reports `0.37.1`.

## [v0.37.0] - 2026-12-10

### Added

- `Panel.WithLoupe(asaka.LoupeConfig{Enabled: true})` serves `GET {prefix}/_loupe/manifest.json` for the [Loupe](https://github.com/qalainau/loupe) visual test CLI: the dashboard, each resource's index, create, edit and view routes, and custom pages, with expected components, columns and fields for the signed-in user's role. Off by default; with `APP_ENV=production` it stays off unless `AllowInProduction` is set. The route sits behind the panel guard.
- Each route carries a `hash` built from its schema (fields, constraints, conditions, wizard and tab order, actions), so `loupe check --affected` re-checks a route when any of them change, and the manifest carries an `assets_hash` of the bundled UI.
- Create, edit and custom-page routes carry `field_validation` (type, required, min/max, length, step, options, editable) and `form` (wizard steps and actions) in Loupe's manifest format, plus an `asaka_form` block: `visible_when`, `required_when` and `disabled_when` per field, the steps that reveal a field inside tabs or a wizard, the expected state after an action is cancelled or confirmed, and an `unsupported` list with a reason per field (for example `searchable_select`, `belongs_to`, `repeater`, `options_resolver`). Only declarative conditions are exported: closures and option resolvers are never run or serialised, and a condition with an unknown operator stops the field instead of guessing.
- `LoupeConfig.FormScenarios` adds generated scenarios that never submit: condition flips and value retention, required-when checks, wizard back and forth, action cancel, and per-role checks that a hidden field does not appear on any tab.
- Forms render stable test hooks: `data-asaka-field`, `data-asaka-error`, `data-asaka-wizard`, `data-asaka-step`, `data-asaka-tabs`, `data-asaka-tab`, `data-asaka-tab-panel`, `data-asaka-wizard-previous`/`-next`, and `name` on inputs, plus `minlength`/`maxlength` from the field rules.
- MCP implementation version now reports `0.37.0`.

### Changed

- A role that may not create records gets the create route with `expect_status: 403` and no form contract.
- The edit and view routes pick a sample record the role can read (through the resource's read scope), so they no longer point at a record that returns `404` for that role.

### Fixed

- `RequiredWhen` is now enforced on the server for resource forms, section saves, custom pages and action forms, and a field hidden by `VisibleWhen` is no longer required. **Breaking:** a field marked `Required()` that a `VisibleWhen` condition hides is now accepted empty; before, the server rejected it although the page did not show it.
- `RequiredWhen` and `DisabledWhen` now take effect in the bundled pages (a required marker that follows the condition, and a disabled input). Before, they were sent to the page but ignored. Projects with copied pages need `asaka install --force` (or re-copy `components/SchemaRenderer.tsx`, `components/ActionModal.tsx`, `pages/Admin/ResourceCreate.tsx`, `pages/Admin/ResourceEdit.tsx` and `pages/Admin/CustomPage.tsx`).
- Custom pages drop fields hidden from the user (`VisibleFor`) from the state they send, and reject changes to `NotEditable` fields with `422`, as resource forms do.

## [v0.36.0] - 2026-12-09

### Added

- `Panel.PageProps(r)` returns the props every panel page shares (`panel`, `nav`, `flash`, `notifications` and, with `WithAssistant`, `asaka.assistant`) for an application's own Inertia page inside `AdminLayout`. Such pages previously had no way to show the assistant launcher, flash messages or queued notifications. Call it inside `panel.WithGuard`.
- MCP implementation version now reports `0.36.0`.

### Changed

- Requires Laravel for Go `v0.3.0` (was `v0.2.0`). **Breaking:** the user type of `Accounts`/`WithAccounts` must implement `auth.MustVerifyEmail` (and `auth.Authenticatable`), as Laravel for Go v0.3.0 requires.
- **Breaking:** a verification link is sent only when the users table has an `email_verified_at` column. Previously a user type with an `EmailVerified` field but no such column also got one.
- The UI treats a `403` with `X-CSRF-Error: token-mismatch` like `419` (expired page) in action modals and the resource table, as Laravel for Go v0.3.0 reports a CSRF mismatch that way.

### Fixed

- The README section on widgets in the assistant chat (v0.35) was placed above the title; it is now at the end with the other version sections.

## [v0.35.0] - 2026-12-08

### Added

- The assistant can show application widgets in the chat: `AssistantConfig.Widgets` become tools `widget_<id>` with one enum input per select filter (`Widget.WithFilters`). The resolver reads the data; the model receives only `{"shown","heading","filters"}`. Changing a filter in the card refreshes it through `POST {prefix}/assistant/widget` without a model call (own rate bucket; 404 when hidden, 422 for an unknown option).
- `AssistantConfig.Charts` offers `show_chart`: a chart the model draws from numbers in the conversation (limits 100 labels, 8 datasets, 500 points, finite numbers, 80-character labels), labelled as not live data.
- `Widget.WithVisible(func(ctx) bool)` hides a widget on dashboards, resource header/footer widgets, custom pages and in the assistant. A panic in it counts as hidden.
- `CustomWidget(id, heading, kind, resolve)` sends `data` to a React widget registered with `registerAsakaWidget(kind, …)`, on dashboards and in the chat.
- Startup checks for assistant widgets: empty or duplicate IDs, tool names outside `^[a-zA-Z0-9_-]{1,64}$`, filter names outside `^[a-zA-Z0-9_.-]{1,64}$`, non-select filters, reserved custom kinds and tool-name collisions.
- MCP implementation version now reports `0.35.0`.

### Changed

- A widget whose resolver returns an error, or whose custom `data` or table rows cannot be encoded as JSON, is sent without data instead of failing the page. Previously a NaN in such data returned 500.
- The launcher stores the transcript in `sessionStorage` per panel and tenant, without widget payloads, and sends only the model-relevant parts back (result displays are stripped).
- Assistant user bubbles and confirm buttons use `emerald-700` for AA text contrast.

### Fixed

- A record context whose resource name matched a widget tool could call a missing handler (500); only resource `get` tools are used for context.

## [v0.34.0] - 2026-12-08

### Added

- Chart widgets draw scatter, bubble, radar and polar area in addition to line, bar, area, pie and doughnut, with constants `asaka.ChartLine` … `asaka.ChartPolarArea`. Scatter and bubble read the new `ChartDataset.Points` (`asaka.ChartPoint{X, Y, R, Label}`); `ChartData.XLabel`/`YLabel` title the axes.
- Every chart has an accessible summary (`role="img"`), tooltips on marks, text legends, and a **Show data** button that opens the numbers as a keyboard-reachable table.
- `make:widget --type=chart --chart=<type>`.
- The chart drawing is a separate stub, `components/ChartView.tsx`, which `asaka install` copies.
- MCP implementation version now reports `0.34.0`.

### Changed

- Bar charts draw every dataset (grouped) instead of only the first; bar, line and area handle negative values from a zero line; axes show tick labels.
- A chart widget with an unknown type stops startup (Mount and `asaka.Package`) with an error naming the widget. Previously it was drawn as a bar chart.
- Chart text stays left-to-right inside the SVG in RTL layouts; the surrounding legends and tables follow the page direction.

### Fixed

- A NaN or ±Inf in chart data, points or stat sparklines made the page's JSON encoding fail. Such values are now sent as `null` (a gap) and points with a non-finite X or Y are dropped.

## [v0.33.0] - 2026-12-07

### Added

- `Action.WithQueue()` runs row and bulk `Each` actions as `asaka.run_action` jobs. Acceptance checks permissions, policies, `Authorize`, `Visible`/`Disabled`, and supplied versions, then stores pending rows in `asaka_action_runs`. The job restores the tenant, rereads and locks each row, checks `Visible`/`Disabled` again, and runs each row in a savepoint; it does not recheck versions, and the logged-in user is not restored. Progress is saved every 50 rows, cancellation is checked between rows, and completion sends a bell notification to the notification recipient. A scheduled task fails runs left `running` past the job timeout plus 5 minutes or `queued` for over 24 hours. UI requests receive a flash, API requests receive `202` with `{run:{id,status,total,status_url}}`, and MCP returns `status: queued`. Status and cancellation are available at `{prefix}/action-runs/{id}` and `/cancel`, `/api/<panel>/action-runs/{id}`, and MCP tools `action_runs_get` / `action_runs_cancel` when a queued action is exposed with `WithAPI()`. The assistant displays a `run` card with progress and a Stop control.
- Assistant chat-table paging uses `POST {prefix}/assistant/page` to run only the user's `<resource>_list` tools, without a model call and with its own rate-limit bucket.
- `asaka.Package` registers the `asaka_action_runs` migration and action job. Startup rejects `WithQueue` without `Each`, on `ResumeAction`, replicate, or header actions, and when using `Mount` instead of `asaka.Package`.
- MCP implementation version now reports `0.33.0`.

### Changed

- On panels without their own accounts (`WithoutAuth` behind an application guard), export, job, and run ownership now falls back to the framework's `auth.ID`, making them user-scoped. Exports created earlier with an empty owner return `404` until cleanup.
- JSON API requests (without an `RBAC.ResolveUserID`) are owned by `api:<auth.ID>`, separate from panel sessions, so API callers never share an empty owner. Data stored under an earlier API owner value no longer matches. An accounts-enabled panel refuses to queue a run when it cannot tell the owner.

### Security

- Queued actions recheck each row's tenant scope and `Visible`/`Disabled` state under a row lock immediately before the callback. Acceptance-time permissions and policies are not re-evaluated in the job because no logged-in user is restored.

## [v0.32.0] - 2026-12-07

### Added

- Per-panel AI assistant via `Panel.WithAssistant(AssistantConfig{Model, Title, Instructions, Launcher, PerMinute, PerDay, MaxSteps})`, with `asaka.Assistant(label)` form nodes and `asaka.AssistantEntry(label)` infolist entries for inline chats, plus an optional panel-wide launcher. The browser holds and resubmits the transcript; assistant tool calls use the same MCP tools, so resources and actions marked `API: true` are available without enabling `WithAPI`.
- `AssistantModel` interface for custom providers and `asaka/anthropic.Model`, an adapter for the official Anthropic Go SDK. Its default model is `claude-opus-5-5`; server-side refusal fallback is enabled by default and can be disabled with `NoFallback`.
- Assistant endpoints `POST {prefix}/assistant` and `POST {prefix}/assistant/confirm`, with read/table/confirmation/result display cards. Model calls have a 60-second timeout, each turn a 4-minute timeout, and request bodies are limited to 512 KiB. Defaults are 10 turns per minute and 8 model/tool steps; `PerDay` is a limit for the whole panel (all users together, for example as a cost cap), disabled unless set.
- API-enabled `ResumeAction` over REST API and MCP. API `get` exposes eligible actions in `_actions`, which is excluded from `_version`; trashed records have no actions, and eligible single-record bulk actions are included. The API `describe` endpoint marks these actions with `resume: true`.

### Security

- Assistant confirmation is performed by a person in the UI. Confirmation tokens stay in browser memory for the confirmation request and are removed from persisted/browser transcripts; tokens supplied by the model are stripped and cannot confirm an action. Assistant limits require a shared atomic cache store, and startup refuses `CACHE_STORE=discard`. `WithAssistant` startup also requires a model and at least one API resource.
- ResumeAction confirmation follows the API/MCP action confirmation flow. Its stale check rereads the record immediately before resume, not under a row lock, because workflow resume is applied after commit.

### Fixed

- MCP implementation version now reports `0.32.0`.

### Changed

- ResumeAction API responses report `done`, `not_waiting`, `already_decided`, or `stale`; `Disabled` is honored. Resume actions accept one record, and eligible API/MCP `get` results advertise them in `_actions` without changing `_version`.

## [v0.31.0] - 2026-12-06

### Added

- Per-panel MCP server via `Panel.WithMCP(asaka.MCPConfig{...})` (configured after `WithAPI`, requiring `asaka.Package`), mounted at `/api/<panel>/mcp` (for example `/api/admin/mcp`) on the official MCP Go SDK v1.9 using stateless Streamable HTTP JSON responses without SSE or server-side sessions.
- Automatic MCP tool registration for `API: true` resources and actions (`<resource>_list`, `<resource>_get`, `<resource>_<action>`), with search, filters, sorting, `page`/`cursor` pagination (max `100`), schemas generated from `describe` and `Form`/`ActionInput`, and `readOnlyHint` / `destructiveHint` annotations.
- Per-record `_version` values on `list` and `get` responses (a hash of the API-visible output plus `updated_at` when available) and optimistic concurrency checks via `versions` (optional on REST API actions while validating every supplied ID; required for all IDs on MCP record actions; not required on header actions), returning error code `stale` on version mismatch.
- API-shaped `structuredContent` paired with short text `content` summaries on MCP tool results, with tool failures returned via `isError: true` and unknown tools returned as JSON-RPC protocol errors.

### Security

- MCP request bodies are limited to 1 MiB before leading whitespace is skipped. MCP panels with confirmation actions reject discard cache configuration at startup; non-retaining custom stores fail closed when consuming tokens. Memory cache is single-process only; multiple instances require a shared atomic store.
- MCP endpoints share the panel REST API guard, panel gate, stateless session refusal, `X-Asaka-Tenant` tenant membership verification, and rate limits. JSON-RPC batches are refused before the SDK; each tool call has its own API request state.
- Two-step confirmation for `RequiresConfirmation` actions over MCP: the initial call performs no mutation and returns target row labels and `version` values, submitted `data`, and a single-use, 10-minute HMAC-SHA256 confirmation token signed with a purpose key derived from the app key and bound to action, user, tenant, and expiry; replaying with altered `ids`/`versions`/`data` or an expired, tampered, or consumed token is refused. This is an agent-safety step, not a security boundary: the same bearer token can invoke the REST action directly. Consumed MACs are retained in the framework cache until expiry.

### Fixed

- Versioned `Each` callbacks and their version rechecks use per-row savepoints, preserving successful rows when another row fails. Whole-batch handler failures roll back their savepoint; deadlocks and serialization conflicts abort the whole call. Rows remain locked during callbacks; avoid slow external services and separate-connection writes to the same rows, and note that dispatched jobs can run before commit.
- MCP list/get schemas use the same builders at startup and at request time; resolution failures never silently omit tools.
- Loopback reverse proxies can forward public Host headers to the bearer-only, session-free MCP endpoint.
- Versioned API/MCP record actions lock and reread rows, check versions, and run synchronous callbacks on the supplied context in one transaction. Independent database connections and external effects are outside this transaction.
- MCP list parameters preserve JSON number spelling; startup validates action handlers and resolves input schemas, and published schemas omit unreachable type definitions.

## [v0.30.0] - 2026-12-06

### Added

- Opt-in JSON API for resource list/show endpoints and synchronous actions via `Panel.WithAPI(APIConfig)`, `Resource.API`, and `Action.WithAPI`, registered only under the framework API group via `asaka.Package`.
- `GET` discovery endpoint, cursor and page pagination capped at 100 rows per request, and typed `ActionInput[T]` handlers shared between UI and API.
- Synchronous API actions reuse existing form validation and the v0.24 bulk JSON result shape; queued actions are not exposed over the API (no action `202` response or status URL in v0.30).

### Security

- Requires an application-supplied stateless `auth.Via` guard; API routes never use sessions or CSRF protection and enforce user-scoped throttling (default 60 requests/minute).
- Resolves multi-tenant context from `X-Asaka-Tenant` checked against `ListTenants`, defaulting to the user's first authorized tenant.
- Enforces the same policies, `Scope`, per-row authorization checks, and `VisibleFor` rules as the panel, omitting hidden and password fields, fields with non-empty `HiddenOn`, and columns with `ToggledHiddenByDefault`.
- Unmarked resources and actions return `404`, and direct CRUD write endpoints are not exposed.
- API requests also run the panel gate after stateless authentication. Shared gates must use `auth.Check` / `auth.User`; session-reading gate panics are logged and return generic `403` JSON.
- Failed request-guard authentication has a normal allowance of 60 failures/minute/IP/panel prefix, which valid credentials bypass. A hard ceiling of 600 failures in a one-minute window starting with the first failure blocks every request before the guard until the window ends. `Retry-After` reports the actual remaining wait. Guard 4xx errors return generic `401` JSON and count as failures; internal errors (5xx) are logged and return generic `500` JSON without counting. Tokens must be long random values. Configure `m.Proxies` behind a reverse proxy.
- Startup rejects legacy `WithAuth` combined with `WithAPI`; use `WithAccounts` or `WithAuthGuard` and a stateless API guard.
- A field with any non-empty `HiddenOn`, such as `.MakeHiddenOn("edit")`, is omitted from API output even if its column appears in the UI list.

### Fixed

- UI bulk actions retain their existing update/delete permission behavior and blank labels for unviewable rows, including refused bulk deletes. API actions continue to skip unviewable rows as `not_found`; restore/force-delete permission checks are unchanged.
- Only API lists answer `422` for invalid `page`: `must be a number` for non-numbers, `at most 1000000` above the cap (including integer overflow), and `must be at least 1` for zero or negative pages. UI lists fall back to page 1 for non-numbers and clamp large pages to 1000000 (or use page 1 on parse overflow).

## [v0.29.0] - 2026-12-06

### Added

- Shared dialog focus hook supporting nested dialogs.
- Keyboard controls and accessible labels for `en`, `ja`, and `ar`.

### Changed

- Rebuilt the embedded UI bundle with the updated keyboard and focus behavior; copied pages need re-copying with `asaka install --force` to pick up these changes. This overwrites local edits; back them up and reapply them afterward. A partial re-copy under `resources/js/` must include `components/ActionModal.tsx`, `components/AdminLayout.tsx`, `components/GlobalSearchModal.tsx`, `components/InfolistRenderer.tsx`, `components/NotificationCenter.tsx`, `components/QueryBuilderBar.tsx`, `components/RelationManagerPanel.tsx`, `components/SchemaRenderer.tsx`, `pages/Admin/ResourceIndex.tsx`, `pages/Admin/Auth/AccountForm.tsx`, `pages/Admin/Dashboard.tsx`, `pages/Admin/ResourceEdit.tsx`, `pages/Admin/ResourceView.tsx`, `lib/i18n.ts`, and the new `lib/useDialogFocus.ts`, including both library files.

## [v0.28.0] - 2026-12-06

### Security

- Isolated panel notifications per signed-in user by default when `WithAccounts` or an enabled legacy `WithAuth` is configured: recipients default to the signed-in user ID string unless overridden with `WithNotificationRecipient`, empty-recipient broadcast rows and SSE events are excluded unless `WithBroadcastNotifications()` is enabled, and own CSV import/export completion and queued failure messages use the same recipient.

- Added token-bucket login throttling in `WithAccounts` and legacy `WithAuth`: 5 attempts per email + IP and per matched user ID + IP (`rate.PerMinute(5)`), plus 60 attempts per IP (`rate.PerMinute(60)`), reserved before authentication. Successful login clears only email + IP and user ID + IP counters, retaining the IP counter. Forgot-password, reset-password, registration, and verification actions have separate throttles.
- Returned neutral responses for forgot-password requests (registration and legacy registration may still disclose account existence via application validation).
- Required the current password to change email or password in both `WithAccounts` and legacy `WithAuth`; with `WithAccounts`, email changes clear `email_verified_at` and queue verification, and password changes use framework `UpdatePassword` to invalidate other sessions while keeping the current session.
- Hardened legacy `WithAuth` with session rotation on login, registration, and logout, plus login and registration throttling.
- Enforced `ListTenants` membership verification before selecting a created tenant (returning `403` otherwise) and validated tenant names to 1–100 Unicode characters.

### Added

- Added `asaka.WithAccounts[U](panel, asaka.Accounts[U]{...})` backed by Laravel for Go `auth.Session[U]` web middleware (failing startup if matching middleware is missing), with panel-prefixed routes for login (`remember` supported), logout, password reset, email verification, optional registration (`Accounts.Register`), and profile updates (`Accounts.UpdateProfile` or `model.Update` with configurable `NameColumn`/`EmailColumn`).
- Added `RequireVerifiedEmail` handling redirecting unverified users to the panel verification notice (`403` for JSON) and unauthenticated guests to login with intended URL (`401` for JSON), compatible with `ModelPolicy`.
- Added `panel.WithLogoutURL(...)` for displaying a `POST` logout button on custom `WithAuthGuard` panels.
- Added optional `TenantConfig.CanCreate func(*web.Request) bool`, an empty-tenant create/invitation page, and translated tenancy notifications.
- Added `en`, `ja`, and `ar` translations for account UI and new server strings.

### Changed

- JSON account and tenant form submissions return a redirect URL with status 200, preventing fetch from replaying POST/PUT requests; browser forms keep HTTP redirects. Unverified JSON logins succeed before browser navigation to the verification notice.
- Login throttling now reserves attempts atomically and adds limits per IP and found user ID + IP. Profile current-password checks are throttled per user.
- Login, reset, and profile email checks are case-insensitive, including addresses stored with capitals. Profile updates reject duplicate emails with validation errors and only clear verification when the model has that column.
- Registration callback errors are logged and returned as generic validation errors unless they are `*web.InputError`. Verification mail failure after saving shows a translated notice while keeping the save. Account input has length limits and malformed bodies return 422.
- Tenant creation and membership checks share a database transaction; callbacks must use their supplied context. The empty-tenant page includes logout when available.
- Legacy `WithAuth` logout preserves other panels' sessions and tenant choices. With `WithAuthGuard`, the logout button is shown only when `WithLogoutURL` is supplied.
- Profile display respects configured name/email columns. A second `WithAccounts` panel in one package is refused at startup because reset and verification route names are shared.
- Kept `POST <prefix>/upload` registered for compatibility with custom upload code, except on guarded panels after public panels that `Package` validation exempts because they have no upload fields, custom fields, or custom page components; exempted panels skip `POST` registration while shared downloads retain the first panel's guard.
- Updated generic live search placeholders and resource search hints so they no longer refer to demo counts or orders.
- Deprecated legacy `WithAuth` in favor of `WithAccounts` (legacy `WithAuth` continues to work).
- Mounted account routes after application web routes via `asaka.Package(panel)` so existing `login`, `password.reset`, `verification.notice`, and `verification.verify` route names are preserved.
- Updated tenant switching to navigate to the current resource's list view.

### Upgrade notes

- On legacy `WithAuth` panels and `WithAccounts` panels, empty-recipient broadcasts (`recipient_id = ''`) are now hidden by default, including `SendToDatabase(ctx, "")`, v0.27 export-completion rows, and jobs queued before upgrading with `Recipient: ""`. Call `Panel.WithBroadcastNotifications()` to show them again.
- After upgrading from v0.27, run `asaka install --force` to re-copy `resources/js/pages/Admin/Auth/` and `resources/js/components/AdminLayout.tsx`; back up and reapply application customizations. The new `current_password` field is required for email/password changes in both auth modes. `WithAccounts` requires the new pages and layout.
- Legacy email rows differing only by case are resolved by lowest `id`; these duplicates must be merged before using case-insensitive account lookup.

## [v0.27.0] - 2026-12-06

Copy a record, totals that say what they cover, saving one section of a form, and a panel that writes numbers, dates and its own messages in the language on screen. Nothing changes for a panel that uses none of the new API, except that the footer and the group headers of the bundled list say what their numbers cover, and the times listed under "Changed" are now RFC 3339.

### Added
- **`Resource.Replicate` (`*asaka.Replication` with `Exclude`, `Mutate`, `Relations`) and `asaka.ReplicateAction()`**: a "Replicate" row action (also on the View and Edit pages) that opens `GET {prefix}/{slug}/create?replicate={key}` filled with the row's values. It is shown to a user who may create and may read the row, and whom the action's `Authorize` and `Visible` allow (they decide the link and the save too, not only the button), and the create page asks again (`404` for a missing row or one outside the tenant or scope, `403` when `View` or create refuses). Only fields the user may see and edit are copied; the key, timestamps, tenant column, `Exclude`d fields, passwords and `SkipSave` fields never are. The create page gets the `initial_values` and `replicate_of` props, and shows "Copy of Order #12". The save is the ordinary create with `_replicate_of`; the source is read again (`403` and nothing created when the user may not read it), `Relations(ctx, from, to)` runs in the transaction of the create (an error saves nothing) and the activity entry names the source. A unique field still collides until the user changes it. Without `ReplicateAction()` in `RowActions` the action is added at the end; placing it without `Replicate` stops startup.
- **Group summaries**: with `?group=`, the `group_summaries` prop has each group's `count` and the aggregates of the `Summarize` columns over **every matching row** (one `GROUP BY` query with the list's tenant, scope, label gates, search, filters, tab and trash; only for the groups on the page; SQLite, PostgreSQL and MySQL). The group header shows "12 on this page · 1,996 in all" and the aggregates. NULL and "" are one group whichever of them the page holds; a total, an average or a range is made only for numeric columns (on SQLite by its type affinity: MONEY and NUMBER count as numbers; a column with no declared type is tried as before); a group query that fails is logged and the list shows no group totals instead of failing.
- **`summary_details`**: the range of a column as `{min, max}` numbers. `summaries` keeps the text (`"1 – 9"`).
- **`SchemaNode.WithSaveButton()` and `WithKey(key)`** for a `Section`: a button that saves only the section's fields on the edit page (`_section` in the body of the ordinary update). The update validates and writes only those fields, with the same checks, hooks, events, activity and stale check (on the whole row) as a full save; the answer is JSON `{version, values, record}` (`record`: every field the user may see, so the page does not keep stale values in the other sections) and the page keeps the other sections' unsaved input. A save that moves the row out of the user's Scope answers `200` with `out_of_scope: true` and the page returns to the list, and when other sections held unsaved input the list says, until dismissed, that those changes could not be saved because the record is no longer in the user's list. Characters typed into the section while its save is in flight are kept. An unknown key or a section without the button is a `422`; duplicate keys stop startup. The edit page's full save stays on the page with an error when the server answers anything but success, `409` or `422` (it used to go to the list).
- **The language reaches the server.** The bundled UI writes an `asaka_lang` cookie (path = the panel prefix, `SameSite=Lax`, one year) when it loads and when the language changes. **`asaka.Locale(ctx) string`** is the cookie's value when it is one of the panel's locales, otherwise the panel's default (`WithLocale`); it works for the `*web.Request` an action, a Stat or a handler gets and for any context made from it, so an app can write its own flash or Stat value in the language on screen. The cookie is written by the browser, so `EncryptCookies` discards it; Asaka reads the raw header and needs no `Except`.
- **Asaka's own server texts are translated** (English, Japanese, Modern Standard Arabic): the flashes and notifications of create, update, delete, restore, permanent delete, actions, bulk runs and imports; validation messages (a field's label goes through `WithLabelTranslations`); the `409` (stale), the `422` texts (not editable, section save, replicate, bulk limit, list changed) and the sign-in, register and profile messages; bulk reasons (the `code` is unchanged; a reason the app wrote with `Reject` or an ability's `Deny` is not touched); the bell notifications of CSV import and export (a queued job and a background import use the language on screen when the work was queued: `ImportCSV.Locale` and `ExportCSV.Locale`, empty for a job queued by an earlier version means the panel's default); the errors and done messages of the system pages; and the PDF (headings, "Generated ...", "Page n / m", "N records", the truncated note, Yes/No and the date format). `Panel.WithTranslations(locale, map)` overrides any of them on the server too, with the same map the screen reads (the keys are camelCase, such as `flashCreated`, `stale`, `valRequired`, `pdfFooter`, `bulkDoneCount`; a `{name}` in a text is replaced; where the screen and the server share a key, they share its `{placeholders}`, and the server's bulk and "queued" texts have keys of their own: `bulkDoneCount`, `bulkFailedCount`, `bulkSkippedCount`, `importQueuedFlash`, `exportQueuedFlash`). A language with a region (`ja-JP`) reads its base language (`ja`) before English, on the server and on the screen. A right-to-left PDF (Arabic, Hebrew, Persian, Urdu) keeps its fixed texts in English even with a font, because the PDF writer does no shaping or bidi. The PDF's built-in fonts hold no Japanese or Arabic: without `WithPDFFont` or `WithPDFFontFile` such a report keeps its fixed texts in English.
- **`Column.Currency` and `Column.WithCurrency("JPY")`** (also `InfolistEntry.Currency` and `WithCurrency`): the ISO 4217 currency of a money column; the default is USD, which looks as it did in English. The PDF writes `$`, `€`, `£`, `¥` or the code.
- **`useFormat()`** in `stubs/lib/format.ts` (`asaka install` copies it): numbers, percentages, money, dates, date-times and relative times through `Intl` in the language of the page. A date without a time (`2026-12-06`) is a calendar date and never shifts with the time zone; a date-time is shown in the browser's time zone with the zone named. Money shows each currency with its own locale's symbol (`CA$`, `A$`, `ر.س.‏`); only USD, JPY, GBP and EUR, which some languages write `US$`, `JP¥` or `JPY`, are shortened to `$`, `¥`, `£`, `€` (also in right-to-left languages).
- Stubs: the bundled pages no longer have English words written in the code; every text is `t()` (`ja` and `ar` hold all of them), and an app's labels in infolists, widgets, stats, relation tabs, actions and notifications go through `tLabel`.

### Changed
- **UI times from the server are RFC 3339 (UTC)**: `systemTime` in the Workflows and Failed jobs pages (list cells and the run and job details, `2026-12-06T09:30:00Z` instead of `2026-12-06 09:30:00`) and the `created_at` of the bell notifications (instead of `2026-12-06 09:30`). The bundled UI shows them in the browser's time zone; a page of your own that printed these strings needs `new Date(value)`. Date and date-time values of table columns are unchanged. The activity log's `created_at` is stored as before, and its `summary` stays English in the database.
- The bundled pages write numbers, money, percentages and dates with `Intl` for the language of the page instead of `en-US` and `$`. English output is the same except that a money value with cents shows two decimals (`$1,234.50`, it was `$1,234.5`), a range of a money column carries the currency symbol, and date columns are written as dates (`Dec 6, 2026`) instead of the raw text.
- `JA_LABELS` and `AR_LABELS` are gone from `lib/i18n.ts`: they held the demo app's labels (Orders, Customers, ...). An app passes its own with `WithLabelTranslations`. Asaka keeps only the words it writes itself ("Replicate", "System", "Workflows", "Failed jobs", "Feature flags", "General", "Workspace", ...).
- The footer of the list says "Total of N matching" (it always was the total of every matching row, not of the page), and the numbers in group headers no longer pass the count of the page's rows off as the group's size.
- The bundled page writes a range from `summary_details` with the number format of the page's language. Pages that copied Asaka's stubs keep working (all new props and fields are optional); copy the new `ResourceCreate`, `ResourceEdit`, `ResourceIndex`, `SchemaRenderer` and `i18n` to get the features.

### Fixed
- The page's own labels (headings, "Back to ...", action buttons) are translated on the first paint: a page mounted its translation listener after its layout had registered the panel's labels, and so showed them untranslated until its next render.
- A group header shows the label of a badge or select column's value (in the language on screen) instead of the raw value.

## [v0.26.0] - 2026-12-06

Who may read which rows and fields is now decided once and followed by every way out of the panel, and every way the panel writes runs the application's rules. A panel that uses none of the new API behaves as before, except for the security fixes below.

### Security
- **A tenant that is not known no longer means every tenant.** With `WithTenancy` or `WithTenantScope`, a request whose tenant could not be resolved (a session that has not picked one yet, a resolver that returned `false`) read and wrote every tenant's rows. It now reads no rows and gets `403` on writes. `WithTenancy` picks the first tenant of `ListTenants` for a session with none, and checks once per request that the session's tenant is still listed. A resolver that really means every tenant returns `(asaka.AllTenants, true)` (its backup holds every tenant's rows). When Asaka leaves the request (an import's transaction, a background import) it carries the resolved tenant in the context, so the unique checks and hooks there see it.
- **A relation tab's update and delete of a child that is also a Resource of the panel** went through raw SQL with only the parent's `Update`, skipping the child Resource's policy, its model hooks and events, its soft delete and its `Hooks`. They now go through the child Resource (its record policy, model, hooks, tenant and scope) as well as the tab's `CanUpdate`/`CanDelete`. Create goes through it too and needs the child Resource's `Create`. A tab whose own table is its owner's writes through its owner. A tab whose fields are not all columns of the child's model writes with SQL (a warning at startup and in `asaka doctor`), but only after the child row is read through the child Resource (tenant and scope: `404`; record policy: `403`), with the child's soft delete, tenant and `Hooks`. Name the child with `RelationTab.Resource` when several Resources share its table; an unknown slug stops the application at startup.
- **Permanent delete** (`_api/force-delete/{id}`) deleted a row that was not in the trash; it now needs a trashed row (`404` otherwise), on the table and the Model paths, and is checked before any hook runs. Restore and permanent delete of a Resource without a Model now ask the record policy (`CanUpdateRecord`, `CanDeleteRecord`) as the Model path did.
- **Creating an option from a select** needed either `Create` or `Update` of the current Resource and wrote raw SQL into the option's table. It now needs `Create` of the Resource that owns that table (and goes through its model, hooks and tenant), and the current Resource's `Create` on a create form or `Update` on an edit form (the stubs send `_screen`; a request without it is asked for either, as before).
- **Attach** accepted any id; the attached row must now be one the user may see in the target Resource (tenant and scope), or it is a `404`. Attach and detach are written to the activity log.
- **A `belongs_to` value** that a save sets or changes must be a row of the target Resource that the user may see (tenant and scope); another is a `422` (an unchanged value is not checked again, and a target in the trash still counts). The label of a row outside the user's tenant or scope is not shown, searched or sorted on (the join carries the target's tenant and scope); a target in the trash still shows its label, as before. A queued import checks the values with the scopes of the user who started it.
- **Cmd+K** leaves out rows that `View` (`CanViewRecord`) refuses, `auth.DenyAsNotFound()` included.
- **Cmd+K does not ask the search engine** for a Resource when the user may not see a field that the engine indexes as text (it searches the visible columns instead), so the engine cannot tell whether a hidden field holds a word.
- **The `belongs_to_many` relation list** applies the target's tenant, scope and soft delete.
- **The menu leaves out a Resource the user may not view** (`ViewAny` / `CanView`, roles included), and does not count its rows: it listed every Resource with its row count.
- **A header action that its `Authorize` refuses** is left off the page, as a refused row or bulk action already was (it was shown and then refused with `403`).
- **The tenant column of a new row is the request's tenant.** A create (form, relation tab, create-option, CSV import of every kind) took a submitted value for the tenant column before the resolved tenant, so a form or file that carried it could create a row in another tenant. The resolved tenant now always wins (except for `asaka.AllTenants`), and an update ignores a submitted tenant column (an inline edit of it is a `422`).
- **Create-option** follows the field rules of the Resource that owns the option's table (hidden fields dropped, not-editable ones a `422`). Reorder is a `403` when the reorder column is not editable for the user.

### Added
- **`Abilities.Scope` / `GuestAbilities.Scope`**: `func(ctx context.Context, user *U, q *model.Builder[T]) *model.Builder[T]`, a policy scope written as a scope of your model. It narrows the list and its counts, summaries and groups, tab and navigation counts, bulk selections, Cmd+K (columns and search engine), CSV (sync, background and queued) and PDF exports, the view, edit and PDF of a record, relation lists, the options of selects and relation pickers, attach and backup; and the writes: update, inline edit, delete, bulk delete, restore, permanent delete, reorder and relation writes. A record outside it is a `404`. Not applied to creating or to unique checks. A guest gets no rows with `Abilities`; a scope that panics or returns `nil` gives no rows (logged). The scope becomes `"id" IN (SELECT "id" FROM (<the scope's SQL>) AS __asaka_scope)` through the framework's `ToSQL`. A queued export carries the SQL and its values; a value it cannot carry refuses the export (`422`).
- **`Column.VisibleFor`, `Field.VisibleFor`, `Field.EditableFor`, `InfolistNode.VisibleFor`**, and `asaka.Allows` / `asaka.AllowsGuest` to use an `auth.Ability` as the check. A hidden name is in no exit (list, view, forms, CSV, PDF, Cmd+K, bulk results, the stale `409`, `/live`, relation tabs, backup) and cannot be searched, sorted, filtered or grouped on; a name hidden on a column, field or infolist entry is hidden on all of them. A field that may not be edited is read only: a save that changes it is a `422` on the field ("You may not change this field."), an inline edit a `403`, and a CSV import that maps it is refused before any row. On create a value is a `422` (empty or the default counts as not sent); a not-editable field with `WithDefault` is filled from it.
- **`RelationTab.CanDissociate`**: unlink a `has_many` child by setting its foreign key to `NULL`, separate from delete (the model's field must be nullable, or startup fails).
- **`RelationTab.Resource`**: the slug of the Resource a relation tab writes through.
- A table of every write path and what runs on it (README: "Who sees which rows and fields").

### Changed
- A soft delete of a Model Resource calls the model's `Deleting(ctx)` first; an error refuses it. (The framework has no soft delete: the write is an update, which runs `Updating`/`Updated`; `Deleted` is not dispatched.)
- The sync CSV import runs `Hooks.BeforeCreate`/`AfterCreate` as the background import does; a row that `BeforeCreate` refuses is reported with its message. The background import writes an activity entry.
- Reorder works on MySQL and SQLite (it was PostgreSQL only), with bound values.
- The PDF list, tab counts, navigation counts, relation lists and relation pickers work on MySQL (their SQL was not rewritten for it).
- A `has_many` relation list leaves out soft-deleted children when the child Resource has `SoftDeletes`. A relation tab's create and update check its type.
- The options of selects, dependent selects and relation pickers sort by label and then by `id`, so equal labels no longer move across the limit between requests.
- The stale version (v0.25) leaves out columns hidden from the user.
- Cursor pages sorted by a relation column compare `COALESCE(label, '')`, so rows without a label are no longer skipped.
- Cursor pages sorted by a column that can hold `NULL` put the `NULL`s last on every database and no longer skip rows across them (they did on every database). Whether a column can hold `NULL` comes from the model's field type, or once from the database's catalog for a table without a model; a `NOT NULL` column keeps its plain, index-friendly order.
- On MySQL, a backslash inside a quoted string of your SQL (a tab's or a custom filter's `WhereSQL`) is read as MySQL reads it, so the placeholders after `'it\'s'` are kept.
- The `belongs_to` check also covers the pivot fields of attach, the form of "create an option", action forms and custom page forms.
- Stubs: `SchemaRenderer`, `ResourceCreate`, `ResourceEdit` and `ResourceIndex` changed (read-only fields, `_screen`); `asaka install` updates them.

### Notes
- Dashboard widgets, `Stats` and `NavigationBadge` are your own code and are not scoped.
- A tab whose `WhereSQL` reads a hidden column still shows its count.
- The unique check of a field sees rows outside the user's scope (a `422` says the value is taken).
- A queued job dispatched before v0.26 carries no scope and no label gates.
- `AfterCreate` of a sync import runs inside the import's transaction, before it commits.
- `activity_logs.changes` stores every changed column, hidden ones too. Asaka does not show it; if your app does, leave out the fields the viewer may not see.

## [v0.25.0] - 2026-12-06

A save that was written for an older version of a record is refused, so that opening a record, waiting, and saving no longer overwrites what someone else saved in between. A client that sends no version (your own forms, scripts, the old API) works as before.

### Added
- **A version for every record you edit.** The edit page's props carry `recordVersion`: an HMAC-SHA256 of the whole row, keyed with the application's key (`APP_KEY`; the first 16 bytes in hex; plain SHA-256 where no key is available), so that a column the page hides (`BeforeFill`) cannot be guessed from the version. Bytes are hashed as bytes. It is, read the way a save reads it (the table path: `SELECT base.*` with the panel's tenant; the Model path: the binding's `find` and a snapshot of every column). It is not `updated_at` (a MySQL `DATETIME` has whole seconds, and not every table has the column). The edit page reads the version before the record, so a save that lands in between makes the form's save refused, never lost.
- **`_version` and `_original` in a save body.** With `_version`, `PUT {prefix}/{resource}/{id}` opens a transaction, locks the row (`FOR UPDATE` on PostgreSQL and MySQL; SQLite has no row locks, but the framework's driver opens every transaction with `BEGIN IMMEDIATE`, so two saves run one after the other), reads it again, compares the version and only then writes. A different version is **`409`** with nothing written and no hook, event or activity entry: `{"code":"stale","message":"Someone else changed this record after you opened it.","version":"<the current version>","changed":[{"field":"title","label":"Title","current":"A"}]}`. `_original` (the form's values when it opened) is used only to name the changed fields; `changed` lists only fields the edit form shows, never a password or a hidden field (`current` is the value the list would show). The tenant (404) and the policy (403) answer before the version does. A record that the tenant does not have is a 404 for a save with `_version`.
- **Inline edits.** `PATCH {prefix}/{resource}/{id}/inline` takes an optional `expected` (the value the cell showed). It is compared with the locked row's value of that field (numbers, numeric text, an empty value against null, `true`/`"true"`/`1`/`"1"` and a JSON column as text or decoded are treated as equal; `expected` of a password or hidden field is ignored). Toggle cells send it too; a different value is the same 409, with that field in `changed`, and the cell goes back to the current value with a message. `changed[].current` of a select is the option's label.
- **"Someone else saved this record."** A save that went through is published on an in-process hub. The edit page asks the notifications stream for its record (`GET {prefix}/notifications/stream?watch={resource}/{id}`, one connection per tab as before: a browser keeps only a few connections to one host over HTTP/1.1) and shows a banner with "Reload their changes" and "Keep editing". A watch the user may not have (malformed, another tenant's record, no permission, not there) is ignored and the stream goes on with notifications alone, the same way for every cause, so only people who can edit the record, in its tenant, receive the event and the answer leaks nothing. A page's own save is skipped through a per-tab `_client` id in the save body (`client` in an inline body). The hub lives in the process: with several servers a page hears only the saves of its own server; the 409 of a save works across servers.
- **The 409 screen.** On a conflict the edit page keeps the inputs and shows a banner with the changed fields and their current values, with "Reload (discard my changes)" and "Save mine anyway" (it sends the save again with the new version). English, Japanese and Arabic, with `role="alert"` and `role="status"`, and logical (RTL-safe) spacing.
- **An unsaved-changes warning** on the create and edit forms (`lib/unsaved.ts`, a new stub file): Inertia visits and links ask for confirmation, and reloading or closing the tab raises the browser's own prompt. A save that went through, and Cancel, do not ask.
- `Resource.LastWriteWins`: turns the check off for that Resource (no `recordVersion` on its edit page, and a `_version` or `expected` in a body is ignored).

### Changed
- `asaka/stubs` has a new file, `lib/unsaved.ts` (`asaka install` copies it; if you update the page files by hand, copy it too, because `ResourceEdit` and `ResourceCreate` import it). `ResourceEdit` and `NotificationCenter` changed; `ResourceIndex` sends `expected` with inline edits.
- A save with `_version` reads the row before the hooks run (`BeforeUpdate` does not run for a save that is already stale).

### Notes
- **`BeforeUpdate` can run for a save that a concurrent save refuses at the last moment** (the early check passed, then the locked compare failed). Keep side effects out of `BeforeUpdate`; `AfterUpdate`, the activity log and the model's events run only after the write.
- Changing `APP_KEY` changes every version, so an edit page opened before the change is refused once.
- The edit form keeps the version it opened with. If the page's props reload under a form (a record action, a tenant switch) the form adopts the new record when its inputs are untouched; with unsaved input it shows the "Someone else saved this record." banner and the save is refused until the user reloads or overwrites.
- The unsaved warning ignores prefetches, partial reloads and a reload of the same page that keeps its state.
- A `belongs_to` field shows its id in `changed` (its label would cost a query).
- Bulk actions, row actions and header actions carry no version, on purpose: the server reads the rows again and decides with the current state (policy, `Authorize`, `WithEach`; v0.24), so no stale screen value is written. Only a form and an inline edit write what the screen showed.
- The Back button of a page that Inertia opened is not covered by the unsaved warning (Inertia renders the earlier page before any listener can stop it); links, visits, reloading and closing the tab are.
- The version covers the row, not the relations: a relation manager's changes (v0.26) are not part of it.
- The version of the table path is made from the same text as the list (`queryRowsAsMaps`: a timestamp to the second, so a change below the second that nothing else changes is not seen); the version of the Model path has the model's precision. Both are read the same way at the edit page and at the save, so an unchanged row has the same version every time.

## [v0.24.0] - 2026-12-06

A bulk delete or bulk action can take every row that the list matches, not only the rows on the page, and it reports what happened to each row. What you wrote before (`Run`, `RunWithForm`, `ids` in the body) works as it did, with the change under Changed.

### Added
- **Select all matching.** The body of `bulk-delete` and `actions/<name>` takes `selection`: `{"mode":"ids","ids":[...]}` (the picked rows; the old top-level `ids` means the same) or `{"mode":"all","query":{...},"except":[...]}`. In `all` the server reads the keys again with the list's own filters (the panel's tenant, soft deletes, `filter_*`, the tab and the search, from one shared `buildListFilter`), and `except` leaves rows out of either mode. The body's `query` is read only for those names: it cannot lift the tenant or the soft delete rule, `ids` next to `all` add nothing and a count sent by the screen is never read. Ids may be JSON numbers or strings and are read as the key type of the Resource (`int64`, or the Model's key such as a uuid); an id that is not a key is skipped as not found. Under `WithBundledUI` and `asaka install` the list shows "Select all N matching" after the page is selected (the server's own total, offset pagination), and a row unchecked after that goes into `except`.
- **Per-record results.** `asaka.BulkResult` / `BulkRecord` (`done`, `rejected`, `failed`, `skipped`, a label, a reason). After a bulk run the list shows a banner with the counts of each kind, with an icon and a word for each (not color only), and the first 100 refused or failed rows with their label and reason. The result is a flash: it is shown once. Its rows are kept in the application's cache (`CACHE_STORE`, `go.laravel.com/cache`) for 15 minutes and bound to the session, because the session cookie is too small for them; the counts are in the session. With the `discard` store, or a `memory` store that another instance does not share, the banner shows the counts only and offers no "continue". The refused ids that "continue" needs are sent only when there are at most 1,000. The activity log and the notification carry the counts. A mixed result is never worded "done".
- **Reasons.** A refused record's reason is the text of the ability's `auth.Deny("...")` when a `ModelPolicy` gave one (this also shows a reason where v0.21 left it out), and "You do not have permission." otherwise (`auth.Allow(false)`, a plain `Policy`, `Action.Authorize`). A row that an ability hides with `auth.DenyAsNotFound()`, one of another tenant and one that is gone are skipped as "Not found." and never refused, so the result does not say that they exist.
- `Action.WithEach(func(ctx, record map[string]any, data map[string]any) error)`: runs the action one record at a time with the record as the list shows it (never an id). `nil` is done, `asaka.Reject("reason")` is rejected (the reason is shown), any other error is failed (the screen says it failed; the error goes to the log), a panic is a failure. A refused or failed record does not stop the rest. `Action.StopOnFailure()` skips the records after the first failure (a rejection does not stop it). Asaka opens no transaction: use `db.Transaction` inside the function.
- "Continue without the refused rows". When a `Run`, `RunWithForm` or bulk delete is refused as a whole, the banner has a button that sends the same request again with the refused rows added to `except` (it asks to confirm for a delete); the server checks everything again. The screen puts a random `request_id` in each bulk body and the result echoes it, so the button appears only for the request that it remembers (kept in memory, never in storage: an action's form data stays out of it; after a full reload it is not offered).
- `selection.expected_max` (sent for "all matching": the total the list showed less the excluded rows): if more rows match now, the server answers `409` (`code: "list_changed"`) and runs nothing.
- `Action.WithBulkLimit(n)` overrides the limit for one action (a read-only action can take 10,000 while bulk delete stays small). `Panel.WithBulkLimit(n)` (default 10,000) and `Resource.BulkLimit`: more rows than that (distinct ids; repeats are not counted), picked or matched, is a 422 (`{"errors":{"_form":"..."},"code":"bulk_limit","limit":n}`) and nothing runs.
- A bulk run reads and checks the rows 500 at a time (`id IN (...)` with the tenant), not one by one: 10,000 rows are 21 `SELECT`s, and the deletes are 500 rows per statement in one transaction. For a Resource with a `Model` the delete goes through the model as before, so its events and hooks fire for each deleted record.

### Changed
- **A refused bulk run is now a redirect with a result, not 403 (or 404).** A bulk delete, a row action or a bulk action in which the policy, `Authorize` or an ability refuses one of the selected records still does nothing, but the HTTP response is `302` to the list with the result in the flash instead of `403` (`404` for an ability that hid the record). Anything that called these endpoints outside the screen and read the status needs to read the result instead. The resource-level checks (`Policy.CanDelete`, `CanUpdate`, RBAC, a header action's `Authorize`) are still `403`.
- **Rows that are hidden or missing no longer stop the run.** In v0.23 a record that an ability hid with `auth.DenyAsNotFound()` made the whole bulk delete or action answer 404 and nothing ran; and a missing row or a row of another tenant was left out silently. Now such rows (hidden, of other tenants, missing) are skipped as "not found" and **the other rows are deleted or run**. `Run` is given only the ids that were found. For a Resource with no record callbacks, no `Authorize` and no tenant, `Run` reads nothing and gets the ids as before.
- Bulk delete now always reads the selected rows first (500 per `SELECT`), on every path: a row that is soft deleted already is skipped ("Already deleted.") and not touched again (the table path's `UPDATE` also has `deleted_at IS NULL`), and a missing row is skipped, never counted as done. A header action takes no selection: the `ids` and `selection` of its body are ignored, and its `Authorize` is asked before the body is read.
- A `WithEach` run stops when the request ends (the rest are skipped, "Not run, because the request ended."); a wrapped `asaka.Reject` (`fmt.Errorf("...: %w", asaka.Reject(...))`) is a rejection, and `Reject("")` gets the reason "Refused.". A run that changed nothing writes no activity log entry. "Select all" stays across pages and ends when the search, the tab or a filter changes. A bulk request that fails keeps the action's form open (419 says the page expired).
- A bulk run whose result is mixed (refused, failed or skipped rows) no longer sets the list's success `flash`: the banner and a warning notification say what happened. A clean run still flashes its message.
- `handleBulkDeleteModel` is gone; the uuid and the integer Resources share one handler.

### Removed
- The hard-coded "Demo guard" limits and messages (bulk delete 50 rows, custom actions 100 rows) in the library. Use `WithBulkLimit` or `Resource.BulkLimit` where you want a smaller limit (a public demo should).

### Notes
- `WithEach` on a Resource whose Model has a non-integer key is still refused at registration (RowActions and BulkActions are not supported there); the bulk delete of such a Resource takes the new selection and gives the new result.

## [v0.23.0] - 2026-12-06

Asaka can serve its own screens from `/vendor/asaka/`, so an application needs neither a copy of the page files (`asaka install`) nor Node to run them. A panel without `WithBundledUI` works as before, and `asaka install` is unchanged.

### Added
- `Panel.WithBundledUI(opts...)`. The panel's pages use Asaka's own root view and load `/vendor/asaka/asaka.js` and `asaka.css` (embedded in the module, built from `asaka/stubs`, the files `asaka install` copies), not the application's `/build/` assets. It needs `asaka.Package` (`Mount` panics).
- Behind a proxy that terminates TLS, trust it with `m.Proxies` so the bundle's absolute URLs are `https` (README).
- With `WithBundledUI`, label translations an application added to its own `resources/js/lib/i18n.ts` do not reach the panel; give them with `WithLabelTranslations` (README).
- `asaka.UIExtensions(entry)`: the application's own Vite entry (your `registerAsakaField` fields, widgets and pages). The page loads it after Asaka's bundle, and Asaka renders only after it ran (`window.Asaka.ready(task)` holds the first render for an extension that registers after an `await`). The entry is resolved through the application's Vite manifest; outside debug mode an entry that an existing manifest lacks stops the application at startup (`asaka.Package` returns an error naming it); with no manifest at all it logs a warning and the panel loads no extension.
- `asaka.UIInertia(inertia.Middleware)`. The panel removes the application's `inertia.Middleware` from its routes (`Router.Without`; one in the global middleware stays and the panel's runs inside it) and runs its own, in a type of its own, built from your value: `Share`, `EncryptHistory`, `PreserveBigIntegers`, `AllErrors`, `RootID` and the rest are copied; `RootView` is Asaka's, `ErrorPage` is the new `Admin/Error` page (stubs; English, Japanese, Arabic, `dir`), and `Version` is yours (or the hash of your Vite manifest) followed by the hash of the embedded bundle, so a `go get` that brings a new bundle reloads open pages. Without `UIInertia` the defaults apply. The pages are not server-side rendered (`inertia.WithoutSSR`), and every script and stylesheet carries the request's `cspNonce` (the root view also sets it as `<meta name="csp-nonce">` for the Inertia client).
- `window.Asaka = { React, ReactDOM, ReactDOMClient, JsxRuntime, Inertia (the whole @inertiajs/react), AdminLayout, registerAsakaField, registerAsakaWidget, registerAsakaPage, ready, __start }` from the bundle. `registerAsakaPage(name, component)` adds a page of your own (the component a Go handler renders with `inertia.Render`). With `UIExtensions` the bundle never starts by itself: the root view puts a module script that calls `window.Asaka.__start()` after the extension scripts (document order), and the first render waits for the promises given to `ready()`. Without extensions it starts at once.
- `asaka install --extensions` writes `vite.asaka.ts` (a small Vite plugin that points `react`, `react-dom`, `react-dom/client`, `react/jsx-runtime` and `@inertiajs/react` at `window.Asaka` for the extension entry and every module it reaches, so the page runs one React) and a `resources/js/asaka-extensions.ts` stub. It copies no UI files. `--force` overwrites. `asaka install` without it is unchanged; it now also copies the new `pages/Admin/Error.tsx`.
- `npm run build:asaka-ui` in `asaka/ui/` (its own `package.json`, for maintainers; `cd asaka/ui && npm ci && npm run build:asaka-ui`) builds `asaka/ui/dist` (`asaka.js`, `asaka.css`, `asaka-ui.json`) with Vite 8 from `asaka/stubs`. `asaka-ui.json` records a hash of the stubs, `asaka/ui/src`, the Vite config and `asaka/ui/package-lock.json`; a Go test (`TestUIBundleMatchesTheStubs`) fails when `dist` is older than its inputs. Release step: `cd asaka/ui && npm ci && npm run build:asaka-ui`, then commit `asaka/ui/dist`.

### Notes
- **What you lose with `WithBundledUI`:** editing Asaka's page files (they are in the module; copy them with `asaka install` and keep the older way if you need to change one), Tailwind classes of your own inside extensions that Asaka's CSS does not contain (the bundle's CSS holds only the classes Asaka's pages use; style an extension with your own CSS file, or with the CSS variables `--color-*` of Tailwind's palette that Asaka's CSS reads, see the README), the application's `Share` props on Asaka's pages unless you pass `UIInertia`, and hot reload of Asaka's pages (an extension reloads the page in development).
- Error pages of the panel are Asaka's own (`Admin/Error`), not the application's `ErrorPage`. An error that no panel route answers (an unknown URL) is still the framework's.
- Size: `asaka.js` 662 kB (178 kB gzip), `asaka.css` 81 kB (12.5 kB gzip), 0.73 MB committed in `asaka/ui/dist` and embedded in every binary of an application that uses the package; every release that changes the pages adds about that much to the module. A file in `public/vendor/asaka/` overrides the embedded one and survives upgrades.
- The hash that checks `dist` skips dotfiles and reads CRLF as LF; `.gitattributes` keeps `asaka/stubs` and `asaka/ui` on LF. The bundle's Tailwind scans only `asaka/stubs/{pages,components,lib}` and `asaka/ui/src`.

## [v0.22.0] - 2026-12-06

Cmd+K can find rows through your application's search engine (the framework's `search` package) instead of `ILIKE`. A Resource that does not set `GlobalSearch` works as before.

### Added
- `Resource.GlobalSearch` with `asaka.SearchColumns` (the default: `ILIKE` over the `Searchable` columns, as before) and `asaka.SearchEngine`. With `SearchEngine`, Cmd+K asks `search.Query[T](q)` for the keys (`WhereEq` on the tenant column when the panel is tenant-scoped, `Limit(20)`, best match first), reads those rows again with Asaka's own SQL (`id IN (...)`, the tenant and the soft delete filter) and shows the first 5 in the engine's order. The Resource's `Policy.CanView` is checked first, as before.
- `SearchEngine` needs `Model: asaka.Model[T]()`, `search` tags on `T` and `T{}` in `Searchable`. A panel with a tenant column also needs `search:"filterable"` on the tenant field of the model (`SkipTenant` Resources are exempt). `Mount` panics and `asaka.Package` returns an error that stops the application for a `SearchEngine` Resource with no `Model` or with a tenant field that is not filterable.

### Fixed
- The `ILIKE` search of Cmd+K ran its SQL without the dialect rewrite, so it found nothing on SQLite and MySQL (the error was dropped). It now goes through `Dialect.RewriteSQLWithArgs` like the other handlers.

### Notes
- **Asaka's SQL has the last word.** Whatever keys the engine returns (a stale index, an engine that ignores a filter), a row of another tenant or a soft-deleted row is never shown.
- If the engine returns an error (a model that is not in `Searchable` is an error too), takes more than 2 seconds (it has a deadline of its own, so the fallback and the other Resources keep their time), cannot be given the tenant, or returns keys of which none is a row that can be shown (a stale index whose top 20 are deleted rows), that Resource falls back to `ILIKE` for the request. The error is logged with `slog` once per Resource and process. The other Resources of Cmd+K are not affected. An engine that finds nothing shows nothing, and `SEARCH_ENGINE=discard` always shows nothing (no fallback).
- **What the engine does not know, Cmd+K does not find:** rows that `SearchIndexed` leaves out (drafts) and relation labels. For a Resource with `SoftDeletes`, have `SearchIndexed` return `q.WhereNull("deleted_at")`.
- The tenant is given to the engine in the Go type of the model's field (the tenancy mode's tenant is a string). A model with a `SearchDocument` takes its tags, and the `filterable` tenant field, from the document struct.
- The search box of a list, the exports and the CSV are unchanged. The `database` engine of the framework runs on PostgreSQL, MySQL and SQLite (this release's tests pass on all three), but it scans with `LIKE` unless a field is `fulltext`, and ignores `weight=N`; relevance order comes from the `fulltext` fields (not on SQLite), Meilisearch, Typesense or Turbopuffer.

## [v0.21.0] - 2026-12-06

Use your application's `auth.Ability` policies as the Policy of a Resource, so the rule is written once. A Resource that does not use `ModelPolicy` works as before.

### Added
- `asaka.ModelPolicy(asaka.Abilities[T, U]{ViewAny, View, Create, Update, Delete})` returns a `Policy`: `ViewAny` becomes `CanView`, `View` `CanViewRecord`, `Create` `CanCreate`, `Update` `CanUpdateRecord`, `Delete` `CanDeleteRecord`. `ViewAny` and `Create` are `func() auth.Ability[U]`, the others `func(*T) auth.Ability[U]` (the names and shapes of Laravel for Go's policies guide); a nil field allows, as a nil function of `Policy` does. Nothing is added to `Resource`, so every place that asks the `Policy` (list rows, show, edit, update, inline update, delete, bulk delete, restore, permanent delete, the PDF of a record) asks the abilities.
- `asaka.GuestAbilities[T, U]`: the same fields with `auth.GuestAbility[U]`, which also run for a visitor who is not logged in (a nil user). Go has no field type that holds both kinds of function, so a Resource uses `Abilities` or `GuestAbilities`; convert an `Ability` with `auth.GuestAbility[U](ability)` to put it among the guest ones (it then runs for a guest with a nil user).
- A record ability gets a `*T` built once for the row from the values the panel has read, with no new query. **The panel reads every column of the model** for the list, show, edit, delete, bulk delete and restore of such a Resource (each is selected under a short alias `__ap<N>`, as the database returns it, so a JSON column, bytes, a time with its zone and an empty string reach the policy exactly as stored; an encrypted column is decrypted with the application's encrypter), so a policy that reads `order.UserID` sees it although the list does not show it. Those extra columns are removed from every row before it is sent to the browser (list, show, edit, PDF of a record).
- `Mount` panics, and `asaka.Package` returns an error that stops the application, for a `ModelPolicy` on a Resource with no `Model`, with a `Model` of another type, with a model column that starts with `__ap` (the panel's alias), or on a panel that uses Asaka's own `WithAuth(...)` (`auth.Can` does not see its users, so everything would be denied: use `WithAuthGuard` with the framework's `auth.Session`).
- An ability that returns `auth.DenyAsNotFound()` makes the pages of that record answer `404` instead of `403` (the list only shows `can_*` false).

### Security
- **Row and bulk actions check `CanUpdateRecord`.** `POST {prefix}/{resource}/actions/{name}` asked only `CanUpdate` (the Resource's) and the Action's `Authorize`, so a user could run an action on a record that the record's policy refuses to update. It now loads every selected record and answers `403` without running anything when one is refused (header actions are unchanged). This applies to every Resource that sets `CanUpdateRecord`, not only `ModelPolicy`.
- **Relation managers check the parent's record policy.** Listing a relation needs `CanViewRecord` of the parent; creating, updating and deleting a child, attaching and detaching need `CanUpdateRecord`. Before, only the Resource-level `CanView` / `CanUpdate` and the tenant were asked.
- **Reordering checks `CanUpdateRecord` of every record in the list** (the cap of 500 stays); one refusal answers `403` and nothing is reordered.
- **Restore and permanent delete check the record's Policy** (see Changed).

### Changed
- The notification bell is translated (en, ja, ar: title, unread count, mark read, delete, close, empty state), and a notification's title and body take `dir="auto"`, so an English message in the Arabic panel keeps its period at the end.
- **Restore and permanent delete check the record's Policy.** With a `Model`, restoring and permanently deleting a soft-deleted record asked only `CanUpdate` and `CanDelete` (the Resource's), never `CanUpdateRecord` and `CanDeleteRecord`, so a rule on the record did not apply to them. They now check them as update and delete do (403 for a refused record). A Resource that sets `CanUpdateRecord` or `CanDeleteRecord` and a `Model` and relied on restoring any record must allow them there.

### Notes
- **Closed by default.** Anything but an allow denies: a denial, an error from `auth.Can` that is not a denial (logged with `slog`), a panic in an ability (logged; `auth.Can` panics for a request with no authentication, so a `WithoutAuth()` panel that has no `auth.Session` denies everything), a row that cannot be turned into a `*T` (logged), and a guest for an `Ability`. The panel's own `Policy` functions are not touched.
- A column that the row lacks is an error that denies, never a zero `T` field: the policy would read it as a fact. Encrypted columns (`crypt.Encrypted`) reach the policy decrypted with the application's encrypter; if the key is missing or wrong, the row is denied.
- Roles (`WithRBAC`) and an `Action`'s `Authorize` still apply: all of them have to allow. A bulk delete with a refused row is refused as a whole (403), as it is for a `Policy` of functions, and nothing is deleted.
- `ViewAny` refuses the list, the export and the record pages. As before, `CanView` does not hide the Resource from the navigation. **`View` is not a row filter**: the list, the CSV and PDF exports and the global search still show every row of the Resource; it only decides the view page, the record's PDF and `can_view`. To hide rows, use the tenant scope (`WithTenantScope`) or a query scope.
- Restore uses the `Update` ability and permanent delete uses `Delete`.
- The edit page's `record_meta` (and so the buttons) comes from the record as stored, not from what `BeforeFill` returned.
- A request's record ability runs for each row of the list (`can_update`, `can_delete`, `can_view`): an ability that queries the database runs one query per row. Prefer abilities that read the model.
- Upgrading: nothing to run.

## [v0.20.0] - 2026-12-06

Send to Asaka's notification bell from the notifications of your own application (Laravel for Go `notification`), next to mail and SMS. Nothing changes for a panel or an application that does not use it.

### Added
- `asaka.Bell{Title, Body, Tone, Icon, URL, Label}`: a message for the `"asaka"` notification channel, which `asaka.Package` registers (nothing to configure; `Mount` alone does not register it). Put it in `notification.Messages.Channels`. It is stored exactly as `asaka.Notify(...).SendToDatabase(ctx, recipient)` stores a notification: a row in `asaka_notifications` and a push to the in-process hub, so it shows in the bell, and the user can read, mark and delete it there.
- `asaka.BellNotifiable`: the notifiable (a `*models.User`) implements `AsakaRecipient() string`, the same value as the panel's `NotificationRecipient`. The channel name `"asaka"` is recorded in queued jobs and will not change (`asaka.BellChannelName`).
- `Bell.URL` becomes one action of the notification, labelled `Label` (default `Open`). `Tone` defaults to `info`.
- `Bell.Validate`, called by the framework as the notification is built (so it fails in the code that sends it and in `notificationtest`, not on the worker): every text valid UTF-8 with no NUL; `Title` of 1 to 200 characters and not blank; `Body` at most 65535 bytes; `Label` at most 100 characters; `Tone` empty or `success`, `warning`, `danger`, `info`; `Icon` at most 64 characters (the MySQL column); `URL` at most 2048 bytes and empty, a path that starts with a single `/`, or `http://` / `https://` with a host, with no user name (`https://trusted@evil`) and no `.` or `..` segment (also as `%2e`). `javascript:`, `data:`, `//host`, backslashes and any whitespace or control character in the URL are refused: the bell renders the URL as `<a href>`, and browsers drop a tab or newline from a URL (`/`, a tab, then `/evil` would read as `//evil`).

### Changed
- **Security: live toasts follow the list API.** A subscriber of `GET {prefix}/notifications/stream` with an empty recipient (a panel with no `NotificationRecipient`) used to receive every targeted notification as a live toast, although the bell list showed it only the notifications for everyone. It now receives broadcasts (`SendToDatabase(ctx, "")`) only. A panel without `NotificationRecipient` that relied on seeing notifications that were sent to a user id must set `WithNotificationRecipient`.
- `SendToDatabase` publishes to the live hub after the transaction commits (at once outside a transaction), so a rolled-back notification no longer shows a toast.
- `asaka:doctor` (`Panel.DoctorNotes`) notes a panel that has no `NotificationRecipient`: `asaka.Bell` messages to users do not show in its bell.

### Fixed
- `Notify(...).SendToDatabase` (and so `Send`-style helpers that call it) inside a database transaction no longer runs DDL when `asaka_notifications` is missing: MySQL commits the open transaction on DDL, which ended the caller's transaction. It now returns an error that tells you to run `laravel migrate`. Outside a transaction the table is still made on first use.

### Notes
- **No one-to-everyone.** In Asaka an empty `recipient_id` means "everyone". A notifiable whose `AsakaRecipient()` returns `""` is skipped by the framework like any channel with no route, and the channel refuses an empty recipient as well, so a bell message never becomes a panel-wide notification. To notify everyone, keep using `asaka.Notify(...).SendToDatabase(ctx, "")`.
- **Live toast only in the web process.** The toast comes from the in-process hub of the process that sent. Sent from a queue worker (`notification.Queue` with a real queue), the row is stored and shows when the user next opens the bell or changes page; with `QUEUE_CONNECTION=sync` or `notification.Send` inside a request it also shows live.
- A message to a notifiable with no recipient is not validated (the framework validates a message only for a notifiable that has a route).
- Tests: `notificationtest.New(client)` and `sent.AssertSentTo(user, func(s notificationtest.Sent[N]) bool { b, ok := s.Message[asaka.Bell](); ... })`. The fake validates the message and stores nothing.
- **Inside a transaction the table is not created** (see Fixed): a bell message sent in a transaction returns an error that tells you to run `laravel migrate` when `asaka_notifications` does not exist yet.
- An `AsakaRecipient()` longer than 191 characters (the width of `recipient_id`) fails with a permanent error, so the queue does not retry it.
- `Icon` is stored with the notification, but the bell of the embedded UI does not render it yet.
- Upgrading: run `laravel migrate` (`asaka.Package` adds the migration that creates `asaka_notifications`).

## [v0.19.0] - 2026-12-06

Keep the files that the panel's upload route receives on a Laravel for Go storage disk, so two web servers (or a deploy that replaces the disk of one) share them. A panel that does not opt in works exactly as before.

### Added
- `panel.WithUploadDisk("s3")`: the upload route (`POST {prefix}/upload`) writes the file to the named disk at `asaka/uploads/<ms>_<hex32>_<name>` instead of `public/uploads/asaka`. The URL it returns, and that records hold, is still `/uploads/asaka/<name>`, so records and front ends made before the switch keep working, and so does a later change of disk.
- The route that serves it is the same guarded route (the guard of the first panel), so a visitor who is not logged in gets neither the file nor a redirect.
  - Images and PDFs (png, jpg, jpeg, gif, webp, pdf) of a bucket disk (S3, Laravel Cloud) answer `302` to `Disk.TemporaryURL` (5 minutes): the bytes do not pass through the app.
  - A local disk is always streamed by the app, images and PDFs too, with no CSP on them (as the local folder is): the framework serves a temporary URL of a local disk's mount with a `sandbox` policy, which stops a PDF from showing.
  - Everything else (svg, csv, txt, json) is never redirected. The app streams it with `Content-Disposition: attachment`, `Content-Security-Policy: default-src 'none'; sandbox` and `nosniff`, because a bucket cannot send those headers and an SVG served inline from it would run its script.
  - A bucket disk whose `TemporaryURL` fails streams the image or PDF as well.
  - A file that the disk does not have is looked for in the old local folder `public/uploads/asaka`, for the files uploaded before the switch. So is a file when the disk cannot say whether it has it (S3 answers 403 to a key that may not list the bucket); only when the local folder does not have it either is that error returned. A name that the disk refuses (`%00`, `%07`) is a 404.
- `asaka.Package` checks the name at startup: a disk that `config.Filesystems.Disks` lacks, a **public local disk** (`config.LocalDisk{Public: true}`, such as the default `public`: its mount serves the files with no guard and no signature, so the guarded route would protect nothing), or a panel whose disk differs from the first panel's (the shared uploads route is the first panel's), is an error that stops the application. Use a private disk: the default `local`, or your own with `Public: false`.
- The upload route takes a form up to 21 MiB (the 20 MB cap of a file plus the form), so a file over the framework's default 16 MiB for uploads reaches Asaka's own size check (`422`). A form over 21 MiB is refused by the framework with `413`. The upload field of the embedded UI (`SchemaRenderer.tsx`) now sends `Accept: application/json` and shows a "file too large" message (`uploadTooLarge`, in en, ja and ar) on a `413` or a reply that is not JSON.

### Fixed
- The upload route answered `400 Unable to parse multipart upload` to every real upload: since Laravel for Go v0.2.0 the framework reads a multipart body before the handler runs, and the handler read it a second time with `net/http`. It now reads the file and `max_size_kb` through `r.Bind`. The limits of the file (extension, size, content) are unchanged.
- The local upload folder is read relative to the working directory for the existence check, but `web.File` resolved it against the application base path; the path is now absolute.

### Notes
- One disk for the whole application: panels share one uploads route, so every panel that sets `WithUploadDisk` must name the first panel's disk. With `asaka.Package` a first panel without it, with a later panel that sets one, is refused; a first panel with it, and later panels without, is accepted (their files stay local and are served through the local fallback). With `Mount` nothing checks this: mount every panel with the same upload disk yourself, or files of a panel with another disk are not found by the route of the first.
- `Mount` has no config, so it cannot check the disk at startup: the first upload or download with an unknown or public disk fails with an error that names `WithUploadDisk`. Use `asaka.Package` to get the startup check.
- Files already on the disk are not moved, and old local files are not copied: copy `public/uploads/asaka/*` to `asaka/uploads/` on the disk when you want them there (the local fallback keeps serving them meanwhile).
- The disk must be private: nothing is served from its own URL, only through the guarded route or, for a bucket, a temporary URL of 5 minutes. A temporary URL lets whoever holds it fetch the file until it expires.
- Upgrading: nothing to run.

## [v0.18.0] - 2026-12-06

Run the asynchronous CSV import and export on the Laravel for Go queue. A panel that does not opt in works exactly as before.

### Added
- `panel.WithQueuedCSV()`, for a panel installed with `asaka.Package`: the CSV import (`import-async`) and export (`export-async`) become the queued jobs `asaka.import_csv` (`asaka.ImportCSV`) and `asaka.export_csv` (`asaka.ExportCSV`) instead of goroutines of the web process, so a restart or deploy does not lose them, a worker runs them, and a failure lands in `failed_jobs` (and on the v0.17 failed jobs page).
- Storage: the uploaded CSV is kept at `asaka/imports/<32 hex>.csv` and the job carries only that path, never the CSV text. Exports and error-row CSVs are written to `asaka/exports/<name>`, each with a `<name>.owner.json` sidecar; the download route (`GET {prefix}/exports/{filename}`) reads them from the default storage disk, with the same owner and tenant checks (a refusal is a 404). A file that an older version wrote to the local folder is still served.
- Jobs run once (`Tries: 1`) with a 2 minute `Timeout`, the time of the goroutine path. The import is one transaction, so a failure rolls everything back; the user gets the same notification as before, and the job returns the error.
- A failed import keeps its CSV, so `queue:retry` (or Retry on the failed jobs page) can import it. A notification that cannot be stored after the commit is logged and is not a job error, so a retry never imports rows twice.
- `asaka-csv-cleanup`: a daily scheduled task (registered when a panel uses `WithQueuedCSV`; it needs `schedule:run`) that deletes files under `asaka/imports` and `asaka/exports`, with their sidecars, that are older than 7 days.
- On the `sync` queue connection the job runs inside the request. The request still answers `202`, because the user has already been told about a failure.
- The tenant of a job travels typed: an integer id (any integer type, up to `int64`) as decimal text, a string as it is, so ids above 2^53 are not rounded by the queue. A tenant resolver that returns another type makes the request fail and queues nothing.
- A job checks its payload: the import path must be `asaka/imports/<32 hex>.csv`, and the tenant column must be the panel's tenant column for that resource. A job that fails the check fails permanently (`queue.Fail`), tells the user, and does not touch storage.

### Fixed
- MySQL: the notification that tells the user an import or export finished was never stored (the INSERT used `RETURNING` and `$n` placeholders).
- MySQL: the asynchronous CSV export query used PostgreSQL quoting and placeholders, so no export file was written.
- MySQL: the asynchronous CSV import of a resource with no `Model` failed on its INSERT.
- A notification that cannot be stored after an import or export is now logged. It was dropped without a trace.

### Notes
- Use one `asaka.Package(...)` per application when a panel uses `WithQueuedCSV`: the package registers itself as a service, and the framework refuses a second one of the same type. Put every panel in the one package.
- `Mount` alone cannot run queued jobs: `WithQueuedCSV` with `Mount` panics ("WithQueuedCSV needs asaka.Package").
- The values that a request carries in its context are not in a job. The tenant is restored (the model hooks and the unique-field checks of the import see it); the logged-in user and other values are not.
- The storage disk must be shared by the web servers and the workers, and must be private: the CSVs hold your data. Run a queue worker, and `schedule:run` for the cleanup.
- Upgrading: nothing to run. Without `WithQueuedCSV` nothing changes, except for the MySQL fixes above.

## [v0.17.0] - 2026-12-06

System pages: read what the framework already keeps about workflows, failed jobs and feature flags. Asaka keeps no state of its own.

### Added
- `panel.WithSystemPages(asaka.SystemPages{Workflows, FailedJobs, Features, Authorize, AcrossTenants, TenantAttribute, FeatureStore})`, off by default, in a "System" nav cluster.
  - Workflows: runs newest first (100), filter by status, detail, cancel, retry.
  - Failed jobs: list, detail, retry, forget. `context` and `hidden_context` are never shown; the job's data only with `system.jobs.payload`, cut at 2 KB.
  - Feature flags: every defined feature; global bool features can be switched, other global features set. Opening the page never decides or stores a value: pass `FeatureStore` (the same store as `FEATURE_STORE`) to show stored values.
- Abilities: `system.workflows.view|cancel|retry`, `system.jobs.view|retry|forget|payload`, `system.features.view|update`. `Authorize` is required; with RBAC on, the role needs the same permission too (`"system.workflows": {"view": true}`). A `"*"` resource in a role does not grant them.
- Startup checks: no `Authorize`, or a tenant panel without `AcrossTenants` (Workflows alone may use `TenantAttribute` instead), refuse to start.

### Not covered
- Batches (the framework has no function that lists them) and the schedule (the app's schedule cannot be read from a request). Use `queue:batches`-style commands and `schedule:list`.

### Upgrading
- Run `asaka install --force` (or copy `pages/Admin/SystemPage.tsx`, `lib/i18n.ts` and `components/AdminLayout.tsx`) before turning the pages on.

## [v0.16.0] - 2026-12-06

An approve button that resumes a Laravel for Go workflow.

### Added
- `asaka.ResumeAction(name, label, token, value)`: a row action that calls `workflow.Resume` with a token built on the server from the record. It shows on the record's View and Edit pages only while a run waits for that token (`workflow.WaitingFor`), never on the list. Pressing it loads the record scoped by tenant, checks `AllowsUpdateRecord`, the action's `Authorize` and that the run still waits, then resumes it and writes `action:<name>` to the activity log.
- `Action.OnRecordPage` / `ShowOnRecordPage()`: show a row action on the View and Edit pages. Only actions that set it appear there.
- `Action.Authorize` / `WithAuthorize(...)`: who may run an action, for every action. A row action is hidden on records it refuses, and running it on any refused record is a 403; a header action gets `record == nil`. Only actions that set it change.
- `asaka.RecordInt(record, column)`.

### Limits
- A resume action cannot be a bulk or header action (`Register` panics), and, like other row actions, not on UUID / string-key resources.
- With an asynchronous queue, two presses before the worker advances the run deliver two values. Wait for a token only once in your workflow, or include `run.ID()` in the token.
- Production needs the workflow tables (`workflow.CreateTables` in a migration) and a queue worker on a connection that can delay jobs.

## [v0.15.0] - 2026-12-06

Install Asaka as a Laravel for Go package. `Mount` keeps working.

### Added
- `asaka.Package(panels ...*Panel)`: list it in `laravel.Options.Packages`. It mounts each panel, adds migrations for Asaka's own tables (`asaka_notifications`, `asaka_roles`, `asaka_user_roles`; `IF NOT EXISTS`, so they run over tables the runtime already created) and registers the `asaka:doctor` command. `activity_logs` remains the application's table.
- Startup checks return an error from the package (the application does not start) instead of panicking: no panel, a nil panel, two panels with the same prefix, a panel with no access control, and a `WithoutAuth()` panel listed before a guarded one (the shared uploads route uses the first panel's guard). Model-binding problems still panic in `Panel.Register`.
- `asaka install` prints the package steps; `asaka install --mount` prints the older `Mount` steps.

### Fixed
- MySQL: sending a database notification or checking an RBAC permission no longer runs `CREATE TABLE IF NOT EXISTS` when the table exists. MySQL commits the open transaction on any DDL, so a notification sent inside `db.Transaction` used to commit the earlier writes.

### Not changed
- RBAC role storage and `asaka:doctor` are still PostgreSQL-only. The package's RBAC migration creates the tables on MySQL and SQLite too, but the runtime path does not.

## [v0.14.0] - 2026-12-06

Bind a resource to a Laravel for Go model, so that edits made in the panel run the app's model hooks and events. Resources without a model keep working exactly as before.

### Added
- `Resource.Model` and `asaka.Model[T]()`: create, edit, inline edit, delete, bulk delete, soft delete, restore and force delete go through `model.Create` / `model.Update` / `model.Delete`, so `Creating` / `Updating` / `Deleting` hooks run and `model.Created` / `Updated` / `Deleted` are dispatched. The table, key type and timestamps come from the model.
- Soft delete and restore on a model resource write `deleted_at` with `model.Update`, so they dispatch `Updated`, not `Deleted`.
- CSV import (sync and async) of a model resource creates each row with `model.Create`. Events are muted by default (hooks still run); `Resource.ImportDispatchesEvents` turns them on.
- UUID (`uuid.UUID`) and string (`db:",uuid"`, `db:",ulid"`) primary keys on model resources, for the list, view, create, edit, delete, bulk delete, soft delete, restore and cursor pagination.
- Activity log entries for model resources are written in the same transaction as the change, and store per-column old/new values when `activity_logs` has a `changes` column.
- `Panel.DoctorNotes(ctx)`: resources without a model, and a missing `activity_logs.changes` column.
- Model hook errors are shown above the form (HTTP 422, `errors._form`), unless the error has a `StatusCode() int`.

### Not covered (still plain SQL, no hooks or events)
- Drag-and-drop reordering, relation manager create / edit / attach, and resources without `Model`.

### Limits
- The model's key column must be `id`. On UUID / string-key resources, the `int64`-based `Hooks` (`AfterCreate`, `BeforeUpdate`, `AfterUpdate`, `BeforeDelete`, `AfterDelete`), `RowActions`, `BulkActions`, `Relations` and `ReorderColumn` are refused by `Register` (panic).
- Model columns that are not in `Fields` are written as the struct's zero value on create; tag database-defaulted columns `db:",default"`.

## [v0.13.0] - 2026-12-06

Fixes from a code review. No new features.

### Breaking
- `Panel.Mount` now panics unless the panel has a Guard (`WithAuthGuard`), enabled Auth (`WithAuth`), or an explicit `WithoutAuth()`. Before, a panel with neither exposed CRUD, import, bulk delete, uploads and backup to anyone.
- Migration: add `.WithAuthGuard(fn)` or `.WithAuth(cfg)` before `Mount`; for demos only, `.WithoutAuth()` keeps the panel public. `asakatest.New` still mounts unguarded panels for tests.

### Security
- Backup (`GET {prefix}/backup.sql.gz`, still opt-in and now marked experimental): scoped to the current tenant (`SkipTenant` tables are excluded when tenancy is configured; no resolvable tenant → 403), super-admin only when RBAC is enabled, dialect-aware quoting, one read-only transaction, and any read error aborts the stream (no gzip trailer, no "backup complete" line) instead of being skipped. Binary columns are written as hex literals. It is a data-only dump, not a replacement for `pg_dump` / `mysqldump`.
- Export downloads (`GET {prefix}/exports/{filename}`) are restricted to the user and tenant that queued them (others get 404). File names carry 128 bits of randomness; a `<file>.owner.json` sidecar is written next to each CSV.
- Jobs have random IDs and an owner. Use `panel.StartJob(r, name, fn)` for per-user jobs; `panel.Jobs().Start(...)` creates system jobs visible to and cancellable by every panel user. List, stream and cancel hide other users' jobs (404).
- Deleting a database notification requires it to be addressed to you; broadcast notifications can no longer be deleted by one user for everyone. (Read state of broadcasts is still shared.)
- Upload file names carry 128 bits of randomness. Uploads remain reachable by URL; if your web server serves `public/` directly, the panel guard on `/uploads/asaka/{filename}` is bypassed.
- User identity for the checks above: `NotificationRecipient`, else RBAC `ResolveUserID`, else the built-in Auth user. A panel that cannot tell users apart keeps sharing exports and jobs as before.

### Added
- Builders for existing fields: `WithAuthGuard`, `WithTenantScope`, `WithPDFRenderer`, `WithNotificationRecipient`. The fields still work.
- Real-database smoke tests (`TestRealDB`) and CI jobs for PostgreSQL 16, MySQL 8.4 and SQLite.

### Fixed
- MySQL: create, update, delete, soft delete, bulk delete, CSV import and database notifications now work (placeholders rewritten per dialect; inserts use `LastInsertId` because MySQL has no `RETURNING`).
- SQLite: database notifications table creation and queries now work.
- Data race in `JobRunner.Start` returning the snapshot after the goroutine started.

### Changed
- Resource list: built-in Export CSV / PDF / Async CSV sit in one "Export" menu, header actions with `WithGroup(...)` render as a dropdown (like row actions already did), and on narrow screens page actions move to their own row. Text and relation cells stay on one line (truncated, full text in `title`), so the table fits at 1280px without horizontal scroll.
- Forms rendered without explicit `t`/`tLabel` props (custom pages, create/edit, relation managers, action modals) now use the active locale instead of showing raw keys such as `repeaterSubtotal`.
- Dashboard: `Widget.AtBottom()` places a widget after the others; the stats grid uses as many columns as it has cards (up to 4) instead of leaving gaps.
- `Panel.PanelMeta(r)` is exported for custom handlers that render the Core `AdminLayout`.
- README states what is tested: first public release 2026-12-03, PostgreSQL first, MySQL and SQLite experimental with a list of untested features, measured coverage, and where the benchmark numbers came from.

## [v0.12.0] - 2026-12-05
- **Go-Native Observability**: Added `panel.WithDBStats(sqlDB.Stats)` + `panel.DBPoolWidget()`, built-in `GET {prefix}/health` (JSON) and `GET {prefix}/metrics` (Prometheus exposition format), plus `panel.WithServerTiming(true)` for automatic `Server-Timing: asaka;dur=...` headers and subtle sidebar telemetry.
- **In-Process Cancellable Jobs (Zero Redis)**: Added `panel.Jobs()` (`JobRunner`) with `context.Context` immediate cancellation (`POST {prefix}/jobs/{id}/cancel`), live SSE progress stream (`GET {prefix}/jobs/{id}/stream`), `GET {prefix}/jobs`, and `panel.JobsWidget()`.
- **O(1) Streaming SQL Backup**: Added opt-in `panel.WithBackupEnabled(true)` exposing `GET {prefix}/backup.sql.gz` using Go `compress/gzip` + `web.Stream` (zero temp files, zero `pg_dump` dependency).
- **Zero-Config SQLite CLI**: Added `asaka serve --sqlite=<path> [--port=8090]` to launch an instant SQLite browser UI + JSON API + CSV export in one command (no CGO required).
- **Custom React Widget Registry**: Exported `registerAsakaWidget(type, Component)` / `getAsakaWidget(type)` in `WidgetRenderer.tsx` alongside `registerAsakaField`.
- **Go-Native Positioning**: Updated `README.md` and `asakago.com` homepage to lead with Go-native single-binary strengths.

## [v0.11.3] - 2026-12-04
- **Live Theme Customizer**: Built-in header palette popover in `AdminLayout.tsx` to switch 7 primary colors, Sidebar / Top Navigation layout, Dark / Light mode, and LTR / RTL direction with a live Go code preview and reset button.

## [v0.11.2] - 2026-12-04
- **Fix**: Respect `Resource.PageMode = "page"` when clicking table rows in `ResourceIndex.tsx` (navigates to `/{id}/edit` instead of opening a modal).

## [v0.11.1] - 2026-12-04
- **Compact Table Repeater**: Added `.AsTable()` / `.MakeCompact()` and sub-field `.WithWidth(...)` on `asaka.Repeater(...)` for dense single-row line-item editing with live subtotals and grand totals (Filament 4 / WarpWorks style).

## [v0.11.0] - 2026-12-04
- **Go-Native Runtime Telemetry**: Added `asaka.RuntimeWidget()` displaying live Heap RAM, active goroutines, last GC pause, and uptime with 0 ms SQL cost.
- **Concurrent Widget Resolution**: `resolveWidgets` now executes all dashboard and resource header/footer widgets concurrently via goroutines while preserving order.
- **O(1) Streaming CSV Export**: `export.csv` now streams `*sql.Rows` directly into `csv.NewWriter` over `web.Stream` (up to 50,000 rows) with constant memory usage.
- **Exported `Panel.RecordActivity`**: Public helper for custom actions and extensions to record audit entries.

## [v0.10.0] - 2026-12-04
- **Laravel Go v0.2.0**: Upgraded `go.laravel.com` dependency to `v0.2.0`.
- **Cursor / Keyset & Simple Pagination**: Added `Resource.PaginationMode` (`PaginationOffset`, `PaginationSimple`, `PaginationCursor`) with portable keyset WHERE predicates, `COUNT(*)`-free `LIMIT+1` queries, bidirectional `next_cursor` / `prev_cursor`, and React UI support.
- **MySQL / MariaDB Dialect**: Added `asaka.DialectMySQL` with backtick quoting, `?` positional parameter rewriting with argument expansion, `CAST(... AS CHAR/DOUBLE)`, and `NULLS LAST` stripping.
- **Custom i18n & Arabic (RTL)**: Added `Panel.WithLocale`, `Panel.WithAvailableLocales`, `Panel.WithTranslations`, and `Panel.WithLabelTranslations`, plus built-in `ar` dictionary with automatic RTL direction sync.
- **Codebase & DX**: Split `asaka/handlers.go` into 5 focused files, added package GoDoc (`asaka/doc.go`), and automated `@custom-variant dark` CSS setup + `lucide-react` detection in `cmd/asaka install`.

## [v0.9.2] - 2026-12-04
- **RTL Layout Support**: Added `Panel.WithRTL(bool)`, header LTR / RTL toggle, `?dir=rtl` preview, logical Tailwind properties across all Core UI stubs, and directional icon/toggle flipping.

## [v0.9.1] - 2026-12-04
- **Pure Go Package Split**: Extracted the runnable 10,000-row PostgreSQL demo app into `github.com/qalainau/asaka-demo` and kept `github.com/qalainau/asaka` as a clean Go library + CLI + embedded UI stubs.

## [v0.9.0] - 2026-12-03
- **Native Go PDF Export**: Built-in `export.pdf` table reports and `/{id}/pdf` single-record sheets with optional UTF-8/CJK TrueType font subsetting (`Panel.WithPDFFont` / `Panel.WithPDFFontFile`) and custom `Panel.PDFRenderer` hook.

## [v0.8.0] - 2026-12-03
- **Testing & CI**: Full PostgreSQL feature test suite, GitHub Actions Postgres CI, `asaka/asakatest` fluent testing toolkit (97.7% coverage), and Playwright E2E smoke tests.

## [v0.7.0] - 2026-12-03
- **SSE, Opt-In RBAC, Async CSV Import & SQLite**: Real-time SSE notifications (`GET {prefix}/notifications/stream`), opt-in RBAC (`Panel.WithRBAC`), background CSV import with column mapping & error-row CSV downloads, and `asaka.DialectSQLite`.

## [v0.6.0] - 2026-12-03
- **Unified AdminLayout, Schema Doctor & DB Introspection**: Unified `AdminLayout`, `asaka:doctor` schema verifier, `asaka make:resource --from-db`, and background Async CSV Export.

## [v0.5.0] - 2026-12-03
- **QueryBuilder Filter**: Filament-style compound AND/OR QueryBuilder filter across Go backend and React UI.

## [v0.4.0] - 2026-12-03
- **Query Optimization**: `UNION ALL` nav counts, single-query `FILTER` tab counts, transactional `unnest` reorder, indexed notifications DDL, `Panel.QueryTimeout`, and Go hot-path benchmarks.

## [v0.1.0 – v0.3.0] - 2026-12-03
- Initial release of Asaka: Server-driven Go Resources, all 20 Filament Form Fields, Infolists, Action Modals/Slide-Overs, Relation Managers, Widgets, Custom Pages, Clusters, Auth, Multi-Tenancy, and EN/JA i18n.
