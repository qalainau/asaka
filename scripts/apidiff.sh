#!/usr/bin/env bash
# Compares the exported Go API of Asaka packages against the latest git tag.
# Compatible additions are listed; incompatible changes fail unless CHANGELOG.md
# documents them since that release.
#
#   scripts/apidiff.sh           # requires: go install golang.org/x/exp/cmd/apidiff@latest
set -euo pipefail
cd "$(dirname "$0")/.."

if ! command -v apidiff >/dev/null 2>&1; then
  echo "apidiff not found. Install with: go install golang.org/x/exp/cmd/apidiff@latest" >&2
  exit 1
fi

base_tag="$(git tag --list 'v*' --sort=-v:refname | head -n 1 || true)"
if [ -z "$base_tag" ]; then
  echo "No release tags found; skipping apidiff."
  exit 0
fi

root="$(pwd)"
work="$(mktemp -d)"
trap 'git -C "$root" worktree remove --force "$work" >/dev/null 2>&1 || rm -rf "$work"' EXIT

git worktree add --detach "$work" "$base_tag" >/dev/null 2>&1

summary="${GITHUB_STEP_SUMMARY:-/dev/null}"
echo "### Public API diff vs \`${base_tag}\`" >> "$summary"

status=0
packages=("./asaka" "./asaka/asakatest" "./asaka/anthropic")

for pkg in "${packages[@]}"; do
  [ -d "$work/$pkg" ] || continue
  [ -d "$root/$pkg" ] || continue

  base_out="$work/$(echo "$pkg" | tr './' '__').base.export"
  head_out="$work/$(echo "$pkg" | tr './' '__').head.export"

  (cd "$work" && apidiff -w "$base_out" "$pkg")
  (cd "$root" && apidiff -w "$head_out" "$pkg")

  incompat="$(apidiff -incompatible "$base_out" "$head_out" || true)"
  compat="$(apidiff -compatible "$base_out" "$head_out" || true)"

  if [ -n "$compat" ]; then
    echo "=== Compatible changes in $pkg (vs $base_tag) ==="
    echo "$compat"
    {
      echo "<details><summary>Compatible changes in <code>$pkg</code></summary>"
      echo ""
      echo '```'
      echo "$compat"
      echo '```'
      echo "</details>"
    } >> "$summary"
  fi

  if [ -n "$incompat" ]; then
    echo "=== INCOMPATIBLE changes in $pkg (vs $base_tag) ==="
    echo "$incompat"
    # Check whether CHANGELOG.md mentions Breaking or Changed above base_tag
    top_notes="$(awk -v tag="$base_tag" '
      $0 ~ "## \\[" tag "\\]" { exit }
      { print }
    ' "$root/CHANGELOG.md")"
    if ! echo "$top_notes" | grep -qiE 'breaking|removed|renamed|changed'; then
      echo "ERROR: Incompatible API change in $pkg is not documented in CHANGELOG.md above [$base_tag]." >&2
      status=1
    else
      echo "Note: Incompatible change in $pkg is accompanied by CHANGELOG.md notes above [$base_tag]."
    fi
    {
      echo "**Incompatible changes in \`$pkg\`:**"
      echo '```'
      echo "$incompat"
      echo '```'
    } >> "$summary"
  fi
done

if [ "$status" -eq 0 ]; then
  echo "API diff check passed against $base_tag."
fi
exit "$status"
