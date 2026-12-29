#!/usr/bin/env bash
# Moves go.mod to the requested Laravel for Go version (or the newest published
# release when empty) and reports both the pinned and tested versions for CI.
#
#   scripts/compat.sh            # newest published go.laravel.com
#   scripts/compat.sh v0.7.0     # specific version
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:-}"
pinned="$(go list -m -f '{{.Version}}' go.laravel.com)"

if [ -z "$version" ]; then
  version="$(go list -m -versions go.laravel.com | awk '{print $NF}')"
fi

if [ -z "$version" ]; then
  echo "Failed to resolve latest go.laravel.com version" >&2
  exit 1
fi

echo "Pinned:  $pinned"
echo "Testing: $version"

if [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "pinned=$pinned" >> "$GITHUB_OUTPUT"
  echo "version=$version" >> "$GITHUB_OUTPUT"
fi

if [ "$version" != "$pinned" ]; then
  go get "go.laravel.com@${version}"
  go mod tidy
fi
