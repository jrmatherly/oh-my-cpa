# Rejected Management Key Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Starting or running the console with a management key that CPA rejects no longer gets it banned, and tests stop failing at random because they share one credential cache.

**Architecture:** Both problems are state about a gateway that lives in the wrong place. A `GatewayState`, owned by the console's handler and given to every management client, holds the credential cache and a key guard. The guard sits where the client sends the key, so every caller is covered: the first request with an unproven key goes alone, and a rejected key is not sent again until a retry is safe.

**Tech Stack:** Go 1.26 standard library. No new dependency, setting, migration, `/api` route or frontend change.

**Spec:** none separate. The Findings and Decisions tables below are the spec.

## Findings

Checked 2026-12-21 against `main` `4d4eb66c` and CPA v8.1.33, v8.1.35 and `main`, whose ban code is identical. Measured with the real binary against a stand-in that copies CPA's rule.

| # | Finding | Evidence |
| --- | --- | --- |
| F1 | CPA bans a client address for 30 minutes at its fifth rejected key, loopback included. A success clears the count. Otherwise it is forgotten only after two idle hours, checked hourly. A banned client is refused even with the right key, and attempts during a ban are not counted. | `authenticateManagementKey` and `purgeStaleAttempts` in CPA's `internal/api/handlers/management/handler.go` |
| F2 | Started with a wrong key, the console is banned in 1.3 seconds with nobody using it. Fixing the key and restarting then still fails for up to 30 minutes. | Five rejections at start: version probe, stored configuration, login list, usage channel, usage queue |
| F3 | The health check and scrapes are only two of about 60 callers, so guarding those two cannot fix F2. | Callers of `clientForInstance` and `capabilityClient`, and three clients built in `internal/app/app.go`. A fourth there, `seedDemoResources`, runs only in demo mode and needs no guard. |
| F4 | The usage collector's five-minute pause does not avoid the ban. One attempt every five minutes is banned at 20 minutes, and one collector cycle makes up to three attempts. | Simulation of F1; F2's log |
| F5 | The key leaves the client in three places: `sendAccepting` (`client.go`), `sendPluginHost` (`client_plugin_host.go`) and the usage channel's `AUTH` (`usage_stream.go`). CPA counts all three. | `redis_queue_protocol.go` in CPA calls the same check |
| F6 | `TestCodexQuotaRefreshHonorsCredentialUserAgentAndPatchInvalidation` and `TestWarmupRoundOnlyResolvesEnabledTaskAccounts` fail at random because one process-wide cache empties itself at a 17th gateway, and each parallel test is a gateway. | With the limit lowered to 3, 12 package runs on `main` gave 5 and 1 failures. With handler-owned state they gave none. |

## Decisions

| # | Decision | Why |
| --- | --- | --- |
| D1 | Guard the key inside the management client, not in callers | F3. One rule covers callers that upstream adds later. |
| D2 | Handler-owned state, not a process-wide map | A process-wide guard would repeat F6: a test's rejected key would block a later test that reuses its port. |
| D3 | While a key is unproven, one request goes first and the others wait for its answer | Without it, the requests at start spend all five attempts at once. Letting a real request lead, instead of sending an extra probe, breaks no upstream test; an extra probe broke nine. |
| D4 | Retry a rejected key after 5 minutes, then 15, then every 190 | At most three rejections fall inside F1's three-hour memory. Simulated for 14 days at nine clock phases: the count peaks at 3, no bans. |
| D5 | During a ban, retry every 5 minutes without advancing D4 | Those attempts are free (F1). Advancing would make a console with the right key wait 3 hours after a ban instead of 1 minute. |
| D6 | Only CPA's own texts close the guard: `invalid management key` and `IP banned due to too many failed attempts` | They are what CPA counts. A 401 from a proxy or a plugin must not pause the console. |
| D7 | Restarting the console tries the key at once | The guard is in memory. The documented rotation already restarts both processes. |
| D8 | Only a success proves the key | A 502 from a proxy, a 404 without a management secret and CPA's `remote management disabled` are all answered before the key is checked. In the prototype, one 502 at start let 8 parallel requests send a wrong key. |
| D9 | A success sent before a rejection does not count | A slow request that started before the key changed would otherwise reopen the guard. |
| D10 | A timeout or network error never un-proves the key | In the prototype it did, and a fast read then waited 2.9 s behind an unrelated slow one. |

**Left out:** a retry button, persisting the guard across restarts, a new health status in the console, changing the collector's own pause (it now asks the guard, which costs nothing), and moving the version-probe cache (`apiSupportCache`) into the new state.

**Known limit, the owner's choice:** requests already in flight when CPA's key changes each use an attempt. Measured with ten parallel reads against a running console:

| Page loads | `main` | This plan | With a 2-second proof |
| --- | --- | --- | --- |
| 3 s after the key changed, collection on | ban, 6 of 6 | 1 rejection, 6 of 6 | 1 rejection, 6 of 6 |
| 3 s after the key changed, collection off | ban, 6 of 6 | 1 to 4 rejections, no ban in 6 | 1 rejection, 6 of 6 |
| In the same instant, collection on | ban | ban, 3 of 8 | ban, 2 of 8 |

The last column trusts a key for only 2 seconds after its last success, then lets one request go first again and holds the others for up to half a second. It is about 13 more lines and slows requests on healthy consoles to help only the second row. This plan leaves it out and tells operators to stop the console before changing CPA's key.

## Global Constraints

- One branch, `fix/rejected-management-key`, and one pull request. Push or open it only when the owner says so.
- Never log or return the key. The guard's error and log line name only the retry time.
- Once CPA has accepted the key, no request is added, dropped, reordered or held back.
- Every existing upstream test passes unedited. The only existing test that changes is the fork's own `TestMetricsDoNotResendARejectedKey`.
- English only. Text for this public repository names no private deployment.

## Review Focus

1. The right key during a ban left by something else: the console recovers within five minutes of the ban ending. (Task 2)
2. CPA accepts the connection but never answers: waiting callers fail with the first one instead of queueing for a timeout each. (Task 2)
3. The first request is cancelled by its caller: the next waiter takes its place, and nothing stays locked. (Task 2)
4. A plugin page answers 401 for its own reasons, or a proxy answers the usage channel with HTTP: the console keeps working. (Task 2)
5. The key is corrected on CPA while the console runs: it reconnects at the next retry, which is 190 minutes away if three requests were rejected together. Restarting is the quick way back, and the docs say so. (Tasks 2 and 4)

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/cpa/management/gateway_state.go` (new) | `GatewayState`, the key guard and its schedule |
| `internal/cpa/management/gateway_state_test.go` (new) | Guard behavior against a model of CPA's counter |
| `internal/cpa/management/client.go`, `client_plugin_host.go`, `usage_stream.go` | Ask the guard before sending the key, report the answer after |
| `internal/api/handler.go` | Own the state, attach it in `clientForInstance` |
| `internal/app/app.go` | Attach the same state to the three clients built outside the handler |

---

### Task 1: Handler-owned gateway state

**Files:**
- Create: `internal/cpa/management/gateway_state.go`, `internal/cpa/management/gateway_state_test.go`
- Modify: `internal/api/handler.go` (`Handler`, `NewHandler`, `clientForInstance`), `internal/app/app.go` (`cpaModelLister`, `resolveDefaultCPAServerID`, `buildUsagePipeline`)

**Interfaces:**
- Produces: `type GatewayState struct`, `func NewGatewayState() *GatewayState`, `func (c *Client) WithGatewayState(state *GatewayState) *Client` (no-op for a nil client or state), `func (h *Handler) GatewayState() *management.GatewayState`.
- Consumes: the existing `Client.credCache` field and `newCredentialCacheStore()`.

- [ ] **Step 1: Write the failing test** in `gateway_state_test.go`:

```go
// Each console has its own state, so many gateways elsewhere cannot empty its cache.
func TestGatewayStatesKeepTheirOwnCredentials(t *testing.T) {
	newClient := func(url string) *Client {
		client, err := NewClient(url, "management-key", time.Second, false)
		if err != nil {
			t.Fatal(err)
		}
		return client.WithGatewayState(NewGatewayState())
	}
	client := newClient("http://127.0.0.1:1")
	client.credentialCache().putMetaIfGen(client.cacheScope(), "a.json", "w1", credentialMetaResult{userAgent: "ua"}, 0, 0)
	for port := range maxCredentialCacheGateways + 1 {
		other := newClient(fmt.Sprintf("http://127.0.0.1:%d", port+2))
		other.credentialCache().gateway(other.cacheScope(), true)
	}
	if meta, ok := client.credentialCache().getMeta(client.cacheScope(), "a.json", "w1"); !ok || meta.userAgent != "ua" {
		t.Fatal("another gateway emptied this console's credential cache")
	}
}
```

- [ ] **Step 2: Run** `go test ./internal/cpa/management -run TestGatewayStates` → FAIL, `undefined: NewGatewayState`.
- [ ] **Step 3: Implement.** `GatewayState` holds `credentials *credentialCacheStore`. `NewHandler` creates one. `clientForInstance` ends with `.WithConfigBackup(...).WithGatewayState(h.gateway)`. In `app.go`, `cpaModelLister` gets a `gateway` field, `resolveDefaultCPAServerID` a `gateway *management.GatewayState` parameter, and `buildUsagePipeline` attaches `handler.GatewayState()` when `handler` is not nil. A client without a state keeps using `defaultCredentialCache`.
- [ ] **Step 4: Run** `go test -short ./internal/cpa/... ./internal/api ./internal/app` → PASS.
- [ ] **Step 5: Prove the flake is gone.** Copy `credential_cache.go` to a scratch file with `maxCredentialCacheGateways = 3`, build the `internal/api` tests with `go test -c -overlay`, and run the binary 12 times with `-test.short` from `internal/api`. Expected: no `watermark cache` or `custom downloads` failure. The same on `main` fails about half the runs.
- [ ] **Step 6: Commit** `fix(api): give each console its own credential cache`

### Task 2: The key guard

**Files:**
- Modify: `internal/cpa/management/gateway_state.go`, `gateway_state_test.go`, `client.go` (`Client`, `NewClient`, `sendAccepting`), `client_plugin_host.go` (`sendPluginHost`), `usage_stream.go` (`dialRESP`)

**Interfaces:**
- Produces:
  - `type keyGuard struct` with `now func() time.Time`; `func newKeyGuard() *keyGuard`; field `Client.keys *keyGuard`, set by `NewClient` and replaced by `WithGatewayState`.
  - `func (g *keyGuard) admit(ctx context.Context, scope string) (report func(error), err error)`. Call `report` exactly once with the request's outcome. `scope` is `c.cacheScope()`.
  - `var keyRetryDelays = [...]time.Duration{5 * time.Minute, 15 * time.Minute, 190 * time.Minute}`

**Rules for `admit`:**
- Before the retry time: return `&HTTPError{StatusCode: 401, Body: "CPA rejected the management key; it is not sent again before <15:04:05>, because CPA bans a client after five rejected keys"}` without sending. The collector already treats that as a rejected key.
- Key proven: return at once. Otherwise the first caller leads, and the others wait for its report or their own context.
- After the lead reports, waiters check again. If the lead could not reach CPA, they return its error.

**Rules for `report`, in this order:**

| Outcome | Effect |
| --- | --- |
| nil | proven, rejections 0, unless a rejection or ban arrived after this request was admitted (D9) |
| text contains `IP banned due to too many failed attempts` | not proven; retry in 5 minutes; rejections unchanged (D5) |
| text contains `invalid management key` | not proven; one more rejection, at most 3; retry after the delay for that count |
| a `*url.Error`, from the lead, while its `ctx` is alive | pass the error to the waiters |
| anything else | no change (D8, D10) |

A rejection or ban also logs a warning with `slog.Default()` that names only the retry time. Every report ends the lead. Keep the lead's error in a value created per lead, not on the shared state: a new lead otherwise clears it before the waiters read it.

- [ ] **Step 1: Write the failing tests** in `gateway_state_test.go`.

`TestKeyGuardStaysUnderCPABan` runs a fake clock for 14 days in 1-minute steps, for clock phases 0 to 56 minutes in steps of 7. Each admitted call reports `&HTTPError{StatusCode: 401, Body: "invalid management key"}` and feeds this model. Assert `bans == 0`.

```go
// cpaKeyCounter copies authenticateManagementKey and purgeStaleAttempts in CPA v8.1.35.
type cpaKeyCounter struct {
	count, bans         int
	last, until, purged time.Time
}

func (c *cpaKeyCounter) reject(now time.Time) {
	for !now.Before(c.purged.Add(time.Hour)) {
		if c.purged = c.purged.Add(time.Hour); c.purged.Sub(c.last) > 2*time.Hour {
			c.count = 0
		}
	}
	if now.Before(c.until) {
		return
	}
	c.last = now
	if c.count++; c.count >= 5 {
		c.until, c.count, c.bans = now.Add(30*time.Minute), 0, c.bans+1
	}
}
```

| Test | Setup | Assertion |
| --- | --- | --- |
| `TestKeyGuardSendsAWrongKeyOnce` | HTTP server that sleeps 20 ms, then answers 401 `{"error":"invalid management key"}`; 50 goroutines call `Health`, each on its own client sharing one state. A second case answers the very first request with 502 | one rejected request in both cases; a later call is an `*HTTPError` with status 401 |
| `TestKeyGuardSchedule` | fake clock | refused at 4m59s and admitted at 5m; after a success, three rejections together refuse for 190 minutes |
| `TestKeyGuardRecoversAfterABan` | fake clock; ban answers every 5 minutes for 29 minutes | admitted at the next step |
| `TestKeyGuardIgnoresALateSuccess` | two requests admitted with a proven key; the second reports a rejection, then the first reports nil | after 5 minutes one call is admitted and a second one waits |
| `TestKeyGuardSurvivesACancelledLead` | the lead reports `context.Canceled` while a second caller waits | the second caller is admitted |
| `TestKeyGuardWaitersShareADeadGateway` | listener that never answers; client timeout 200 ms; 20 goroutines call `Health` | all return within 2 seconds |
| `TestKeyGuardLeavesAnAcceptedKeyAlone` | proven key; one read times out, a second slow read is in flight | a fast read succeeds at once |
| `TestKeyGuardJudgesPluginAnswers` | `sendPluginHost` with `pluginHostManagementAuth`, answered 401 with CPA's text, with `{"error":"sign in"}`, and with CPA's text plus a valid `X-CPA-SERVER-ID` | the guard closes only for the first |
| `TestKeyGuardOnTheUsageChannel` | `ProbeUsageChannel` answered `-ERR invalid management key`, `HTTP/1.1 400 Bad Request`, `-ERR redis usage output disabled in home mode` and `+OK` | the guard closes only for the first |

Break each rule in turn (D3, D4, D5, D8, D9, the shared error) and confirm a test fails.

- [ ] **Step 2: Run** `go test ./internal/cpa/management -run TestKeyGuard` → FAIL.
- [ ] **Step 3: Implement** the guard, then wire it:
  - `sendAccepting`: admit before setting the header. Report nil for an accepted status, the `Do` error, or `&HTTPError{StatusCode, Body}` with the raw body. Report before `redactSecret` runs: a key that is part of CPA's sentence would be cut out of it. Never log that body.
  - `sendPluginHost`: only for `pluginHostManagementAuth`. Report nil for a 2xx or when `SafeServerIDHeader` finds an ID, which CPA sets only after accepting the key. Otherwise report `&HTTPError{StatusCode, Body}`.
  - `dialRESP`: admit before dialing, so a refused key opens no connection. Report the dial error or `AUTH`'s result.
- [ ] **Step 4: Run** `go test -race -short ./internal/cpa/... ./internal/usage/... ./internal/app` → PASS with no edit to an existing test.
- [ ] **Step 5: Commit** `fix(api): stop a rejected CPA key from causing a ban`

### Task 3: Drop the scrape's own guard

**Files:**
- Modify: `internal/api/metrics.go` (`listCredentials`), `internal/api/metrics_test.go`

- [ ] **Step 1: Replace `TestMetricsDoNotResendARejectedKey` with a test of the real path.** A fake CPA answers `/v8/management/credentials` with 401 `{"error":"invalid management key"}` and counts those requests. Scrape three times and `GET /api/healthz` three times through `h.Router()`. Assert `omcpa_cpa_up 0` each time and a count of 1.
- [ ] **Step 2: Delete the `AuthRejected` block** and its comment from `listCredentials`.
- [ ] **Step 3: Run** `go test -race ./internal/api -run 'TestMetrics|Healthz'` → PASS. Remove the guard's `admit` call temporarily and confirm the new test fails, then restore it.
- [ ] **Step 4: Commit** `refactor(api): use the shared key guard for scrapes`

### Task 4: Docs and proof

**Files:**
- Modify: `docs/operations.md` (the "A rejected management key can lock the console out" bullet), `docs/install/troubleshooting.md` (the `degraded` row), `docs/operate/keys.md` ("Rotating the CPA management key"), `docs/cpa-v8-compat.md` (beside the paragraph on undecided `401` answers), `.claude/skills/upstream-review/SKILL.md` (deviations table)

- [ ] **Step 1: Write the docs.**
  - `keys.md`, once, for operators: CPA bans a client for 30 minutes after five rejected keys. The console holds a rejected key back for 5 minutes, then 15, then about 3 hours at a time. Several requests rejected together can start the long wait at once. After correcting the key, restart the console to try it at once. Each restart with a wrong key uses one attempt, so five restarts in a row can still cause a ban. When rotating, stop the console before changing CPA's key.
  - `operations.md` and `troubleshooting.md`: one sentence each, linking to `keys.md`. Remove the claims that scrapes depend on usage collection.
  - `cpa-v8-compat.md`: the two message texts the guard relies on (D6), so a CPA upgrade review checks them.
  - Deviations row: `GatewayState` and the guard, the three send sites, verdict "keep ours; a new place that sends the management key must ask the guard".
- [ ] **Step 2: Run the checks:** `pnpm test:fast`, `pnpm lint:go`, `pnpm verify:docs`, `pnpm verify:static:repository` (only the macOS "resyncing public icons" self-test may fail), `go test -race -short ./internal/...`, `pnpm build && pnpm verify:browser:smoke`.
- [ ] **Step 3: Prove it on the real binary** against a stand-in that applies `cpaKeyCounter` to `/v8/management` and to `AUTH`, and otherwise forwards to `demo.StartUpstream`. Keep the stand-in out of the commit.

| Scenario | On `main` | Expected |
| --- | --- | --- |
| Wrong key, collection `auto`, nobody connected, 15 s | banned at 1.3 s | 1 rejection |
| Wrong key, collection `off`, health check every 10 s, scrape every 15 s, 35 s | banned at 0.8 s | 1 rejection |
| Key changed on CPA while health checks run | banned after 14 s | 1 rejection |
| Right key, same traffic | no rejection | no rejection, `omcpa_cpa_up 1` |

- [ ] **Step 4: Review.** `/simplify`, `/code-review` and the `omc-reviewer` agent on the branch diff. Fix what holds up.
- [ ] **Step 5: Commit** `docs(api): explain how a rejected CPA key is retried`
- [ ] **Step 6: Open one pull request, on the owner's go.** Title `fix(api): stop a wrong CPA key from banning the console`, `--label fix --label full-ci`, body from the repository template.
