# Company Sign-In and Three Roles Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** People sign in to the console with their company account and get the Admin, Operator or Auditor role, and no reply shows a role more than it may see.

**Architecture:** First every reply learns to follow the role of its caller, while the management key is still the only sign-in. Then the console hides what a role cannot use. Company sign-in comes last, so no release can let a second role in before the first two parts are done. Each person is a row in `ui_preferences`, held in memory, and read on every request.

**Tech Stack:** Go, `github.com/coreos/go-oidc/v3` v3.22.0 (new, with `go-jose/v4` behind it), `golang.org/x/oauth2` (present), React, Vitest, Playwright. No migration.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 4 (sections "People", "Sign-in" and "Roles"). The work list is "Left for phase 4" in `docs/superpowers/plans/completed/2026-12-26-audit-actor-and-roles.md`.

**Status:** pull requests A (Tasks 1 to 4) and B (Tasks 5 and 6) were built on 2026-12-29, and C (Tasks 7 to 10) on 2026-12-30. A check in the real Safari is left. The plan was proposed on 2026-12-27 and reviewed against the code the same day. D1 to D6 were researched again later that day, and the owner accepted the answers below. Two fresh reviews then checked the tasks against the code, and their confirmed findings are in the text.

## Order

The upstream sync to v0.5.7 ([issue 92](https://github.com/jrmatherly/oh-my-cpa/issues/92)) comes before pull request B. It splits OMC Settings into one file per section, and Tasks 5 and 6 below name the new files.

| Pull request | Tasks | Title and labels |
| --- | --- | --- |
| A | 1 to 4 | `refactor(api): make every reply follow the caller's role`, `refactor`. It adds audit events, so the release notes name it |
| B | 5 and 6 | `refactor(web): show each role what it can use`, `refactor`, `ignore-for-release` |
| C | 7 to 10 | `feat(api): sign in with a company account`, `feat`, `full-ci` |

## The owner's decisions

Settled 2026-12-27.

| # | Question | Decision |
| --- | --- | --- |
| D1 | May an Operator add, edit or delete an API connection, or upload a credential file? The spec says yes. | **No.** An Operator names a connection, switches it on and off, and refreshes its balance. They sign in accounts as the spec says. Whoever sets the address of a connection can receive everybody's prompts and raw client keys, and the spec gives both to Admins only. |
| D2 | May an Operator set a `Host` header on a stored credential? | **No, nor any other custom header.** One check refuses `headers` beside `proxy_url`. |
| D3 | Who reads the error text of a failed request? It can quote a prompt. | **Admins and Operators.** An Auditor sees the status and the code. The rule also covers the status text of a credential. |
| D4 | Which preferences does an Auditor read? The spec says only those for display. | **All that an Operator reads.** The filters of the Logs page join the Admin-only keys, because that page is for Admins. Phase 5 needs a shorter list for Users. |
| D5 | Does a cookie from before a person was disabled or deleted work again after they are enabled or sign in anew? | **No.** The row stores the time from which sessions count. The cookie needs no new field. |
| D6 | May an Operator change the text of a client key? | **No, and the server refuses it.** They can add, name and delete keys. |

### What the answers rest on

Run on 2026-12-27 with CPA v8.1.38, fake keys and fake upstreams:

- **D1, prompts.** Two connections served the same model. The one with priority 1000 got all four requests, with their prompts, and the other got none.
- **D1, client keys.** CPA replaces a header value such as `$Authorization` with that header of the caller's request. A connection with `X-Copy: $Authorization` received the caller's raw client key. An uploaded credential file with its own `base_url` and `headers` did the same. The console stores both without a check.
- **D1, the first reasons.** One of them was wrong: the API keeps stored headers when a save leaves `headers` out. Only the form erases them, because it always sends them. The other holds: an edit can keep the stored key and change its address.
- **D2.** CPA sent the stored key with `Host: operator.example` to the stored address. A proxy there that serves several sites would pass it to the other site. Without credentials, the servers of Anthropic, ChatGPT, xAI and Google did not serve another customer's page when asked this way, so the risk is a shared proxy in front of a private address.
- **D3.** An upstream error that quoted a prompt came back word for word as the credential's `status_message`, which `GET auth-files` returns to an Auditor. Whether a real provider quotes prompts was not seen.
- **D5.** [OWASP ASVS 5.0](https://github.com/OWASP/ASVS/blob/master/5.0/en/0x16-V7-Session-Management.md) asks at level 1 that disabling or deleting an account ends its sessions (7.4.2), and names a date per user as one way to do it (7.4.1).

Read in the code:

- **D6.** `PUT api-keys/{index}` is open to Operators, and hiding the control would not have closed it.
- **The audit log.** An upload of a credential file and a changed preference leave no audit event. An upload with an existing name replaces that credential. Some failure events hold CPA's raw answer, which an Auditor reads.

What stays open under D1: an Operator can sign in an account of their own, and requests then run through that account. The guide must say that an Operator is trusted that far.

## Where the code differs from the spec

- **The row key.** `validPreferenceKey` refuses a dot, so `access.person.<id>` cannot be stored. The key is `access_person_<id>`.
- **Callers of a person** are not stored yet. Phases 5 and 6 add them when they have a use.
- **No version in a write yet.** The spec wants each write to name the version it read. Disabling and deleting give the same result when repeated, so the version comes with the first edit that needs it.

## Global Constraints

- Commit, push or open a pull request only when the owner says so.
- An install without the new settings behaves as before: same sign-in page, same navigation, same replies. The only new thing it can notice is the audit events of Tasks 2 and 4.
- The management key always works and always gives Admin. No setting of company sign-in may stop the start of the console.
- A person's email, name, subject and groups never enter logs, metrics, URLs or preferences replies. The audit log names a person by ID, role and name. A person without a name is named by the ID alone.
- A company session lasts 12 hours at most (`auth.SessionLifetime`) and has no "keep me signed in".
- Several matching groups give the highest role, in the order Admin, Operator, Auditor.
- A failed company sign-in never counts for the limiter of the management key. Otherwise colleagues behind one office address could lock the owner out.
- A reply built from a cache is copied before parts are removed. The caches are shared between callers.
- New behavior goes in new files where possible. Each changed upstream file gets a row in `.claude/skills/upstream-review/deviations.md`, in the pull request that changes it.
- Each new or changed `/api` route has Swagger comments and a run of `pnpm openapi:generate`.
- Copy lives in `apps/web/src/shared/i18n/locales/en/` and follows `STYLE.md`.

## Review Focus

1. A shared browser: an Admin leaves without signing out, and an Auditor signs in with a company account. Nothing of the Admin's stored data or the mirrored management key may remain. Task 5 tests this.
2. A person loses every group. The next sign-in is refused, and their open sessions must end too. Task 1 tests this.
3. The provider is down or its address is wrong. The console starts, the management key works, and the company button gives a clear error. Tasks 7 and 8 test this.
4. The provider sends no groups, or too many (Microsoft Entra ID leaves the claim out above 200). The page must say which of the two happened. Tasks 7 and 8 test this.
5. Two tabs start a sign-in at once. The older one must fail with "start again" and must not sign anybody in. Task 8 tests this.

## What was already checked

- **The callback cannot simply redirect.** Run on 2026-12-27 in Chromium 159, with the provider on another site. After a 303, the first page load had no `SameSite=Strict` cookie. After a page with `<meta http-equiv="refresh">` it had it. In both cases the console's own request for the session carried the cookie, so a browser that behaves differently only loses the page snapshot. Firefox and Safari were not run.
- **The attempt cookie works as `Lax`.** It was present on the callback in the same test.
- **`go-oidc` v3.22.0** asks for Go 1.25, checks the issuer during discovery, and keeps only the HTTP client of the context, so discovery can run on the first sign-in.
- **`ui_preferences` is safe to use.** The preferences API serves an allowlist, the agent's database query refuses the table, and backups include it. Listing preferences reads the person rows too and drops them, which is little work for hundreds of small rows.
- **A sign-in proxy is not a gap.** An Operator may name a proxy when they sign in an account, and CPA v8.1.38 keeps it on the credential. For a stored credential, CPA refuses any other account (`commitAndCompleteBuiltinOAuthSession`). The caller must therefore be able to sign in to that account anyway.
- **`safe-fields` returns the names of custom headers and not their values**, and hides the login of a proxy.
- **Entra ID** sends group object IDs, not names, and replaces the claim with `_claim_names` above 200 groups ([Microsoft](https://learn.microsoft.com/entra/identity-platform/id-token-claims-reference#groups-overage-claim)).

## Files

| File | Responsibility |
| --- | --- |
| `internal/access/people.go` (new) | People in memory, and the rules for their sign-in and state |
| `internal/repository/people.go` (new) | The rows behind them |
| `internal/auth/session.go` | Which session a cookie names |
| `internal/auth/company.go` (new) | The OpenID Connect exchange, and groups to role |
| `internal/config/company.go` (new) | The settings |
| `internal/api/actor.go` (new) | From a request to its actor |
| `internal/api/role_projection.go` (new) | What is removed from a reply for a role |
| `internal/api/company_sign_in.go` (new) | The two sign-in routes |
| `internal/api/management_people.go` (new) | The people routes |
| `apps/web/src/shared/access/` (new) | The role in the browser, and what it may use |
| `apps/web/src/features/people/` (new) | The People page |

---

## Pull request A: replies follow the role

### Task 1: People and their sessions

**Files:**
- Create: `internal/access/people.go`, `internal/repository/people.go`, `internal/api/actor.go`
- Modify: `internal/auth/session.go`, `internal/api/handler.go`, `internal/api/spa_bootstrap.go`, `internal/api/agent_http.go`, `internal/api/analytics_cache.go`
- Test: `internal/access/people_test.go`, `internal/repository/preferences_test.go`, `internal/auth/session_test.go`, `internal/api/role_policy_test.go`

**Interfaces:**
- Produces, in `access`:

```go
type Person struct {
	ID           string `json:"id"`
	Issuer       string `json:"issuer"`
	Subject      string `json:"subject"`
	Email        string `json:"email,omitempty"`
	Name         string `json:"name,omitempty"`
	Role         Role   `json:"role,omitempty"` // empty: the last sign-in matched no role
	IsDisabled   bool   `json:"is_disabled,omitempty"`
	LastSignInMS int64  `json:"last_sign_in_ms"`
	SessionsFrom int64  `json:"sessions_from"` // Unix milliseconds; an older session does not count
}

type PersonStore interface {
	ListPeople(ctx context.Context) ([]Person, error)
	PutPerson(ctx context.Context, person Person) error
	DeletePerson(ctx context.Context, id string) error
}

func PersonID(issuer, subject string) string // first 32 hex digits of sha256(issuer + "\x00" + subject)
func NewPeople(ctx context.Context, store PersonStore) (*People, error)
func (p *People) SignIn(ctx context.Context, person Person) (Person, error) // ErrPersonDisabled, ErrNoRole
func (p *People) Actor(id string, startedAt int64) (Actor, bool)
func (p *People) List() []Person // by name, then ID
func (p *People) SetDisabled(ctx context.Context, id string, isDisabled bool) (Person, error) // ErrPersonNotFound
func (p *People) Delete(ctx context.Context, id string) error // no error for an unknown ID
```

- Produces, in `auth`: `type Session struct{ PersonID string; StartedAt int64 }` (both empty for the management key), `(*Manager).Session(request) (Session, bool)` and `(*Manager).IssuePerson(w, personID string) error`, which always uses `SessionLifetime`. `Valid` is removed.
- Produces, in `api`: `(*Handler).actorOf(request) (access.Actor, bool)`

Removing `Valid` is on purpose. New upstream code that asks only "is there a session" then fails to compile, instead of treating an Auditor as the owner.

- [x] **Step 1: Write the failing tests for people**

`TestPeople` in `people_test.go`, with a store in memory:

| Case | Expected |
| --- | --- |
| A first sign-in as Operator | stored, and `Actor` gives `{KindPerson, ID, RoleOperator, Name}` |
| The same issuer and subject again, with another email and role | one person, with the new email and role |
| The same subject at another issuer | a second person |
| A disabled person signs in | `ErrPersonDisabled`, still disabled, and `Actor` gives false |
| An unknown person without a role | `ErrNoRole`, nothing stored |
| A known person without a role | `ErrNoRole`, stored with an empty role, and `Actor` gives false |
| `SetDisabled` or `Delete` twice | the same result as once |
| Disabled and enabled again, or deleted and signed in anew, or without a role and then with one | a session from before gives false, and one from after works |
| The store fails on a write | the error, and memory still holds the old state |
| `Name` is empty | the actor has an ID and no name. The email is not used, because the audit log is never deleted |
| The store blocks during the sign-in of one person | `Actor` of another person still answers |

In `preferences_test.go`, `TestPeopleStayOutOfPreferences` stores a person, then checks that `ListPeople` returns it and that `PreferenceRevision()` did not change. In `role_policy_test.go`, `TestPreferencesReplyHoldsNoPerson` does the same and checks that `GET /api/v1/preferences` contains neither `access_person_` nor the email.

- [x] **Step 2: Write the failing tests for sessions.** Extend `session_test.go`: a cookie from `Issue` gives an empty `PersonID`. One from `IssuePerson` gives its ID. A changed ID, an expired cookie and a `v3` cookie signed with another key give false. A stored `v2` cookie still works. The existing calls of `Valid` in this file move to `Session`.

- [x] **Step 3: Write the failing router test**, `TestASessionGetsTheRoleOfItsPerson`. It uses the real `Router()` with `IsDemoMode` off and a session from `IssuePerson`:

| Person | Request | Expected |
| --- | --- | --- |
| Auditor | `GET /api/v1/pricing` | 200 |
| Auditor | `PUT /api/v1/pricing/models/x` | 403 `role_forbidden` |
| Operator | `GET /api/v1/management/config` | 403 `role_forbidden` |
| Auditor, disabled after the cookie was issued | `GET /api/v1/pricing` | 401 |
| Auditor, deleted after the cookie was issued | `GET /api/v1/pricing` | 401 |
| Operator | `POST /api/v1/agent/run` | 403 `role_forbidden` |
| Nobody, with a second handler in demo mode | `GET /api/v1/pricing` | 200, as today |

- [x] **Step 4: Run them and see them fail**

```bash
go test -short ./internal/access ./internal/auth ./internal/repository ./internal/api -run 'People|Person|Session|Manager'
```

- [x] **Step 5: Implement.** Rows use the key `access_person_` plus the ID and the JSON of `Person`. The repository writes them with its own SQL, so a sign-in does not count as a changed preference. `People` writes to the store first and to memory second. One mutex orders the writers. Readers do not take it: they load an `atomic.Pointer` to a map that is replaced and never changed. SQLite has one write connection, and a write that waits for it must not hold up everybody's requests. A person cookie is `v3.<expiry>.<nonce>.<person ID>.<signature>`. Its start is its expiry minus `SessionLifetime`, which never varies for a person. The expiry in a `v3` cookie, `StartedAt` and `SessionsFrom` are Unix milliseconds, because whole seconds would refuse a person who signs in again within the same second. `v2` stays in seconds. `People` has a `now` function, as `Manager` has. `SessionsFrom` is now for a new person, and now plus one millisecond when a person is disabled or loses their role. `Actor` refuses a session that started earlier (D5). `NewHandler` loads the people. If that fails, it logs the error, and only the management key works.
- [x] **Step 6: Replace every `Valid` call with `actorOf`**: `session` and `requireAuthentication` in `handler.go`, two places in `spa_bootstrap.go`, `analyticsPrincipalScope`, and `capabilityPrincipal`. The last one returns `agent.PRINCIPAL` only for an Admin. `requireAuthentication` passes the actor to `serveAs`. In demo mode a request without a valid cookie is served as `access.ManagementKey`, as today. `agent_analytics_wiring.go` builds requests without headers, and some tests use an empty `Handler{}`. So a request without headers and a handler without people both mean "no session", and neither may panic.
- [x] **Step 7: Run** `go test -short ./...`. Expected: pass.
- [x] **Step 8: Commit** when approved: `refactor(api): let a session name a person`

---

### Task 2: Preferences by role

**Files:**
- Modify: `internal/api/management_preferences.go`, `internal/api/role_policy.go`, `apps/web/src/shared/types/audit.ts` (`preference` in the category `config`), `apps/web/src/shared/i18n/locales/en/logs.ts` (a label for `preference.update`)
- Create: `internal/api/role_projection.go`
- Test: `internal/api/role_policy_test.go`

**Interfaces:**
- Produces: `var sharedPreferences map[string]bool` and `func preferenceAllowed(key string, role access.Role) bool` in `role_projection.go`, and a new first parameter `role access.Role` for `loadPreferencesSnapshotExcluding`

These seven keys are for Admins only: `PreferencePlaygroundSession`, `PreferencePlaygroundPresets`, `PreferenceAgentTarget`, `PreferenceOMCPluginSource`, `PreferenceUpdateCheck`, `PreferenceLogFilters` and `PreferenceServiceLogFilters`. The other known keys are shared. Admins and Operators write them, and Auditors read them.

- [x] **Step 1: Write the failing tests.** `TestPreferencesFollowTheRole`, through the real router: an Operator's and an Auditor's list leaves out the seven keys. `GET /preferences/playground_session` answers 403 `role_forbidden` for both. An Operator writes the theme and gets 200. An Operator writes `omc_update_check` and an Auditor writes the theme, and both get 403. `TestEveryPreferenceHasAClass` checks that `sharedPreferences` and the seven keys above together are exactly `knownPreferences`, so a new upstream key fails until somebody classifies it. An unlisted key is for Admins. A write of `PreferenceQuotaAutoPause` or `PreferenceQuotaAutoRefresh` records `preference.update` with the key and without the value: an `attempt` before the write, then `success` or `failure`. Nothing is saved when the first cannot be recorded.
- [x] **Step 2: Run them and see them fail**

```bash
go test -short ./internal/api -run 'Preference'
```

- [x] **Step 3: Implement**, with the audit events, and change the table. `preferenceAllowed` answers true for a shared key whatever the role, because the table decides who writes. Both `GET` routes become `accessRead` and the `PUT` becomes `accessOperate`. `TestRoleGuard` uses a stub in place of the handlers, so it cannot see their refusals. Remove its row for `preferences/playground_session`. `TestPreferencesFollowTheRole` covers it.
- [x] **Step 4: Run** `go test -short ./internal/api`. Expected: pass.
- [x] **Step 5: Commit** when approved: `refactor(api): give each preference a role`

---

### Task 3: Replies that hold more than a role may see

**Files:**
- Modify: `internal/api/role_projection.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go` (`revealKeysAllowed`), `internal/api/events_live.go`, `internal/api/management_identity_directory.go`, `internal/api/management_ranking.go`, `internal/api/usage_events.go`, `internal/api/management_auth_files.go`, `internal/api/management_audit.go`, `internal/api/spa_bootstrap.go`
- Test: `internal/api/role_projection_test.go` (new)

**Interfaces:**
- Consumes: `actorOf`, `access.ActorFrom`, and the changed `loadPreferencesSnapshotExcluding`
- Produces: `func identityPluginsFor(role access.Role, plugins []PluginItemDTO) []PluginItemDTO`

| Reply | For a role other than Admin | New class |
| --- | --- | --- |
| `GET api-keys`, `GET providers` | masks, also with `include_keys=true`, as the demo does it. No reveal event is recorded | `accessRead` |
| `GET /api/events`, `GET /api/v1/events` | every event without `data`, which holds the configuration, and without `error`, which quotes CPA | `accessRead` |
| `GET identity-directory` | plugins with only `id`, `configured`, `registered`, `enabled`, `effective_enabled`, `logo`, and the fields for sign-in and quota providers. `pages` and `config_fields` are empty lists | `accessRead` |
| `GET ranking/status` | no `pending_oauth` | `accessRead` |
| `GET usage/events/{id}` | for an Auditor, no `fail_body`, and an empty `body` and no `auth_status` in each of `related_errors` (D3) | stays `accessRead` |
| `GET audit/events`, `GET audit/export` | an `error` in the details ends after `CPA returned HTTP <status>`. The rest is CPA's raw answer, which can quote plugin or raw configuration. For an Auditor, a provider's answer ends after its status too (D3) | stay as they are |
| `GET auth-files` | for an Auditor, no `status_message` (D3). `status` stays | stays `accessRead` |
| `GET quota`, `GET quota/{authIndex}` | for an Auditor, each `error` ends after `HTTP <status>` (D3) | stay `accessRead` |
| Any other reply, and the page, that repeats what CPA answered | the status or a general message, without CPA's words. The writer of the reply cuts them, not each handler. An Operator still reads why an account sign-in failed | |
| The page snapshot in `GET /*` | preferences by role, the reduced identity directory, no `plugins` | public, by session |

- [x] **Step 1: Write the failing test**, `TestRepliesFollowTheRole`. Seed the fake CPA and the database with one marker text for each part that must be removed: a raw client key, a raw provider key, a plugin `config_fields` name, a pending ranking link, a request's error text, a related error's text and its `auth_status`, a credential's `status_message`, CPA's answer in an audit event, and a saved Playground conversation. Call every row of the table as Admin, Operator and Auditor through the real router. Then call every other `accessRead` route without a parameter as an Auditor and look for the error text. Leave out the four live streams (`/api/events`, `/api/v1/events`, `usage/live`, `system/live`), which stay open for minutes. Step 3 covers the first two. Admin replies contain the marker. The other replies contain it only where the table allows it.
- [x] **Step 2: Write `TestPageSourceFollowsTheRole`.** Warm the caches as an Admin, then load `/dashboard` as an Auditor. The page contains `"authenticated":true` and none of the markers. Load it as an Admin again: the plugins are complete, which proves that no shared copy was changed.
- [x] **Step 3: Write `TestLiveEventsHideTheConfiguration`.** It needs a state coordinator, because the route answers 204 without one, and a request that the test cancels. Publish a `sync_error` event with `Data`. An Operator's stream has the event without `data`, and an Admin's has it with `data`.
- [x] **Step 4: Run them and see them fail**

```bash
go test -short ./internal/api -run 'RepliesFollowTheRole|PageSourceFollowsTheRole|LiveEventsHide'
```

- [x] **Step 5: Implement**, change the classes in the table, and remove the rows of `TestRoleGuard` for both `events` routes, `providers?include_keys=true` and `api-keys?include_keys=true`. The tests above cover them. `revealKeysAllowed` also asks for the Admin role. The audit rule goes into `auditEventDTOs`, which the list and the export share, so it covers old events too. Admins keep the full text. Do not shorten `HTTPError.Error()` instead: the guard against a rejected management key reads it, and its tests fail.
- [x] **Step 6: Run** `go test -short ./...`. Expected: pass.
- [x] **Step 7: Commit** when approved: `refactor(api): remove what a role may not see from replies`

---

### Task 4: Only an Admin decides where requests go

**Files:**
- Modify: `internal/api/management_auth_file_fields.go`, `internal/api/management_auth_file_upload.go`, `internal/api/role_policy.go`, `apps/web/src/shared/i18n/locales/en/logs.ts` (a label for `auth_file.upload`), `docs/openapi/swagger.json` (generated)
- Test: `internal/api/management_auth_files_test.go`, `internal/api/role_policy_test.go`

`POST providers/pull-models` stays Admin only, because only the edit form uses it. That settles its item in "Left for phase 4" without a change.

- [x] **Step 1: Write the failing tests.** Add to `TestOnlyAnAdminChangesACredentialProxy`: an Operator who sends `headers` is refused with 403, whatever is in it (D2).

Add rows to `TestRoleGuard` that refuse an Operator on each route of this table:

| Route | From | To | Why |
| --- | --- | --- | --- |
| `POST providers`, `DELETE providers/{id}`, `POST providers/probe` | `accessOperate` | `accessAdmin` | D1. The probe serves only the edit form |
| `POST auth-files`, `POST auth-files/vertex-import` | `accessOperate` | `accessAdmin` | D1. A file can name its own address, and an import its own cloud project |
| `PUT api-keys/{index}` | `accessOperate` | `accessAdmin` | D6 |

`TestUploadIsAudited`, with a raw upload and a batch of two files: each records one `attempt` of `auth_file.upload` with the names joined by commas, as `auth_file.delete` does, and then `success`, `partial` or `failure`. Nothing reaches CPA when the attempt cannot be recorded.

- [x] **Step 2: Run them and see them fail**

```bash
go test -short ./internal/api -run 'CredentialSends|RoleGuard|UploadIsAudited'
```

- [x] **Step 3: Implement**, and change the classes in the table. The check on `proxy_url` in `patchManagementAuthFileFields` covers `headers` too. `handleUploadResults` takes the request, because it cannot record an event with a context alone. The upload route gets `@Failure 500` in its Swagger comments. `PUT providers/{id}` stays `accessAdmin` (D1). Its comment in the table names the prompts and client keys too.
- [x] **Step 4: Update the records**: the deviation rows for pull request A, and the paragraph on roles in `docs/dev/architecture.md`.
- [x] **Step 5: Run the checks for pull request A**

```bash
go test -short ./...
```

```bash
golangci-lint run ./internal/...
```

```bash
pnpm verify
```

- [x] **Step 6: Commit** when approved: `refactor(api): let only an Admin decide where requests go`

---

## Pull request B: the console by role

### Task 5: The role in the browser

**Files:**
- Create: `apps/web/src/shared/access/role.ts`
- Modify: `internal/api/handler.go` (`session`, `login`), `internal/api/spa_bootstrap.go`, `apps/web/src/shared/api/client.ts`, `apps/web/src/shared/utils/reloadRecovery.ts`, `apps/web/src/shared/api/bootstrap.ts`, `apps/web/src/shared/api/queryPersistence.ts`, `apps/web/src/App.tsx`, `apps/web/src/shared/components/common/AuthGate.tsx`, `apps/web/src/shared/components/common/HeaderNav.tsx`, `apps/web/src/shared/components/common/ShellLoading.tsx`, `apps/web/src/shared/components/common/navigation.tsx`, `apps/web/src/shared/types/sidebarNav.ts`, `apps/web/src/shared/components/common/AppLayout.tsx`, `apps/web/src/routePreload.ts`, `apps/web/src/shared/hooks/usePreference.ts`, `apps/web/src/shared/theme/ThemeContext.tsx`, `docs/openapi/swagger.json` (generated)
- Test: `apps/web/tests/logic/sidebar-nav.test.ts`, `apps/web/tests/client-contracts.contract.test.ts`, `apps/web/tests/logic/query-persistence.test.ts`, `apps/web/tests/preferences.component.test.tsx`, `apps/web/tests/shared-primitives.component.test.tsx` (it holds the tests of `AuthGate`), and `internal/api/handler_test.go`

**Interfaces:**
- Produces: these fields of `AuthSessionResponseDTO` and of the page snapshot, set only for a signed-in caller: `role`, `name`, and `identity` (`management-key` or the person's ID)
- Produces, in `role.ts`:

```ts
export type Role = 'admin' | 'operator' | 'auditor';
export type Ability = 'operate' | 'administer' | 'export-audit';
export function can(role: Role, ability: Ability): boolean;
export function canVisit(role: Role, path: string): boolean; // an unknown path is for Admins
export function currentRole(): Role; // for code outside React
export function setRole(role: Role): void;
export function useRole(): Role;
export function useCan(ability: Ability): boolean;
```

The role is one value in this module, read in React with `useSyncExternalStore`. A React context would not do: `routePreload.ts` and the start-up code of `App.tsx` run outside React and need the role too. It starts as `admin`, which is right for the demo and keeps existing tests as they are. Reset it with `registerTestResetter`.

- Produces, in `queryPersistence.ts`: `claimBrowser(identity: string, role: Role): void`

`canVisit` for the console's pages:

| Pages | Roles |
| --- | --- |
| `/agent`, `/authorize`, `/playground`, `/logs`, `/plugins` and below, `/plugin-store`, `/plugin-pages`, `/config` | Admin |
| `/omc-settings` | Admin, Operator |
| `/`, `/ai-providers`, `/auth-files`, `/oauth`, `/quota` | all three. They only lead to another page |
| `/dashboard`, `/model-square`, `/api-connections`, `/oauth-management`, `/api-keys`, `/routing`, `/usage/events`, `/audit`, `/insights`, `/trends`, `/ranking`, `/pricing`, `/system` | all three |

- [x] **Step 1: Write the failing tests**

  - In `sidebar-nav.test.ts`: the navigation of each role holds exactly the pages above. A group without pages is left out. Every key of `STATIC_NAV_GROUP_SPECS` and `PLUGIN_STATIC_NAV_ITEMS` is named in the test, so a new page must be classified. An Auditor who opens `/` or `/quota` may, and `/config` may not.
  - In `client-contracts.contract.test.ts`: `getSession` returns the new fields.
  - In `query-persistence.test.ts`: the browser holds a stored query cache in both places (`localStorage` and IndexedDB) and the last identity `management-key`. `claimBrowser('p-1', 'auditor')`, then `hydrateShellQueryCache`, then `armAuthenticatedQueryPersistence`: no stored entry reaches the cache. With the same identity, the entries do. **Without a stored identity, they do not**, because every browser in use today has none.
  - In the same file: `claimBrowser` with a role other than Admin removes the mirrored key `cli-proxy-auth`.
  - In `preferences.component.test.tsx`: an Auditor changes the theme. No `PUT` is sent. After a new mount the Auditor's theme is still there. When an Admin then signs in, it is not sent either.
  - In Go, `TestSessionNamesTheRole`: the management key gives `admin` and `management-key`, a person gives their role, name and ID, and nobody signed in gives only `authenticated: false`.

- [x] **Step 2: Run them and see them fail**

```bash
pnpm exec vitest run --config apps/web/vitest.config.ts apps/web/tests/logic/sidebar-nav.test.ts apps/web/tests/logic/query-persistence.test.ts apps/web/tests/preferences.component.test.tsx apps/web/tests/client-contracts.contract.test.ts
```

```bash
go test -short ./internal/api -run 'SessionNamesTheRole'
```

- [x] **Step 3: Implement.**
  - **Another identity.** `claimBrowser` keeps the last identity as `omc:identity`. When it is missing or differs, it clears the stored query cache and calls `clearReloadRecoveryState`, because an installed app would otherwise open the last page of the other person. Then, or when the role is not Admin, it removes the mirrored key. Call it at two places, each before the stored cache is read: in `App.tsx` right after `hydrateBootstrapCache` returns true, and at the top of `warmAuthenticatedBootstrap` in `AuthGate`, for a page without a snapshot. `AuthGate` alone would be too late, because `App.tsx` reads the stored cache when its module loads. Call `setRole` at the same two places. `warmAuthenticatedBootstrap` has three callers: a page with a snapshot takes the role from the snapshot, a session check from its reply, and a sign-in from the login reply. Nothing has to wait: clearing removes the stored epoch at once, and IndexedDB entries of an old epoch are refused.
  - **A page the role may not open** shows an `EmptyState` with the title "Your role can't open this page" and a button to the dashboard, and requests no data. Put this check around the outlet in `AppLayout` and around `/authorize/:id`, which is outside of it. The code of a page may still be loaded, because it is public. Its data may not: `warmRouteIntent` and `prefetchLandingRouteData` skip the data of a page that `canVisit` refuses. Otherwise a bookmark of `/config` sends three requests that answer 403.
  - **Navigation.** One function filters the groups by role. `AppLayout`, `ShellLoading` and `SidebarEntriesRow` (`features/settings/components/`) all build the navigation and use it.
  - **Preferences of an Auditor** change the query cache and are not sent. They last until the page is reloaded.
  - **The theme of an Auditor** stays in the browser. `ThemeServerSync` neither sends nor takes over a theme, and leaves nothing marked as unsent.
  - **`AppLayout`** asks for plugins only as an Admin.
  - **The header** shows the name and the role beside the sign-out button, except for the management key. That explains missing controls on a shared browser.
- [x] **Step 4: Run** `pnpm test:fast`. Expected: pass.
- [x] **Step 5: Commit** when approved: `refactor(web): follow the role in navigation and stored data`

---

### Task 6: Controls by role

**Files:**
- Modify: the pages in the tables, and `apps/web/src/routePreload.ts`
- Test: `scripts/verify/browser-acceptance.mjs`, `scripts/fixture/seed-usage`, `apps/web/tests/auth-file-detail-draft.component.test.tsx`, `apps/web/tests/system-update.component.test.tsx`, `apps/web/tests/logic/mask-key.test.ts`

**Interfaces:**
- Consumes: `useCan`, `useRole`
- Produces: `sweepAs(role)` in `browser-acceptance.mjs`, which Task 10 calls after a real sign-in

A control that a role cannot use is left out and not disabled. A form that is only for reading keeps its values.

| Page | Only with `administer` | Only with `operate` |
| --- | --- | --- |
| API connections | add, edit, delete, probe, pull models, showing keys | name, switch, refresh balances, choose an icon |
| OAuth management | upload, Vertex import, download, the proxy and header fields of a stored credential, the plugin store query | sign in, edit, switch, delete, refresh, redeem, reset, warmup |
| API keys | showing, copying and changing a key | add, name, delete |
| Routing, pricing, model square | | every change and refresh, choosing an icon |
| Request records | viewing and downloading the request log, its `logs/status` query, "Enable request log" | collect now, set a price |
| Ranking | joining, settings, sync, reset, withdraw | |
| System | backups (do not mount the card), restore, diagnostics, maintenance, check and apply updates, links to the GitHub token | dismissing an update |
| OMC settings | outbound proxy, GitHub token, data retention, and all of Updates & plugins: the server keeps the plugin check interval in the same Admin-only preference as the update checks | the rest of the page |
| Dashboard | | editing the board, refresh quota, connect, set a price |
| Trends | | refresh quota |
| Audit trail | the export needs `export-audit` (Admin, Auditor) | |
| Command palette and sidebar search | CPA settings, "Connect MCP", "Add connection" | "Sign in" |

Some requests start by themselves on pages that a role may open, and would answer 403. Do not send them:

| Request | Where | Send it only as |
| --- | --- | --- |
| `POST system/check-updates` when the page opens | `SystemPage.tsx` | Admin |
| `GET database-backup-automation` | `routePreload.ts`, `DatabaseBackups.tsx` | Admin |
| `GET github-token`, `GET outbound-proxy` | `routePreload.ts` | Admin |
| `GET plugins` | `SidebarEntriesRow.tsx`, `OAuthManagementPage.tsx` | Admin |
| `GET management/config` for Claude and Google Ultra | `OAuthConnectPanel.tsx` | Admin. An Operator gets no hint about the scope |

These points make the work smaller, or prevent a mistake:

- `useOpenPriceEditor()` may be null, and its callers then hide the action. One check in its provider covers every "set a price".
- `canEdit` already makes the credential drawer and `SIWCDialog` read-only, and it already carries `canEditFile`. Pass both: `canEditFile && useCan('operate')`. The proxy and header fields also need `useCan('administer')`.
- `onMove`, `onRefreshBalance` and `onRefreshQuota` are optional, and a control without its handler is hidden.
- On OAuth management, a role other than Admin takes the plugins from the identity directory.
- On API connections, a row does not open for a role other than Admin, and `?provider=` leads to the list. `?action=add` needs `administer`, and `?action=connect` needs `operate`.
- Each OMC setting is a row in `OMC_SETTINGS_SECTIONS` (`shared/types/omcSettings.ts`), which the page and the search of `CommandPalette.tsx` both read. Leave a setting out for a role in both, and leave out a section without settings, such as Network for an Operator.
- On API keys, `buildKeyRecords` joins by the text of the key. Masks of short keys are all alike, so names and usage would land on the wrong rows. Join by `index`, which the reply has. `ApiKeysPage.tsx` looks keys up by their text in five more places, for example when it saves a name, and they need the fingerprint instead. No test covers `buildKeyRecords` yet. Add a case with two equal masks to `mask-key.test.ts`.

- [x] **Step 1: Write the failing acceptance step.** `sweepAs(role)` opens every page that `canVisit` allows, with the suite's `auditRoutes` and `attachPageListeners`, which already fail on an unexpected 403. `/insights` and `/ranking` are missing from the suite's route list and need entries. A short list in the sweep names one selector for each control above that shows without a click. Each must be **there as Admin** and absent for a role that lacks it, so a selector that no longer matches fails too. Also open `/config` as an Auditor, which must show the refusal and send nothing that answers 403. Open the Claude sign-in panel, a request's diagnostics and the command palette. The sweep runs in the smoke suite, because pull requests run only that.

  Until Task 8 exists, the seeder (`scripts/fixture/seed-usage`) stores a person and prints a cookie that `IssuePerson` made. It gets the role, the management key and the base path as flags, and it runs before the console starts. Its flag `-people` already means caller keys, so call the new one `-session-role`.
- [x] **Step 2: Test the update check.** In `system-update.component.test.tsx`: with `update_check_on_page_load`, an Operator's page sends no check, and an Admin's sends one. The acceptance suite turns this setting off, so it cannot notice a mistake here.
- [x] **Step 3: Run both and see them fail**

```bash
pnpm exec vitest run --config apps/web/vitest.config.ts apps/web/tests/system-update.component.test.tsx apps/web/tests/logic/mask-key.test.ts
```

```bash
pnpm build && pnpm verify:browser:smoke
```

- [x] **Step 4: Extend the draft test**: as an Operator, the credential drawer has no proxy or header fields, and saving a new priority sends neither.
- [x] **Step 5: Implement the tables.**
- [x] **Step 6: Run the checks for pull request B**: `pnpm verify`, which includes the frontend tests and the demo check, and `pnpm verify:build && pnpm verify:browser`, which includes the bundle budget. Look at each page as an Auditor at 1366px and 390px.
- [x] **Step 7: Add the deviation rows, and commit** when approved: `refactor(web): show each role the controls it can use`

---

## Pull request C: company sign-in

### Corrected on 2026-12-30

The owner approved these changes after a review against the code, the current standards and three browser engines. They are part of the tasks below, and where a task says something else, this list counts.

**Gaps left from pull request B, fixed first:**

- "Show all" and "Reset order" of the sidebar leave alone what the role cannot see.
- The identity directory names a plugin for every role. The button to a plugin's own page stays for Admins only, and an Operator starts the sign-in from the same panel.
- When somebody else takes the browser, the other tabs reload even with unsaved work (`queryPersistence.ts`).

**Task 7:**

- The time limit for the provider belongs to the HTTP client and not only to the request. `go-oidc` shares one request for the signing keys and removes the caller's limit from it. In a test, one hanging request blocked every later sign-in.
- `Begin` and `Finish` share the discovery, because the console can restart between the two.
- `SignInError.Cause` holds the provider's error code or the HTTP status, never its text, which can name a person.
- `OMCPA_OIDC_ISSUER` is compared exactly, with its trailing slash. An `OMCPA_PUBLIC_URL` that is not an absolute `http` or `https` address counts as a problem. An `http://` issuer may also be `localhost`.
- `email_verified` can be missing (Entra ID) or a text. Only a value that says "false" removes the email.

**Task 8:**

- `actorOf` refuses a person while company sign-in is off. Turned on again with the same settings, it accepts a session that is younger than 12 hours. Changing the issuer, the client ID, the groups claim or the groups of a role ends the sessions, because the row names the settings that gave the role.
- Signing out ends all sessions of that person (ASVS 5.0, 7.4.1). It uses the time from D5.
- The button starts at `OMCPA_PUBLIC_URL`, because the cookie of the attempt belongs to one host. `companySignIn` in the page is therefore the address of the start route, or empty.
- `return_to` is refused above 1,024 bytes, with a control character, with a `..` segment, and below `/api/`. Browsers dropped a cookie of 4,100 bytes. The groups in the error cookie have a total limit of 2,048 bytes.
- The callback has 45 seconds in total and extends the write limit of the server, as the sign-in for backups does.
- Four exchanges run at a time. Failures after the check of the token count per person in a limiter of their own, and a locked person adds no more audit events. The code is `too_many_attempts`.

**Not added:** signing out at the provider, a `prompt` setting and an inactivity limit. Support for the first two differs between providers. The guide says what this means on a shared computer.

### Task 7: Settings and the exchange with the provider

**Files:**
- Create: `internal/config/company.go`, `internal/config/company_test.go`, `internal/auth/company.go`, `internal/auth/company_test.go`
- Modify: `internal/config/config.go` (one field, one call), `go.mod`, `go.sum`

**Interfaces:**
- Produces, in `config`: `Config.Company *CompanyConfig`, which is nil when company sign-in is off, and `Config.CompanyProblem string`

| Variable | Default | Meaning |
| --- | --- | --- |
| `OMCPA_OIDC_ISSUER` | unset | The provider's issuer address. Unset turns company sign-in off |
| `OMCPA_OIDC_CLIENT_ID` | unset | Required with an issuer |
| `OMCPA_OIDC_CLIENT_SECRET` | unset | Required with an issuer |
| `OMCPA_OIDC_SCOPES` | `openid profile email` | Separated by spaces. Some providers need `groups` here, and others refuse it |
| `OMCPA_OIDC_GROUPS_CLAIM` | `groups` | A list or a single text |
| `OMCPA_OIDC_EMAIL_CLAIM` | `email` | Phase 6 links gateway callers by it |
| `OMCPA_OIDC_ADMIN_GROUPS`, `OMCPA_OIDC_OPERATOR_GROUPS`, `OMCPA_OIDC_AUDITOR_GROUPS` | unset | Separated by commas, compared exactly. At least one is required |

- Produces, in `auth`:

```go
type Attempt struct {
	State, Nonce, Verifier, ReturnTo string
	ExpiresAt                        int64
}
type Identity struct {
	Issuer, Subject, Email, Name string
	Groups                       []string
	Role                         access.Role // empty: no group matched
}
type SignInError struct{ Code string; Cause error } // Cause is for the log and holds no token
func NewCompany(cfg config.CompanyConfig, redirectURL string, client func() *http.Client) *Company
func (c *Company) Begin(ctx context.Context, returnTo string) (location string, attempt Attempt, err error)
func (c *Company) Finish(ctx context.Context, attempt Attempt, state, code string) (Identity, error)
```

Codes: `provider_unavailable`, `sign_in_expired`, `provider_refused`, `token_invalid`, `groups_missing`, `groups_overage`. Task 8 adds `no_role` and `person_disabled`.

- [x] **Step 1: Write the failing tests for the settings.** `TestCompanySettings`: no issuer gives nil and no problem. An issuer without a client ID, a client secret, a role group, `OMCPA_PUBLIC_URL` or `OMCPA_CPA_MANAGEMENT_KEY` gives nil and a problem that names the variable. The management key is needed because it signs the cookie. An `http://` issuer that is not on a loopback address gives nil and a problem too. Demo mode gives nil and no problem. In no case does `Load` return an error. A problem never contains the secret.
- [x] **Step 2: Write the failing tests for the exchange.** `TestCompanySignIn` runs a provider in the test, with `httptest` and an RSA key: discovery, keys and a token route that checks the PKCE verifier.

| Case | Expected |
| --- | --- |
| Groups `ops` and `admins`, both configured | `RoleAdmin` |
| The claim is one text, `auditors` | `RoleAuditor` |
| Groups that match nothing | an empty role, and the groups in `Groups` |
| No groups claim | `groups_missing` |
| No groups claim, and `_claim_names` names it | `groups_overage` |
| `email_verified` is false | an empty email, and the sign-in works |
| A wrong state, or an expired attempt | `sign_in_expired`, and the token route is not called |
| A wrong nonce, audience, issuer or signature, or an expired token | `token_invalid` |
| The provider is down during `Begin`, and back for the second call | `provider_unavailable`, then success |

- [x] **Step 3: Run them and see them fail**

```bash
go test -short ./internal/config ./internal/auth -run 'Company'
```

- [x] **Step 4: Implement.** Discovery runs on the first `Begin` or `Finish`, one at a time. A success is kept, and a failure for 10 seconds, so an outage does not make every click wait. An attempt lasts 10 minutes. Each call to the provider has a limit of 10 seconds. The state, the nonce and the verifier have 32 random bytes each.
- [x] **Step 5: Run** the command of Step 3 again. Expected: pass. Then run `go mod tidy` and check that `go.mod` gained only `go-oidc` and `go-jose`.
- [x] **Step 6: Commit** when approved: `feat(api): read company sign-in settings and check the provider's token`

---

### Task 8: The sign-in routes and the button

**Files:**
- Create: `internal/api/company_sign_in.go`, `internal/api/company_sign_in_test.go`
- Modify: `internal/auth/session.go`, `internal/api/handler.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go`, `internal/app/app.go`, `apps/web/src/shared/types/config.ts`, `apps/web/src/shared/components/common/AuthGate.tsx`, `AuthGate.module.css`, `apps/web/src/shared/i18n/locales/en/shell.ts`, `docs/openapi/swagger.json`
- Test: also `apps/web/tests/shared-primitives.component.test.tsx`

**Interfaces:**
- Consumes: `Company.Begin`, `Company.Finish`, `People.SignIn`, `Manager.IssuePerson`
- Produces, in `auth`: `(*Manager).Seal(purpose string, value any) (string, error)` and `(*Manager).Open(purpose, sealed string, value any) bool`. They sign and do not encrypt
- Produces: `GET /api/auth/oidc/start?return_to=` and `GET /api/auth/oidc/callback`, both public, and refused in the demo
- Produces `companySignIn` in `window.__OMCPA_CONFIG__`, beside `demo`. A page with a snapshot never asks for the session, so after 12 hours the sign-in page would not know about the button
- Produces, in the reply of `GET /api/auth/session`: `sign_in_error: {code, groups}`, once

| Cookie | Path | Mode | Life |
| --- | --- | --- | --- |
| `omc_sign_in`, the sealed attempt | `<base>/api/auth/oidc/` | `Lax`, `HttpOnly` | 10 minutes, removed by the callback whose state matches |
| `omc_sign_in_error`, a sealed code and groups | `<base>/api/auth/` | `Strict`, `HttpOnly` | 1 minute, removed when the session route reads it |

- [x] **Step 1: Write the failing test**, `TestCompanySignInRoutes`, through the real router with the provider of Task 7, moved to a shared test helper:

  - A full sign-in ends in a 200 page with `<meta http-equiv="refresh">` to the return address, a `Strict` session cookie, and `Cache-Control: no-store`. The session route then gives the role and the name.
  - The redirect address is the scheme and host of `OMCPA_PUBLIC_URL` plus the base path. Test it with and without a base path. It never uses the `Host` of the request, so do not call `consoleURL`, which falls back to it.
  - `return_to` accepts only a path below the base path. `//evil.example`, `/\evil.example`, `https://evil.example` and an empty value lead to the base path. The page escapes the address: `return_to` with `"><script>` adds no markup.
  - Each code from Task 7, plus `no_role` and `person_disabled`, issues no session and returns to the console. The next session reply holds the code, and the one after it does not. `no_role` also holds the groups: at most 20, each cut to 64 characters. The URL and the log hold no group, email or token.
  - Two sign-ins start in one browser. The callback of the first gives `sign_in_expired` and leaves the cookie of the second, which works.
  - A callback for a second time in the same browser gives `sign_in_expired`.
  - A success records `auth.login` in the name of the person, with `method: company`. When it cannot be recorded, no session is issued.
  - A failure after the token was checked (`groups_missing`, `groups_overage`, `no_role`, `person_disabled`) records `auth.login` without an actor, with the code. The other failures only go to the log, because anybody can cause them without signing in, and the audit log is never deleted.
  - Ten failed company sign-ins from one address do not lock the management key.
  - Without company settings both routes answer 404, and `companySignIn` is false in the page.
  - With a wrong issuer the console starts, and a sign-in with the management key works.
  - `h.people` is nil when the people could not be loaded, and its methods other than `Actor` then panic. The sign-in ends with a clear error code instead.

- [x] **Step 2: Run it and see it fail**

```bash
go test -short ./internal/api -run 'CompanySignIn'
```

- [x] **Step 3: Implement.** `app.go` logs `CompanyProblem` as an error. Calls to the provider use the handler's outbound transport, as other calls of the console do.
- [x] **Step 4: Write the failing component test.** With `companySignIn: false` the page is as today. With `true` it has the primary button "Sign in with your company account" above the form, and a click opens `/api/auth/oidc/start` with the current path, query and hash as `return_to`, as a sign-in with the management key keeps them. The form's button is then secondary. Each code has its own text. `no_role` lists the groups, or says that the provider sent none.
- [x] **Step 5: Implement the button and the texts.** The page does not start a new sign-in by itself.
- [x] **Step 6: Run** `go test -short ./...` and `pnpm test:frontend`. Expected: pass.
- [x] **Step 7: Commit** when approved: `feat(api): sign in with a company account`

---

### Task 9: The People page

**Files:**
- Create: `internal/api/management_people.go`, `internal/api/management_people_test.go`, `apps/web/src/features/people/PeoplePage.tsx`, `apps/web/src/shared/i18n/locales/en/people.ts`
- Modify: `internal/api/handler.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go`, `apps/web/src/App.tsx`, `apps/web/src/routePages.ts`, `apps/web/src/routePreload.ts`, `apps/web/src/shared/types/sidebarNav.ts`, `navigation.tsx`, `apps/web/src/shared/utils/reloadRecovery.ts`, `apps/web/src/shared/api/client.ts`, `locales/en/index.ts`, `locales/en/shell.ts`, `locales/en/logs.ts`, `apps/web/src/shared/types/audit.ts` (`person` in the category `access`), `apps/web/src/shared/access/role.ts`, `scripts/build/boot-manifest.mjs`, `scripts/verify/check-demo.ts`, `docs/openapi/swagger.json`

**Interfaces:**
- Consumes: `People.List`, `SetDisabled`, `Delete`
- Produces:

| Route | Class | Reply |
| --- | --- | --- |
| `GET /api/v1/management/people` | `accessAudit` | `{people: [{id, name, email, role, is_disabled, last_sign_in_ms}]}` |
| `PUT /api/v1/management/people/{id}/status` with `{is_disabled}` | `accessAdmin` | the person |
| `DELETE /api/v1/management/people/{id}` | `accessAdmin` | 204 |

- [x] **Step 1: Write the failing test**, `TestPeopleRoutes`: the list leaves out issuer and subject. Disabling ends the person's session at the next request. Doing it twice gives the same reply. Disabling an unknown ID gives 404. Each change records `person.disable`, `person.enable` or `person.delete` with the ID as target. When that fails, nothing changes. An Operator gets 403, and an Auditor gets 200 for the list alone. When the people could not be loaded (`h.people` is nil), each route answers 503.
- [x] **Step 2: Run it and see it fail**

```bash
go test -short ./internal/api -run 'People'
```

- [x] **Step 3: Implement the routes**, then the page: name, email, role, last sign-in and state, with a `ConfirmAction` for disabling and deleting. Deleting says that the person can sign in again while a group still gives them a role, and that the audit log keeps their name. The page is in the group `control`, for Admins and Auditors in `canVisit`, and only when `companySignIn` is true. Add that condition to the function from Task 5, so the loading skeleton and the settings panel of a small install do not show it either.
- [x] **Step 4: Run** `go test -short ./...`, `pnpm test:fast` and `pnpm check-i18n`. Expected: pass.
- [x] **Step 5: Commit** when approved: `feat(web): list people and disable them`

---

### Task 10: Prove it, and write the guide

**Files:**
- Create: `scripts/dev/fake-oidc.mjs`, `docs/operate/company-sign-in.md`
- Modify: `scripts/verify/browser-acceptance.mjs`, `scripts/build/sync-docs-site.mjs`, `docs/reference/environment.md`, `docs/dev/architecture.md`, `docs/dev/domain-language.md`, `docs/operations.md`, `docs/ops/sqlite-operations.md`, `scripts/release/native-release.mjs`, `scripts/release/native-release.test.mjs`, `deploy/compose/compose.full.yml`, `deploy/compose/compose.omc.yml`, `docs/install/compose.md`, `deploy/native/native.env.example`, `.env.example`, the spec, the finished phase 2 plan, `deviations.md`

- [x] **Step 1: Add the acceptance run.** `fake-oidc.mjs` signs tokens with Node's own `crypto` and offers one button for each person: an Admin, an Operator, an Auditor and one without a role. The suite opens the console on `127.0.0.1`, so the provider listens on `localhost`: that makes them two sites, as in real use. The suite needs a value for `OMCPA_PUBLIC_URL`, which is empty today, and the provider's address in `allowedOrigins`. Company sign-in is then on for the whole suite, so only the component test covers the page without it. For each role, sign in with the button and call `sweepAs(role)`. The person without a role sees their groups on the sign-in page. This replaces the signed cookie from Task 6, and the seeder's flag goes with it.
- [x] **Step 2: Test it against a real provider.** Run Dex, whose image is on the owner's Mac, with its `mockCallback` connector and the containers named `omcoidc-*`. That connector sends the group `authors`. Set `OMCPA_OIDC_SCOPES` to include `groups`. Sign in, and check the role and the audit entry.
- [ ] **Step 3: Test Firefox and Safari by hand** with the provider of Step 1 (Firefox 153 and WebKit 27.2 passed by script on 2026-12-30, the real Safari is left): sign in, reload, sign out, sign in as somebody else. The first page after a sign-in must not show the sign-in form.
- [x] **Step 4: Write the guide**: the settings, the redirect address to register, a table of what each role may do, and these points:
  - Entra ID sends object IDs of groups. Above 200 groups it sends none, so limit the claim to the groups assigned to the application, or use app roles with `OMCPA_OIDC_GROUPS_CLAIM=roles`.
  - Group changes count from the next sign-in, 12 hours at the latest. Disabling a person counts at once for new requests. A live connection that is already open ends at its next event, or within 5 minutes.
  - A new management key ends company sessions too. Disabling a person and enabling them again ends their sessions alone (D5). Signing out does the same, in every browser of that person.
  - An Operator is trusted with accounts: requests can run through an account that they signed in (D1).
  - The console reaches the provider through its outbound proxy. A provider in the internal network may need an exception there.
  - After a change of role, controls in an open tab are out of date until it is reloaded. The server uses the new role at once.
  - Which personal data is stored, and what deleting a person leaves behind.
  - Restoring an older backup restores its people too, so somebody who was disabled since then is enabled again.
  The native archive ships a fixed list of guides. Add this one to both lists in `scripts/release/`, or a link to it is dead there. Also add it to the table of guides in `docs/operations.md`, and add the provider to that file's table of outbound requests.
- [ ] **Step 5: Correct the older documents.** `architecture.md` says that the management key is the only sign-in and that nobody is refused. The spec needs the row key and its new status. Empty "Left for phase 4". Nothing in it stays open. Move this plan to `completed/` once Step 3 is done, and correct its path in the spec and in the phase 2 plan.
- [x] **Step 6: Run the checks for pull request C**

```bash
pnpm verify
```

```bash
pnpm verify:build && pnpm verify:browser
```

```bash
pnpm verify:docs
```

- [x] **Step 7: Commit** when approved: `docs: explain company sign-in`

## Not in this plan

- The User role, a person's own usage and own keys (phase 5), and links to gateway callers (phase 6).
- Signing out at the provider, more than one provider, and asking Microsoft Graph or a user-info route for groups.
- Opening the agent, external tools (MCP), plugins or the Playground to other roles.
