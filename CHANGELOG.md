# Changelog

All notable changes to **Asaka** (`github.com/qalainau/asaka`) are documented in this file.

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
