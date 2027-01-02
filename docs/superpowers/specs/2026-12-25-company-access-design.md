# Company access: people, roles and load

**Status:** proposed on 2026-12-25 and reviewed against the code the same day. The owner's decisions below are settled. Phases 1 to 7 are done, by the plans `docs/superpowers/plans/completed/2026-12-25-console-load.md`, `docs/superpowers/plans/completed/2026-12-26-audit-actor-and-roles.md`, `docs/superpowers/plans/completed/2026-12-26-gateway-identity-trial.md`, `docs/superpowers/plans/completed/2026-12-27-company-sign-in.md`, `docs/superpowers/plans/completed/2026-12-30-own-usage-and-keys.md`, `docs/superpowers/plans/completed/2026-12-31-gateway-plugin.md` and `docs/superpowers/plans/completed/2027-01-02-provider-terms-guide.md`. The section "Where this plan differs from the spec" of the last three says what changed. Phase 3 was a trial, and its plugin was not kept as code. Phase 7 is the guide `docs/operate/provider-terms.md`, without L3, which nobody needs yet. It ships with the next release. Phase 6 is the plugin [cpa-gateway-identity](https://github.com/jrmatherly/cpa-gateway-identity) v0.1.0, the console's v1.15.0 and the guide `docs/operate/claude-apps-gateway.md`. Real requests from Claude Code (2027-01-01) and Claude Desktop (2027-01-02) showed the right person.

## Goal

A company with dozens to hundreds of internal users can run Oh My CPA. Each request is traceable to a person. Each person sees only what their role allows. The console stays usable while many people have it open.

A small install must notice nothing. Without the new settings, sign-in and behavior stay as they are today.

## The owner's decisions

Settled 2026-12-25.

| # | Decision |
| --- | --- |
| O1 | The users are internal to one company. The number of requests a day is unknown. |
| O2 | Claude Code and Claude Desktop come first, through [Lockkeep](https://github.com/jrmatherly/Lockkeep) and the Claude apps gateway. OpenCode, VS Code and other clients also matter. |
| O3 | The console gets role-based access with tiers such as Admin, Operator, User and Audit. |
| O4 | Company sign-in is optional. The CPA management key sign-in stays, for installs without a sign-in provider. |
| O5 | Requests are traceable to a person in this console too, not only in Lockkeep. |
| O6 | A User sees their own usage, and creates and revokes their own keys. |
| O7 | Spend limits for clients outside Lockkeep come later. The design leaves room for them. |
| O8 | Provider terms are documented. No code checks, warns about or blocks a type of provider account. |
| O9 | History length is set by an environment variable or in the console. Both exist already (`OMCPA_USAGE_RETENTION_DAYS`, and **OMC Settings > Data retention**). |

Settled 2026-12-27, for phase 4. The plan of that phase holds the evidence.

| # | Decision |
| --- | --- |
| D1 | Only an Admin adds, edits, deletes or tests an API connection, or uploads a credential file. |
| D2 | Only an Admin sets custom headers on a stored credential. |
| D3 | Admins and Operators read the error text of a failed request and the status text of a credential. An Auditor sees the status and the code. |
| D4 | An Auditor reads the preferences that an Operator reads. |
| D5 | Disabling or deleting a person, or the loss of their role, ends their sessions for good. |
| D6 | Only an Admin changes the text of a client key. |

Settled 2026-12-30, for phase 5. The plan of that phase holds the evidence.

| # | Decision |
| --- | --- |
| E1 | When the last client key goes, a random key that nobody knows takes its place. Without any key, CPA serves everybody. |
| E2 | Only an Admin assigns an existing key to a person, and only a key without an owner. |
| E3 | Losing every group ends a person's sessions and not their keys. The People page warns about the keys. |
| E4 | Deleting a person revokes their keys, as disabling does. |
| E5 | A User sees the estimated cost of their own requests. |
| E6 | Keys have no expiry date. The People page warns about working keys of somebody who has not signed in for 90 days. |

Settled 2026-12-31, for phase 6. The plan of that phase holds the reasons.

| # | Decision |
| --- | --- |
| F1 | The gateway plugin has its own public repository. |
| F2 | Only Admins and Auditors see whose a gateway request is. An Operator sees a mask, which hides the name and is no barrier. |
| F3 | After a person is deleted, the next person with the same email sees the past gateway requests. The dialog to delete says so and offers to disable instead. |
| F4 | A receipt image names no person unless the one who makes it turns names on. The switch is off each time. Settled 2027-01-01. |
| F5 | The plugin adds an ending to a caller's name that only a holder of its secret can compute, and refuses a secret under 32 characters. The console cuts the ending off. Settled 2027-01-01. |

## Not in this design

- A second replica, or a database other than SQLite.
- Local usernames and passwords.
- Spend limits (O7).
- Several companies in one install.
- Changes to Lockkeep's code. Its own project owns them.

## How the pieces fit

| Person | Path of a request | How the person is known |
| --- | --- | --- |
| Uses Claude Code or Claude Desktop | Claude apps gateway, then CPA | The gateway sends the person's email to CPA |
| Uses OpenCode, VS Code or another client | CPA directly | The person's own CPA key |

Lockkeep manages the gateway: its configuration, its sign-in and its spend caps for Claude apps. Oh My CPA manages CPA and shows usage from both paths. Neither replaces the other, because requests from other clients never reach Lockkeep.

## What the load test found

The test ran the real binary against a fake CPA with 900,000 stored records, which is 10,000 a day for 90 days. Each simulated console had its own session. Half showed the dashboard and half showed the request list. The machine was an Apple M3 Pro that other work also used, so compare rows with each other and do not read them as targets.

100 consoles, 50,000 requests a day, times in milliseconds (median / 95th percentile):

| Build | Consoles open | Dashboard, 24 hours | Filter lists, 90 days | Failed first dashboard reads |
| --- | --- | --- | --- | --- |
| v1.11.2 plus PR 82 | over 12 s | 4,036 / 7,002 | 1,182 / 3,062 | 0 of 100 |
| v1.11.2 plus PR 82 | all at once | 25,864 / 28,261 | 15,730 / 25,769 | 67 of 100 |
| Prototype of L1 and L2 | over 8 s | 18 / 152 | 5 / 821 | 0 of 100 |
| Prototype of L1 and L2 | all at once | 1,074 / 1,438 | 3,451 / 3,532 | 0 of 100 |

"All at once" is what happens after a restart, when every open tab reconnects. A dashboard reads two things when it opens, so 50 dashboards make 100 first reads. Each row is one run. Repeated runs of close variants differed by up to a factor of two, so read small differences as noise.

**There were three causes.** This describes the code before phase 1.

1. **Reads wait for the write connection.** A stack dump during the failure showed 173 tasks waiting for a database connection. All of them waited for the single write connection. The four read connections were idle. Dashboards, sign-ins and the usage collector waited behind one scan for the filter lists.
2. **That scan throws its result away.** The filter lists have an index per day that makes them cheap. A full scan fills it, but only if no request was recorded while the scan ran (the end of `getUsageFacetsCached`). Under steady traffic a scan of a second or more is almost never kept, so the next console scans everything again.
3. **The index is discarded every 15 seconds anyway.** The job that updates the usage totals only reads request records, but the write gate counts it as a change to them. Four consoles read the filter lists for 45 seconds with cause 2 fixed. The 95th percentile was 8.8 seconds, and 0.2 seconds once this cause was fixed too.

**These things are not limits at this size:**

- **Collection.** At about 100 requests a second, the collector kept up and used 6% of one CPU core.
- **Memory.** The highest value with the current build was 345 MB.

**Storage.** A request record takes about 0.8 KB with its indexes. At 250,000 requests a day, 90 days would take about 18 GB. That figure is extrapolated, because the test machine had no room to measure it. The permanent totals took 68 MB for the 90 days.

**A restart can lose usage.** CPA keeps unread usage for 60 seconds by default (`redis-usage-queue-retention-seconds`). A company install should raise it, so that an update of the console loses nothing.

## Design: load

| # | Change | Evidence |
| --- | --- | --- |
| L1 | Send the console's hot reads to the read connections | With the write connection held, 6 of 7 hot reads timed out before phase 1. All pass in the prototype |
| L2 | Run the filter scan inside one read transaction, and let one scan at a time fill the index | A transaction keeps showing the data from its start, so later writes cannot make the result wrong. The existing catch-up step adds the later rows. The totals job stops counting as a change |
| L3 | Let more than 64 consoles follow live updates | The 65th gets a 503 and reads every 10 to 15 seconds instead. That works, so this waits until it is needed |

L1 without L2 made the test slower, because every console repeated the scan in parallel. They land together.

**Considered and dropped:**

- **A shared dashboard cache.** Today each session has its own. Sharing it made no difference beyond noise when all consoles opened at once.
- **More read connections.** Raising them from 4 to 12 did not stop the failures.
- **Reading the filter lists from the stored totals.** L2 makes it unnecessary, and the totals lack some filter fields.

`scripts/verify/load-test.mjs` repeats the test. The work is done when 100 consoles that open at once all get an answer, and the 95th percentile of every first read is under 5 seconds on the same data and machine.

**Result, 2026-12-25.** Both halves are met when the machine has free CPU. In four runs of the finished code on a mostly idle machine, all 100 consoles got an answer, and the 95th percentile of every first read was under 3 seconds. Over these and four earlier runs, the filter lists took 0.4 to 2.7 seconds for 7 days and 1.6 to 2.7 seconds for 90 days. The code before phase 1 failed 90 to 98 of 100 first dashboard reads in each of three runs.

**The rest of the page reads, 2026-12-26.** The plan left other reads on the write connection as rare. That was wrong: nearly every page load also asks for quota, warmup, update notices and usage by client, and most ask for identities. They did not fail with 100 consoles, but they hung for as long as a database rebuild ran. They use the read connections now, and the load test sends them too. In a reconnect storm the update notices and warmup, which load in the background, take up to three times as long as before, because they share the four read connections with the scans. Eight connections were slower than four. A separate pool for quick reads helped these two and is not worth its upkeep yet.

**On a machine without free CPU, everything is slower.** With other work using nearly all of it, the filter lists took up to 30 seconds and dashboards up to 14. In one run with consoles opening over 40 seconds, three live dashboard reads failed after waiting 15 seconds for a read connection. Five more such runs had no failure.

**After a start.** Maintenance fills the index at once, so a person who opens the page after that does not wait for it. It scans each day once. Before, routine work at the start discarded the index up to four times, and the first readers scanned 95 to 178 days. An hourly pass no longer discards it either, unless the pass deletes request records, and that happens about once a day. The same pass then fills it again. While one write stays open for seconds, readers still scan by themselves.

## Design: identity

### People

Each person is one row in the existing `ui_preferences` table, with the key `access_person_<id>` and a JSON value. It holds the sign-in issuer and subject, the email, the display name, the role, a disabled mark, the last sign-in and the time from which sessions count. Phases 5 and 6 add the callers that belong to the person.

A caller is the fingerprint that every usage record and total already stores as `api_group_key`. A person can have several: one for each CPA key, and one for each identity at the gateway. Usage tables do not change. A person's usage is the usage of their fingerprints.

**Why not new tables.** This fork has added no migration. The rules in `.claude/rules/migrations.md` explain why the first one is costly: a number can collide with upstream's next file, and a reserved range breaks the restore of a backup. The same rules name this table as the cheapest way out. It is part of every backup, and the preferences API serves only an allowlist of keys, so these rows never reach a browser through it. The server keeps all people in memory, which is small for hundreds of them.

### Who did what

Audit events had no field for the person before phase 2. The actor goes into the event's details, where `recordAudit` already adds the client's request ID. No migration is needed. An actor is one of three kinds:

- **A person**, with their ID, role and name.
- **`management-key`**, because a shared key cannot name a person.
- **`system`**, for background jobs.

`recordAudit` is not the only writer. The actor must also travel in `PendingAuditRecord`, because configuration writes record their outcome after the request has ended. The agent and external tools record their own events, and the request's context already carries the actor to them. Scheduled backups, warmup and quota jobs record `system`. The same work started by a person names that person. A decision that the console makes by itself after it, and the event of a finished job, still record `system`.

This part comes first, because every later part needs it.

### Sign-in

- The console uses OpenID Connect with the authorization code flow, PKCE, `state` and `nonce`. `github.com/coreos/go-oidc/v3` checks the tokens. `golang.org/x/oauth2` is already a direct dependency.
- Settings are environment variables: issuer, client ID, client secret, groups claim, and the groups for each role. The redirect address comes from `OMCPA_PUBLIC_URL`. Without an issuer, the sign-in page looks as it does today.
- The management key always works and always gives Admin. A wrong OpenID Connect setting therefore cannot lock the owner out.
- Before phase 4 the session cookie named nobody, and `auth.Valid` answered only yes or no. A new cookie version carries the kind of session and the person's ID. One function returns the actor and replaces `Valid` everywhere it is called: the API, the HTML page, the agent and the dashboard cache. The old version keeps meaning management key.
- The cookie's signing secret comes from the management key. A new key therefore ends company sessions too, and company sign-in needs a configured management key. Both are true of today's sessions.
- A person whose groups match no role is refused, and the page says which groups the provider sent. With several matches, the highest role counts, in the order Admin, Operator, Auditor, User.
- A company session lasts 12 hours at most, because group changes are read only at sign-in. The server reads the person's row on each request, so disabling a person works at once. The row also stores the time from which sessions count, so an older cookie stays refused after the person is enabled again or signs in anew (D5). Signing out moves that time too, and so ends the person's sessions in every browser.
- The session cookie is `SameSite=Strict`. A browser does not send such a cookie on the redirect back from the provider. The sign-in attempt needs its own short-lived `Lax` cookie, and the callback must end on a page of the console that then loads the app.

### Roles

| Area | Admin | Operator | Auditor | User |
| --- | --- | --- | --- | --- |
| Own usage and own keys | Yes | Yes | Yes | Yes |
| Everyone's usage and cost | Yes | Yes | Read | No |
| Credentials, quota, pricing, routing | Yes | Yes, except uploads, proxies and custom headers | Read | No |
| API connections | Yes | Name, switch on and off, refresh balances | Read | No |
| Everyone's keys | Yes | Add, name, delete | Read masks | No |
| Error text of requests and credentials | Yes | Yes | No | No |
| Audit log and its export | Yes | Read | Yes | No |
| Reveal a raw client key or provider key | Yes | No | No | No |
| Request logs that hold prompts | Yes | No | No | No |
| Playground | Yes | No | No | No |
| Plugins and plugin pages | Yes | No | No | No |
| Raw configuration, backups, restore, updates | Yes | No | No | No |
| Downloads of credentials, and the CPA management key | Yes | No | No | No |
| People and roles | Yes | No | Read | No |
| Agent and external tools (MCP) | Yes | No | No | No |

An Operator does not decide where requests go. Whoever sets the address of a connection can receive everybody's prompts, and CPA can copy a caller's raw key into a custom header. A proxy or a `Host` header could also lead a stored credential to another server. An Operator can still sign in an account of their own, and requests can then run through it. The guide must say that an Operator is trusted that far.

Plugin pages are Admin only for a reason. They read the CPA management key from the browser, and that key controls everything in CPA.

The agent starts as Admin only. `capability.Principal` can already limit a caller to named actions, so a later version can open read actions to more roles. The agent has one conversation and the Playground has one history, so Admins share both.

**How the server enforces it.** `internal/api/demo_policy.go` already classifies every route, and its test fails when a route is missing. Roles use the same method: one table gives the set of roles for each method and route, and a test walks the real router. A lowest role would not do, because an Auditor may export the audit log and an Operator may not. A route that is missing from the table is Admin only. The browser hides what a role cannot use, but the server decides.

The table is a new file. A role field in `demo_policy.go` would avoid a second list, but that file belongs to upstream and has more than 260 rules, so every sync would conflict.

**Places a route table does not cover.** These three shape the design. Phase 4 worked through the full list, by its plan `docs/superpowers/plans/completed/2026-12-27-company-sign-in.md`.

- **The HTML page.** `GET /*` puts a snapshot of plugins, credential identities and quota into the page (`spa_bootstrap.go`). The snapshot must follow the role. A User gets none of these.
- **`?include_keys=true`.** The same route returns masks or raw keys (`revealKeysAllowed`). A reveal needs Admin. A raw client key would let its reader send requests as that person.
- **Preferences.** They belong to the whole install, and one route writes the theme as well as quota auto-pause and the plugin source. A few keys are for Admins only, such as the Playground's conversation and the plugin source. Operators and Admins write the others, and Auditors read them (D4). Users read only the keys that affect display. Auditors and Users write none, and their own theme choice stays in their browser.

**A shared browser.** The console mirrors the CPA management key into browser storage for plugin pages. A sign-in without the Admin role clears that copy and the stored query cache.

### Own usage

A User gets separate routes under `/api/v1/me`, for usage, requests and keys. Their handlers take the person from the session and accept no caller parameter. A User is refused on every other data route.

The other option was to add a forced filter to each existing usage route. Several of them, such as the token heatmap and the model breakdown, have no caller filter today. One forgotten filter would show a colleague's data. Separate routes remove that risk.

The page of a User reads once a minute and does not follow live updates. Hundreds of Users therefore do not use up the live connections.

### Own keys

- The server generates the key, adds it to CPA, and shows it once. It stores the fingerprint and the owner, never the key. Today the browser supplies the key, so the generation is new code in `internal/operations`.
- The owner is recorded first, and the answer waits until CPA has accepted the key. No key can then work without an owner, and the list of working keys comes from CPA, so nobody sees a key that never works. The usual configuration write answers before CPA has the change (`X-OMC-Sync` selects the other path).
- Revoking uses the fingerprint. The existing route deletes by position in the list, which could remove a colleague's key after a reorder. The server finds the position inside the write lock and refuses a key that the person does not own.
- A person can have at most 10 keys. The limit is a constant until somebody needs another number.
- Disabling or deleting a person revokes their keys, after a confirmation that lists them (E4).
- Existing keys have no owner. An Admin can assign one (E2), and past usage of that key then belongs to that person. Replacing the value of a key ends its link to the person.

### People who come through the gateway

Three parts are needed:

1. **The gateway sends the identity.** `forward_user_identity: true` on its CPA upstream adds `x-claude-gateway-user-id` and `x-claude-gateway-user-email` to each request ([documentation](https://code.claude.com/docs/en/claude-apps-gateway-config)). Lockkeep's configuration check accepts the setting today. Its guides do not mention it.
2. **A small CPA plugin reads it.** CPA ignores these headers today. A plugin with the `FrontendAuthProvider` capability can return the caller's name, and CPA writes that name into the usage record as the caller. It runs beside CPA's own keys, so other clients keep working.
3. **The console links it.** The caller's name is the email with A to Z in lower case, and an ending that nobody can guess, which the console cuts off (F5). The console computes the same fingerprint from the email of a person. It is of another kind than that of a client key, so that no email can name a key. The console stores only the fingerprint, so it cannot name a caller it has never met. Such a caller shows as its mask alone, until the person signs in or an Admin adds their email.

**The plugin must check who is speaking.** It trusts the headers only on a request that carries the gateway's own secret. That secret is set in the plugin, or from its v0.2.0 on in CPA's environment, and is not one of CPA's client keys. Otherwise anybody with a CPA key could send a colleague's email. The gateway sends it as a static header on its CPA upstream. The header's name contains `token`, so CPA shortens the value in its logs.

**The console must not store the email as a mask.** A mask keeps the first 8 and last 4 characters of a long caller name, which is most of an email. A caller from the plugin gets `plugin`, the filler and the first 4 characters of its fingerprint instead.

**The join uses the email, not the subject.** The console accepts an email only if the provider does not mark it as unverified, as the gateway does. A setting names the claim, because both sides must read the same one. Some providers, such as Microsoft Entra ID, give each application a different subject for the same person. A provider that sends no email gives only a subject, and an Admin then links that caller by hand.

**The trial, 2026-12-27.** This path works. It ran with CPA v8.1.38, the gateway of Claude Code 2.1.355, a throwaway plugin, made-up people and a fake provider.

- A request through the gateway stored the fingerprint that a separate program computed from the person's email. It did so with a streamed answer, with capitals in the email, and when the provider was down.
- A person without an email was stored under their subject.
- A forged email changed nothing, through the gateway or with a client key sent to CPA directly.
- With a wrong secret, or with the right secret and no identity, CPA answered 401 and recorded nothing.
- With the plugin off, gateway requests got 401 and client keys kept working.

It also showed what phase 6 must handle:

- **The gateway's own credential for CPA must not be a client key.** CPA checks its keys first, so such a request counts for the key and not for the person. The guide must say so.
- **CPA's logs hold the email in plain text.** With request logging off, a failed request still writes an error log with the email.
- **CPA's management API returns the plugin's secret in plain text**, in the v8 configuration and in `config.yaml`. Whoever may read the raw configuration can therefore send any email. In this console that is an Admin.
- **A token count leaves no usage record.**

The trial did not cover a real Claude Code or Claude Desktop, a real provider, a CPA with other plugins, or load. A billing plugin such as `cpa-key-billing` also acts on the caller's name, so phase 6 must test the two together.

**The two together, 2027-01-01.** The real plugin and `cpa-key-billing` 1.5.6 work side by side on CPA v8.1.43 and v8.2.0. Each request counts for the right person in both, and a quota for one person leaves the others alone. Two gaps came up. The account view of the billing plugin takes a caller's name as the key, so whoever knows an email could read that person's usage there. And a quota of the billing plugin does not hold for somebody without an email when the gateway has a second upstream. The plan `docs/superpowers/plans/completed/2027-01-01-gateway-caller-privacy.md` answers both: the name gets an ending that nobody can guess, and limits belong in the gateway.

## Design: provider terms

A new guide, `docs/operate/provider-terms.md`, names the rules that the owner of an install must check, with links and the date they were read. It covers the account sign-ins and the API keys of Anthropic, OpenAI, Google, Kimi and xAI. For every other provider it gives questions to ask.

Two rules show why it is needed:

- Anthropic does not permit third-party developers to route requests through Free, Pro, Max or Ultra credentials on behalf of their users. Customers may give their own API key to their own authorized users ([legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)).
- OpenAI's agreement for businesses does not allow several users to share one login ([services agreement](https://openai.com/policies/services-agreement/)).

The guide says that it is not legal advice. The console adds no check and no warning (O8).

## Order of work

Each phase is one pull request or a few, and each can be released alone.

| Phase | Content | Done when |
| --- | --- | --- |
| 0 | Release PR 82, which is merged | The next version is published |
| 1 | Load: L1 and L2 | The load test meets the target above |
| 2 | The actor in the audit log, and the role table with the management key as Admin | Every route is classified, and nothing changes for a small install |
| 3 | A trial of the gateway path, which is thrown away afterwards | One real request through a plugin stores the fingerprint that the console computes from the email |
| 4 | Company sign-in, with Admin, Operator and Auditor | A test provider signs in each role. A refused route answers 403. The page source holds nothing the role may not see |
| 5 | Users: own usage and own keys | A User cannot read another person's record by any route |
| 6 | The gateway plugin and its guide | One real request through the gateway shows the right person |
| 7 | The guide on provider terms, and L3 if it is needed by then | The guide is published |

Phase 1 comes first because it helps every install today, and because later phases add more people to the same connection. Phase 0 can ship with it.

Phase 3 comes early because the way people are linked rests on it, and nobody had run it.

Phases 4 to 6 make this fork differ more from upstream. The role table and the `/me` routes live in new files, which keeps the changes to shared files small.

## Risks

| Risk | Answer |
| --- | --- |
| A User sees a colleague's data | Separate routes with no caller parameter, and a test that asks for another person's record |
| The stored data becomes personal data, because it holds emails | Emails stay in the person's row, and out of this console's masks, logs and metrics. CPA's request and error logs do hold the email of a person who comes through the gateway. The guide of phase 6 must say so, and how to limit it: keep request logging off, and set a low `error-logs-max-files`, where 0 means no limit. Deleting a person removes that row and the links, and the totals stay without a name. Three traces remain: names in the audit log, which is never deleted, the encrypted raw payloads until their retention ends (7 days by default), and older backups |
| Two Admins edit a person at once | Each person is a separate row. Disabling and deleting give the same result when repeated. The first edit that needs it must name the version it read |
| An email moves to a new employee | An Admin confirms before the same email links to a new subject, also when the earlier person is disabled. After a delete there is no link left to ask about (F3) |
| One replica means a short outage on each update | It affects only the console. CPA keeps serving, and a longer queue retention keeps the usage |
