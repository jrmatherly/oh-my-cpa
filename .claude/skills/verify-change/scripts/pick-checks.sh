#!/bin/bash
# Prints (or with --run, runs) the lowest-layer checks from docs/dev/testing.md that
# cover the files changed since <base> (default: HEAD, plus untracked files).
set -euo pipefail

run=0; base=HEAD
for arg in "$@"; do
  case "$arg" in --run) run=1 ;; *) base="$arg" ;; esac
done
root=$(git rev-parse --show-toplevel)
cd "$root"
git rev-parse -q --verify "$base^{commit}" >/dev/null || { echo "pick-checks: not a commit: $base" >&2; exit 2; }

files=$( { git diff --name-only "$base" --; git ls-files --others --exclude-standard; } | sort -u )
[ -z "$files" ] && { echo "No changed files relative to $base." >&2; exit 0; }

cmds=()
add() { cmds+=("$1"); }
# A here-string, not a pipe: grep -q stops at the first match, and on a long list pipefail
# would turn the writer's SIGPIPE into "not changed".
changed() { grep -qE "$1" <<<"$files"; }

# Paths come from the repository, so each one is shell-quoted before it reaches eval.
quoted() { while IFS= read -r p; do printf '%q ' "$p"; done; }

go_files=$(printf '%s\n' "$files" | grep -E '\.go$' || true)
if [ -n "$go_files" ]; then
  go_pkgs=$(printf '%s\n' "$go_files" | while IFS= read -r f; do printf './%s\n' "${f%/*}"; done | sort -u | quoted)
  add "gofmt -l -- $(printf '%s\n' "$go_files" | quoted)"
  add "go test -short $go_pkgs"
  add "golangci-lint run $go_pkgs"
fi
changed '^migrations/' && add "go test -short ./internal/repository/..."

if changed '^(apps/web/src|apps/web/tests|scripts/acceptance)/'; then
  add "pnpm type-check"
  add "pnpm test:logic"
  changed '^apps/web/tests/.*\.component\.test\.tsx$|^apps/web/src/.*components/' && add "pnpm test:components"
  changed '\.module\.css$|\.tsx$' && add "pnpm check-css-modules"
  changed '^apps/web/src/.*\.tsx?$' && add "pnpm check:feedback"
  changed '^apps/web/src/shared/i18n/' && add "pnpm check-i18n"
fi
changed '^scripts/.*\.(mjs|ts)$' && add "pnpm type-check:tooling"
changed '^scripts/.*\.(mjs|ts)$|^(apps/site|deploy)/' && add "pnpm test:self"
if changed '^(docs|apps/site)/'; then add "pnpm verify:docs"   # runs check-docs first
elif changed '\.md$|^scripts/|^deploy/compose/|^(cmd|internal)/.*\.go$'; then add "pnpm check-docs"; fi
changed '^\.github/workflows/' && add "pnpm verify:workflow:lint"
changed '^(internal/api|internal/demo)/' && add "pnpm check:demo"
changed '^internal/api/' && add "pnpm check:openapi"

# The fork is English only; this fails on any Chinese character outside its allow list.
add "pnpm check:english"

printf '%s\n' "${cmds[@]}"
if [ "$run" -eq 1 ]; then
  status=0
  for c in "${cmds[@]}"; do
    echo; echo "▶ $c"
    if ! eval "$c"; then status=1; echo "✗ failed: $c" >&2; fi
  done
  exit $status
fi
