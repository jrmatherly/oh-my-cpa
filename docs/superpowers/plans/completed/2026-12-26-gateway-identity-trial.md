# Gateway Identity Trial and Two Access Gaps Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Know whether a request through the Claude apps gateway can be traced to a person, and close two gaps that would leak data once a second role can sign in.

**Architecture:** Tasks 1 and 2 are small fixes in the API, each with a test. Task 3 is a trial on one computer: the gateway sends a person's email to CPA, a small CPA plugin turns it into the caller's name, and the console stores its fingerprint. The plugin and the setup are thrown away. Only the result is kept, in the spec (Task 4).

**Tech Stack:** Go, CPA v8.1.38, the Claude apps gateway (`claude gateway`), Dex, PostgreSQL and Docker. The plugin uses only Go's standard library and CPA's plugin interface, ABI 1. No new dependency, migration, setting or route in this repository.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 3 (section "People who come through the gateway"). The two gaps were in "Left for phase 4" in `docs/superpowers/plans/completed/2026-12-26-audit-actor-and-roles.md` until Tasks 1 and 2 closed them.

**Status:** Tasks 1 and 2 are built in pull request 89. The trial in Task 3 ran on 2026-12-27, and all nine cases passed. Task 4 recorded the result in the spec, in the section "People who come through the gateway".

## Order

1. **Tasks 1 and 2** are one pull request: `fix(api): drop unredacted signals and guard credential proxies`, with the labels `fix` and `ignore-for-release`. It needs no release note, because nobody sees a difference while only an Admin can sign in.
2. **Task 3** changes no tracked file. It can run before or after the pull request.
3. **Task 4** comes last. It is a direct commit on `main`, as this repository does for plans and specs.

## Global Constraints

- Commit, push or open a pull request only when the owner says so.
- An install with only the management key behaves as before.
- The trial never touches the live CPA, its logins, the Lockkeep stack or a real model provider. Its containers are named `omctrial-*`, it publishes only the ports 18080, 18091 and 18317, and every secret in it is made up. Another session often runs Lockkeep's own stack on 8090, 8091, 5434 and 5556.
- The trial's files live in `private/gateway-trial/`, which Git ignores. None of them, and no plugin code, is committed.
- Do not change `~/.claude/settings.json` or sign this computer's Claude Code in to the trial gateway.
- Each changed behavior of an upstream file gets a row in `.claude/skills/upstream-review/deviations.md`.

## Review Focus

1. An Operator edits a credential's priority and does not touch its proxy. The edit must work. Task 2 tests this.
2. An Operator clears a proxy instead of setting one. That also changes the route, so it is refused. Task 2 tests this.
3. A client sends a colleague's email with its own CPA key. The request must count for the key. Task 3, case 5.
4. The same person signs in as `Jane.Doe@Example.com` and `jane.doe@example.com`. Both must count as one person. Task 3, cases 1 and 2.
5. The plugin is missing or switched off. Gateway requests must be refused, and other clients must keep working. Task 3, case 9.

## What was already checked

Run on 2026-12-26 with the images on the owner's Mac:

- **The gateway sends the identity.** With `forward_user_identity: true`, CPA's place received `x-claude-gateway-user-email` and `x-claude-gateway-user-id`, on messages and on token counts. The email keeps its capitals. A person without an email has only the ID.
- **A client cannot forge it through the gateway.** Its own `x-claude-gateway-user-email` and secret header were replaced.
- **The gateway can send the plugin's secret** as a static header (`headers:` on the upstream).
- **CPA with an ordinary client key works in this setup**, streamed or not. When the provider is down, the console records a failed request with the caller's fingerprint. Without the plugin, a gateway request gets 401.
- **CPA does not pass the identity on.** The provider received neither the email nor the secret.
- **The fingerprint can be compared.** For an ordinary client key, the value in the console's database equals the one that a separate program computes.
- **Lockkeep's configuration check has no objection to `forward_user_identity`.** It wants each secret as a reference to an environment variable, and an `https://` address.
- **A plugin can be built here.** A Go library cross-compiled with `zig` found all its libraries in the CPA image. It was an empty library, and CPA has not loaded it.
- **Both fixes work.** Each test below failed without its fix and passed with it, and lint and the tests of `internal/api` passed. The change is in `private/gateway-trial/gap-fixes.patch`.

From CPA's source at `41c5a70`, not run:

- A plugin that declines a request lets CPA try the next check. A plugin that fails counts as one that declined.
- CPA stores the plugin's caller name as the record's key, and `plugin:<plugin>:<name>` as `access_provider`.

**One finding needs an answer in phase 6.** CPA's request log contains the email in plain text. The secret is shortened there, because CPA does that for header names that contain `token`. By CPA's settings, a failed request writes an error log even when request logging is off, and that log prints headers too. Step 6 of the trial checks whether the email is in it.

---

### Task 1: Drop the unredacted quota signals

Each entry of `GET /api/v1/management/quota` carries the same signals twice. `quota.signals` leaves out names that look like credentials and cleans the values. `raw_signals` copies everything. CPA fills the signals only from a list of quota headers, so no secret is known to be in there today. The list belongs to CPA and can change.

The copy adds nothing: the console merges the two and also works with `quota.signals` alone. So the fix is a deletion.

**Files:**
- Modify: `internal/api/management_quota.go` (`computeQuotaOverview`)
- Test: `internal/api/management_quota_test.go`

- [x] **Step 1: Write the failing test**, `TestQuotaListReturnsOnlyRedactedSignals`, with `startAuthFilesTestServer`. The fake CPA returns one Codex credential with `"quota":{"signals":{"x-codex-plan-type":"plus","session_token":"synthetic-private-token"}}`. The reply must contain `"signals":{"x-codex-plan-type":"plus"}` and must not contain `synthetic-private-token`.
- [x] **Step 2: Run it and see it fail**

```bash
go test -short ./internal/api -run TestQuotaListReturnsOnlyRedactedSignals
```

- [x] **Step 3: Delete the block that fills `normalized.RawSignals`** (`if file.Quota != nil { ... }`). Leave the field in `quota.NormalizedQuota` and the two reads in the console: they belong to upstream, and removing them would only add conflicts.
- [x] **Step 4: Run** `go test -short ./internal/api`. Expected: pass.
- [x] **Step 5: Commit** when approved: `fix(api): drop the unredacted quota signals`

---

### Task 2: Keep the proxy of a credential for Admins

`PATCH /api/v1/management/auth-files/fields` accepts any `proxy_url`. An Operator may edit credentials, but could then send a stored credential through a server of their own. With HTTPS that server sees which provider is called and can block it, but should not see the token. That follows from how HTTPS proxies work and was not tested. The global proxy is already for Admins only.

The route stays open to Operators, and only this field is refused. An Operator can still name a proxy when they sign in an account or upload a credential, because then they already hold it. A new sign-in sends only the new tokens through that proxy, and an upload replaces the whole file. One other route can change the proxy of a stored credential: a new sign-in that targets it. CPA rejects a different account, so the caller must be able to sign in to that one.

**Files:**
- Modify: `internal/api/management_auth_file_fields.go` (`patchManagementAuthFileFields`), `docs/openapi/swagger.json` (generated)
- Test: `internal/api/role_policy_test.go`

**Interfaces:**
- Consumes: `access.ActorFrom`, `access.RoleAdmin`, `writeErrorCode`, and the fields from `normalizeManagementAuthFileFields`, which turns `proxy-url` into `proxy_url`

- [x] **Step 1: Write the failing test**, `TestOnlyAnAdminChangesACredentialProxy`. It calls the handler directly with an actor in the context:

| Role | Field | Refused with 403 `role_forbidden` |
| --- | --- | --- |
| Operator | `"proxy_url":"http://operator.example:8080"` | yes |
| Operator | `"proxy-url":""` | yes |
| Operator | `"priority":1` | no |
| Admin | `"proxy_url":"http://proxy.example:8080"` | no |

"No" means any other answer. The test handler has no CPA, so it is 503.

- [x] **Step 2: Run it and see it fail**

```bash
go test -short ./internal/api -run TestOnlyAnAdminChangesACredentialProxy
```

- [x] **Step 3: Refuse the field.** After the check for "no fields to update" and before the handler asks for the CPA client, answer 403 with the code `role_forbidden` and the message `only an Admin may change the proxy of a credential` when `fields` has `proxy_url` and the actor's role is not Admin.
- [x] **Step 4: Document the answer.** Add `@Failure 403 {object} ErrorResponseDTO` to the handler and run `pnpm openapi:generate`.
- [x] **Step 5: Update the records.** Remove both gaps from "Left for phase 4" in the finished plan, and add that the credential drawer must hide the proxy field from Operators. Add two deviation rows: one for the signals, one for the proxy.
- [x] **Step 6: Run the checks for pull request A**

```bash
go test -short ./...
```

```bash
golangci-lint run ./internal/...
```

```bash
pnpm verify
```

```bash
pnpm check:demo
```

`TestSPABootstrapDeadlineAndNormalCompletion` can fail on a busy machine, because it measures time: it failed once in four runs at a load of 33. Check `uptime` and run it alone before you look for a cause.

- [x] **Step 7: Commit** when approved: `fix(api): keep the proxy of a credential for Admins`

---

### Task 3: Run the trial

**Question:** does a request through the gateway store the fingerprint that the console computes from the person's email?

**Files, all in `private/gateway-trial/`:**
- Exist and were run: `run.sh` (`up` and `down`), `ask.sh` (sends one request), `token.py` (makes a gateway sign-in), `fp.go` (computes a fingerprint), `echo.py` (a fake provider), `omc.sh` (starts the console), `dex.yaml`, `gateway.yaml` and `cpa/config.yaml`
- Create: `plugin/main.go`, `plugin/go.mod`, `RESULT.md`

If the folder is missing, these values matter:

| Part | Setup |
| --- | --- |
| Gateway | One upstream: `provider: anthropic`, `base_url: http://cpa:8317`, `forward_user_identity: true`, `headers: {x-gateway-token: trial-plugin-secret-0001}`, `auth: {api_key: not-a-cpa-key-0001}`. Any image with a native `claude` of v2.1.277 or later. It shares Dex's network, so Dex's container publishes 18091 for it, and it needs `CLAUDE_GATEWAY_ALLOW_LOOPBACK=1` |
| Sign-in | A token signed with the gateway's own `session.jwt_secret` (HS256), with `iss` set to its `public_url`, `aud: claude-gateway`, `sub`, and `email` when there is one |
| CPA | `eceasy/cli-proxy-api:v8.1.38`, with `config.yaml` and `plugins` under `/CLIProxyAPI`, `access.api-keys: [trial-client-key-0001]`, usage statistics on, request logging on, and one `api-keys.claude` entry that points at the fake provider |

**The plugin's decision**, in this order:

| Request | Answer |
| --- | --- |
| `x-gateway-token` is missing or wrong | decline, so CPA checks its own keys |
| The secret is right and there is an email | accept, with the email trimmed and in lower case as `Principal` |
| The secret is right and there is only an ID | accept, with `subject:` and the ID as `Principal` |
| The secret is right and there is neither | refuse with 401 |

Compare the secret in constant time. An empty secret in the plugin's settings declines everything.

- [x] **Step 1: Write the plugin.** Start from CPA's own example, `examples/plugin/frontend-auth/go/main.go` at tag `v8.1.38`, without its `binary.go` and `only.go`. `binary.go` offers a second interface, which CPA would use instead. Use `encoding/json`, so the module has no dependency. These points are not in the example:

  - The example ignores the request. Pass `C.GoBytes(unsafe.Pointer(request), C.int(requestLen))` to `handleMethod`.
  - `plugin.register` and `plugin.reconfigure` receive `config_yaml`, in base64. Reading the line that starts with `secret:` is enough here. The answer needs a `Name`, `Version`, `Author` and `GitHubRepository`, or CPA refuses the plugin. It declares `frontend_auth_provider` and `frontend_auth_provider_omit_body` with `schema_version` 7, so CPA does not copy each prompt to the plugin.
  - `frontend_auth.identifier` answers `gateway`.
  - `frontend_auth.authenticate` receives `Headers` as a map of lists with names like `X-Gateway-Token`. Decode it into `http.Header` and read it with `Get`.
  - Every decision is a normal answer: `Authenticated` and `Principal` to accept, `Authenticated: false` to decline, and `Authenticated: false` with `DenyStatusCode: 401` to refuse. CPA reads an error as "declined".

- [x] **Step 2: Build it** from `private/gateway-trial/plugin`

```bash
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC="zig cc -target aarch64-linux-gnu.2.36" go build -buildmode=c-shared -o ../plugins/gateway-identity.so .
```

- [x] **Step 3: Switch it on.** Add this under `plugins:` in `cpa/config.yaml`

```yaml
  configs:
    gateway-identity:
      enabled: true
      secret: trial-plugin-secret-0001
```

- [x] **Step 4: Start it and see the plugin load.** After `bash run.sh up`, `docker logs omctrial-cpa` must show `plugin registered`. If it does not, the trial's first answer is no. Write down CPA's message before you change anything.
- [x] **Step 5: Run the cases.** A request through the gateway looks like this, and `ask.sh cpa` sends one to CPA directly:

```bash
bash ask.sh gateway false -H "Authorization: Bearer $(python3 -I token.py jane.doe@example.com)"
```

  `true` in place of `false` streams the answer. Without an email, `token.py` makes a sign-in that has only the ID `person-1`. Read `api_group_key`, `api_key_mask` and `access_provider` from `usage_events` in the console's database. "Fingerprint of X" is what `fp.go` prints for the master key in `omc.sh` and X. It imports internal packages, so run it with `go run -overlay`, mapped to a path under `cmd/`.

| # | Request | Expected |
| --- | --- | --- |
| 1 | Gateway, signed in as `jane.doe@example.com` | 200, fingerprint of `jane.doe@example.com`, and `access_provider` starts with `plugin:gateway-identity:` |
| 2 | Gateway, as `Jane.Doe@Example.com`, streaming | 200 and the same fingerprint as case 1 |
| 3 | Gateway, signed in without an email | 200, fingerprint of `subject:person-1` |
| 4 | Gateway, as Jane, with a forged email header of a colleague | 200, Jane's fingerprint |
| 5 | CPA directly, with `trial-client-key-0001` and a colleague's email header | 200, fingerprint of the key |
| 6 | CPA directly, with an email header and a wrong secret, no key | 401, no record |
| 7 | CPA directly, with the right secret and no identity | 401, no record |
| 8 | Gateway as Jane, while the fake provider is stopped | an error, and a failed record with Jane's fingerprint |
| 9 | Plugin set to `enabled: false` and CPA restarted, then case 1 and case 5 again | 401 for case 1, 200 for case 5. Start the fake provider again first (`docker start omctrial-echo`) |

- [x] **Step 6: Write down what the design needs to know**, whatever it is:

  - The gateway's own credential for CPA is a real CPA key, and the secret and email are right. Does the request count for the person or for the key? The guide in phase 6 depends on it.
  - What does the mask of case 1 show? The spec expects most of the email, `jane.doe` and `.com`.
  - Does a token count through the gateway create a usage record?
  - Does CPA's management API return the plugin's secret in its configuration?
  - Do CPA's logs contain the email, with request logging off too?

- [x] **Step 7: Write `RESULT.md`**: one line for each case and each question, with the value that was seen, and the versions of CPA and the gateway.
- [x] **Step 8: Stop it** with `bash run.sh down`. `docker ps -a --filter name=omctrial` must be empty, and nothing may listen on port 18080.

**The trial answers yes** when cases 1 to 9 all behave as expected. If case 1 or 2 fails, stop and show the owner: phases 5 and 6 rest on it. A failure of another case changes the plugin's design in phase 6 and not the approach.

**Not covered:** a real Claude Code or Claude Desktop, a real model provider, a CPA with other plugins, and load. A billing plugin such as `cpa-key-billing` also acts on the caller's name, so phase 6 must test the two together.

---

### Task 4: Record the result

**Files:**
- Modify: `docs/superpowers/specs/2026-12-25-company-access-design.md`

- [x] **Step 1: Replace** "This path was traced in the code of CPA at `41c5a70`. It has not been run." with the result, its date and the versions.
- [x] **Step 2: Correct every sentence of that section that the trial disproved.** Add what Step 6 found, and that the gateway's secret is a static header with `token` in its name.
- [x] **Step 3: Add to the risk about emails** that CPA's request and error logs contain them, and what phase 6 will do about it.
- [x] **Step 4: Set the spec's status** to phases 1 to 3 built, and move this plan to `completed/`.
- [x] **Step 5: Run** `pnpm check-docs` and `pnpm check:english`, and commit on `main` when approved: `docs(plans): record the gateway identity trial`
