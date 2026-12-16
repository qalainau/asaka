# Staying on Top of Security Releases

An Asaka app is a Go binary plus a small frontend, so security fixes can come from five places:

| Source | Examples | How you pick up the fix |
| --- | --- | --- |
| Go toolchain & standard library | `net/http`, `crypto/tls`, `html/template` | Build with a patched Go release and redeploy |
| `golang.org/x/*` modules | `x/net`, `x/crypto` | `go get` the fixed version |
| Laravel for Go (`go.laravel.com`) | router, sessions, validation | `go get go.laravel.com@<fixed>` |
| Asaka (`github.com/qalainau/asaka`) | panel handlers, uploads, MCP | `go get github.com/qalainau/asaka@<fixed>` |
| Frontend packages | React, Vite, Inertia | `npm update` / `npm audit fix`, then rebuild assets |

The goal is to be told automatically, not to remember to check. Set up the three layers below once per project.

## 1. Run `govulncheck` every day in CI

[`govulncheck`](https://go.dev/doc/tutorial/govulncheck) checks your module against the [Go vulnerability database](https://pkg.go.dev/vuln/), covering the standard library and every module in your build. It only reports vulnerabilities in functions your code can actually reach, so it is much quieter than a plain version scan.

Add a scheduled workflow so that a newly published advisory turns CI red even on a day you did not push anything:

```yaml
# .github/workflows/vuln.yml
name: Vulnerability check

on:
  push:
  pull_request:
  schedule:
    - cron: "0 0 * * *" # daily
  workflow_dispatch:

permissions:
  contents: read

jobs:
  govulncheck:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          check-latest: true
      - run: go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

GitHub emails you when a scheduled run fails. Asaka's own repository runs the same workflow.

### Check the binary you actually deployed

A Go binary contains the standard library it was built with. If production was built before a Go security release, it stays vulnerable until you rebuild and redeploy, even after `go.mod` is fixed. Check the deployed file directly:

```bash
go run golang.org/x/vuln/cmd/govulncheck@latest -mode=binary ./path/to/your-app
```

## 2. Turn on Dependabot

In **Settings → Code security**, enable **Dependabot alerts** and **Dependabot security updates**. Then add `.github/dependabot.yml` so routine updates arrive as pull requests, including the npm packages that `govulncheck` does not cover:

```yaml
version: 2
updates:
  - package-ecosystem: gomod
    directory: /
    schedule:
      interval: weekly
  - package-ecosystem: npm
    directory: /
    schedule:
      interval: weekly
  - package-ecosystem: github-actions
    directory: /
    schedule:
      interval: weekly
```

## 3. Subscribe to the announcements

- **Go**: join [golang-announce](https://groups.google.com/g/golang-announce). Security releases are usually pre-announced a few days ahead, so you can plan a rebuild.
- **Laravel for Go**: on [github.com/laravel/go-framework](https://github.com/laravel/go-framework), choose **Watch → Custom → Releases** and **Security alerts**.
- **Asaka**: do the same on [github.com/qalainau/asaka](https://github.com/qalainau/asaka). Releases that only fix vulnerabilities say so in the [CHANGELOG](https://github.com/qalainau/asaka/blob/main/CHANGELOG.md).

## Applying a fix

### Standard library: add a `toolchain` line to your own `go.mod`

```bash
go get toolchain@go1.27.5   # use the patched release named in the advisory
```

This keeps the `go` line (the minimum language version) unchanged and makes local builds and `actions/setup-go` with `go-version-file: go.mod` use the patched Go.

The `toolchain` line in a dependency's `go.mod` does not apply to your module. When Asaka moves to a patched Go, your app does not move with it: add the line to your own `go.mod`.

### Modules

```bash
go get golang.org/x/net@latest          # or the exact fixed version
go get github.com/qalainau/asaka@latest # picks up the module versions Asaka requires
go mod tidy
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

Upgrading Asaka raises its dependencies to at least the versions Asaka requires. A newer fix in a shared dependency can be taken directly with `go get`, without waiting for an Asaka release.

### Frontend

```bash
npm audit
npm update   # or npm audit fix
npm run build
```

If you serve Asaka's prebuilt UI with `WithBundledUI`, its JavaScript ships inside the Asaka module, so upgrading Asaka updates it.

### Then redeploy

Every fix above takes effect only after you rebuild the binary (and assets) and deploy it. After deploying, run the `-mode=binary` check against the new file.
