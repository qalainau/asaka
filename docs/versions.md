# Versions, Compatibility & Known Limits

## Versioning Policy (`v0.x`)

Asaka is in active `v0.x` development alongside Laravel for Go (`0.x`).

- **Minor releases (`v0.64.0`, `v0.65.0`)** add features or update the required `go.laravel.com` version. Any incompatible exported Go API change is checked automatically by `scripts/apidiff.sh` in CI and documented in [CHANGELOG.md](../CHANGELOG.md).
- **Patch releases (`v0.64.1`)** ship bug fixes, security updates, and dependency bumps without intentional API breaks.
- **Database migrations** in `asaka.Package` are forward-only and idempotent across PostgreSQL, MySQL, and SQLite.

## Compatibility Matrix

| Asaka | Laravel for Go | Go | Tested Databases | Notes |
| --- | --- | --- | --- | --- |
| `v0.65.x` (`main`) | `v0.7.0` | `1.27+` | PostgreSQL 16, MySQL 8.4, SQLite | Adds Media Library, User Dashboards, ContentLocales, Shared Tags, Health / Log Viewer / Calendar plugins, nightly compat CI, and `apidiff` checks. |
| `v0.64.1` | `v0.7.0` | `1.27+` | PostgreSQL 16, MySQL 8.4, SQLite | Laravel for Go `v0.7.0` support (`auth.LoginWithTwoFactor`, `auth.LogoutOtherDevices`, `r.IPNetwork()`), MCP version fix, and dependency updates. |
| `v0.64.0` | `v0.7.0` | `1.27+` | PostgreSQL 16, MySQL 8.4, SQLite | Initial Laravel for Go `v0.7.0` support. |
| `v0.60.0` – `v0.63.0` | `v0.4.0` | `1.27+` | PostgreSQL 16, MySQL 8.4, SQLite | Live validation (Precognition), duplicate queued-work refusal, device logout. |
| `v0.55.0` – `v0.59.0` | `v0.3.0` | `1.27+` | PostgreSQL 16, MySQL 8.4, SQLite | Enterprise approvals, `HasManySync`, numbering, period lock, TOTP 2FA, security update notices. |

## Nightly Compatibility Check

Every night, `.github/workflows/compat.yml` updates `go.mod` to the latest published `go.laravel.com` release (including betas) and latest stable Go, then runs unit tests and real-database smoke tests across PostgreSQL, MySQL, and SQLite. Failures open a tracking issue automatically so upstream breaking changes are surfaced the day they ship.

To test against a specific Laravel for Go version locally:

```sh
bash scripts/compat.sh v0.7.0
go vet ./...
go test ./...
```

## Known Limits

- **Laravel for Go only.** Asaka depends directly on `go.laravel.com` (`web`, `db`, `auth`, `inertia`, `queue`, `workflow`, `storage`) and does not target other Go web frameworks.
- **Database coverage.** PostgreSQL is the primary target. MySQL 8.4 and SQLite are tested in CI for core CRUD, auth, RBAC, relations, query builder, widgets, global search, media library, shared tags, user dashboards, and PDF/CSV export. Features backed by framework workflows or PostgreSQL-specific extensions should be verified against your target database before production rollout.
- **Plugins run in-process.** Registered `asaka.Plugin` values execute inside your application binary with full access to the panel and database; only register plugins you trust.
- **UI bundle vs. copied stubs.** `WithBundledUI()` ships a pre-built React bundle with zero Node build required in your app. Projects that copied stubs via `asaka install` need `asaka install --force` (after backing up local edits) when upgrading to receive new UI screens.
