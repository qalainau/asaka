# Security Policy

## Reporting a Vulnerability

Please report security vulnerabilities privately through GitHub's **Report a vulnerability** button on the repository's **Security** tab instead of opening a public issue.

Reports affecting authentication, two-factor sign-in, RBAC / policy / tenant isolation, file uploads, rich-text sanitization, SQL generation, CSV formula injection, or MCP / API authorization are especially welcome.

## What Asaka Enforces by Default

Asaka is designed to fail closed until your application explicitly grants access. The behaviors below are enforced by default and covered by automated tests:

| Threat | Default Protection |
| --- | --- |
| **Unprotected `/admin` panel** | `asaka.Package` and `Panel.Mount` refuse to start a panel that has no access control (`WithAccounts`, `WithGuard`, or legacy `WithAuth`) unless `WithoutAuth()` is opted in explicitly. |
| **Password guessing & spraying** | Sign-in attempts are rate-limited before checking passwords: per email+IP network, per user+IP network, per IP network (`r.IPNetwork()`, handling IPv6 `/64` subnets), and across IPs per account. `WithAccounts` also honors Laravel for Go `auth.Validate` 429 throttling and `Retry-After`. See [docs/sign-in-protection.md](docs/sign-in-protection.md). |
| **Two-factor sign-in bypass** | TOTP secrets are encrypted with `APP_KEY`; recovery codes are one-time use; sign-in, registration, and challenge completion call `auth.LoginWithTwoFactor` so framework-level 2FA is never bypassed. |
| **SQL injection via sort / filter / search** | Only declared resource columns, sortable columns, and whitelisted filters reach SQL; identifiers are quoted per dialect and values are bound as parameters. `%` and `_` in user search text are escaped literally across PostgreSQL, MySQL, and SQLite. |
| **Hidden field & column leaks (`VisibleFor`)** | Columns/fields hidden by `VisibleFor` are stripped from list responses, summaries, CSV/PDF exports, global search (`Cmd+K`), bulk labels, optimistic-lock `409` payloads, realtime collaboration state, and user dashboards. |
| **IDOR & mass assignment** | Only declared editable fields are accepted on save; `HasManySync` rejects foreign child IDs with `422`; `belongs_to` and nested repeater/builder relation IDs are verified against the active tenant and scope; `Media` fields bind uploads with an HMAC signature over user, panel, resource, and field. |
| **Malicious file uploads** | Uploads are checked by extension and sniffed content bytes (never trusting client `Content-Type` alone), stored under random filenames on a private disk behind the panel's auth guard, and enforced against per-field `Accept` and `MaxSizeKB` at save time. |
| **Cross-tenant data leaks** | When tenancy is configured, every list, detail, create, update, delete, search, export, media item, shared tag suggestion, user dashboard widget, and backup dump is scoped to the active tenant. |
| **PII in staging dumps** | `Field.MakeSensitive()` / `Field.WithMask(fn)` anonymizes columns in `GET {prefix}/backup.sql.gz?mask=1`. |
| **Known dependency vulnerabilities** | Daily `govulncheck` in CI (`.github/workflows/vuln.yml`), Dependabot for Go and UI dependencies, and optional in-panel security update notices (`WithSecurityUpdates`). See [docs/security-updates.md](docs/security-updates.md). |

## Staying Up to Date

See [docs/security-updates.md](docs/security-updates.md) for how to audit your running binary and apply Go toolchain, Laravel for Go, and Asaka security updates.
