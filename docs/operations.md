# Operations

Day-to-day running of an installed console: what each task is, and the rules a deployment
must keep. Every setting is listed in [Environment variables](reference/environment.md).

| Task | Guide |
| --- | --- |
| Change the port or keep data in a host directory | [Ports and storage](operate/ports-storage.md) |
| Release notices and one-click updates | [Updates](operate/updates.md) |
| Back up, restore and recover the database | [Backup and restore](ops/sqlite-operations.md) |
| Keep the master key safe, rotate the management key | [Keys](operate/keys.md) |
| Let people sign in with their company account | [Company sign-in](operate/company-sign-in.md) |
| Count requests through the Claude apps gateway for the person who sent them | [Claude apps gateway](operate/claude-apps-gateway.md) |
| Check what providers allow before other people use your accounts | [Provider terms](operate/provider-terms.md) |
| Choose the calendar for daily statistics | [Time zone](operate/time-zone.md) |
| Audit outbound hosts, triggers, and offline behavior | [External requests](#external-requests) |
| Read usage, spend, quota and login health from Prometheus | [Prometheus metrics](#prometheus-metrics) |

## Deployment constraints

- **Single replica**: SQLite WAL requires exclusive single-process access. Run one
  replica mounting the data directory; do not mount over network filesystems
  (NFS/CIFS).
- **Master key**: `OMCPA_MASTER_KEY` is required to decrypt stored credentials and
  payloads. Back it up securely.
- **Framed content**: The console's document declares `frame-src 'self' blob:`. It frames plugin pages from its own origin; a reverse proxy must not replace that policy with one that allows other frame sources.
- **Network security**: Keep CPA on a private network or loopback interface. The supplied
  Compose files publish CPA and OMC only on loopback; use direct local access or an SSH
  tunnel. Public access requires HTTPS through operator-owned infrastructure.
- **Reverse proxy headers**: Set `OMCPA_TRUSTED_PROXY_CIDRS` to the CIDRs of reverse
  proxies whose forwarding headers may be trusted. Both Compose files default to an
  empty trust list. Name only actual proxy peers; leave it unset for direct clients;
  never trust a public range.
- **Gateway version**: The console requires CPA v8.1.29 or later and speaks its v8
  Management API exclusively (excluding CPA's exempted plugin-hosting paths). A gateway
  without `/v8/management` routes or reporting a non-v8 config version is refused and every
  page shows setup or upgrade guidance instead. CPA v8 reads an existing v7 `config.yaml`
  unchanged, so upgrading CPA needs no configuration change. The console's first
  configuration save converts such a file to the v8 layout, after reading the raw bytes via
  `GET /v8/management/config.yaml?raw=true` and keeping an encrypted copy of the original
  that the configuration page offers for download (see [CPA contract](cpa-v8-compat.md)).
- **Gateway configuration**: Omitted request retries and maximum cooldown wait
  both mean `0`; the `3` and `30` in CPA's example configuration apply only when configured.
  Header passthrough forwards filtered upstream response headers to clients.
  See the configuration editor for supported settings and [CPA integration](cpa-v8-compat.md) for write semantics.
- **Base path**: New installations serve the console at `/`. A configured
  `OMCPA_BASE_PATH` is served with a trailing slash; OMC answers the bare prefix with
  a 308 redirect to it. An operator-owned proxy must preserve a configured prefix and
  route both the bare prefix and everything beneath it. At the root, the proxy forwards
  the site unchanged (`deploy/native/nginx.conf` and [Remote access](install/remote-access.md#reverse-proxy) show examples); CPA
  keeps its separate port regardless of OMC's base path. A deployment copied from an
  older minimal example that relied on the former implicit `/omc` default without
  setting the variable must add `OMCPA_BASE_PATH=/omc` before replacing the image if
  it must retain that URL.
- **Search engines**: Every response carries `X-Robots-Tag: noindex, nofollow, …`, which
  is what keeps a publicly proxied console out of search results. Crawlers read
  `robots.txt` only at the origin root; OMC answers it there and under a configured base
  path, so a proxy that forwards only the prefix and wants the advisory file too must
  also route `/robots.txt` to OMC.
- **Container image**: Compose pulls `ghcr.io/jrmatherly/oh-my-cpa:latest` from GitHub Container Registry by
  default; the full-stack CPA image also defaults to `:latest`. Pin `OMCPA_IMAGE` to the desired version or digest; updates recreate only
  OMC with its existing data and master key. The image runs as non-root uid/gid `10001:10001`
  by default (overridable via `OMCPA_USER` in the supplied Compose files when matching a
  host bind mount), includes its own health probe and needs no mounted deployment scripts. A health
  result of `degraded` keeps the container healthy but does not establish CPA access.
- **Existing CPA and panels**: OMC-only Compose can attach to an existing external
  Docker network. It does not replace the gateway or other panels; collection ownership
  must be resolved separately. See [Standalone](install/standalone.md#other-management-panels).

## External requests

The table below lists every built-in outbound HTTP(S) request initiated by the Oh My CPA
server, browser SPA, or `oh-my-cpa-updater` sidecar. Server-initiated downloads follow
**Console Settings → Network → Network proxy** (`internal/outbound/proxy.go`); browser-initiated requests
use the visitor's browser network directly; `OMCPA_DEMO_MODE=true` disables background
refresh loops and refuses server-initiated external calls.

Operator-configured targets sit outside this built-in list: the configured CPA gateway
(`OMCPA_CPA_BASE_URL`), the local updater sidecar
(`OMCPA_UPDATER_URL`), operator-entered provider endpoints during manual connectivity probes
(`30s`, `internal/api/management_provider_probe.go`, defaulting omitted base URLs for Claude,
Gemini, and Vertex to `api.anthropic.com`, `generativelanguage.googleapis.com`, and
`aiplatform.googleapis.com`) and model-list pulls (`15s`,
`internal/api/management_provider_models.go`), remote database backup destinations and their
Google Drive or OneDrive OAuth flows (`internal/backup/rclone_destination.go`,
`internal/backup/oauth.go`, `30s` exchange timeout including
`https://graph.microsoft.com/v1.0/me/drive` for OneDrive), and external hyperlinks opened on
user click.

| Purpose & endpoint (override) | Initiator | Trigger & frequency | Timeout & retry | Degradation / fallback | Code path |
| --- | --- | --- | --- | --- | --- |
| **API connection balances and limits** — `https://api.deepseek.com/user/balance`, `https://opencode.ai/inference/go/v1/usage`, `https://openrouter.ai/api/v1/credits` (fixed endpoints; `1 MiB` response cap) | Server | Enabled connections with eligible stored keys are checked when due under **Console Settings → Data → Scheduled quota refresh**. OpenRouter uses its stored management key. Manual queries remain available. | `15s` per request; failed readings wait for the next scheduled interval unless refreshed manually | The console reads cached observations or sanitized failure details from SQLite | `internal/api/management_provider_balances.go`, `internal/api/provider_balance_auto_refresh.go` |
| **Model pricing & specs** — `https://openrouter.ai/api/v1/models?output_modalities=all` (`32 MiB` cap) and `https://openrouter.ai/api/v1/models/{author}/{slug}/endpoints` (`4 MiB` cap per model, fixed) | Server | Startup, then every `24h` by default (configurable `1`–`168h` or `0` to disable scheduled ticks); manual sync (`POST /api/v1/pricing/sync`); `5m` catalog reconciliation reuses the `15m` in-memory cache and SQLite snapshot, fetching only when SQLite holds no snapshot and an unpriced model exists; interactive previews of an unchecked model may each query endpoints; saving may query again before caching the result | `20s` HTTP timeout (`2m` sync run deadline, `8s` per-endpoint timeout across up to 6 concurrent workers); no immediate retry, retries on next scheduled tick or manual sync | Retains the last stored OpenRouter catalog and synced prices in SQLite; endpoint lookup errors retain a previously verified endpoint rate when available; a model whose endpoints are empty or hosted only by resellers keeps the model-level catalog rate; manual prices and pinned links remain intact; Model Square metadata reads the local cache only | `internal/pricing/openrouter.go`, `internal/pricing/endpoints.go`, `internal/pricing/service.go`, `internal/remotedata/fetch.go` |
| **Maker list prices** — `https://models.dev/api.json` (`32 MiB` cap, fixed host) | Server | During a price sync and on a save of a linked or matched model, only when at least one such model has no maker endpoint; a successful download is reused for `1h`, a failed one waits `15m` before the next attempt. A read-only price preview never downloads. Stored whole in `pricing_list_price_catalog` (never committed to the repository) | `20s` HTTP timeout inside the sync run | Uses the stored snapshot when a refresh fails, so a rate already derived from a maker list is kept with its source; only when no snapshot exists does the model keep the rate OpenRouter publishes, with no source recorded. A failed read, oversized payload or unusable record is never a price | `internal/pricing/listprice.go`, `internal/pricing/service.go`, `internal/remotedata/fetch.go` |
| **Display currency exchange rates** — `https://api.frankfurter.dev/v2/rates?base=USD` (fixed; `1 MiB` cap; redirects refused) | Server | Startup when elapsed time since stored `attempted_at_ms` meets the interval, then every `24h` by default (configurable `1`–`168h` or `0` in Console Settings → Language & formats); manual refresh (`POST /api/v1/exchange-rates/refresh`) | `20s` HTTP timeout (`30s` refresh context); fetch failures advance `attempted_at_ms` and wait one full interval (`5m` retry only on local SQLite read/write errors) | Retains the last complete snapshot in SQLite across offline periods and restarts (rejecting partial payloads); USD accounting continues and uncached non-USD amounts render `—` | `internal/exchangerate/frankfurter.go`, `internal/exchangerate/service.go`, `internal/exchangerate/policy.go`, `internal/remotedata/fetch.go` |
| **DeepSeek pricing calendar** — `https://raw.githubusercontent.com/NateScarlet/holiday-cn/master/<year>.json` (fixed host and repository; `64 KiB` cap; redirects refused) | Server | On startup and daily for the Beijing calendar year; also prefetches the next year in December | `10s` per year; waits for the next scheduled run on failure | Uses bundled calendars and keeps any newer valid data in memory. Without the matching year, the balance stays available and uncertain pricing windows are left unmarked. | `internal/pricing/holiday_reference.go` |
| **OMC & CPA release feeds** — `https://api.github.com/repos/<owner>/<name>/releases?per_page=30&page=1..2` (fixed host `api.github.com`, same-origin redirects only; repos default to `jrmatherly/oh-my-cpa` and `router-for-me/CLIProxyAPI`, overridable via `OMCPA_OMC_REPO` / `OMCPA_CPA_REPO`; sends CPA `server.github-token` when set; `4 MiB` per page) | Server | Background sweep after first interval when `OMCPA_UPDATE_CHECK_ENABLED` is `true` (boolean switch, default `true`; interval configured in **Console Settings → Updates & plugins**, default `60m`, range `15m`–`24h` or `0`); System Information load (`OMCPA_UPDATE_CHECK_ON_PAGE_LOAD`) and manual check (`POST /api/v1/management/system/check-updates`), both bounded by a `15m` per-product attempt floor (bypassed once per product after updating `server.github-token` or outbound proxy settings); up to 2 pages per product (`If-None-Match` on single-page cache) | `15s` per request; no immediate retry (failed attempts advance the `15m` floor and wait for the next sweep or post-floor check, except after the one-shot credential/proxy reset) | Keeps the last stored release index in SQLite and surfaces the redacted `check_error`; release notes live in memory only and stay unavailable while offline or after restart | `internal/release/github.go`, `internal/release/service.go`, `internal/release/policy.go`, `internal/api/management_system.go` |
| **Repository stargazer count** — `https://api.github.com/repos/jrmatherly/oh-my-cpa` (fixed host and repo; sends CPA `server.github-token` when set; `1 MiB` cap) | Server | End of each background release sweep (`OMCPA_UPDATE_CHECK_ENABLED`) and header mount (`GET /api/v1/management/system/repository`, gated by `OMCPA_UPDATE_CHECK_ON_PAGE_LOAD`); `1h` in-memory attempt floor across all callers (cleared while the count is still unknown after updating `server.github-token` or outbound proxy settings) | `5s` context timeout (within `15s` client timeout); no retry (failed attempts advance the `1h` floor; browser query sets `retry: false`) | Returns HTTP `200` with `stargazers_count: null` (plain GitHub link without badge) before first success; keeps the last in-memory count across later failures | `internal/release/stargazers.go`, `internal/api/management_system.go`, `apps/web/src/shared/components/common/HeaderNav.tsx` |
| **CPA Usage Ranking** — `https://ranking.router-for.ai` (overridable via `OMCPA_RANKING_SERVICE_URL`): `GET /v1/leaderboards/{board}/{period}` for each board, `/avatars/catalog.json` and `/avatars/images/...`, GitHub avatars from `avatars.githubusercontent.com`; joining sends `POST /v1/clients/register/start` (with the CPA server id) and `/v1/clients/register/complete`; after joining, `PUT /v1/clients/report/{utc_day}` with per-model daily totals (model name, token, request and success counts, latency) and the `oh-my-cpa` client name; leaving sends `POST /v1/clients/withdraw` | Server | Only with `OMCPA_RANKING_ENABLED=true` (fork default `false`, which builds no ranking service). Leaderboards and avatars on opening **Ranking**; registration and withdrawal on the operator's action; the report every 2 minutes while joined, reporting is on and usage capture is active, never before joining | Bounded per request; a failed report keeps the day pending for the next run | The page shows the last boards read; when the switch is off it says ranking is turned off | `internal/ranking/protocol.go`, `internal/ranking/service.go`, `internal/api/management_ranking.go` |
| **GitHub token rate-limit probe** — `https://api.github.com/rate_limit` (fixed host `api.github.com`; redirects refused; `64 KiB` cap) | Server | On-demand only when testing a candidate or configured GitHub token (`POST /api/v1/management/github-token/test`) | `15s` timeout; no retry | Returns a structured `invalid` or `error` diagnostic without modifying saved CPA configuration | `internal/release/rate_limit.go`, `internal/api/management_github_token.go` |
| **Signed OMC release manifest & signature** — `https://github.com/<owner>/<name>/releases/download/<tag>/release-manifest.json` and `.sig` (repo via `OMCPA_OMC_REPO`; up to 2 HTTPS redirects only to `objects.githubusercontent.com` or `release-assets.githubusercontent.com`; `64 KiB` cap each) | Server | When applying an Oh My CPA update, container or native, by hand (`POST /api/v1/management/system/updater/apply`) or automatically | `15s` per file; no retry | Fails closed with HTTP `502` (`manifest_unavailable` or `manifest_missing`) and records an audit entry; the running console remains untouched | `internal/release/manifest.go`, `internal/api/management_system_updater.go` |
| **Native release archives** — `https://github.com/<owner>/<name>/releases/download/<tag>/...`: the Oh My CPA archive, and CLIProxyAPI's `checksums.txt` and archive (repos via `OMCPA_OMC_REPO` / `OMCPA_CPA_REPO`; same redirect hosts; `128 MiB` archive cap) | Server on a native install, or a standalone native updater | When applying a native update, by hand or automatically | `15m`; no retry | The update fails before anything is stopped, and the outcome is audited | `internal/release/manifest.go`, `internal/updater/native_service.go`, `internal/updater/native_cpa.go` |
| **Google Fonts server installer** — `https://fonts.googleapis.com/css2?...` (overridable via `OMCPA_GOOGLE_FONTS_URL`) plus referenced font files on `fonts.gstatic.com`, `fonts.gstatic.cn`, `fonts.googleapis.com`, `fonts.googleapis.cn`, or the mirror's own site (up to 2 redirects; caps: `2 MiB` CSS, `600` faces, `32 MiB`/file, `96 MiB` total) | Server | On-demand only when installing a Google Fonts family in Settings (`POST /api/v1/fonts/google`); installed faces are stored in SQLite and served from OMC's own origin afterward | `3m` total install timeout (`4m` HTTP handler deadline), up to 8 concurrent face downloads; single fallback from `:wght@400;700` to bare family name on CSS `400`/`404`; no transport retry | Returns HTTP `404` or `502` without altering stored fonts; previously installed fonts and offline local uploads (`POST /api/v1/fonts/upload`) continue working | `internal/fontasset/google.go`, `internal/api/fonts.go` |
| **Publisher-declared plugin logos** — optional `http://` or `https://` artwork URLs from CPA plugin metadata (`logo`, `metadata.logo`, `oauth_provider_entries[].logo`; userinfo rejected; `data:image/` URIs make no request) | Browser | On-demand when rendering plugins or plugin-registered OAuth providers (`<img referrerPolicy="no-referrer">`), and via `fetch()` during usage request-sheet PNG export; uses standard browser HTTP caching | Standard browser image/fetch timeouts; no custom retry | Page views fall back automatically to a bundled provider icon or neutral puzzle icon without blocking rendering; request-sheet PNG export awaits the artwork `fetch()` before drawing, so an unresponsive host can delay export until the browser timeout and the neutral export-box fallback appears only after the request fails | `apps/web/src/shared/types/pluginOAuthProviders.ts`, `apps/web/src/features/plugins/components/PluginIcon.tsx`, `apps/web/src/shared/components/common/MarkArtwork.tsx`, `apps/web/src/shared/components/common/RemoteImage.tsx`, `apps/web/src/features/usage/components/requestSheetPainter.ts` |
| **Company sign-in** — the provider at `OMCPA_OIDC_ISSUER`: its discovery document, token endpoint and signing keys | Server | Off without an issuer. Discovery runs at the first sign-in after a start, the token endpoint at each sign-in, and the keys when a token needs one that is not cached | `10s` per request, `45s` for a sign-in; a failed discovery is not repeated for `10s` | The sign-in page says that the provider does not answer; the management key keeps working | `internal/auth/company.go` |
| **Container image pulls** — container registry for running OMC (`ghcr.io/jrmatherly/oh-my-cpa` by verified `@sha256:...` digest) and CPA (`eceasy/cli-proxy-api` by configured tag) images (Docker Hub `registry-1.docker.io` / `auth.docker.io` and blob redirects, or the container's custom registry) | Updater sidecar (`oh-my-cpa-updater`) or host Docker daemon | When applying an update on an unpinned container deployment, by hand or automatically (`POST /api/v1/management/system/updater/apply`, `OMCPA_UPDATER_ENABLED=true`); default route delegates to Docker (`POST /images/create`), while `proxy` or `direct` routes pull in the sidecar and stream into Docker (`POST /images/load`) | `30m` download timeout for sidecar `proxy` / `direct` pulls via `go-containerregistry` (proxy failures never fall back to direct); Docker daemon defaults on deployment-default route (`45m` console job watch limit) | Job ends in `failed` before modifying running containers, or rolls back if replacement health verification fails (`OMCPA_UPDATER_HEALTH_TIMEOUT`, default `5m`) | `internal/updater/service.go`, `internal/updater/engine.go`, `internal/updater/proxy_image.go` |

### External endpoints delegated to CPA

Several external URLs appear in OMC source files because OMC manages CPA configuration or calls CPA management endpoints while **CPA** performs the actual outbound fetch:

- **CPA model catalogs (`models.router-for.me`)**: `https://models.router-for.me/models.json`, `https://models.router-for.me/codex_client_models.json`, and `https://models.router-for.me/devin_models.json` appear in `apps/web/src/shared/types/configSchema.ts` only as field placeholders for CPA's `models.catalog`, `models.codex-catalog`, and `models.devin-catalog` settings. Clicking **Refresh catalogs** in Model Square (`internal/api/model_square_refresh.go`, `internal/cpa/management/client_model_definitions.go`) invokes CPA (`POST /v8/management/routing/model-definitions/refresh`), and CPA fetches those catalogs.
- **OMC-Community plugin registry (`raw.githubusercontent.com`)**: `https://raw.githubusercontent.com/omc-community/omc-plugins/main/registry.json` (`internal/pluginregistry/registry.go`) is reconciled into CPA's `plugins.store-sources` (`internal/api/management_plugin_source.go`) while the OMC-Community plugin source toggle is enabled. CPA downloads the registry and plugin packages; OMC's scheduled and manual plugin-update checks (`internal/api/management_plugins.go`) query CPA's management API only.
- **Provider OAuth quota and subscription endpoints**: Upstream URLs allowlisted in `internal/quota/service.go`, `internal/quota/devin.go`, and `internal/quota/google_ultra.go` (`chatgpt.com`, `api.anthropic.com`, `daily-cloudcode-pa.googleapis.com`, `daily-cloudcode-pa.sandbox.googleapis.com`, `cloudcode-pa.googleapis.com`, `generativelanguage.googleapis.com`, `api.kimi.com`, `api.kimi.ai`, `cli-chat-proxy.grok.com`, `api.x.ai`, `api.meta.ai`, `api.github.com`, `server.codeium.com`) are dispatched through CPA's `api-call` management endpoint so CPA executes them with its managed credentials.

See [Updates](operate/updates.md) for outbound proxy routing across OMC, CPA, and the updater, and [Environment variables](reference/environment.md) for every environment toggle.

## Prometheus metrics

The console can serve what it already stores to Prometheus, on a port of its own. The port is
off by default.

> **Warning:** The metrics port has no sign-in. Anyone who can reach it can read your models,
> spend, quota and the display names you gave your logins. Keep it off public networks, do not
> publish it or route a proxy to it, and let only Prometheus connect.

To turn it on, set `OMCPA_METRICS_LISTEN_ADDR` and restart the console:

- In a container, use `:9464`. Prometheus must share a network with the container. The supplied
  Compose files pass the setting through and publish no port for it.
- For a native install on the Prometheus host, use `127.0.0.1:9464`.

Then add a scrape job. `sample_limit` protects Prometheus by rejecting a scrape that has more
samples than this. Each combination of model, provider and login that was ever used adds 11, so
raise the limit if yours come near 1,800 combinations:

```yaml
scrape_configs:
  - job_name: oh-my-cpa
    sample_limit: 20000
    static_configs:
      - targets: ["oh-my-cpa:9464"]
```

`GET /metrics` returns usage, tokens and cost by model, provider and login, the state and quota of
each login, and whether CPA and usage collection are working. Every metric describes itself in its
`HELP` line. A scrape reads stored data and CPA's login list. It writes nothing and never asks a
provider for quota.

### Queries and alerts

Spend per login over the last day, without API connections:

```text
sum by (auth_index, name) (
  increase(omcpa_usage_cost_usd_total[1d])
  * on (job, instance, auth_index) group_left (name) omcpa_credential_info
)
```

Average request duration by model, in seconds:

```text
sum by (model) (rate(omcpa_usage_request_duration_seconds_sum[5m]))
/ sum by (model) (rate(omcpa_usage_request_duration_seconds_count[5m]))
```

| Alert when | Expression |
| --- | --- |
| The console is down or gone, or a scrape failed | `up{job="oh-my-cpa"} == 0 or absent(up{job="oh-my-cpa"})` |
| The console cannot read CPA's login list | `omcpa_cpa_up == 0` |
| Usage collection has stopped or is failing | `omcpa_usage_collector_up == 0` |
| Usage records were lost | `increase(omcpa_usage_coverage_gaps_total[1h]) > 0 or (omcpa_usage_coverage_gaps_total > 0 unless last_over_time(omcpa_usage_coverage_gaps_total[1h] offset 1h))` |
| Usage records could not be decoded | `increase(omcpa_usage_undecodable_records_total[1h]) > 0 or (omcpa_usage_undecodable_records_total > 0 unless last_over_time(omcpa_usage_undecodable_records_total[1h] offset 1h))` |
| Usage records are not being decoded | `time() - omcpa_usage_oldest_pending_timestamp_seconds > 600` |
| A login has used more than 90% of a quota window | `omcpa_credential_quota_used_ratio > 0.9 unless on (job, instance, auth_index) omcpa_credential_disabled == 1 unless omcpa_credential_quota_reset_timestamp_seconds < time()` |
| The latest quota refresh of a login failed, with no reading since | `omcpa_credential_quota_refresh_success == 0 unless on (job, instance, auth_index) omcpa_credential_disabled == 1` |

The quota alerts leave out disabled logins, because the console does not refresh those and their
last values would keep an alert firing. The 90% alert also leaves out a window whose reset time has
passed, because its last reading usually describes the
window that ended.

In the alerts on lost and undecodable records, the part after `or` catches a loss before the first
scrape of a new series, such as a replaced pod with a new address. `increase()` does not count the first value it
sees. If Prometheus misses the console for more than an hour, that part can also repeat an earlier
loss for up to an hour.

### Reading the values

- **Quota is as old as its last reading.** A scrape does not refresh it. By default the console
  refreshes quota every six hours and after a window resets, and Codex and Claude responses can
  update it in between. A response covers only some windows. It clears a failed refresh, but the
  other windows keep their old values, so compare each window's
  `omcpa_credential_quota_observed_timestamp_seconds` with the current time.
- **`omcpa_usage_collector_up` covers collecting usage, not decoding it.** A record that cannot be
  decoded is retried, then counted in `omcpa_usage_undecodable_records_total` and left out of the
  usage totals; the log gives the reason under `usage records discarded`. The reason
  `decrypt usage inbox row` usually means the record was stored under another master key. Restoring
  that key later does not bring the record back.
- **Records normally wait less than a second to be decoded.** If
  `omcpa_usage_oldest_pending_timestamp_seconds` falls minutes behind the current time, decoding has
  stopped or cannot keep up. Look for `usage decode failed` in the log; decoding that hangs logs
  nothing. The metric is missing when no record waits, when usage collection is off, and when it
  could not be read, which logs `metrics scrape could not read pending usage`.
- **A quota alert also clears when its values are missing.** If quota series vanish while
  `omcpa_cpa_up` is 1, look for `metrics scrape could not read stored login state` in the log.
- **`omcpa_cpa_up` can stay 0 after you fix a rejected management key.** OMC waits before it tries
  the key again; restart it to try at once. See
  [If CPA rejects the key](operate/keys.md#if-cpa-rejects-the-key).
- **Cost can jump.** Pricing older unpriced requests raises the cost counter at once.
- **A login's `auth_index` changes if its file is renamed or moved.** Signing in again to the same
  file keeps it.
- **`omcpa_credential_unavailable 0` means CPA did not report the login unavailable.** An older
  gateway may not report it at all.
- **The spend query covers logins only.** `omcpa_credential_info` lists the logins CPA holds now,
  so the join leaves out API connections and removed logins. For all spend, use
  `sum by (provider) (increase(omcpa_usage_cost_usd_total[1d]))`.
- **Short windows can read low.** A model, provider and login combination first appears with its
  usage so far, and `increase()` does not count that first value. The console has the exact figure.
- **Private values are hidden.** A model, provider or login ID that holds a URL, an email or
  a key in a recognized format appears as `redacted:` and a hash. A display name that holds one, or
  any `@`, is blank, and a quota window with such an ID is left out.
  Not every provider's key format is recognized, so never put a key in a display name.
