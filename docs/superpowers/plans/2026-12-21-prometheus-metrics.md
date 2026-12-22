# Prometheus Metrics Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let an operator's Prometheus read the usage, spend, quota and login health that Oh My CPA already stores, without holding the CPA management key.

**Architecture:** An optional second HTTP listener serves `GET /metrics` and nothing else. A collector builds every value at scrape time: usage from the permanent usage facts, quota from the latest stored readings, login state from CPA's cached credential list. It writes nothing and never asks a provider for quota.

**Tech Stack:** Go 1.26, `github.com/prometheus/client_golang` v1.25.0 (already compiled in through rclone), SQLite, chi for the existing console routes (untouched).

**Spec:** none separate. The Decisions table below is the spec.

## Decisions

Settled 2026-12-21. The owner delegated the two open choices (D1, D6) to the research.

| # | Decision | Evidence |
| --- | --- | --- |
| D1 | A separate port with no credential, off unless `OMCPA_METRICS_LISTEN_ADDR` is set | authentik, Authelia, Immich, Argo CD, Envoy Gateway and Traefik keep metrics off the main port. Prometheus says metrics are not secret but must not face the internet. A main-port endpoint depends on middleware order: Static Web Server served `/metrics` ahead of its auth (GHSA-97q6-jph8-rxgm). |
| D2 | The listener has its own mux with the single `/metrics` route: no pprof, health check or console route | The severe metrics-port flaws came from other handlers being reachable there: Milvus (GHSA-7ppg-37fh-vcr6), Envoy Gateway (GHSA-j777-63hf-hx76). |
| D3 | Use `client_golang`, not hand-written text | Already linked. Prototype binary grew 0.4 MB. Its lint found no problems. |
| D4 | Usage counters come from `QueryUsageFacts` over all time | Prototype: 40 requests still read 40 after folding and after retention deleted 20 of the 40 records. Counters survive restarts. |
| D5 | No cache | Prototype median scrape on an Apple silicon Mac, 40 dimension combinations, 242 series: 10 ms for 30 days, 42 ms for 1 year, 113 ms for 3 years (30 scrapes each). |
| D6 | Key logins by CPA's `auth_index`. Put the operator's display name only on `omcpa_credential_info`, blank if it contains `@`, a URL or a key | At v8.1.33 CPA hashes `type:file path`, so signing in again to the same file keeps the ID. OpenMetrics recommends an `_info` metric for descriptive labels. A display name exists only if the operator typed one. |
| D7 | Do not reuse `buildQuotaOverview` | It can clear stored cooldown evidence and makes extra CPA calls. A scrape must be read-only. |
| D8 | Labels are limited to `model`, `provider`, `auth_index`, `type`, `window`, `name`, `version` | Unbounded labels exhaust memory (yopass, GHSA-6r69-c6wg-7g8m). CPA rejects unregistered models with 400 before routing. Client keys are left out. Window IDs can hold raw provider or plugin text (`internal/quota/antigravity.go`, `fetchPluginQuota`), spaces included, so a window whose ID contains `@`, a URL or a key is skipped, and a display name that does is blank. Usage labels are masked as the Trends page masks them, because a provider label can be an endpoint URL (added while building). `sample_limit` on the scrape is the backstop. |
| D9 | Durations are summaries with `_sum` and `_count` only | The facts store sums and counts, so averages are exact and percentiles are impossible. |
| D10 | Any failure to reach CPA (no instance, unusable client, refused or slow list) keeps usage metrics and sets `omcpa_cpa_up 0`. A failed usage read fails the scrape with 500 | Prometheus exporter guidance allows both. A missing counter must not look like a healthy scrape. |
| D11 | One 8-second deadline covers a scrape, and CPA gets at most 5 seconds of it | Prometheus gives up after 10 seconds by default. The console's own query timeout is 15 seconds, and a collector receives no request context to cancel it. |

**Left out:** failures by status code and latency histograms (the facts do not hold them), Go runtime metrics, per-client-key usage, a settings page, a bundled dashboard, and TLS or a token on the metrics port. Add a token on this port if a deployment shares its network with untrusted workloads.

## Global Constraints

- One branch, `feat/prometheus-metrics`, and one pull request. Commit, push or open it only when the owner says so.
- With `OMCPA_METRICS_LISTEN_ADDR` unset, no second socket opens and behavior is unchanged.
- Metric prefix `omcpa_`. Base units: seconds, USD, ratios from 0 to 1. Unix timestamps end in `_timestamp_seconds`.
- Never export an email, file name, account ID, key, key mask, key fingerprint or error text.
- No migration, no write, no provider request, no `/api` route, so no OpenAPI change.
- English only. No middle dot between facts in docs. Text for this public repository names no private deployment.
- Extend existing test files where a domain file exists (`internal/config/config_test.go`, `internal/app/app_test.go`).

## Metric contract

`U` = `model, provider, auth_index`. `C` = `auth_index, provider`. `W` = `auth_index, provider, window`.

| Metric | Type | Labels | Source |
| --- | --- | --- | --- |
| `omcpa_build_info` | gauge, 1 | `version` | `cfg.Version` |
| `omcpa_cpa_up` | gauge | none | 1 when the credential list was read |
| `omcpa_usage_requests_total` | counter | U | `Requests` |
| `omcpa_usage_failures_total` | counter | U | `Failures` |
| `omcpa_usage_tokens_total` | counter | U, `type` = `prompt` or `completion` | `Accounting.PromptTokens`, `Accounting.CompletionTokens` |
| `omcpa_usage_cache_read_tokens_total` | counter | U | `Accounting.EffectiveCacheReadTokens`, a subset of prompt |
| `omcpa_usage_cost_usd_total` | counter | U | `CostNanos / 1e9` |
| `omcpa_usage_priced_requests_total` | counter | U | `PricedRequests` |
| `omcpa_usage_request_duration_seconds` | summary | U | `LatencySumMS / 1000`, `Requests` |
| `omcpa_usage_time_to_first_token_seconds` | summary | U | `TTFTSumMS / 1000`, `TTFTCount` |
| `omcpa_usage_collector_up` | gauge | none | health from `Pipeline.CollectorStatus`; absent when collection is off |
| `omcpa_usage_last_capture_timestamp_seconds` | gauge | none | `Collector.LastCaptureAt`; absent when nil |
| `omcpa_usage_coverage_gaps_total` | counter | none | `Collector.CoverageGaps`; resets on restart |
| `omcpa_credential_info` | gauge, 1 | C, `name` | display name by file name (D6) |
| `omcpa_credential_disabled` | gauge | C | `Disabled` |
| `omcpa_credential_unavailable` | gauge | C | `Unavailable` |
| `omcpa_credential_quota_refresh_success` | gauge | C | last attempt succeeded; absent when never tried |
| `omcpa_credential_quota_used_ratio` | gauge | W | `UsedPercent / 100` |
| `omcpa_credential_quota_reset_timestamp_seconds` | gauge | W | `ResetAtMS / 1000`; absent when nil |
| `omcpa_credential_quota_observed_timestamp_seconds` | gauge | W | the window's `ObservedAtMS`, else the snapshot's |

## Review Focus

1. CPA accepts the connection but never answers, or no CPA instance exists yet: usage metrics still arrive inside Prometheus's default 10-second timeout, with `omcpa_cpa_up 0`. (Task 3)
2. Two quota windows share an ID: the scrape still answers 200 with the first one. The prototype returned 500 without this. (Task 3)
3. Two logins report the same `auth_index`: neither gets credential metrics, matching how automatic quota refresh treats them, and the scrape answers 200. (Task 3)
4. A login has never had a quota reading: it has info and state metrics but no invented 0% or timestamp. (Task 3)
5. The metrics port is already taken: startup fails naming `OMCPA_METRICS_LISTEN_ADDR`, and the console port is released. (Task 4)

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/api/metrics.go` (new) | Descriptors, collector, `MetricsHandler` |
| `internal/api/metrics_test.go` (new) | Scrape behavior against SQLite and a fake CPA |
| `internal/config/config.go` | Parse and validate the setting |
| `internal/app/metrics.go` (new) | Bind and serve the second listener |
| `internal/app/app.go` | Start it in `Run` and shut it down |
| `docs/operations.md` | Operator guide, one new section |

---

### Task 1: The setting

**Files:**
- Modify: `internal/config/config.go` (`Config` struct near `ListenAddr`; `Load` after `listenAddr`)
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces: `Config.MetricsListenAddr string`, empty when metrics are off.

- [ ] **Step 1: Write the failing test.** Add `"OMCPA_METRICS_LISTEN_ADDR"` to `clearConfigEnv`, then:

```go
func TestMetricsListenAddr(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("OMCPA_MASTER_KEY", "config-test-master-key-0123456789abcdef")
	for raw, want := range map[string]string{"": "", " :9464 ": ":9464", "127.0.0.1:9464": "127.0.0.1:9464", "[::1]:9464": "[::1]:9464"} {
		t.Setenv("OMCPA_METRICS_LISTEN_ADDR", raw)
		cfg, err := Load()
		if err != nil || cfg.MetricsListenAddr != want {
			t.Errorf("%q: got %q, %v; want %q", raw, cfg.MetricsListenAddr, err, want)
		}
	}
	for _, raw := range []string{"9464", "http://127.0.0.1:9464", "127.0.0.1:", "127.0.0.1:port", ":0", ":70000"} {
		t.Setenv("OMCPA_METRICS_LISTEN_ADDR", raw)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "OMCPA_METRICS_LISTEN_ADDR") {
			t.Errorf("%q: want an error naming the variable, got %v", raw, err)
		}
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/config -run TestMetricsListenAddr` → FAIL, `cfg.MetricsListenAddr undefined`.
- [ ] **Step 3: Implement `loadMetricsListenAddr() (string, error)`** in `config.go`. Trim; return empty for empty; split with `net.SplitHostPort`; require a numeric port from 1 to 65535. The error reads `OMCPA_METRICS_LISTEN_ADDR must be host:port or :port, got %q`.
- [ ] **Step 4: Run `go test ./internal/config`** → PASS.
- [ ] **Step 5: Commit** `feat(api): add the metrics listen address setting`

### Task 2: Usage and collector metrics

**Files:**
- Create: `internal/api/metrics.go`, `internal/api/metrics_test.go`
- Modify: `go.mod` (`client_golang v1.25.0` becomes a direct requirement)

**Interfaces:**
- Consumes: `repo.QueryUsageFacts`, `h.usage` (nil when collection is off), `h.now()`, `defaultInstanceID()`.
- Produces: `func (h *Handler) MetricsHandler() http.Handler`; `type metricsCollector struct { h *Handler; cpaTimeout time.Duration }`; test helpers `newMetricsTestHandler(t *testing.T, cpa http.HandlerFunc) *Handler`, `emptyCredentialList` (an `http.HandlerFunc` that answers `{"files":[]}`), `insertUsage(t *testing.T, h *Handler, model string, n int, ageMS int64)`, `scrapeMetrics(h http.Handler) (int, string)` and `assertScrape(t *testing.T, h *Handler, lines ...string)`.

- [ ] **Step 1: Write the failing tests.** `newMetricsTestHandler` opens a file-backed database in `t.TempDir()`, stores the `default` instance pointing at `newFakeCPA(cpa)`, and builds a handler, as `startAuthFilesTestServer` does. `insertUsage` inserts `usage_events` rows with `instance_id` `default` (that instance row must exist first), a unique `event_key`, any `api_group_key`, `created_at_ms` 0, provider `claude`, auth index `a1`, `latency_ms` 1500 and `cost_nanos` 2500000000.

```go
func TestMetricsUsageSurvivesFoldAndRetention(t *testing.T) {
	h := newMetricsTestHandler(t, emptyCredentialList)
	const day = int64(86_400_000)
	insertUsage(t, h, "opus", 5, 1000)
	insertUsage(t, h, "opus", 5, 10*day)
	const requests = `omcpa_usage_requests_total{auth_index="a1",model="opus",provider="claude"} 10`
	assertScrape(t, h, requests,
		`omcpa_usage_cost_usd_total{auth_index="a1",model="opus",provider="claude"} 25`,
		`omcpa_usage_request_duration_seconds_sum{auth_index="a1",model="opus",provider="claude"} 15`,
		`omcpa_usage_request_duration_seconds_count{auth_index="a1",model="opus",provider="claude"} 10`)

	ctx := context.Background()
	if _, err := h.repo.AggregateUsageFacts(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	assertScrape(t, h, requests)
	cutoffs := map[string]int64{repository.LifecycleUsageDetail: time.Now().UnixMilli() - 5*day}
	// The first pass publishes the horizon; the second deletes.
	for range 2 {
		if _, err := h.repo.RunLifecycle(ctx, cutoffs, 100); err != nil {
			t.Fatal(err)
		}
	}
	var left int
	if err := h.repo.SQL().QueryRow(`SELECT COUNT(*) FROM usage_events`).Scan(&left); err != nil || left != 5 {
		t.Fatalf("retention left %d records: %v", left, err)
	}
	assertScrape(t, h, requests)
}

func TestMetricsFailWhenUsageCannotBeRead(t *testing.T) {
	h := newMetricsTestHandler(t, emptyCredentialList)
	_ = h.repo.ReadSQL().Close()
	if code, _ := scrapeMetrics(h.MetricsHandler()); code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", code)
	}
}
```

`assertScrape(t, h, lines...)` requires status 200 and each line as a whole line of the body. Also add `TestMetricsCollectorHealth`: with no pipeline the three collector metrics are absent; with a stub `usagePipeline` returning `Healthy: true`, `CoverageGaps: 2` and a `LastCaptureAt`, they read `1`, `2` and that Unix time.

- [ ] **Step 2: Run** `go test ./internal/api -run TestMetrics` → FAIL, `MetricsHandler undefined`.
- [ ] **Step 3: Implement.**
  - `MetricsHandler` creates a new `prometheus.Registry`, registers the collector with a 5-second `cpaTimeout`, and returns `promhttp.HandlerFor(registry, promhttp.HandlerOpts{})`. The default error mode gives the 500. Do not set `MaxRequestsInFlight`: a second Prometheus replica would get 503.
  - `Describe` sends nothing, so the collector is unchecked (changed in review: a list of descriptors would be a second copy to maintain). `prometheus.DescribeByCollect` would query the database at registration.
  - `Collect` reads `UsageFactQuery{InstanceID: defaultInstanceID(), FromMS: 0, ToMS: h.now().UnixMilli(), Dimensions: {Model, Provider, Credential}}` under an 8-second context that covers the whole scrape. On error it sends `prometheus.NewInvalidMetric` and returns. Log the error; do not rely on the response body.
  - The default promhttp 500 body includes the error text. Give `NewInvalidMetric` the fixed error `errors.New("usage could not be read")`.
  - The three collector metrics come from `Pipeline.CollectorStatus`, which reads memory only (changed in review: `Status` counts whole tables on the single write connection, so a long write could use up the scrape's deadline and report CPA down).
- [ ] **Step 4: Run** `go mod tidy && git diff --stat go.mod go.sum && go test ./internal/api -run TestMetrics` → PASS. The `go.mod` diff only moves `client_golang` to the direct block.
- [ ] **Step 5: Commit** `feat(api): export usage totals as Prometheus metrics`

### Task 3: Login and quota metrics

**Files:**
- Modify: `internal/api/metrics.go`, `internal/api/metrics_test.go`

**Interfaces:**
- Consumes: Task 2's collector and helpers; `clientForInstance`, `readCachedAuthFiles`, `snapshotMatchesFile`, `normalizedQuotaFromSnapshot`, `quota.DetectProvider`, `repo.GetLatestQuotaSnapshots`, `repo.GetQuotaRefreshAttempts`, `repo.ListCredentialDisplayNames`.
- Produces: the `omcpa_cpa_up` and `omcpa_credential_*` metrics.

- [ ] **Step 1: Write the failing tests.** Review later merged some of these, so `metrics_test.go` owns the final names. The fake CPA lists `{"auth_index":"a1","name":"person@example.com.json","email":"person@example.com","type":"claude","provider":"claude","disabled":false,"unavailable":false}`. Seed with `repo.SaveQuotaSnapshot`, `repo.SaveQuotaRefreshAttempt` and `repo.SetCredentialDisplayName`. Display names are keyed by the file name, not by `auth_index`.

| Test | Setup | Assertion |
| --- | --- | --- |
| `TestMetricsQuota` | snapshot windows `[{"id":"five_hour","used_percent":0.5,"reset_at_ms":1800000000000}]`, observed at 1790000000000 | used ratio `0.005`, reset `1.8e+09`, observed `1.79e+09`, `omcpa_cpa_up 1` |
| `TestMetricsNeverExposeAnEmail` | display name `Primary seat`, then `me@example.com` | `name="Primary seat"`, then `name=""`; no body contains `example.com` |
| `TestMetricsSkipDuplicateWindowIDs` | two windows with ID `w`, 1% and 2% | 200, only `0.01` |
| `TestMetricsSkipAmbiguousLogins` | two files with `auth_index` `a1` | 200, no `omcpa_credential_` sample |
| `TestMetricsOmitUnreadQuota` | no snapshot | `omcpa_credential_info` present, no `omcpa_credential_quota_` sample |
| `TestMetricsIgnoreAnotherLoginsReading` | snapshot provider `codex` for the `claude` login | no `omcpa_credential_quota_used_ratio` sample |
| `TestMetricsKeepUsageWhenCPAHangs` | fake CPA blocks until the request context ends; collector built with `cpaTimeout: 50 * time.Millisecond` and registered in its own registry | 200 in under 2 seconds, usage line present, `omcpa_cpa_up 0`, no `omcpa_credential_` sample |
| `TestMetricsDoNotWrite` | insert one `error_events` row; record `SELECT total_changes()` on `h.repo.SQL()` before and after a scrape | unchanged |
| `TestMetricsWithoutAnInstance` | build the handler with no `default` instance row | 200, `omcpa_build_info` present, `omcpa_cpa_up 0` |
| `TestMetricsSkipWindowIDsWithAnEmail` | windows with IDs `ag_Gemini Models_week` and `pool me@example.com` | only the first is exported; no `@` in the body |
| `TestMetricsPassPrometheusLint` | usage, quota and a name present | `promlint.New(strings.NewReader(body)).Lint()` returns no problems (package `prometheus/testutil/promlint`) |

- [ ] **Step 2: Run** `go test ./internal/api -run TestMetrics` → the new tests FAIL.
- [ ] **Step 3: Implement `collectCredentials(ctx context.Context, ch chan<- prometheus.Metric)`**, called after usage with a child of the scrape context limited to `cpaTimeout`.
  - If the instance lookup, `clientForInstance` or the list fails, or the collector says CPA rejected the key, send `omcpa_cpa_up 0` and return. Do not log it: the metric reports it, and a log line per scrape would bury the service log.
  - Count trimmed `auth_index` values first and skip any that is empty or appears more than once.
  - Read snapshots, attempts and names once for all logins. If one of those reads fails, log it and omit only its metrics.
  - Skip a snapshot unless `snapshotMatchesFile`. Skip a window with a nil `UsedPercent` or an ID that is empty, repeated, or contains `@`, a URL or a key. Keep spaces in IDs.
  - `quota_refresh_success` is 1 when `Outcome == repository.QuotaRefreshAttemptSucceeded`.
- [ ] **Step 4: Run** `go test ./internal/api -run TestMetrics -race` → PASS.
- [ ] **Step 5: Commit** `feat(quota): export login and quota state as Prometheus metrics`

### Task 4: The separate port

**Files:**
- Create: `internal/app/metrics.go` (`startMetrics`)
- Modify: `internal/app/app.go` (`Run`)
- Test: `internal/app/app_test.go`

**Interfaces:**
- Consumes: `cfg.MetricsListenAddr`, `handler.MetricsHandler()`.
- Produces: `startMetrics`, which returns the running `*http.Server`, nil when off.

- [ ] **Step 1: Write the failing tests**, with the environment setup of `TestRunReportsProcessListenAddressConflictWithoutLoggingListening`. Set `application.refreshScheduler = nil` before `Run`: on a new database those loops start by fetching exchange rates and holidays from the internet. Reserving a port and releasing it before `Run` leaves a small race, which these tests accept.
  - `TestRunServesOnlyMetricsOnTheMetricsAddress`: reserve two free loopback ports, run the app in a goroutine, poll until ready. `GET /metrics` is 200 and contains `omcpa_build_info` and `omcpa_cpa_up 0`. `GET /`, `/api/healthz` and `/debug/pprof/` on that port are 404. `POST /metrics` is 405. After cancelling the context, `Run` returns nil and both ports can be bound again.
  - `TestRunReportsMetricsAddressConflict`: occupy the metrics port. `Run` returns an error containing `OMCPA_METRICS_LISTEN_ADDR`, does not log `HTTP server listening`, and leaves the console port bindable.
- [ ] **Step 2: Run** `go test ./internal/app -run 'TestRun'` → the new tests FAIL.
- [ ] **Step 3: Implement.**
  - Leave `wrapListenError` as upstream has it (changed in review); `startMetrics` names its own setting in every listen error.
  - Bind both listeners before serving either or logging. On a metrics bind failure, close the console listener and return.
  - The metrics mux registers only `GET /metrics`. Reuse the console server's timeouts.
  - Make `serverErrors` hold two values, so neither serving goroutine blocks. Either listener failing ends the run.
  - Shut down the metrics server beside `a.httpServer`, before `Run` returns, because the caller then closes the database. Log `metrics server listening` with its address.
- [ ] **Step 4: Run** `go test ./internal/app -race` → PASS.
- [ ] **Step 5: Commit** `feat(api): serve Prometheus metrics on a separate port`

### Task 5: Operator docs, deployment files and proof

**Files:**
- Modify: `docs/operations.md` (new section `## Prometheus metrics`), `docs/reference/environment.md` (Serving table), `docs/dev/architecture.md` (Security boundaries), `.env.example`, `deploy/native/native.env.example`, `deploy/compose/compose.omc.yml`, `deploy/compose/compose.full.yml`, `docs/install/compose.md`, `.claude/skills/upstream-review/SKILL.md` (deviations table)

- [ ] **Step 1: Write the `## Prometheus metrics` section of `docs/operations.md`** with these parts:
  - Turning it on: `OMCPA_METRICS_LISTEN_ADDR=:9464` in a container, `127.0.0.1:9464` for a native install on the Prometheus host.
  - The warning: the port has no sign-in. Anyone who can reach it can read models, spend, quota and the display names you set. Keep it off public networks, do not publish it or route a proxy to it, and admit only Prometheus.
  - What is exported, in one sentence, and that every metric describes itself in its `HELP` line. No metric table: the code owns the list.
  - A static `scrape_configs` example with `sample_limit: 20000` (raised in review: each model, provider and login combination is 11 samples).
  - These queries: spend per day by login, `sum by (auth_index, name) (increase(omcpa_usage_cost_usd_total[1d]) * on (job, instance, auth_index) group_left (name) omcpa_credential_info)`; average duration by model, `sum by (model) (rate(omcpa_usage_request_duration_seconds_sum[5m])) / sum by (model) (rate(omcpa_usage_request_duration_seconds_count[5m]))`; and alert expressions for `omcpa_cpa_up == 0`, `omcpa_usage_collector_up == 0`, `omcpa_credential_quota_used_ratio > 0.9` and `omcpa_credential_quota_refresh_success == 0`, the last two without disabled logins, and `up == 0` for a failed scrape.
  - What to know: quota changes only when the console refreshes it (every six hours and after a reset by default), so check the observed timestamp. Pricing old unpriced requests raises the cost counter at once. An ID changes if its login file is renamed or moved. `omcpa_credential_unavailable 0` means CPA did not report the login unavailable; older gateways may not report it at all. Usage of a removed login stays in the counters but drops out of a query joined to `omcpa_credential_info`.
- [ ] **Step 2: Update the other files.** Both Compose files and `docs/install/compose.md` pass `OMCPA_METRICS_LISTEN_ADDR: ${OMCPA_METRICS_LISTEN_ADDR:-}` and publish no port. The deviations row names `internal/api/metrics.go`, the listener in `internal/app/metrics.go` and the setting, with the verdict: keep ours; if upstream adds metrics, compare before adopting.
- [ ] **Step 3: Run the checks**, in parallel where they do not share build output:

```bash
pnpm test:fast
pnpm lint:go
pnpm verify:docs
pnpm verify:static:repository
go test -race ./internal/api ./internal/app ./internal/config
go run golang.org/x/vuln/cmd/govulncheck@latest ./internal/api
```

Expected: all pass and `docs/openapi/swagger.json` is unchanged. `verify:static:repository` includes the English, OpenAPI and Compose checks. On macOS its "resyncing public icons" self-test fails on `main` too; nothing else may fail. No frontend file changes, so component tests are left to CI.

- [ ] **Step 4: Prove it on the real binary.** Run `pnpm build && pnpm verify:browser:smoke`. The prototype already served 18 usage groups and 11 quota windows from demo data. Start the built binary with `OMCPA_DEMO_MODE=true`, a scratch `OMCPA_DATA_DIR`, `OMCPA_LISTEN_ADDR=127.0.0.1:18080` and `OMCPA_METRICS_LISTEN_ADDR=127.0.0.1:19464`. Confirm that `/metrics` returns 200 with usage and quota samples and no `@`, that `/` on that port is 404, and that ten scrapes in a row never lower a counter. Restart without the setting and confirm port 19464 refuses connections.
- [ ] **Step 5: Review.** Run `/simplify`, then `/code-review` on the branch diff, and the `omc-reviewer` agent. Fix what holds up.
- [ ] **Step 6: Commit** `docs(api): explain the Prometheus metrics port`
- [ ] **Step 7: Open one pull request, on the owner's go.** Title `feat(api): add an optional Prometheus metrics port`, `--label feat --label full-ci`, body from the repository template.

## After it ships

Deploying it (opening the port to Prometheus, scraping it, dashboards and alerts) belongs to the operator's deployment repository, after a release carries this change.
