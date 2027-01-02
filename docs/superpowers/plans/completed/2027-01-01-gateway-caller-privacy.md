# Private Gateway Callers and Limits That Hold Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Knowing a person's email opens nothing in CPA or its plugins, and the plugin's guide names limits that hold for everybody who uses the gateway.

**Architecture:** The plugin adds an ending to each caller's name that only a holder of the gateway's secret can compute. The billing plugin keeps treating the name as a key, and now it is one. The console cuts the ending off before it computes the fingerprint, so it needs no secret. Limits, prices and plans need no code: the gateway has its own spend limits, and the guide says how to use them.

**Tech Stack:** Go, standard library only (`crypto/hmac`, `crypto/sha256`).

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, section "People who come through the gateway". The phase plan is `docs/superpowers/plans/completed/2026-12-31-gateway-plugin.md`.

**Where:** one branch, `fix/private-caller-name`, and one pull request in `jrmatherly/cpa-gateway-identity`. The console's half is not built yet. It is in Task 4 of the phase plan and cannot share a pull request with another repository.

**Status:** the owner settled the design (F5) on 2027-01-01, after tests and a review that attacked it. Both tasks are done and merged as [pull request 1](https://github.com/jrmatherly/cpa-gateway-identity/pull/1) of the plugin's repository the same day. The console's half and the install are done too. Only the default spend limit is left, under "After the merge".

## What was found, and what answers it

Measured on 2027-01-01 with CPA v8.1.43, `cpa-key-billing` 1.5.6 (the newest) and the gateway of Claude Code 2.1.358. The scripts are in `private/gateway-plugin-fix/`, which git ignores.

| Finding | Cause | Answer | Evidence |
| --- | --- | --- | --- |
| Whoever knows an email reads that person's usage in the billing plugin. Where `allow_api_key_quota_reset` is on, they can also reset the quota of a provider account | It takes the caller's name as a key | The ending (Task 1) | `name.sh`: the email and `subject:<id>` open nothing, and the full name opens no model request. The console files all four callers under the same fingerprints as before |
| A quota does not hold for somebody without an email when the gateway has a second upstream | The gateway passes a 429 on only with an email. Its documentation says so | The gateway's own spend limits (Task 2). It checks them before it chooses an upstream, by the person's ID | `limits.sh`: with and without an email, 429 and no upstream is asked |
| Nobody has a limit by default, and a plan needs a first request | The billing plugin knows a caller only after a request | The same spend limits. A default for the organization holds from the first request | `limits.sh`: a default set before anybody came stops a person's second request, and somebody with a cap of 0 is refused on their first request ever |
| People see "all upstreams failed" when a model has no price | **Mostly the test itself**, which had no internet. The billing plugin loads prices from models.dev by itself | The guide says what is left: CPA must reach models.dev, and a model that it does not list needs a price by hand (Task 2) | `prices.sh`: five current Claude models had a price on their first request, and a made-up model had none |
| People look alike on the billing page | It shows the first 6 and last 4 characters | The ending (Task 1) differs for each person | `person.0` to `person.2` show as `person…a12d`, `person…93cb` and `person…6480` |

**The ending helps in one more place.** For some requests CPA sends the provider an ID that it computes from the caller's name alone (`codex_executor_request.go:282` in v8.2.0). With a bare email, somebody who sees the ID can test a guess. With the ending they cannot. `leaves.sh` shows that neither the email, the person's ID nor the ending itself reaches a Claude or OpenAI-compatible provider or comes back to the client. It does not run the Codex path.

**Considered and dropped:**

- **Blocking `/v0/resource/plugins/cpa-key-billing/` in the proxy.** Each install must remember it, whoever reaches CPA without the proxy gets around it, and holders of a client key lose their own view.
- **A name without the email**, such as the keyed hash alone. The console would need the secret to know whose it is, and after a change also each earlier one.
- **The `Metadata` of CPA's answer to a plugin** as the place for the email. CPA does not put it in the usage record.
- **A random name for each person.** The plugin would have to store it, and the console to ask for it.
- **A space in the name.** The billing plugin takes one word as a key, so it would refuse the name today. That rests on one line of somebody else's code, and a guessed email could still be confirmed.
- **A second secret for the names.** The console needs none, and the gateway's secret is enough. The price, measured with `secret.sh`: after a change of the secret, the billing plugin knows each person as somebody new, without their plan and used quota. The console still counts one person. CPA also starts their sessions and prompt caches again once, which follows from the new name and was not measured.
- **A plugin that refuses people without an email.** The gateway tries the next upstream after a 401 and a 403 too.
- **A change in the billing plugin.** It is not ours, and for client keys it is right.

**What stays open:** every plugin in CPA can read the headers of a request, and with them the secret and the email (`adapters_interceptors.go:173`). Plugins that record usage get the full name. An operator must trust each plugin with that. The billing plugin keeps the rows of earlier names, so after a leak of the secret its old usage stays readable to whoever has the old one, until its records are deleted. `leak.sh` shows it on v8.2.0, and the README says what to do.

The gateway checks a cap before a request and counts after it. Eight requests at once by one person all passed, and the next one was refused. Without its database the gateway lets requests through, unless `enforcement.fail_closed_on_error` is set.

## Global Constraints

- The name is `<person>#<32 lower-case hex digits>`. `<person>` is the email with A to Z in lower case, or `subject:` and the ID, as today.
- The digits are the first 16 bytes of HMAC-SHA256 with the plugin's secret as the key and `caller`, a zero byte and `<person>` as the message.
- Each accepted request gets the ending. There is no setting to turn it off.
- The plugin refuses a secret under 32 characters with a 401 that says so, and only to somebody who sends that secret. It still registers, because CPA without an access provider and without a client key lets everybody in.
- No new dependency. The plugin logs neither the secret nor a name.
- The repository is public: made-up people and secrets, and no host name of an install.
- Commit, push, open the pull request, merge and tag only when the owner says so.

## Review Focus

1. An email that holds a `#` itself. The console cuts at the last one. Task 1 tests it here, and Task 4 of the phase plan in the console.
2. The secret changes. The same person gets another name, and the console must still count both as one. Task 1 tests the first half, and Task 4 of the phase plan the second.
3. A weak secret. Somebody with the billing plugin's database can try about two million secrets a second against a known email, and the secret also lets its holder name anybody. Task 1 refuses a short one.
4. A console of v1.14.0 or older. It cannot match the person. The README asks for a version whose release notes name the Claude apps gateway (Task 2).
5. A plugin build without the ending, such as a local one from before this plan, runs beside the billing plugin. Its rows stay open to the bare email. Nobody has such a build but the owner, and none was released. Do not install one.

---

### Task 1: The caller's name

**Files:**
- Modify: `decide.go`, `README.md` (section "What it does")
- Test: `decide_test.go`, `main_test.go`

**Interfaces:**
- Produces: `func callerName(secret, person string) string` and `const minSecretLength = 32`

- [x] **Step 1: Write the failing tests.**

```go
func TestCallerName(t *testing.T) {
	const jane = "jane@example.com"
	if got, want := callerName("s", jane), "jane@example.com#d85ac63819c9e373b1da617cccc6a402"; got != want {
		t.Errorf("callerName = %q, want %q", got, want)
	}
	if callerName("s", jane) == callerName("t", jane) {
		t.Error("two secrets give one name")
	}
	if name := callerName("s", "a#b@example.com"); name[:strings.LastIndexByte(name, '#')] != "a#b@example.com" {
		t.Errorf("the person cannot be read from %q", name)
	}
}
```

In `TestDecide`, the secret `s` becomes `0123456789abcdef0123456789abcdef` wherever a row has it, as the setting or as the token. Each accepted row keeps its person, and the test expects `callerName(c.secret, person)` as the `Principal`. Two rows are new. With a setting and a token of 31 characters and an email, the answer is refused with 401 and `the plugin's secret is shorter than 32 characters`. With that setting and another token, it is declined. In `TestHandleMethod`, the secret becomes one of 32 characters too, and `accepted` becomes a variable with its `callerName` as the `Principal`. `decide_test.go` needs the import of `strings`.

- [x] **Step 2: Run** `go test ./...`. Expected: it does not compile, `undefined: callerName`.
- [x] **Step 3: Implement `callerName`** in `decide.go`, and run the tests again. Expected: `TestCallerName` passes, and `TestDecide` and `TestHandleMethod` fail, because `decide` still gives the bare name. Then use it for both accepted answers of `decide`, and add the check of the length after the comparison of the secret. The comment of `callerName` gives the reason: another plugin may take a caller's name as a key, so an email alone must not be one.
- [x] **Step 4: Run** `go test -race ./...`, `go vet ./...` and `gofmt -l .`. Expected: pass, and no file listed.
- [x] **Step 5: Change the README.** After the numbered list in "What it does":

```markdown
The plugin then adds `#` and 32 hex digits, which it computes from the name and your
secret. Other plugins may accept a caller's name as a key: `cpa-key-billing` shows
somebody's usage to whoever sends it and, where `allow_api_key_quota_reset` is on,
lets them reset the quota of a provider account. With the ending, knowing an email is
not enough. Oh My CPA cuts the ending off again and needs no secret for that.

When you change the secret, each person gets a new ending. Oh My CPA still counts
them as one person. `cpa-key-billing` does not: it starts again without their plan
and without the quota they had used. Sessions and prompt caches in CPA start again
once.

If the secret leaked, change it and also delete the old records in `cpa-key-billing`.
Whoever has the old secret and knows an email can still read that person's earlier
usage there.

Nobody can open their own page in `cpa-key-billing` through the gateway, because
nobody is told their full name. Oh My CPA shows people their own usage.
```

- [x] **Step 6: Commit** when approved: `fix: make a caller's name impossible to guess`

### Task 2: The guide to limits and prices, and the proof

**Files:**
- Modify: `README.md` (new section "Limits, and `cpa-key-billing`" after "The setting", and the sections "The setting" and "What it trusts"), `main.go` (the description of the setting), `.github/workflows/check.yml` (the newest CPA)

- [x] **Step 1: Write the section.**

```markdown
## Limits, and `cpa-key-billing`

**Limit people in the gateway, not in `cpa-key-billing`.** The gateway has its own
[spend limits](https://code.claude.com/docs/en/claude-apps-gateway-spend-limits).
Set a default for the whole organization first. It is a limit for each person and not
a shared budget. A limit for a group or for one person replaces it only for the same
period: a weekly limit does not lift a monthly default. The default holds from the
first request, also for somebody whose sign-in provider sends no email, and the gateway
does not try another upstream after it. A limit caps the estimated cost in dollars for
a day, a week or a month. Requests that somebody sends at the same moment can
together go over it. Without its database the gateway lets requests through, unless
you set `enforcement.fail_closed_on_error`.

A plan in `cpa-key-billing` is weaker for people who come through the gateway. You
can give one only after the first request. When it is used up and the gateway has a
second upstream, somebody without an email is served there.

**Prices.** With `allow_unpriced_models: false`, which is the default, a model
without a price is refused, and the person sees only "all upstreams failed". With a
second upstream they are served there, and CPA counts nothing.
`cpa-key-billing` loads prices from models.dev by itself, so CPA must be able to
reach it. Set a price by hand for a model that models.dev does not list. Send one
request to each model of your gateway before people use it.
```

In "The setting", add that the secret comes from `openssl rand -hex 32`, that the plugin refuses one under 32 characters, and what that looks like. Ask for a version of Oh My CPA whose release notes name the Claude apps gateway, because an older one stores the first 8 characters of the email and cannot match the person. The description of the setting in `main.go` names the 32 characters too.

In "What it trusts", replace "Give it to your gateway and CPA alone." with: "Give it to your gateway and CPA alone. Every other plugin in CPA can read the headers of a request, and so this secret and the email. Install only plugins that you trust with both." A new point after it says that CPA's operators can read the secret in its configuration, and the email in its logs.

- [x] **Step 2: Build and load-test.** Run `./build.sh 0.1.0`, and `./loadtest.sh` with the amd64 file on v8.1.29 and the arm64 file on v8.1.43 and v8.2.0. Expected: 6, 8 and 8 checks pass.
- [x] **Step 3: Repeat the two proofs with the built file**, in `private/gateway-plugin-fix/` of oh-my-cpa: `PLUGIN_ZIP=<the arm64 zip> bash run.sh up`, `bash name.sh`, `bash limits.sh`, `bash step4.sh`, `bash secret.sh`, `bash leaves.sh`, `bash short.sh` and `bash run.sh down`. Expected: "all as expected" each time. `leaves.sh` first wipes the billing data, because `secret.sh` leaves a used-up plan behind. Then `bash prices.sh`, which needs the internet and not the stack. Expected: `has a price` for the five Claude models and `no price` for `made-up-model`. `step4.sh` sends 50 streams as 10 people. The console there is built with the prototype of Task 4 (`decode.go`), which does not check that the ending is hex. Task 4 does.
- [x] **Step 4: Commit** when approved: `docs: say where limits hold and how models get a price`
- [x] **Step 5: Push and open the pull request** when approved: `fix: keep a caller's usage private from whoever knows the email`. Its text names the five findings and the answer to each.
- [x] **Step 6: Merge** when approved and its checks have passed. Create no tag: the first release belongs to Task 9 of the phase plan.

## After the merge

- Task 4 of the phase plan builds the console's half, before or after this pull request. No release of the plugin comes before a release of the console that has it, and that release's note must name the Claude apps gateway, because the README sends people there.
- On the owner's install: Task 9, Step 2 of the phase plan has the default spend limit and the request to each model.
