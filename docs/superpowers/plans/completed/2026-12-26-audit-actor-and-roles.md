# Audit Actor and Role Table Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every audit event says who acted, and every route says which roles may call it, while an install with only the management key works as before.

**Architecture:** The actor travels in the request's `context.Context`. Every request starts with nobody, the authentication middleware puts the actor there, and `RecordAuditEvent`, which every audit writer already calls, reads it. The same middleware asks a table of routes whether the actor's role is allowed. Only the management key exists today, and it is Admin, so the table refuses nobody yet.

**Tech Stack:** Go, chi 5.5, SQLite, React with TypeScript. No new dependency, migration, setting or route.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 2 (sections "Who did what" and "Roles")

**Status:** proposed on 2026-12-26, and reviewed against the code the same day. All four tasks were built the same day. Building and reviewing Task 4 moved nine routes to admin, because they return or do more than the other roles may. From read: `GET state`, `GET identity-directory`, `GET ranking/status` and the two `events` streams. From operate: `PUT providers/{id}` and the three `preferences` routes. The reasons are below.

## Pull requests

| PR | Tasks | Title | Labels | Depends on |
| --- | --- | --- | --- | --- |
| A | 1 to 3 | `feat(api): show who acted in the audit log` | `feat` | nothing |
| B | 4 | `refactor(api): classify every route by role` | `refactor`, `ignore-for-release` | A, for `internal/access` |

Both change `internal/api/handler.go` and `internal/api/agent_http.go`, so B starts from A.

## Where this plan differs from the spec

1. **`capability.Principal` does not change.** The spec carries the actor there. The executor already passes the request's context to its audit writes, and agent runs keep that context's values. The prototype recorded the right actor for an MCP call without it.
2. **A route names a set of roles, not the lowest one.** The spec's own matrix has no order that works. An Auditor may export the audit log and an Operator may not, but an Operator may do more elsewhere. The spec says so now.
3. **A request without a sign-in names no actor.** The spec has three kinds, and none is true for a failed sign-in, or for the cloud provider's redirect that ends a backup authorization.

## Global Constraints

- Commit, push or open a pull request only when the owner says so. One branch per pull request.
- An install with only the management key behaves as before. The one visible change is a line in the audit entry, and the `actor` object in audit details.
- No migration. The actor is the key `actor` in `details_json`. Old events have none and are never rewritten.
- `auth.Valid` stays. Phase 4 replaces it, together with the new cookie version.
- `internal/api/demo_policy.go` belongs to upstream. Do not edit it.
- Each edit to an upstream file is as small as the step says, and gets a row in `.claude/skills/upstream-review/deviations.md`.
- Extend existing test files. The new test files are the two beside new source files: `internal/access/actor_test.go` and `internal/api/role_policy_test.go`.

## Review Focus

1. A CPA configuration write records its outcome after the request has ended. The outcome must name the same actor as the attempt. Task 1 tests this.
2. A person refreshes a quota, and that makes the console pause a credential. The refresh names the person. The pause names `system` in its attempt and its outcome. Task 2 tests this.
3. A model name with an encoded slash (`openai%2Fgpt-5`) reaches the pricing route. An Operator must not be refused. Task 4 tests this.
4. Upstream adds a route. The build must fail until somebody classifies it, and until then only an Admin reaches it. Task 4 tests this.
5. A display name could look like a secret to the redaction step. An ordinary name and ID must come back unchanged. Task 1 tests this.

## What the prototype showed

A throwaway copy of Tasks 1 and 4 ran on `25a72d01`:

- The short tests of `repository`, `statecoord`, `capability`, `agent`, `backup`, `operations`, `demo`, `usage`, `auth`, `mcpbridge` and `app` passed. In `api`, only `TestModelCatalogRefreshHTTP` failed. Its 11 golden files store the audit details, so that is expected.
- Real requests recorded `management-key` for a sign-in, for both rows of a delayed key deletion and for an MCP call. A wrong key recorded no actor.
- The table matched the router's 269 routes exactly, mounted at `/` and at `/omc`. At `/omc` a walk gives 271 rows, because `/robots.txt` is served at both places.
- One lookup took 2 to 4 microseconds and 960 bytes on a busy Apple M3 Pro.

Not run: the zero `Actor` in `assignRequestID` (the prototype handled a failed sign-in in `recordAudit`), the backup and quota changes of Task 2, the console change of Task 3, the full checks, and a browser.

---

### Task 1: Record the actor

**Files:**
- Create: `internal/access/actor.go`, `internal/access/actor_test.go`
- Modify: `internal/repository/audit.go` (`RecordAuditEvent`), `internal/api/handler.go` (`assignRequestID`, `requireAuthentication`, `login`), `internal/api/agent_http.go` (`requireConsoleOrCapability`), `internal/api/agent_mcp.go` (`serveMCP`), `internal/statecoord/coordinator.go` (`PendingAuditRecord`), `internal/api/state_coordinator.go` (`buildPendingAuditRecord`, `recordDeferredDomainAudit`)
- Test: `internal/repository/audit_test.go`, `internal/api/agent_mcp_test.go`, `internal/api/management_database_oauth_test.go`, the golden files in `internal/api/testdata/golden/model-catalog-refresh/`

**Interfaces, produced in package `access`:**

```go
type Role string // RoleAdmin "admin", RoleOperator "operator", RoleAuditor "auditor", RoleUser "user"
type Kind string // KindPerson "person", KindManagementKey "management-key", KindSystem "system"

type Actor struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id,omitempty"`
	Role Role   `json:"role,omitempty"`
	Name string `json:"name,omitempty"`
}

var ManagementKey = Actor{Kind: KindManagementKey, Role: RoleAdmin}
var System = Actor{Kind: KindSystem}

func WithActor(ctx context.Context, actor Actor) context.Context
func ActorFrom(ctx context.Context) Actor // System without a request
```

The zero `Actor` means "nobody has signed in".

- [ ] **Step 1: Write the failing repository test**, `TestAuditEventNamesItsActor`. Record one event per row and read it back:

| Context | Expected `details["actor"]` |
| --- | --- |
| no actor | `{"kind":"system"}` |
| `ManagementKey` | `{"kind":"management-key","role":"admin"}` |
| a person with ID `p-1`, role `auditor`, name `Ana Token-Smith` | all four values unchanged |
| the zero `Actor` | the key is absent |

It also asserts that the caller's `Details` map has no new key after the call.

- [ ] **Step 2: Write the failing API tests.** `TestAuditNamesTheManagementKey` uses `newProviderTestFixture`. Sign in with a wrong key, sign in with the right key, delete client key 0, and call the MCP tool `inventory_read`. Poll the audit log, with a 5 second limit, until `api_key.delete` has a `success` row. Expected: the failed sign-in has no `actor`. The last successful sign-in, both `api_key.delete` rows and both `capability.inventory_read` rows have `management-key`. Also extend the callback test in `internal/api/management_database_oauth_test.go`: `system.database.authorization.start` has `management-key`, and the `system.database.authorization.complete` event that the callback writes has no `actor`.

- [ ] **Step 3: Run them and see them fail**, together with the extended callback test

```bash
go test -short ./internal/repository ./internal/api -run 'TestAuditEventNamesItsActor|TestAuditNamesTheManagementKey'
```

- [ ] **Step 4: Implement `internal/access/actor.go`**, with a private context key type. Its test covers a round trip and a context without an actor.

- [ ] **Step 5: Implement the one write.** `RecordAuditEvent` takes the actor from the context. Without one it uses `System`. The zero `Actor` adds nothing. Otherwise it copies `Details` and sets `actor` in the copy.

- [ ] **Step 6: Put the actor in the context**

  - `assignRequestID`, which every request passes first, also sets the zero `Actor`. No HTTP request can then be recorded as `System` by accident. That covers a failed sign-in and the backup callback `GET /api/auth/database-backup/callback`, whose audit is written by the backup manager. `recordAudit` needs no change.
  - `requireAuthentication` and the bearer branch of `requireConsoleOrCapability` pass on a request with `ManagementKey`. The demonstration's own sessions take the same path.
  - `serveMCP` does so after `authenticateBearer`.
  - `login` records its success with `ManagementKey`, because it runs outside the middleware.
  - `PendingAuditRecord` gets a field `Actor access.Actor`. `buildPendingAuditRecord` fills it from the request, and `recordDeferredDomainAudit` puts it in its own context.

- [ ] **Step 7: Accept the golden files and read the diff.** Each changed file may gain `actor` objects and nothing else.

```bash
UPDATE_GOLDEN=1 go test -short ./internal/api -run TestModelCatalogRefreshHTTP
git diff internal/api/testdata
```

- [ ] **Step 8: Run the affected packages**

```bash
go test -short ./internal/access ./internal/repository ./internal/statecoord ./internal/capability ./internal/agent ./internal/api
```

- [ ] **Step 9: Commit** when the owner has approved commits: `feat(api): record who acted in the audit log`

---

### Task 2: Name the right actor for work that a person triggers indirectly

Two paths would name the wrong actor after Task 1. A manual run of the automatic backup uses the manager's own context, so it would say `system`. An automatic pause that follows a person's quota refresh would name the person in its attempt and `system` in its outcome.

**The rule for a job that outlives its request:** the event that admits the job names the person, and the event that the job writes when it ends names `system`. This applies to database exports and restores, database maintenance and product updates. The two events share the job, so the trail still shows who asked. Carrying the person further would not always work, because a restore and an update can end in a new process. An update that is refused at once writes its end inside the request, so that one names the person. Commands that somebody runs on the server, such as `database restore`, also record `system`, because nobody signs in there.

**Files:**
- Modify: `internal/backup/automation.go` (`RunAutomatic`, `runAutomatic`, `automationTick`), `internal/api/management_database_automation.go` (`runDatabaseAutomation`), `internal/api/quota_auto_pause.go`, `internal/api/management_quota.go`
- Test: `internal/backup/automation_test.go`, the existing auto-pause test file in `internal/api`

**Interfaces:**
- Consumes: `access.WithActor`, `access.System`, `access.ManagementKey`
- Produces: `func (m *Manager) RunAutomatic(ctx context.Context) (Job, error)`

- [ ] **Step 1: Write the failing tests.** In the backup package, `RunAutomatic` with a `ManagementKey` context records `system.database.automation.run` with `management-key`, and a run from `automationTick` records `system`. In the API package, an automatic pause evaluated in a `ManagementKey` context records `system` in both `quota.auto_pause` rows.
- [ ] **Step 2: Run them and see them fail**
- [ ] **Step 3: Put the caller's actor on the admission audit.** `runAutomatic` also takes a context, and copies only its actor onto `m.lifecycle` for the `automation.run` event. The handler passes `r.Context()`, and `automationTick` passes `m.lifecycle`, which has no actor. The job still runs on `m.lifecycle`. Update the seven calls in `automation_test.go`: five of `RunAutomatic` and two of `runAutomatic`.
- [ ] **Step 4: Use `access.WithActor(ctx, access.System)`** at the four `recordBackgroundAuditStrict` calls whose action is `quota.auto_pause`, `quota.auto_resume` (two calls) or `quota.clear_cooldown.automatic`. Leave its `quota.refresh` calls alone, because a person or an agent can start those.
- [ ] **Step 5: Run** `go test -short ./internal/backup ./internal/api`. Expected: pass.
- [ ] **Step 6: Commit** when approved: `feat(api): tell automatic work from a person's in the audit log`

---

### Task 3: Show the actor in the console

The drawer prints unknown details as JSON, so an administrator would see `{"kind":"management-key","role":"admin"}`.

**Files:**
- Modify: `apps/web/src/shared/types/audit.ts`, `apps/web/src/features/audit/components/AuditEventDrawer.tsx`, `apps/web/src/shared/i18n/locales/en/logs.ts`, `internal/demo/audit.go`, `docs/dev/architecture.md`, `docs/dev/domain-language.md`
- Test: `apps/web/tests/logic/audit-trail.test.ts`

**Interfaces, produced in `audit.ts`:**

```ts
export interface AuditActor { kind: 'person' | 'management-key' | 'system'; id?: string; role?: string; name?: string }
/** The recorded actor, or undefined for an older event, a failed sign-in or an unknown shape. */
export function auditActor(details: Record<string, unknown> | undefined): AuditActor | undefined
```

- [ ] **Step 1: Write the failing logic test** for `auditActor`: each of the three kinds, missing details, `actor: "x"` and `actor: { kind: "other" }`. The last three give `undefined`.
- [ ] **Step 2: Run it and see it fail**

```bash
pnpm exec vitest run --config apps/web/vitest.config.ts apps/web/tests/logic/audit-trail.test.ts
```

- [ ] **Step 3: Add the fact to the drawer**, directly after the time. The label is `audit.field_actor`, "Actor". The value is `audit.actor_management_key`, "Management key", or `audit.actor_system`, "System", or a person's name, with the ID when the name is empty. Leave `actor` out of the generic details only when `auditActor` recognized it. An entry without an actor has no such line.
- [ ] **Step 4: Give the demonstration's trail actors.** `seedAudit` records every entry with `ManagementKey`, except the failed sign-in (the zero `Actor`) and `system.maintenance.wal_checkpoint.completed` (`System`).
- [ ] **Step 5: Update the two guides.** Architecture, beside "Audit admission is fail-closed": the authentication middleware sets the actor, work without a request is recorded as `system`, an unauthenticated request names nobody, and the rule from Task 2 for a job that outlives its request. Domain language: add **Actor** beside **Audit Trail**.
- [ ] **Step 6: Verify the built console.** Run `pnpm build`, start the binary against the fake CPA, and sign in. Delete a client key and open its audit entry. Pass: the drawer shows "Actor" and "Management key", and the details hold no JSON for it. Then run `pnpm verify:browser:smoke`.
- [ ] **Step 7: Run the checks for pull request A**

```bash
pnpm test:fast
```

```bash
pnpm test:frontend
```

```bash
pnpm verify
```

```bash
golangci-lint run ./internal/...
```

- [ ] **Step 8: Add the deviation rows and commit** when approved: `feat(web): show the actor of an audit entry`

---

### Task 4: Classify every route by role

**Files:**
- Create: `internal/api/role_policy.go`, `internal/api/role_policy_test.go`
- Modify: `internal/api/handler.go` and `internal/api/agent_http.go` (the two places from Task 1 that pass on the request), the spec's status, `docs/dev/architecture.md`

**Interfaces:**
- Consumes: `access.Actor`, `access.Role`, `access.WithActor`, and the existing `stripBasePath`
- Produces:

```go
type routeAccess []access.Role

var rolePolicy map[string]routeAccess // key: "GET /api/v1/pricing/models/{model}"

func (h *Handler) accessFor(request *http.Request) routeAccess
func (h *Handler) serveAs(actor access.Actor, next http.Handler, writer http.ResponseWriter, request *http.Request)
```

| Class | Roles | Routes |
| --- | --- | --- |
| `accessPublic` | anyone, and the guard does not run | 19 |
| `accessRead` | Admin, Operator, Auditor | 66 |
| `accessOperate` | Admin, Operator | 64 |
| `accessAudit` | Admin, Auditor | 1 |
| `accessAdmin` | Admin | 119 |

No class holds `RoleUser`. Phase 5 adds the `/me` routes for Users, and the guard refuses them on every other route.

**The classification.** The first matching row decides. Paths without `/api` in front are under `/api/v1/management/`.

| Routes | Class |
| --- | --- |
| The console's own files, `/robots.txt`, `/api/healthz`, `/api/auth/*` | public |
| `/api/mcp`, and in `/api/v1/`: `capabilities*`, `agent/*`, `playground/*`, `{workspace:agent\|playground}/*`, `plugin-host/*` | admin |
| `plugins*`, `plugin-store*`, `cpa-credential`, `config*`, `state`, `outbound-proxy`, `github-token*` | admin |
| `logs*`, `service-logs`, `request-error-logs*`, `request-logs/*`, `/api/v1/usage/events/{id}/request-log` | admin |
| `system/database-*`, `system/diagnostics`, `auth-files/download` | admin |
| `GET providers`, `GET api-keys`, `PUT providers/{id}`, `POST providers/pull-models`, `GET identity-directory`, `GET ranking/status`, `/api/events`, `/api/v1/events` and `/api/v1/preferences*` | admin, until phase 4 (see below) |
| `GET audit/export` | audit |
| `system*` and `ranking/*`: `GET` and `HEAD` | read |
| `system*` and `ranking/*`: other methods | admin |
| `oauth/*` except `GET oauth/providers`, and `GET providers/pending-remaps` | operate |
| Everything else: `GET` and `HEAD` | read |
| Everything else: other methods | operate |

**These routes are stricter than the spec's matrix on purpose.** A route table cannot see what a request asks for, so each opens to more roles in phase 4, in the same change that makes its handler check.

- `GET providers` and `GET api-keys` return raw keys when asked with `?include_keys=true`. Only an Admin may see those.
- `POST providers/pull-models` sends a stored key to any address that the caller names. An Operator could collect the key on their own server. The probe beside it already refuses that.
- `PUT providers/{id}` can keep a stored key while its address or proxy changes, which gives an Operator the same way to collect it.
- The `events` streams send what `GET state` returns after a delayed configuration write fails.
- `GET identity-directory` returns the full plugin inventory, with paths on the gateway's disk. Plugins are for Admins.
- `GET ranking/status` returns the sign-in link of a pending registration, which only an Admin may start.
- `preferences` share one route. The keys `playground_session` and `playground_presets` hold the Playground's conversation and saved prompts, which are for Admins only, and other keys do not affect display, so Auditors may not read them. The handler must tell the keys apart.

`GET state` is not in this list. It carries scalar settings of the raw configuration, which the spec keeps for Admins, so it stays Admin only.

**The spec's matrix does not name some areas.** This plan keeps gateway logs, service logs, the outbound proxy and the GitHub token for Admins, and also running database maintenance, changing data retention and changing the public ranking. Operators and Auditors may read the maintenance and retention status. Fonts, custom icons and exchange rates follow the last two rows. Request details stay readable for Auditors, and they include the error text of a failed request, up to 4,096 characters. A provider could quote part of a prompt there. The owner can move any of these before phase 4, and nobody but an Admin exists until then.

- [ ] **Step 1: Write the failing tests** in `role_policy_test.go`

  - `TestRolePolicyMatchesTheRouter` walks `handler.routes()` with `chi.Walk`, for the base paths `/` and `/omc`. It fails on a route without an entry and on an entry without a route. It compares sets of keys, not numbers of rows.
  - `TestEveryGuardedRouteAllowsAdmin` fails if a class other than `accessPublic` lacks Admin. It is what proves that nothing changes for the management key.
  - `TestRoleGuard` calls `serveAs` with a route context whose `Routes` is the real router, for both base paths:

| Role | Request | Status |
| --- | --- | --- |
| Operator | `PUT /api/v1/pricing/models/openai%2Fgpt-5` | 200 |
| Auditor | `PUT /api/v1/pricing/models/openai%2Fgpt-5` | 403 |
| Operator | `PUT /api/v1/management/config/source` | 403 |
| Operator | `GET /api/v1/management/audit/export` | 403 |
| Auditor | `GET /api/v1/management/audit/export` | 200 |
| Auditor | `GET /api/v1/management/api-keys?include_keys=true` | 403 |
| Auditor | `GET state`, both `events`, `GET providers?include_keys=true`, `GET auth-files/download` | 403 |
| Operator | `PUT providers/{id}`, `GET /api/v1/preferences/playground_session` | 403 |
| Operator | `POST /api/v1/management/providers/pull-models` | 403 |
| User | `GET /api/v1/management/dashboard` | 403 |
| Operator | `GET /api/v1/no/such` | 403 |
| Admin | `GET /api/v1/no/such` | reaches the next handler |
| zero role | `GET /api/v1/management/dashboard` | 403 |

- [ ] **Step 2: Run them and see them fail**

```bash
go test -short ./internal/api -run 'TestRole|TestEveryGuardedRouteAllowsAdmin'
```

- [ ] **Step 3: Implement the lookup.** Ask chi for the pattern and do not match paths by hand:

```go
path := request.URL.RawPath // chi routes on the encoded path when there is one
if path == "" {
	path = request.URL.Path
}
pattern := chi.RouteContext(request.Context()).Routes.Find(chi.NewRouteContext(), request.Method, path)
```

`stripBasePath` removes the mount prefix. A pattern without an entry gives `accessAdmin`. The demonstration's matcher is not reused, because it compares decoded paths and depends on the order of its rules.

- [ ] **Step 4: Implement `serveAs`.** It answers 403 with the code `role_forbidden` and the message `your role does not allow this`, or it passes on the request with the actor. The two places in Task 1 call it in place of their own `WithActor`. `serveMCP` keeps its own, because only the management key passes there.
- [ ] **Step 5: Write the table** from the classification above, sorted by class. The counts must match the table of classes. If upstream has added routes since `25a72d01`, name them in the pull request.
- [ ] **Step 6: Run** `go test -short ./internal/api`. Expected: pass.
- [ ] **Step 7: Verify the built console.** Run `pnpm build`, then `pnpm verify:browser:smoke`. It shows that requests pass the guard in the real binary. It does not fail on a 403, so the unit tests above carry that proof. The cost needs no further measurement, because one lookup takes microseconds.
- [ ] **Step 8: Update the documents.** Mark phase 2 as built in the spec. In the architecture guide, add that an unclassified route is Admin only. Move this plan to `completed/`.
- [ ] **Step 9: Run** `pnpm verify` and `golangci-lint run ./internal/...`, add the deviation rows, and commit when approved: `refactor(api): classify every route by role`

---

## Left for phase 4

The table alone does not make a second role safe. Before anybody but the management key can sign in, phase 4 must also cover:

- the snapshot in the HTML page
- the two key lists
- the `events` streams, `identity-directory` and `ranking/status`, which need an answer without the Admin-only part before other roles can use the pages that read them
- `GET /api/v1/usage/events/{id}`, which also returns the error text of other requests on the same credential
- `providers/pull-models`, which should copy the destination check of the probe
- editing a provider, which can keep a stored key while its address or proxy changes, so the same question applies
- preferences, and the two Playground keys among them
- the copy of the management key in the browser
- the agent's fixed `PRINCIPAL`
- the credential drawer, which must hide the proxy field from an Operator, because the server refuses that change
- `PATCH auth-files/fields`, which lets an Operator set a `Host` header on a stored credential. CPA sends it as the host of each request. The connection still goes to the provider, so this matters only where a relay or CDN there routes by host name
- a test through the real router that a session gets the role of its person
