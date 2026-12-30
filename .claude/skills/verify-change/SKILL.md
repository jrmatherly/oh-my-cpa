---
name: verify-change
description: Choose and run the verification checks that cover the files changed in this repo, following the test pyramid in docs/dev/testing.md. Use before declaring any code change in oh-my-cpa complete, when asked to "verify", "run the checks", "what tests should I run", or after editing Go, apps/web/src, migrations, scripts or docs.
argument-hint: "[base-ref]"
allowed-tools: Bash("${CLAUDE_SKILL_DIR}/scripts/pick-checks.sh" *)
---

# Verify a change

Run the lowest layer that can detect the real failure, and only the layers the changed files reach. `pnpm verify:full` exists for releases, not for every edit.

```
!`"${CLAUDE_SKILL_DIR}/scripts/pick-checks.sh" $ARGUMENTS || true`
```

The script lists the commands that cover the diff against the base ref (default `HEAD`, including untracked files). Run them yourself, or run the script with `--run` to execute them in order and report each failure. Do not pass `--run` to the skill: the script above runs while the skill loads, under a two-minute limit.

How the mapping follows docs/dev/testing.md:

| Changed | Checks |
| --- | --- |
| `*.go` | `gofmt -l`, `go test -short` on the touched packages, `golangci-lint run` on them |
| `migrations/` | repository tests, which open a fresh database through the whole chain |
| `apps/web/src`, `apps/web/tests`, `scripts/acceptance` | `type-check`, `test:logic`; `test:components` for components; `check-css-modules` for TSX and CSS modules, `check:feedback` for any `apps/web/src` TypeScript; `check-i18n` for catalogs |
| `scripts/` (`.mjs`, `.ts`) | `type-check:tooling`, `test:self` |
| `*.md`, `scripts/`, `deploy/compose/`, Go under `cmd/` and `internal/` | `check-docs`, which also compares the environment guide and the scripts inventory with the code |
| `docs/`, `apps/site/` | `verify:docs`, which includes `check-docs`; `test:self` for `apps/site/` |
| `deploy/` | `test:self`, which covers the Compose topology and the demo worker |
| `.github/workflows/` | `verify:workflow:lint` |
| `internal/api`, `internal/demo` | `check:demo` (the Cloudflare demo dataset is generated from these handlers); `check:openapi` for `internal/api` |
| anything | `check:english`, since the fork is English only |

After the listed checks pass, state which ran. If a check could not run, say which and why rather than substituting a dev-server pass. A browser run (`pnpm verify:browser:smoke`) is warranted only when the embedded SPA, auth flow, Go/SPA integration or what a role may see or do changed.
