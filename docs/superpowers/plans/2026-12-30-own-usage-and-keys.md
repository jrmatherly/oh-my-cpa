# Own Usage and Own Keys Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A person with the new User role signs in, sees their own usage and requests, and creates and revokes their own keys, and reads nothing of anybody else by any route.

**Architecture:** Each person's row gains the fingerprints of their keys. Separate routes under `/api/v1/me` take the person from the session, and no caller parameter exists on them. Key changes write to CPA and wait for it, under the console's existing write gate. The setting that lets a User in comes last, so no release admits one before their routes and their page are done.

**Tech Stack:** Go, React, Vitest, Playwright. No migration and no new dependency.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 5 (sections "Own usage", "Own keys", "People" and "Roles").

**Status:** proposed on 2026-12-30 and reviewed against the code the same day by two fresh reviewers. Their confirmed findings are in the text. Nothing is built, and E1 to E5 wait for the owner.

## Decisions for the owner

O1 to O9 and D1 to D6 stand. The spec leaves these five open. The tasks follow the recommendations.

| # | Question | Recommendation |
| --- | --- | --- |
| E1 | CPA serves everybody without a key once its last client key is gone (measured below). What happens when the last key is revoked? | **The console puts one random key in its place, which nobody knows.** It is listed as "Keeps the gateway closed". Refusing would leave a disabled person's key working. This also fixes the key page of today |
| E2 | Who assigns an existing key to a person? The spec says an Operator, and its role table says that an Operator does not see people. | **Only an Admin.** Assigning a key shows its past usage to that person. The role table stays as it is, so the key page names the owner of a key to Admins and Auditors alone |
| E3 | Somebody loses every group. Their sessions end (D5). Do their keys end too? | **No, but the People page shows their working keys and has a button to revoke them.** One wrong setting at the provider would otherwise revoke the keys of everybody who signs in, and a revoked key cannot come back |
| E4 | Does deleting a person revoke their keys, as disabling does? | **Yes, after the same confirmation.** Otherwise their keys keep working and belong to nobody |
| E5 | Does a User see the estimated cost of their own requests? | **Yes.** It is their own usage (O6), and spend limits (O7) will need it |

## What was measured

On 2026-12-30, with CPA v8.1.38 and v1.13.0 of the console (`private/own-keys/cpa-facts.mjs`):

- **The last key.** With one key configured, a request without a key or with a wrong one gets 401. After the last key was deleted in the console, requests without a key, with a made-up key and with the deleted key all got 200. The console gives no warning today, and an Operator may delete keys.
- **Waiting for CPA.** The usual write answers in 1 to 2 ms, and the key then works or stops about 270 ms later. A write that waits (`X-OMC-Sync`) answers in 5 to 18 ms, and the change counts at once.
- **Several at once.** Eight creations that waited took 9 to 49 ms, and all eight keys were there.

Read in the code:

- **An empty list of callers means no filter.** `usageEventInClause` and `usageFilterClause` drop an empty list. A person without a key would read everybody's usage.
- **A sign-in replaces the person's row.** `People.SignIn` builds a new `Person` and copies only what it names. The keys would be gone at the next sign-in.
- **The groups are part of what a session is checked against.** `settingsOf` hashes the groups of each role. A new element in that list would end every company session on the upgrade, also where no User group is set.
- **Backups of the CPA configuration.** Each write keeps a copy, and the newest 20 stay by default. Twenty key changes by Users would push out every copy that an Admin made.
- **The reason of a backup is set by the outermost caller.** `WithBackupReason` keeps the first name. `Service.lock` flushes everybody's pending changes first, so a reason that is set before the lock would also mark those.
- **The Playground and the agent use any client key.** `clientKeyForResolution` and `cachedClientKeyForResolution` find a key by its fingerprint. A request that an Admin sends with a person's key would count as that person's.
- **A failed write is undone.** `reconcileFlushFailure` reloads CPA's own state, so a refused key does not stay in memory.

## Where this plan differs from the spec

- **Working keys are not stored.** The row holds the fingerprints. Whether a key still works comes from CPA's own list, so a key that somebody deletes on the key page, in `config.yaml` or by restoring a backup is never shown wrongly.
- **The owner is recorded before CPA gets the key.** The spec wants the opposite order, so that nobody sees a key that never works. The list of working keys comes from CPA, so that cannot happen here. In return, no key can work without an owner, also after a crash.
- **Assigning is for Admins** (E2), and only for a key without an owner. Whoever created a key knows its text, so a key does not move from one person to another.
- **No version in a write yet.** Adding and removing a fingerprint are single changes under the lock of `People`, and none overwrites another. Editing a person's fields still has no route.

## Global Constraints

- Commit, push or open a pull request only when the owner says so.
- An install without company sign-in behaves as before, except for E1.
- A route under `/me` has no parameter that names a person or a key's fingerprint of somebody else. An unknown key and a key of somebody else give the same 404.
- A raw key is in one reply, once, with `Cache-Control: no-store`. It never enters a log, an audit event, the query cache or browser storage.
- A User never gets the error text of a request, a credential, an account, a client address or another person's name.
- A person creates a key only while fewer than 10 of theirs work. Assigned keys count. The number is a constant.
- The audit log takes the attempt before anything changes. Without it, nothing changes.
- New behavior goes in new files where possible. Each changed upstream file gets a row in `.claude/skills/upstream-review/deviations.md`, in the pull request that changes it.
- Each new or changed `/api` route has Swagger comments and a run of `pnpm openapi:generate`, and a line in `role_policy.go` and `demo_policy.go`. The demo refuses all of them.
- Copy lives in `apps/web/src/shared/i18n/locales/en/` and follows `STYLE.md`.

## Review Focus

1. A User without a key opens the page. They see an empty page and never the usage of everybody. Task 3 tests this.
2. The last working key is revoked, by its owner, by a disable or on the key page. A request without a key still gets 401. Tasks 1 and 4 test this.
3. The browser goes away, or CPA's answer is lost, while a key is created. The key is taken out again, and if that fails too, it is on the person's page, where they can revoke it. Task 4 tests this.
4. CPA is down while an Admin disables somebody. The person is out at once, and the page says that their keys still work. Task 5 tests this.
5. A person with keys signs in again, with another name or another role. Their keys and their past usage stay theirs. Task 2 tests this.

## Files

| File | Responsibility |
| --- | --- |
| `internal/operations/keys.go` | `KeepGatewayClosed`, used by the routes and actions that delete a client key |
| `internal/access/people.go` | Which keys belong to whom |
| `internal/operations/own_keys.go` (new) | Create, list and revoke by owner, under the write gate |
| `internal/api/me.go` (new) | The `/me` routes and their replies |
| `internal/api/management_people.go` | Revoking at disable and delete, and assigning |
| `internal/config/company.go`, `internal/auth/company.go` | The groups of the User role |
| `apps/web/src/features/me/` (new) | The page, and the plain shell that a User gets |

## Order

| Pull request | Tasks | Title and labels |
| --- | --- | --- |
| A | 1 | `fix(config): keep CPA closed when its last client key goes`, `fix` |
| B | 2 to 5 | `feat(api): give each person their own usage and keys`, `feat`, `full-ci` |
| C | 6 to 8 | `feat(web): let people see their own usage and keys`, `feat`, `full-ci` |

A stands alone and can be released first, because the problem exists today.

---

## Pull request A

### Task 1: CPA stays closed without a client key

**Files:**
- Modify: `internal/operations/keys.go`, `internal/api/management_client_keys.go`, `apps/web/src/shared/i18n/locales/en/config.ts`, `docs/operate/keys.md`
- Test: `internal/operations/keys_test.go` (create it if there is none), `internal/api/management_client_keys_test.go`

**Interfaces:**
- Produces: `func KeepGatewayClosed(keys []string) (kept []string, placeholder string)`. It returns the list as it is and an empty text while any key is not blank. Otherwise it returns one new key, `sk-cpa-closed-` and 32 hexadecimal digits from `crypto/rand`, as both results.

- [ ] **Step 1: Write the failing tests**

```go
func TestKeepGatewayClosed(t *testing.T) {
	if kept, placeholder := KeepGatewayClosed([]string{"sk-a"}); placeholder != "" || !slices.Equal(kept, []string{"sk-a"}) {
		t.Errorf("a list with a key changed: %v %q", kept, placeholder)
	}
	for _, empty := range [][]string{nil, {}, {"", "  "}} {
		kept, placeholder := KeepGatewayClosed(empty)
		if len(kept) != 1 || kept[0] != placeholder || !regexp.MustCompile(`^sk-cpa-closed-[0-9a-f]{32}$`).MatchString(placeholder) {
			t.Errorf("%q gave %v", empty, kept)
		}
	}
}
```

  In the API package, `TestDeletingTheLastClientKeyKeepsCPAClosed` deletes the only key through the route, once with the state coordinator and once without. The fake CPA then holds one key that starts with `sk-cpa-closed-`. The alias of its fingerprint is `Keeps the gateway closed`. The reply and the audit events do not hold the key. Deleting one of two keys adds nothing.

- [ ] **Step 2: Run them and see them fail**

```bash
go test -short ./internal/operations ./internal/api -run 'KeepGatewayClosed|LastClientKey'
```

- [ ] **Step 3: Implement.** Call it in two places: in the branch of `deleteClientAPIKey` that uses the state coordinator, and in `Service.DeleteKey`, which the other branch and the agent use. Each stores the alias with `SetClientKeyAlias` after its write. A failed alias is logged and does not fail the deletion. An install that has no key today is left alone, because only a deletion calls this. The Admin-only ways to write the whole configuration (its page, its source, a restored copy and plugin pages) stay unguarded, because there the empty list is what the Admin wrote.
- [ ] **Step 4: Say it.** `keys.delete_confirm_desc` gains: "If this is the last key, a random one takes its place, so that CPA does not accept requests without a key." `docs/operate/keys.md` gains a section "Client keys" that says the same, and that an empty list in the configuration opens CPA to everybody who reaches it.
- [ ] **Step 5: Run** the command of Step 2, then `go test -short ./...` and `pnpm test:fast`. Expected: pass. Then run `private/own-keys/cpa-facts.mjs` against the new binary: after the last deletion, a request without a key gets 401.
- [ ] **Step 6: Commit** when approved.

---

## Pull request B

### Task 2: Keys belong to a person

**Files:**
- Modify: `internal/access/people.go`
- Test: `internal/access/people_test.go`, `internal/repository/preferences_test.go`. Both compare `Person` values with `==`, which no longer compiles with a list in it. Use `reflect.DeepEqual` there.

**Interfaces:**
- Produces, in `access`:

```go
// Caller is a CPA key that belongs to a person, named by its fingerprint in the usage records.
type Caller struct {
	Key     string `json:"key"`
	SinceMS int64  `json:"since_ms"`
}
// Person gains: Callers []Caller `json:"callers,omitempty"`

// CallerKeys is safe to filter usage by: without one valid key it names one that no record can
// have, because an empty filter would match everybody.
func (p Person) CallerKeys() []string
func (p *People) Person(id string) (Person, bool)
func (p *People) OwnerOf(key string) (Person, bool)
// AddCaller refuses somebody who is disabled or has no role, and a key that has an owner. Above
// 200 keys it drops the oldest that isWorking does not name.
func (p *People) AddCaller(ctx context.Context, id, key string, isWorking func(key string) bool) error
// RemoveCaller leaves a key without an owner. It does nothing for a key that has none.
func (p *People) RemoveCaller(ctx context.Context, key string) error

var ErrCallerInvalid, ErrCallerOwned error
```

- [ ] **Step 1: Write the failing test**, `TestCallers`:

  | Case | Expected |
  | --- | --- |
  | `CallerKeys()` of a person without callers, and of one whose only caller is `" "` | `[]string{"hmac:none"}` |
  | `SignIn` again, with a new name, a new role and new settings | `Callers` unchanged |
  | `SignIn` with no role | `Callers` unchanged |
  | `AddCaller` for a disabled person, for one without a role, for an unknown one | `ErrPersonDisabled`, `ErrNoRole`, `ErrPersonNotFound` |
  | `AddCaller` with a key that somebody else has | `ErrCallerOwned`, and nothing changes |
  | `AddCaller` with `""`, `unknown`, `[redacted]`, `hmac:none` or a raw `sk-` key | `ErrCallerInvalid` |
  | `RemoveCaller`, then `AddCaller` for somebody else | `OwnerOf` gives the new owner |
  | 201 callers, of which the oldest works | the second oldest is gone |

  `TestPeopleStayOutOfPreferences` also covers a person with callers.

- [ ] **Step 2: Run it and see it fail**

```bash
go test -short ./internal/access ./internal/repository -run 'Caller|People'
```

- [ ] **Step 3: Implement.** A valid key starts with `hmac:` and is not `hmac:none`. `CallerKeys` leaves out what is not valid.
- [ ] **Step 4: Run** the command of Step 2 again. Expected: pass.
- [ ] **Step 5: Commit** when approved: `feat(api): record which keys belong to whom`

### Task 3: Own usage

**Files:**
- Create: `internal/api/me.go`, `internal/api/me_test.go`
- Modify: `internal/api/handler.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go`, `docs/openapi/swagger.json`

**Interfaces:**
- Consumes: `Person.CallerKeys`, `People.Person`
- Produces: `accessOwn = routeAccess{RoleAdmin, RoleOperator, RoleAuditor, RoleUser}`, and `func (h *Handler) ownPerson(writer http.ResponseWriter, request *http.Request) (access.Person, bool)`. It answers 403 with the code `person_required` for the management key, which names nobody.

| Route | Reply |
| --- | --- |
| `GET /api/v1/me/usage?preset=` | `{window, bucket_ms, totals, buckets: [{start_ms, ...}], models: [{model, ...}], keys: [{id, ...}]}`, where `...` is `requests, failed, input_tokens, output_tokens, cached_tokens, total_tokens, cost_usd, unpriced_requests` |
| `GET /api/v1/me/requests?preset=&cursor=` | `{items, next_cursor, has_more}` with 50 items |

An item holds `request_id, timestamp_ms, model, failed, fail_status_code, input_tokens, output_tokens, cached_tokens, total_tokens, cost_usd, latency_ms, key_id, key_name` and nothing else. The preset is `24h`, `7d` or `30d`, and anything else gives 400. There is no route for one request.

- [ ] **Step 1: Write the failing test**, `TestOwnUsage`. Seed records of person A, of person B, and of a key without an owner. Each has its own model, key, account, credential, client address and error text.

  - A's usage and requests hold A's three records and none of the others' values.
  - A person without a key gets zero totals and empty lists.
  - The same reply comes back with `api_group_key`, `api_group_keys`, `key`, `person_id`, `id` or `search` in the query, set to B's values.
  - A cursor from B's list gives A only A's records.
  - The JSON of an item has exactly the fields above. No reply holds an account, a credential, an address or an error text, A's own included.
  - The management key gets 403 `person_required`. Without a session it is 401.
  - A disabled person's next request gets 401.

- [ ] **Step 2: Write the second failing test**, `TestAUserReadsNothingOfAnotherPerson`. For each entry of `rolePolicy`, call the route through the real router as a User. Everything outside this list gives 403 `role_forbidden`, and the list is part of the test: the public routes, the routes under `/api/v1/me`, `GET /api/v1/preferences`, `GET /api/v1/preferences/{key}` and `GET /api/v1/exchange-rates`. Task 6 opens the last three. Until then the test expects 403 for them.
- [ ] **Step 3: Run them and see them fail**

```bash
go test -short ./internal/api -run 'Own|AUser|RoleGuard|RolePolicy'
```

- [ ] **Step 4: Implement.** Use `QueryUsageFacts` with `Filters: {UsageDimensionKey: person.CallerKeys()}`, and `ListUsageEvents` with `APIGroupKeys: person.CallerKeys()`. Copy into the reply's own types and never embed `UsageEventRow`. `key_id` is the fingerprint, and `key_name` comes from `ClientKeyAliasesFor`.
- [ ] **Step 5: Run** the command of Step 3, then `pnpm openapi:generate` and `go test -short ./internal/api`. Expected: pass.
- [ ] **Step 6: Commit** when approved: `feat(api): show people their own usage`

### Task 4: Own keys

**Files:**
- Create: `internal/operations/own_keys.go`, `internal/operations/own_keys_test.go`
- Modify: `internal/api/me.go`, `internal/api/me_test.go`, `internal/api/handler.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go`, `internal/api/playground.go`, `internal/api/agent_wiring.go`, `internal/operations/keys.go`, `internal/operations/capabilities_mutate.go`, `internal/cpa/management/config_backup.go`, `internal/repository/config_backups.go`, `internal/repository/config_backups_test.go`, `apps/web/src/shared/types/configManagement.ts` (`ConfigBackupReason`), `apps/web/src/shared/i18n/locales/en/config.ts`, `logs.ts`, `docs/openapi/swagger.json`

**Interfaces:**
- Consumes: `KeepGatewayClosed`, `AddCaller`, `RemoveCaller`, `OwnerOf`
- Produces, in `operations`:

```go
const MaxOwnKeys = 10 // working at once

type OwnKey struct {
	ID        string `json:"id"` // the fingerprint in the usage records
	Name      string `json:"name"`
	Mask      string `json:"mask"`
	SinceMS   int64  `json:"since_ms"` // when it was created or assigned
}
func (s *Service) OwnKeys(ctx context.Context, person access.Person) ([]OwnKey, error)
func (s *Service) CreateOwnKey(ctx context.Context, people *access.People, personID, name string) (secret string, key OwnKey, err error)
func (s *Service) RevokeOwnKey(ctx context.Context, people *access.People, personID, keyID string) error
// RevokeKeysOf does nothing, and does not ask CPA, for somebody unknown or without keys.
func (s *Service) RevokeKeysOf(ctx context.Context, people *access.People, personID string) error

var ErrOwnKeyLimit, ErrOwnKeyMissing error
```

| Route | Class | Reply |
| --- | --- | --- |
| `GET /api/v1/me/keys` | `accessOwn` | `{keys: [OwnKey], limit: 10}`, working keys only |
| `POST /api/v1/me/keys` with `{name}` | `accessOwn` | 201 `{secret, key}`. 400 for a missing or bad name, 409 `own_key_limit` |
| `DELETE /api/v1/me/keys/{id}` | `accessOwn` | 204. 404 for a key that is unknown or not theirs |

- [ ] **Step 1: Write the failing tests.** `own_keys_test.go` needs one small fake CPA that keeps a list of keys and can refuse a write, lose an answer or stop. For the API tests, `startProviderTestServer` already keeps `clientKeys`.

  | Case | Expected |
  | --- | --- |
  | Create | CPA holds the key when the reply arrives. It matches `^sk-cpa-[0-9a-f]{32}$`. The owner and the alias are stored |
  | The eleventh working key | `ErrOwnKeyLimit`, and CPA gets no write. After one is revoked, it works |
  | CPA refuses the write | an error, no owner, no key |
  | CPA takes the key and its answer is lost, or the request is cancelled at that moment | an error, no owner, no key |
  | The same, and CPA stops before the key is taken out | an error, and `OwnKeys` lists the key once CPA is back |
  | `AddCaller` fails, or the person is disabled | an error, and CPA gets no write |
  | Somebody else adds a client key whose text is A's fingerprint | it is not in A's list |
  | Revoke after the list was reordered | the right key is gone |
  | Revoke B's key, an unowned key or a made-up ID as A | `ErrOwnKeyMissing`, and CPA gets no write |
  | Revoke the last key in CPA | one `sk-cpa-closed-` key is left |
  | A create and `RevokeKeysOf` at once, 50 times, with `-race` | afterwards a disabled person has no working key |
  | The audit log cannot be written | 500, and CPA gets no write |

  The secret is in the reply of the create and nowhere else: not in the audit events, the log, or any later reply.

- [ ] **Step 2: Write the failing test for the backups**, `TestOwnKeyBackupsDoNotDisplaceOthers`: 20 copies with the reason `config_source`, then 30 with `own_keys`. All 20 are still there, with the newest 5 of the others.
- [ ] **Step 3: Run them and see them fail**

```bash
go test -short ./internal/operations ./internal/api ./internal/repository -run 'OwnKey|Own'
```

- [ ] **Step 4: Implement.** Everything after the audit event runs between `s.lock` and its release, in one hold. After the lock, continue on `context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)`, so that a closed browser ends nothing halfway, and set the backup reason only then. The order of a create is: read the keys, check the limit, `AddCaller`, write to CPA, store the alias. When the write fails, read the keys again, take the new one out if it is there, and call `RemoveCaller` only if CPA surely does not have it. Then call `s.Notify`.

  Fingerprint CPA's keys with `security.Fingerprint(s.Cipher, repository.UsageClientKeyPurpose, key)`. `UsageClientKeyFingerprint` returns a text that starts with `hmac:` unchanged. The new reason is `BackupReasonOwnKeys = "own_keys"`, and `pruneConfigBackups` counts it apart, with 5 copies. The configuration page names it "A person's key change". The audit actions are `api_key.create` and `api_key.delete`, as today, with the fingerprint as target and `own: true` in the details.
- [ ] **Step 5: Keep the other users of client keys right**, each with a failing test first.
  - The Playground and the agent answer 409 `client_key_missing` for a key that belongs to somebody other than the actor, and their lists of keys leave it out. The check stands outside the cache of `cachedClientKeyForResolution`.
  - `secret_provision` and `resource_delete` work with 101 client keys. `ListKeys` refuses more than 100, which eleven people with 10 keys reach. Move that limit out of the read that the two previews share.
- [ ] **Step 6: Run** the command of Step 3, then `go test -race -short ./internal/operations ./internal/access` and `pnpm openapi:generate`. Expected: pass.
- [ ] **Step 7: Commit** when approved: `feat(api): let people create and revoke their own keys`

### Task 5: Keys end with the person

**Files:**
- Modify: `internal/api/management_people.go`, `internal/api/management_people_test.go`, `internal/api/management_client_keys.go`, `internal/api/handler.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go`, `apps/web/src/features/people/PeoplePage.tsx`, `apps/web/src/features/keys/ApiKeysPage.tsx`, `apps/web/src/features/keys/components/ApiKeysList.tsx`, `apps/web/src/shared/api/client.ts`, `apps/web/src/shared/i18n/locales/en/people.ts`, `config.ts`, `logs.ts`, `internal/api/role_projection.go`, `docs/openapi/swagger.json`
- Test: also `apps/web/tests/people.component.test.tsx`, `apps/web/tests/api-keys.component.test.tsx`

**Interfaces:**
- Consumes: `RevokeKeysOf`, `AddCaller`, `RemoveCaller`, `OwnerOf`

| Route | Class | Change |
| --- | --- | --- |
| `GET /api/v1/management/people` | `accessAudit` | each person gains `keys: [{id, name, mask}]`, the working ones, or `null` when CPA cannot be read |
| `PUT .../people/{id}/status`, `DELETE .../people/{id}` | `accessAdmin` | disable or delete also revokes. A disable whose revoking failed answers 200, and its `keys` say what still works. A delete whose revoking failed answers 502 and keeps the person, disabled. Without keys, both work as today and do not ask CPA |
| `POST /api/v1/management/people/{id}/revoke-keys` | `accessAdmin` | new. 200 with the person |
| `PUT /api/v1/management/client-key-owners` with `{key_fingerprint, person_id}` | `accessAdmin` | new. An empty `person_id` takes the owner away. 404 for an unknown person. 409 for a key that CPA does not have or that has an owner, and for somebody who is disabled or has no role |
| `GET /api/v1/management/api-keys` | `accessRead` | each key gains `owner_id` and `owner_name`, for an Admin and an Auditor |

- [ ] **Step 1: Write the failing Go tests.** Disabling removes the person's sessions first and their keys second, and leaves everybody else's keys. When CPA refuses the write, the person is disabled and the reply names their two working keys. When CPA cannot be read, `keys` is `null`. In both cases `revoke-keys` finishes the work later. Enabling again brings no key back. After an assignment, the person's own usage includes the key's past records. An Operator's list of keys holds no owner. Replacing the text of an owned key leaves the new key without an owner. `TestPeopleRoutes` still passes as it is: it deletes a person twice, without a CPA. Each route records `person.disable`, `person.delete`, `person.revoke_keys` or `client_key.assign`, with the ID as target and the number of keys. An Operator gets 403 on all four writes.
- [ ] **Step 2: Run them and see them fail**

```bash
go test -short ./internal/api -run 'People|Person|ClientKey'
```

- [ ] **Step 3: Implement the routes.**
- [ ] **Step 4: Write the failing component tests.** The confirmation of a disable and of a delete lists the names of the keys that stop working. A disabled person, or one without a role, whose keys still work shows a warning with their number and a "Revoke keys" button. When `keys` is `null` for a disabled person, the warning says that their keys may still work. The key page shows the owner's name, and only an Admin gets "Assign to a person".
- [ ] **Step 5: Implement the pages**, then run `go test -short ./...`, `pnpm test:frontend` and `pnpm openapi:generate`. Expected: pass.
- [ ] **Step 6: Commit** when approved: `feat(web): end a person's keys with their access`

---

## Pull request C

### Task 6: The User role signs in

**Files:**
- Modify: `internal/config/company.go`, `internal/auth/company.go`, `internal/api/role_policy.go`, `internal/api/role_projection.go`, `internal/api/spa_bootstrap.go`, `deploy/compose/compose.full.yml`, `deploy/compose/compose.omc.yml`, `docs/install/compose.md`, `docs/reference/environment.md`
- Test: `internal/config/company_test.go`, `internal/config/config_test.go` (`clearConfigEnv`), `internal/auth/company_test.go`, `internal/api/role_projection_test.go`

**Interfaces:**
- Produces: `CompanyConfig.UserGroups []string` from `OMCPA_OIDC_USER_GROUPS`, separated by commas and compared exactly. One group for any role is still enough, and the message about missing groups names the new variable too.

- [ ] **Step 1: Write the failing tests.**

  - Groups for a User and an Auditor give the Auditor. Groups for a User alone give `RoleUser`.
  - `settingsOf` without a User group gives the same text as v1.13.0. Pin it as a constant for one fixed configuration, taken by running the function at the tag `v1.13.0`. With a User group it differs.
  - A User reads these preferences and no others: `PreferenceTheme`, `PreferenceReducedMotion`, `PreferenceTimezone`, `PreferenceDisplayCurrency`, `PreferenceTokenStyle`. Every write gives 403.
  - The page snapshot of a User holds the session and those preferences, and none of `health`, `plugins`, `updates`, `repository`, `pricing_attention`, `identity_directory`, `auth_files` or `quota`.

- [ ] **Step 2: Run them and see them fail**

```bash
go test -short ./internal/config ./internal/auth ./internal/api -run 'Company|Preference|Bootstrap|AUser'
```

- [ ] **Step 3: Implement.** `settingsOf` adds the User groups only when there are any. The three shared reads named in Task 3 become `accessOwn`.
- [ ] **Step 4: Run** the command of Step 2 and `pnpm check-docs`. Expected: pass.
- [ ] **Step 5: Commit** when approved, together with Task 7, so that no commit admits a User without a page.

### Task 7: The page

**Files:**
- Create: `apps/web/src/features/me/MyUsagePage.tsx`, `apps/web/src/features/me/OwnKeys.tsx`, `apps/web/src/features/me/UserShell.tsx`, `apps/web/src/features/me/me.module.css`, `apps/web/src/shared/i18n/locales/en/me.ts`, `apps/web/tests/my-usage.component.test.tsx`
- Modify: `apps/web/src/App.tsx`, `apps/web/src/routePages.ts`, `apps/web/src/routePreload.ts`, `apps/web/src/shared/access/role.ts`, `apps/web/src/shared/components/common/RoleGate.tsx`, `apps/web/src/shared/components/common/navigation.tsx`, `apps/web/src/shared/types/sidebarNav.ts`, `apps/web/src/shared/utils/reloadRecovery.ts`, `apps/web/src/shared/api/client.ts`, `locales/en/index.ts`, `locales/en/shell.ts`, `scripts/build/boot-manifest.mjs`
- Test: also `apps/web/tests/logic/sidebar-nav.test.ts`. It expects an Admin to keep the whole navigation, so that case must set a person's name.

**Interfaces:**
- Produces, in `role.ts`: `Role` gains `'user'`, and `homePath(role: Role): string` gives `/my-usage` for a User and `/dashboard` for the others. `/my-usage` is the only page of a User. The other roles have it too, but only when a person is signed in (`usePersonName() !== undefined`).

- [ ] **Step 1: Write the failing tests.**

  - A User can visit `/my-usage` and nothing else. `/`, an unknown address and the button of a refused page lead there.
  - A User gets `UserShell`: the wordmark, their name, the theme menu and "Sign out". "Sign out" clears what the one of `AppLayout` clears: the mirrored key, the saved page state and the stored queries. The shell has no navigation, no search and no live connection, and it sends no request except to `/me`, the preferences and the exchange rates.
  - With the management key, the navigation has no "My Usage".
  - Creating a key asks for a name, then shows the key once with a copy button and the text "Copy this key now. It can't be shown again." After the dialog closes, the key is not in the document, the query cache or browser storage.
  - At 10 keys, "Create key" is disabled and its tooltip says why.
  - Revoking asks first and names the key.
  - The page reads again once a minute, and not while the tab is hidden.

- [ ] **Step 2: Run them and see them fail**

```bash
pnpm exec vitest run --config apps/web/vitest.config.ts my-usage sidebar-nav
```

- [ ] **Step 3: Implement.** The page has the window (24 hours, 7 days, 30 days), the totals as `StatTiles`, the tokens over time as `StackedColumns`, a table of models, the keys, and the requests as `ResponsiveList` with a "Load more" button. The secret lives in the state of the dialog and in nothing else. `UserShell` stands beside `AppLayout` in the router, so that the upstream file `AppLayout.tsx` stays as it is. `StateEventsSync` is off for a User.
- [ ] **Step 4: Run** `pnpm test:fast`, `pnpm test:frontend`, `pnpm check-i18n` and `pnpm check:demo`. Expected: pass. Look at the page at 1366 and 390 pixels, in light and dark.
- [ ] **Step 5: Commit** when approved: `feat(web): let people see their own usage and keys`

### Task 8: Prove it, and write the guide

**Files:**
- Modify: `scripts/dev/fake-oidc.mjs` (a person `user` in the group `omc-users`), `scripts/acceptance/roles.mjs`, `scripts/verify/browser-acceptance.mjs`, `docs/operate/company-sign-in.md`, `docs/operate/keys.md`, `docs/dev/architecture.md`, `docs/dev/domain-language.md`, the spec, `deviations.md`

- [ ] **Step 1: Add the User to the acceptance run.** Sign in as the User, sweep every console address, and check that the page source and every reply hold nothing of the seeded data of others. No request of the page gets 403. Create a key, and `/v1/models` of the fake CPA accepts it. Seed one record with its fingerprint, and it is on the page. Revoke the key, and `/v1/models` gives 401. The fake CPA records no usage, so Step 2 covers the whole path.
- [ ] **Step 2: Test it against a real CPA v8.1.38**, with a second script in `private/own-keys/`: two Users, one key each, and one request each through a fake upstream. Each sees their own request alone. Disable one, and their key gets 401 at once while the other's works. Revoke the last key, and a request without a key gets 401.
- [ ] **Step 3: Repeat the sign-in in Safari, Firefox and WebKit** with the User added to `private/company-sign-in/safari.mjs` and `engines.mjs`.
- [ ] **Step 4: Write the guide**: the User row in the table of roles, `OMCPA_OIDC_USER_GROUPS`, the limits, and these points:
  - Whoever loses their groups or their account at the provider keeps working keys until an Admin disables them. The console asks the provider only at a sign-in.
  - Restoring a backup of the CPA configuration brings back the keys it holds. The People page shows those of a disabled person. Those of a deleted person come back without an owner, and only the key page shows them.
  - Restoring an older backup of the console's database brings back who owned which key at that time. A key that was created later works and has no owner.
  - Requests through the Claude apps gateway are not on the page yet (phase 6).
  - Going back to v1.13.0 loses the owners of a person's keys at their next sign-in.
- [ ] **Step 5: Correct the spec**: the status, E1 to E5, the paragraph on assigning, and what the row of a person holds. Move this plan to `completed/`.
- [ ] **Step 6: Run the checks**

```bash
pnpm verify
```

```bash
pnpm verify:build && pnpm verify:browser
```

```bash
pnpm verify:docs
```

- [ ] **Step 7: Commit** when approved: `docs: explain the User role`

## Not in this plan

- Linking callers of the Claude apps gateway to a person (phase 6), and spend limits (O7).
- Renaming a key, an expiry date for keys, a detail view of one request, filters and an export.
- Asking the provider between sign-ins whether an account still exists.
