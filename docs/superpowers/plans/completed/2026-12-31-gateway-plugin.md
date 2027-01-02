# Gateway Plugin and Its Guide Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A request that somebody sends through the Claude apps gateway counts as theirs in this console, on their own page and in everybody's usage.

**Architecture:** A small CPA plugin reads the identity that the gateway sends, checks the gateway's own secret, and gives CPA the person's email as the caller, with an ending that nobody can guess (F5). The console cuts the ending off. It already stores a fingerprint of every caller. At a sign-in it computes the same fingerprint from the person's email and adds it to the callers of that person, where their keys are too. So My Usage needs no new query.

**Tech Stack:** Go. The plugin is a C shared library with CPA's ABI 1 and schema 7, and `go.yaml.in/yaml/v3`. The console gets no migration, no environment variable and no dependency.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 6 (section "People who come through the gateway").

**Status:** proposed on 2026-12-31 and reviewed against the code three times the same day, twice with a fresh reviewer. The confirmed findings are in the text. The owner approved it the same day, with F1 to F3 as below and a fresh subagent for each task. The owner lifted the hold for Tasks 1 to 3 first, and all three are done. The plugin is in the public repository of F1, [cpa-gateway-identity](https://github.com/jrmatherly/cpa-gateway-identity). Task 3 found a privacy gap beside the billing plugin, and its answer, F5, came before the first release. F4 and F5 are settled. The fix for F5 is merged. On 2027-01-01 the owner also lifted the hold for Tasks 4 to 7. They are built, reviewed twice, and merged in [pull request 111](https://github.com/jrmatherly/oh-my-cpa/pull/111). Task 8, the guide, is written. The console is released with both as v1.15.0, and the plugin after it as v0.1.0, which is Step 1 of Task 9. The owner lifted the last hold on 2027-01-01, and Task 9 is done since that day: a real request from Claude Code counts for the right person. The request from Claude Desktop follows in a test VM of the lockkeep session (Step 3). The upstream merge is on `main` as `7fa4eda7`, and the plan was compared with it on 2026-12-31 ("Before the build").

## The owner's decisions

O1 to O9, D1 to D6 and E1 to E6 stand. The spec left these open. Settled 2026-12-31.

| # | Question | Decision |
| --- | --- | --- |
| F1 | Where does the plugin live? | **A new public repository, `jrmatherly/cpa-gateway-identity`**, with its own releases and a `registry.json`. CPA's store then finds each version by itself. The other way is a folder in this repository and a registry that lists the address and checksum of each file (`"type": "direct"`). It would save a repository, and put a C build into a fork that merges upstream, more files into a release that is checked for exactly 14, and a registry edit into each plugin version |
| F2 | Who sees the name of a gateway caller in the usage pages? | **Admins and Auditors**, as for the owner of a key (E2). An Operator sees `plugin••••••••1a2b`, which tells two callers apart. **This hides the name and is no barrier.** The usage filters turn any text into a fingerprint, so an Operator who types a colleague's email sees that person's usage, as they see everybody's |
| F3 | Somebody is deleted, and a new employee gets their email. Whose are the past requests? | **The new employee's, and the delete dialog says so** and offers to disable instead. The spec has two rules that cannot both hold: an Admin confirms before an email links to somebody new, and deleting removes the links. Keeping a mark of each deleted email would hold the first rule and break the second |
| F4 | Who sees a person's name on a receipt image? The Dashboard makes an image to copy or download, which names each client key beside its cost | **Nobody, unless the person who makes it turns names on.** A gateway caller shows as the mask, and a key keeps its alias. A switch on the receipt, "Show people's names", is off each time the receipt opens and is not stored, so a shared picture never has names by accident. Settled 2027-01-01. The other exports keep the name, for Admins and Auditors alone: the request export, which can redact the key column, the CSV file of Insights, and the copied log of one request |
| F5 | The account view of `cpa-key-billing` takes a caller's name as the key. For a gateway caller that is the email, so whoever can reach CPA and knows the email reads that person's requests, models and cost (Task 3). What closes this? | **The plugin adds an ending to the name that only a holder of its secret can compute**, refuses a secret under 32 characters, and the console cuts the ending off. Settled 2027-01-01, after tests of both halves and a review that attacked the design. The plan is `docs/superpowers/plans/completed/2027-01-01-gateway-caller-privacy.md`. Blocking the page in the proxy would depend on each install, and holders of a client key would lose it |

## What was checked

Run on 2026-12-31 with the plugin of the trial, sent to CPA directly:

- **The trial's plugin works on CPA v8.1.38 and v8.1.43.** With the secret and an email, `GET /v1/models` answers 200. With a wrong secret, or the secret and no identity, it answers 401. A client key works beside it.
- **It ignores its secret when the settings are on one line.** With `gateway-identity: {enabled: true, secret: ...}` CPA registered the plugin, and every gateway request got 401. CPA passes the YAML as it was written, and the trial read it line by line. The plugin needs a YAML parser.
- **A forged identity does not pass the gateway** (Claude Code 2.1.358). Somebody whose provider sends no email added both identity headers to a request, with a colleague's email. The gateway dropped them and sent the real subject alone. The documentation does not say so, so Task 3 tests it again.
- **The gateway percent-encodes the email and the subject** (Claude Code 2.1.358). `josé@example.com` arrives as `jos%C3%A9@example.com`, and a `%` as `%25`. The plugin decodes both, or the console could not match the person.
- **CPA without a client key lets everybody in** when no plugin guards it (v8.1.43). With this plugin on, a request without the secret got 401. With it off, the same request got 200.
- **The trial's plugin works on CPA v8.1.29 too**, built for amd64 and run under emulation, with the secret on its own line. It gives the same answers to a client key, no credential, the secret and an email, a wrong secret, and the secret alone.

Read in the code and the documentation:

- **CPA keeps ABI 1** in v8.2.0, where its schema is 16, as in v8.1.43. v8.2.0 itself was not run. Task 2 runs it.
- **The store checks a file.** It wants `<id>_<version>_<os>_<arch>.zip` with the library at its root, and `checksums.txt`.
- **The gateway** sends the identity from Claude Code v2.1.233 on, and static headers from v2.1.277 on ([documentation](https://code.claude.com/docs/en/claude-apps-gateway-config)). It sends the subject always, and the email when the provider gives one. Its `oidc.email_claim` names the claim. Header values can be `${NAME}`.
- **The gateway does not fail over after a 429** that answers a request with an email. An install with a second upstream must know this.
- **Lockkeep's check** accepts `forward_user_identity` and `headers`, and wants a secret as a reference.
- **A person's callers are more than keys after this.** `KeysOfPeople`, `RevokeKeysOf` and `peopleDTOs` ask whether `Callers` is empty to avoid asking CPA. With a gateway caller in the list, a person without a key could not be deleted while CPA is down, and the People page would warn about keys that do not exist.
- **The usage caches belong to one session** (`analyticsPrincipalScope`), and a session can change its role: a sign-in in another browser gives the new role to the open sessions too. Somebody who was an Admin could then read names from the cache as an Operator, so Task 6 adds the role to the scope. The caches last up to 30 minutes, and only `bumpAnalyticsMetaRevision` ends them early. Writing a person does not call it today, and a call at every sign-in would empty the caches for everybody.
- **The agent reads names through the same function as Trends** (`trendsGroupNames`). A person's name there would go to a model provider.
- **The billing plugin** `cpa-key-billing` admits by CPA's caller scope and shows a caller as its first 6 and last 4 characters. That is part of an email. By its source, a caller that is no key passes, gets an entry at its first request, and can have a plan from then on. Reading CPA's key list again leaves that entry alone. None of this was run. Task 3 does.

## Where this plan differs from the spec

- **The mask is not the plain filler.** It is `plugin`, the filler and the first 4 characters of the fingerprint, and it holds for the caller of every plugin. With the plain filler, all callers look the same to an Operator, and to everybody before the first sign-in.
- **No list of unlinked callers.** The console cannot name them, so an Admin could not tell whose they are. An Admin enters the email or the subject instead, and the console computes the fingerprint.
- **The past requests go with the identity.** My Usage filters by caller and not by time. Whoever gets an identity sees all of its requests, and the earlier holder sees none of them.
- **A moved identity has no screen of its own.** An Admin enters it again at the new person, and the console asks before it takes it from the earlier one.
- **A gateway caller has a fingerprint of its own kind**, `hmac:gateway:` and the digits, under another purpose than a client key. The first build gave both the same kind and marked the gateway callers of a person. The review of 2027-01-01 showed what that allows: somebody who can set their own email claim names a client key there, reads its usage, can revoke it, and it outlives them. Now no email can name a key. Nothing needs a mark either, so a downgrade loses nothing, and one look at an index tells whether the install has gateway requests. A filter for an email as text finds no gateway request any more, so F2 hides more than it says.
- **The People page speaks of the gateway only when the kept requests hold one of it** (`has_gateway`). Every email counts as an identity, and an install without the plugin must notice nothing.
- **An Operator does not see the caller in the audit event of a link**, because the event names the person.
- **The agent can still join a link by hand to a name.** An Admin who lets it read the audit log by a database query gets the caller and the person's ID from one event and the name from another. Nothing hands it a name unasked, and hiding the details of audit events would take all of them from the agent. The same holds for the keys of people since phase 5.
- **The event of a sign-in says `gateway_linked` without a gateway too**, because the link is made there.
- **Disabling a person does not stop their gateway requests.** Only the sign-in provider or Lockkeep can. The dialog and the guide say so.

## Global Constraints

- Commit, push, publish, create a repository or open a pull request only when the owner says so.
- An install without the plugin behaves as before.
- The plugin and the console agree on one caller name: the email, trimmed and with A to Z in lower case, or `subject:` and the trimmed subject. CPA gets it with an ending, `#` and 32 hex digits, which the console cuts off (F5). Other letters stay as they are: `strings.ToLower` turns the Kelvin sign into a plain `k`, and two people would share a name.
- The plugin trusts the identity headers only on a request with its secret, compared in constant time. Without a secret it declines everything.
- The plugin never answers with an error, because CPA reads one as "declined". It logs neither the secret nor an identity.
- The console stores the fingerprint of a gateway caller and never its email in a mask, a log, a metric or an audit event.
- A person's name does not reach the agent or an external tool through this work.
- The audit log takes the attempt before a link changes. Without it, nothing changes.
- New behavior goes in new files where possible. Each changed upstream file gets a row in `.claude/skills/upstream-review/deviations.md`.
- Each new `/api` route has Swagger comments, a run of `pnpm openapi:generate`, and a line in `role_policy.go` and `demo_policy.go`.
- Copy lives in `apps/web/src/shared/i18n/locales/en/` and follows `STYLE.md`.
- Trials use made-up people and secrets, never the live CPA, its logins or Lockkeep's own stack.

## Review Focus

1. The plugin's settings are on one line, or the secret is quoted. The plugin uses the secret. Task 1 tests this.
2. A new employee gets the email of somebody who was disabled. They do not see that person's usage until an Admin moves the identity. Task 5 tests this. After a delete they do (F3), and the dialog in Task 7 says so.
3. CPA is down, and an Admin deletes somebody who has only a gateway caller. It works, and no warning about keys appears. Task 5 tests this.
4. Somebody's email changes at the provider. Their usage under the old email stays theirs, and the new one is added at the next sign-in. Task 5 tests this.
5. The gateway's credential for CPA is a real client key. Every request then counts for that key. The plugin cannot see it, so the guide has a check that shows it. Task 8 covers this.

## Files

| File | Responsibility |
| --- | --- |
| `cpa-gateway-identity`: `decide.go`, `main.go` | The decision, and CPA's C interface around it |
| `cpa-gateway-identity`: `registry.json`, `.github/workflows/release.yml` | What CPA's store reads |
| `internal/usage/gateway_caller.go` (new) | The caller name, the cut of its ending, and the mask of a plugin's caller |
| `internal/access/people.go` | Which callers are keys and which come from the gateway |
| `internal/api/caller_names.go` (new) | One place that names a caller on usage pages |
| `internal/api/management_people_gateway.go` (new) | Linking by hand |
| `apps/web/src/features/people/` | The link on the People page |
| `docs/operate/claude-apps-gateway.md` (new) | The guide |

## Order

| Step | Tasks | Title and labels |
| --- | --- | --- |
| Plugin repository | 1 to 3 | Done |
| Plugin repository | The plan `2027-01-01-gateway-caller-privacy.md` | Done |
| Pull request A | 4 to 7 | `feat(usage): show whose requests come through the Claude apps gateway`, `feat`, `full-ci` |
| Pull request B | 8 | `docs: explain the Claude apps gateway`, `docs` |
| After a release of the console with A and B | The plugin's first release, `v0.1.0`, then 9 | The owner's install |

The fix of the plugin and pull request A can be built in any order. The plugin's release waits for the console's. Pull request B goes into the same release as A, because the sign-in guide is wrong once A is released. **The console must be released before anybody turns the plugin on**, because an older console stores the first 8 characters of the email as the mask. The README of the plugin asks for a console version whose release notes name the Claude apps gateway, so the note of that release must name it, and no earlier release may.

## Before the build

Compared on 2026-12-31 with `main` at `7fa4eda7`, which holds upstream's window through `c4fb86d2`:

- **Nothing that the plan builds on has changed**: `internal/usage`, `internal/access`, `internal/operations/own_keys.go`, the sign-in, the People and `/me` routes, the server code that names callers, and `useInsightsLabels`. Each function that the plan names is there with the same signature.
- **The new flow chart on Insights needs no work.** It names a caller through `useInsightsLabels`. The quota ledger counts by credential and names no caller.
- **The receipt image on the Dashboard names callers through the same hook.** The reviews before had missed it (F4, Task 6).
- **The settings pages have new names**, "Gateway Configuration" and "Console Settings". The guide uses them.
- **A refresh of plugin models does no harm.** On CPA v8.1.43, the trial's plugin answered `registered_models: 0` and status 200, and gateway requests worked after it.
- **Give this plugin no page.** Upstream's new handling of plugin pages has two known gaps, which `deviations.md` lists.

- [x] Ask the owner to lift the hold for Tasks 4 to 7. Lifted on 2027-01-01. The plan of F5 is done.
- [x] Ask the owner to lift the hold for Task 8. Lifted on 2027-01-01.
- [x] Ask the owner to lift the hold for Steps 2 to 5 of Task 9. Lifted on 2027-01-01.

---

### Task 1: The plugin's decision

**Files, in the new repository:** create `go.mod`, `decide.go`, `decide_test.go`, `main.go`, `LICENSE` (MIT, with CPA's notice for the code from its example) and `README.md`. Start from `private/gateway-trial/plugin/`, which ran.

The table below is what was built first. The plan for F5 adds the ending to each accepted name.

**Interfaces:**
- Produces: `func secretFrom(configYAML []byte) string`, `func decide(secret string, headers http.Header) decision`, the plugin ID `gateway-identity` and the identifier `gateway`. CPA then writes `plugin:gateway-identity:gateway` as `access_provider`.

- [x] **Step 1: Write the failing tests.** `TestSecretFrom` returns `s3cret` for each of `secret: s3cret`, `secret: "s3cret"`, `{enabled: true, secret: s3cret}` and `secret: s3cret # note`. It returns an empty text for no secret, for invalid YAML and for `other: {secret: s3cret}`. `TestDecide` has these rows:

| Secret set | Headers | Answer |
| --- | --- | --- |
| `s` | token `s`, email ` Jane@X.com `, ID `1` | accepted as `jane@x.com` |
| `s` | token `s`, ID `1` | accepted as `subject:1` |
| `s` | token `s` | refused with 401, `the gateway sent no identity` |
| `s` | token `t`, email | declined |
| `s` | email alone | declined |
| empty | email, and an empty token | declined |
| `s` | token `s`, email `Jos%C3%A9%2541+x@Example.com` | accepted as `josé%41+x@example.com` |
| `s` | token `s`, ID `1`, and an email that is damaged or reads `subject:2` | accepted as `subject:1` |

- [x] **Step 2: Run** `go test ./...`. Expected: the one-line row, the row with a note and the row with invalid YAML fail with the trial's reader.
- [x] **Step 3: Implement.** Read the settings with `yaml.Unmarshal` into `struct{ Secret string }`. In the registration, take `Version` from `var version = "dev"`, which the build sets with `-X main.version=...`, because CPA refuses a plugin without a name, version, author or repository. Fill all four, declare `frontend_auth_provider` and `frontend_auth_provider_omit_body` with `schema_version` 7, and one `ConfigFields` entry: `secret`, type `string`, "The value of the x-gateway-token header that your gateway sends".
- [x] **Step 4: Run** `go test ./...` and `go vet ./...`. Expected: pass.
- [x] **Step 5: Commit**: `feat: name the person behind a gateway request`

### Task 2: Build, load test and release files

**Files:** create `build.sh`, `loadtest.sh`, `registry.json`, `.github/workflows/check.yml`, `.github/workflows/release.yml`.

**Interfaces:**
- Produces: `gateway-identity_<version>_linux_<amd64|arm64>.zip` with `gateway-identity.so` at its root, and `checksums.txt`. Linux alone for now: CPA's container is Linux. Another platform comes when somebody asks.

- [x] **Step 1: Write `loadtest.sh <zip> <CPA version>`.** It starts `eceasy/cli-proxy-api:<version>` on a loopback port with one client key and the plugin's settings **on one line**, and expects these answers of `GET /v1/models`: client key 200, nothing 401, secret and email 200, wrong secret and email 401, secret alone 401. On v8.1.42 and later it also posts to `/v8/management/plugins/gateway-identity/models/refresh` and expects 200, and the secret and email still give 200. It removes its container when it fails too.
- [x] **Step 2: Run it with the trial's library.** Expected: "secret and email" fails with 401.
- [x] **Step 3: Write `build.sh <version>`.** It uses `CGO_ENABLED=1 GOOS=linux`, `-buildmode=c-shared -trimpath` and `zig cc -target <x86_64|aarch64>-linux-gnu.2.36`, the C library of CPA's image.
- [x] **Step 4: Run** `loadtest.sh` with v8.1.29, v8.1.38, v8.1.43 and the newest CPA. Expected: pass. Use `--platform` for the image. Each image that is not on the machine is a download, which needs the owner's yes. Passed on v8.1.29 (amd64, emulated), v8.1.38, v8.1.41, v8.1.43 and v8.2.0 (arm64).
- [x] **Step 5: Write `registry.json`** with `schema_version` 2 and one entry under `plugins`: `id` `gateway-identity`, `name`, `description`, `author`, `repository` as a full `https://github.com/` address, `license`, and `"install": {"type": "github-release"}`. CPA refuses an entry without an `id`, `name`, `description`, `author` or `repository`. Leave `version` out: CPA reads it from the newest release, and a second place for it can only be wrong.
- [x] **Step 6: Write the workflows.** `check.yml` runs the tests and the load test on each push. `release.yml` runs on a tag such as `v0.1.0` and not on `v0.1.0-rc.1`, because CPA's store offers the newest release to everybody. It takes the version from the tag, builds, runs the load test on the built files, and publishes them. Actions are pinned by commit.
- [x] **Step 7: Commit**: `ci: build, load and release the plugin`

### Task 3: The plugin beside the gateway and the billing plugin

**Question:** does everything the trial found still hold with the real plugin, and does `cpa-key-billing` get along with it?

- [x] **Step 1: Run the trial's nine cases again** in a copy of `private/gateway-trial/`, because `run.sh` deletes its `data/`. Use the new library, and CPA v8.1.43 in place of the v8.1.38 that `run.sh` names. Expected: the values in its `RESULT.md`. Add a tenth case: somebody without an email sends both identity headers with a colleague's values. Expected: the record has the fingerprint of `subject:person-1`. Add an eleventh: `José@Example.com` is stored under the fingerprint of `josé@example.com`.
- [x] **Step 2: Add `cpa-key-billing`** with the settings that the owner's install uses. Downloading it needs the owner's yes. Write down for a gateway request and a client key request: the status, what the plugin counts and for whom, and what its page shows of the email.
- [x] **Step 3: Give one gateway caller a plan** after its first request, and exceed the quota. Expected: that caller is refused, another is not, and both stay after the plugin reads CPA's keys again. If a plan cannot be given, the guide says so, and nothing else changes.
- [x] **Step 4: Ask for 50 streamed answers at once** as 10 people. Expected: each person has 5 records, and none has another person's fingerprint.
- [x] **Step 5: Record the results in the spec**, and in the guide what an operator must know. If the billing plugin refuses or mixes up gateway callers, stop and show the owner before a release.

**Result, 2027-01-01: yes, with two gaps.** On CPA v8.1.43 and v8.2.0, with `cpa-key-billing` 1.5.6 and the gateway of Claude Code 2.1.358:

- Each of the eleven cases was as expected, also beside the billing plugin. Of 50 streams at once by 10 people, each person has 5 records in the console and in billing, and none is mixed up.
- A plan holds for one gateway caller and leaves the others alone, also after a key sync, a changed key list and a restart of CPA. The refusal reaches the person unchanged.
- **Gap 1:** the account view, F5.
- **Gap 2:** a quota of the billing plugin does not hold for somebody without an email when the gateway has a second upstream. The gateway's own spend limits hold there, also before a first request.
- **The missing prices came from the test**, which had no internet. With it, the billing plugin loads the prices of Claude's models by itself.
- The console signs in to CPA v8.2.0, shows it as connected and collects its usage.
- Not run: amd64 beside billing, a real Claude Code, a real provider, shared and money quotas, and whether requests at once can go past a quota.

### Task 4: The caller's name and mask

**Files:**
- Create: `internal/usage/gateway_caller.go`, `internal/usage/gateway_caller_test.go`
- Modify: `internal/usage/decode.go` (`DecodeEventWithFingerprinter`)

**Interfaces:**
- Produces: `func GatewayCallerName(identity string) string`, `func withoutEnding(payload Payload) string` and `func callerMask(payload Payload, groupKey string) string`. `withoutEnding` gives the API key without `#` and 32 lower-case hex digits at its end, and only for an access provider that starts with `plugin:` and ends with `:gateway`. It cuts once and never in a loop, because an email can itself end like somebody else's whole name. `DecodeEventWithFingerprinter` uses it before the fingerprint. The mask goes by the prefix `plugin:` of the access provider and not by this plugin's ID, because a library that somebody renames gets another ID.

- [x] **Step 1: Write the failing tests.** `TestWithoutEnding`: `jane@x.com#` and 32 hex digits give the same fingerprint as `jane@x.com`, also with other digits, because the secret can change. `a#b@x.com` and its ending give `a#b@x.com`. A caller without an ending, one with 31 digits, one whose 32 characters are not all lower-case hex, and a client key that looks like a name with an ending (`config-inline`) stay as they are. `TestGatewayCallerName`: ` Jane@X.com ` gives `jane@x.com`, `subject:AbC` stays `subject:AbC`, and spaces alone give an empty text. `\u212aate@x.com`, which starts with the Kelvin sign, keeps it. Only an email is changed to lower case, because a subject can differ in case. `TestPluginCallerMask`: a payload with the API key `jane.doe@example.com` and the access provider `plugin:gateway-identity:gateway` gives an event whose `APIKeyMask` is `plugin••••••••` and the first 4 characters after `hmac:gateway:` of its `APIGroupKey`. The encoded event contains neither `jane` nor `example`, and with an ending none of its digits. `plugin:renamed:gateway` gives the same. The same API key with `config-inline` keeps `security.MaskSecret`.
- [x] **Step 2: Run** `go test -short ./internal/usage -run 'WithoutEnding|GatewayCaller|PluginCaller'`. Expected: FAIL.
- [x] **Step 3: Implement.** Without a fingerprint, the mask is `plugin••••••••`. `security.IsMask` and `boundedMask` already accept both forms.
- [x] **Step 4: Add a repository test** that stores such an event and reads the same mask back, then run `go test -short ./internal/usage ./internal/repository`. Expected: pass.
- [x] **Step 5: Commit** when approved: `feat(usage): keep emails out of the mask of a gateway caller`

### Task 5: Link a person at their sign-in

**Files:**
- Modify: `internal/access/people.go`, `internal/operations/own_keys.go`, `internal/api/company_sign_in.go`, `internal/api/management_people.go`
- Modify for My Usage: `internal/api/me.go`, `docs/openapi/swagger.json` (generated), `apps/web/src/shared/api/client.ts` (`OwnRequest`), `apps/web/src/features/me/MyUsagePage.tsx`, `apps/web/src/shared/i18n/locales/en/me.ts`
- Test: `internal/access/people_test.go`, `internal/operations/own_keys_test.go`, `internal/api/company_sign_in_test.go`, `apps/web/tests/my-usage.component.test.tsx`. The new parameter of `SignIn` also changes `internal/api/role_policy_test.go` and `internal/api/role_projection_test.go`

**Interfaces:**
- Consumes: `usage.GatewayCallerName`
- Produces:
  - `func IsGatewayCaller(groupKey string) bool` in `internal/usage`, which goes by the prefix
  - `func (p Person) KeyCallers() []Caller`, the callers that are keys
  - `func (p *People) SignIn(ctx context.Context, person Person, gatewayCaller string, admit func(Person) error) (Person, error)`
  - `func (s *Service) GatewayCallerID(identity string) (string, error)` in `internal/operations`

- [x] **Step 1: Write the failing tests in `internal/access`:**
  - `TestSignInLinksTheGatewayCaller`: after a sign-in with `hmac:gateway:jane`, `OwnerOf("hmac:gateway:jane")` is the person, `KeyCallers()` is empty and `CallerKeys()` is `["hmac:gateway:jane"]`. A second sign-in adds nothing.
  - `TestSignInKeepsTheOldGatewayCaller`: a sign-in with `hmac:gateway:new` leaves both `hmac:gateway:jane` and `hmac:gateway:new`.
  - `TestSignInDoesNotTakeAGatewayCaller`: another subject signs in with `hmac:gateway:jane`, also while the first person is disabled. The sign-in works, and the owner stays the first person.
  - `TestSignInWithoutARoleLinksNothing`, and the same for an empty caller.
  - `TestSignInLinksNoKey`: a caller that is no gateway caller is never linked.
  - `TestCallerKeysKeepsTheGatewayCaller`: with one gateway caller and 250 newer keys, the list has 200 entries and the gateway caller is one of them.
- [x] **Step 2: Write the failing tests in `internal/operations`**, with a CPA that fails each request: for somebody with only a gateway caller, `KeysOfPeople` gives an empty list and `RevokeKeysOf` gives 0, both without an error.
- [x] **Step 3: Run them and see them fail.**
- [x] **Step 4: Implement.** `SignIn` adds the caller before `admit`, inside the lock. `KeysOfPeople`, `RevokeKeysOf` and the null check in `peopleDTOs` ask `KeyCallers()` whether there is a key. `workingCallers` and `RemoveCaller` stay as they are: the first already drops what is not in CPA's list, and the key page never shows a gateway caller.
- [x] **Step 5: Connect it in `admitPerson`.** The caller is the ID of `identity.Email`, which is empty when the provider marks the email as unverified. An email that starts with `subject:`, in any case, links nothing, because it would name the caller of somebody else. The plugin does the same. Test it. A failure to compute it is logged without the email, and the sign-in goes on. The audit event `auth.login` gets `gateway_linked: true` when the sign-in added a link. `admit` learns this when it compares the person it gets with the stored one, which `People.Person` still returns at that point. Test through the HTTP route with the fake provider: after Jane's sign-in, `GET /api/v1/me/usage?preset=24h` counts a stored event of the caller `jane.doe@example.com` from before it, and a colleague's does not.
- [x] **Step 6: Name the gateway on My Usage.** The Key column would show a dash, because a gateway request has neither a name nor a mask there. `OwnRequestDTO` gets `is_gateway`, and the column shows "Claude apps gateway". Test both halves, then run `pnpm openapi:generate`.
- [x] **Step 7: Run** `go test -short ./...`, `go test -race ./internal/access ./internal/operations` and `pnpm test:frontend`. Expected: pass.
- [x] **Step 8: Commit** when approved: `feat(api): count gateway requests for the person who sent them`

### Task 6: Name the caller on the usage pages

**Files:**
- Create: `internal/api/caller_names.go`, `internal/api/caller_names_test.go`
- Modify: `internal/repository/repository.go`, `internal/api/company_sign_in.go`, `internal/api/management_people.go`, `internal/api/agent_analytics_wiring.go`, `internal/api/management_trends_usage.go` and `internal/api/management_trends_telemetry.go` (the callers of `trendsGroupNames`), `internal/api/usage_events.go` (`attachClientKeyAliases`, `attachFacetAliases`), `internal/api/management_trends.go` (`trendsGroupNames`), `internal/api/management_insights.go` (`dimensions`), `internal/api/analytics_cache.go` (`analyticsPrincipalScope`), `docs/openapi/swagger.json` (generated), and for F4 `apps/web/src/shared/types/insights.ts`, `apps/web/src/shared/hooks/useInsightsLabels.ts` and `apps/web/src/features/dashboard/components/receipt/ReceiptShowcase.tsx` with its `.css`, and `apps/web/src/shared/i18n/locales/en/dashboard.ts`
- Test for F4: `apps/web/tests/logic/insights-cube.test.ts` and `apps/web/tests/receipt.component.test.tsx` (new)

**Interfaces:**
- Produces: `func (h *Handler) callerNames(ctx context.Context, fingerprints []string) (map[string]string, error)`. It gives the alias of a key. For a gateway caller without one, it gives the owner's name when the actor's role is in `accessAudit`.
- Produces: `func (r *Repository) CallerNamesChanged()`, which calls `bumpAnalyticsMetaRevision`

- [x] **Step 1: Write the failing test** `TestCallerNames` through the request list, its filter lists, Trends and Insights, as Admin, Auditor and Operator. The Admin and the Auditor get `Jane Doe` for her gateway caller, and the Operator gets no name and the mask. An alias wins over the name. Every name of a person goes through `security.MaskEmailAddresses`, because some providers send the email as the name. A person without a name gives their masked email, and without both there is the mask alone. When the people could not be loaded (`h.people` is nil), the aliases still come and nobody is named. A client key of Jane's without an alias gets no name, as today.
- [x] **Step 2: Write two more failing tests and a guard.** `TestCallerNamesFollowTheLink` reads Insights for a closed window, signs Jane in for the first time, and gets her name at the next read. `TestCachedNamesFollowTheRole` reads the same window of Insights as an Admin, makes that person an Operator with a second sign-in, and gets the mask with the first cookie. The guard `TestAgentUsageNamesNobody` passes before and after Step 3. It asks for the agent's usage by client key as an Admin and gets the mask.
- [x] **Step 3: Implement**, and replace the calls of `ClientKeyAliasesFor` in the four functions above. The one in `me.go` stays. `dimensions` takes the function beside the repository, which still gives it the masks. `analyticsPrincipalScope` adds the actor's role to the hash of the cookie. `trendsGroupNames` gets the function that names callers as a parameter: Trends passes `callerNames`, and the agent passes the aliases alone. The handlers call `CallerNamesChanged` after a sign-in that added a link, and after a delete. Task 7 adds each link by hand. Nothing else does: a changed display name may take up to 30 minutes to show on a closed window.
- [x] **Step 4: Hide names on the receipt, with a switch (F4).** `insightsKey` gets `is_person`, which is true when the alias is a person's name. `createInsightsLabelResolver` gets the option `isPersonHidden`, which the receipt alone sets. It gives the mask of such a key as its label and no detail, because the detail would print the mask again. Write the failing test for that function first: with the option, a named key has its alias and a gateway caller has its mask, and without it the gateway caller has the name.
- [x] **Step 5: Add the switch to the receipt.** A `Switch` with the label "Show people's names" (`dash.receipt.show_people`) stands above the two buttons of `.receipt-showcase-actions` and spans both columns. It appears only when the receipt's `cube.keys` has an `is_person`, so an Operator and an install without the gateway never see it. It starts off, and its state lives in `ReceiptShowcase` alone. Write the failing component test first, `apps/web/tests/receipt.component.test.tsx`: without a person there is no switch. With one, the paper shows the mask. After a click it shows the name, and after the receipt is closed and opened again it shows the mask.
- [x] **Step 6: Run** `go test -short ./internal/api`, `pnpm openapi:generate` and `pnpm test:frontend`. Expected: pass. Download one receipt with the switch off and one with it on, at 1366 and 390 pixels, and look at both pictures.
- [x] **Step 7: Commit** when approved: `feat(usage): name gateway callers for Admins and Auditors`

### Task 7: Link an identity by hand

An Admin needs this for a provider that sends no email, for somebody who never signs in with the old email again, and for an email that moved to a new employee. There is no route to unlink: a move corrects a link to the wrong person, and an identity that nobody uses does no harm.

**Files:**
- Create: `internal/api/management_people_gateway.go` and its test
- Modify: `internal/access/people.go`, `internal/api/handler.go`, `internal/api/role_policy.go`, `internal/api/demo_policy.go`, `internal/api/management_people.go`, `docs/openapi/swagger.json` (generated), `apps/web/src/features/people/PeoplePage.tsx`, `apps/web/src/shared/api/client.ts`, `apps/web/src/shared/i18n/locales/en/people.ts`, `apps/web/src/shared/i18n/locales/en/logs.ts`
- Test: `apps/web/tests/people.component.test.tsx`

**Interfaces:**
- Produces:
  - `func (p *People) LinkGateway(ctx context.Context, id, caller string, isMove bool) error`, which gives `ErrCallerOwned` for a caller of somebody else unless `isMove`, and otherwise the errors of `AddCaller`. It checks the new person before it writes anything, so that a refused move leaves the identity where it was.
  - `PUT /api/v1/management/people/{id}/gateway-identity` with `{"identity": "...", "is_move": false}`, `accessAdmin`
  - `PersonDTO.gateway_identities`, a number, and `PersonDTO.gateway_email_owner_id`, set when the person's own email belongs to somebody else

- [x] **Step 1: Write the failing server tests.** A link works for `Jane@X.com` and for `subject:person-1`. An identity of somebody else gives 409 `gateway_identity_owned`, whose message names the owner. With `is_move` it moves, the earlier owner's row first, so that two people never hold it. `CallerNamesChanged` runs after every link, moved or not. Linking or moving to somebody disabled or without a role gives 409 `person_inactive`, and the earlier owner keeps the identity. An empty identity gives 400. Any other text is taken, because the claim that an install uses may hold a user name and no email. An Operator, an Auditor and a User get 403. The audit event `person.link_gateway` holds the caller's fingerprint, and the whole audit log does not contain the email that was entered.
- [x] **Step 2: Implement the route**, with `changeAudited`. It looks up the owner first and answers the 409 itself, as `putClientKeyOwner` looks up the earlier owner. `changeAudited` stays as it is for the case that two Admins act at once. Run `pnpm openapi:generate`, then `go test -short ./internal/api`. Expected: pass.
- [x] **Step 3: Write the failing component tests.** The People page shows the gateway identities of a person as a number. A warning appears when `gateway_email_owner_id` is set, with a button that moves it after a confirmation. The same confirmation follows when the dialog to link gets `gateway_identity_owned`. It names both people and says that all past requests move too, and that the earlier owner no longer sees them. The dialog to link takes one text, says that it is the email or `subject:` and the ID that the provider gives the gateway, and says that the person will see all past requests of that identity. The dialogs to disable and to delete say, for somebody with a gateway identity: "They can still use the Claude apps gateway. End their access at your sign-in provider." The dialog to delete adds: "The next person who signs in with this email sees these requests. If the email may be used again, disable this person instead."
- [x] **Step 4: Implement the page** with `AppModal`, `ConfirmAction`, `StatusLabel` and `ToolButton`. An Auditor sees the number and no button.
- [x] **Step 5: Run** `pnpm test:fast`, `pnpm test:frontend`, `pnpm verify`, `pnpm check:demo`, and `pnpm build && pnpm verify:browser:smoke`. Look at the page at 1366 and 390 pixels.
- [x] **Step 6: Commit** when approved: `feat(web): link a gateway identity to a person`

### Task 8: The guide

**Files:**
- Create: `docs/operate/claude-apps-gateway.md`, with its entry in `DOCS_SECTIONS` in `scripts/build/sync-docs-site.mjs`
- Modify: `docs/operate/company-sign-in.md` (My Usage shows gateway requests now, what is stored, when somebody leaves, after a downgrade), `docs/dev/architecture.md`

- [x] **Step 1: Write the guide.** In this order:
  1. What it does, and the versions: the gateway from v2.1.277, CPA from v8.1.29, and the console version that has pull request A. Update the console first.
  2. Make a secret with `openssl rand -hex 32`. The plugin refuses one under 32 characters. Every plugin in CPA can read the headers of a request, and so this secret: install only plugins that you trust with it. After a leak, change the secret and delete the old records in `cpa-key-billing`, because the old secret still opens them. Install the plugin from its source in CPA's store and set the secret.
  3. The gateway's upstream: `forward_user_identity: true`, `headers: {x-gateway-token: ${...}}`, and an `auth.api_key` that is **not** one of CPA's client keys. Keep at least one client key in CPA all the same: without one, CPA lets everybody in while the plugin is off.
  4. A check: send one request and look at its "Access path" in the request record. `plugin:gateway-identity:gateway` is right, and `config-inline` means that the credential is a client key.
  5. The email must come from the same claim on both sides (`OMCPA_OIDC_EMAIL_CLAIM` and the gateway's `oidc.email_claim`). **It must be a claim that people cannot change themselves.** Somebody who can would take over the past usage of a colleague who never signed in.
  6. What is stored where. CPA's request and error logs hold the email in plain text. Keep request logging off and set a low `error-logs-max-files`, where 0 means no limit. Whoever reads CPA's raw configuration can read the secret and send any email. Other plugins that record usage get the full name of a caller, with the email, and some store it as it is.
  7. Disabling a person ends their sessions and keys here, and not their use of the gateway.
  8. An email that moves to a new employee. If the earlier holder left, disable them and do not delete them: after a delete the new employee sees the past requests. This has a price: the new employee's own gateway requests count for the disabled person, until an Admin moves the identity, and a move hands over the past requests too. If the earlier holder is still here under a new email, move the identity **before** the new employee uses the gateway, because until then their requests show on the earlier holder's page. The past requests go with a move. After a restore of the database, check the moved identities again.
  9. Before you go back to v1.14.0 or older, turn the plugin off. An older console stores the first 8 characters of each email as the mask, and the masks stay after the next upgrade.
  10. Limits: a token count leaves no record. After a 429, the gateway does not try another upstream for somebody with an email. For somebody without one it does, so a quota does not hold there when the gateway has a second upstream.
  11. Beside `cpa-key-billing`:
      - Limit people with the gateway's own spend limits, and set a default for the organization first. It is a limit for each person and not a shared budget, and a limit for a group or one person replaces it only for the same period. The limits hold from the first request, without an email too. They cap estimated dollars for a day, a week or a month. Requests at the same moment can together go over one, and without its database the gateway lets requests through unless `enforcement.fail_closed_on_error` is set.
      - CPA must reach models.dev, where the billing plugin gets its prices. A model that is not there needs a price by hand, or the person sees only 502 "all upstreams failed". With a second upstream the person is served there, and CPA counts nothing.
      - Its database holds no full email. CPA writes an error log with the full email when billing refuses a request.
      - After a change of the secret, it knows each person as somebody new, without the plan and the used quota they had. The console still counts them as one person. Sessions and prompt caches in CPA start again once.
      - Nobody can open the billing plugin's own usage page with a gateway identity. My Usage is the page for that.
- [x] **Step 2: Run** `pnpm verify:docs` and `pnpm check:english`. Expected: pass.
- [x] **Step 3: Commit** when approved: `docs: explain the Claude apps gateway`

### Task 9: One real request

The spec's test for this phase is one real request through the gateway that shows the right person. The trial used made-up requests.

- [x] **Step 1: Release the console first and the plugin after it**, each when the owner says so.
- [x] **Step 2: Ask the home-cluster session** to turn on company sign-in first, which that install does not have on 2026-12-31. Without it nobody is linked. Then it installs the plugin and sets the gateway's upstream, by the guide. Before people use the gateway, it also sets a default spend limit in Lockkeep (**Spend limits**) and sends one request to each model. The owner approves it there. CPA's pod must have a place for the plugin that it can write to, which it has for the store. Done on 2027-01-01, except the default spend limit. Only the owner uses that gateway so far. The limit belongs to the home-cluster session's plan, and must be set before a second person uses the gateway.
- [x] **Step 3: The owner sends one request from Claude Code and one from Claude Desktop** through the gateway, and signs in to the console. Claude Code is done. The owner decided on 2027-01-01 that the lockkeep session sends the one from Claude Desktop, in a test VM with its other validation. It does not hold the phase open, because the spec asks for one real request and the gateway adds the identity, not the app.
- [x] **Step 4: Check** that both requests are on My Usage, that an Admin sees the owner's name in the request list, and that the access path is the plugin's. Check that `cpa-key-billing` still counts client keys. Seen on 2027-01-01 in the live console (v1.16.0, CPA v8.2.0, plugin v0.1.0): the streamed request is on My Usage and under the owner's name in Request Records, with the access path `plugin:gateway-identity:gateway`. `cpa-key-billing` lists the later requests of a client key at the same times as the console.
- [x] **Step 5: Close the phase.** Mark phase 6 as done in the spec, move this plan to `completed/`, and tell the owner that the two repositories now depend on each other.

If the owner's install cannot run it, the phase stays open.
