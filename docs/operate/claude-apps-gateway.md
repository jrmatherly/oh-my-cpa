# Claude apps gateway

People who use Claude Code or Claude Desktop through a
[Claude apps gateway](https://code.claude.com/docs/en/claude-apps-gateway-config) reach CPA with
the gateway's credential and not with a key of their own. This guide connects the gateway to CPA
so that each request counts for the person who sent it, in the console and on their own page.

A small CPA plugin, [cpa-gateway-identity](https://github.com/jrmatherly/cpa-gateway-identity),
reads the identity that the gateway sends. The console links it to the person at their sign-in.

## What you need

- **Oh My CPA** later than v1.14.0. Update the console before you install the plugin: an older
  console [keeps a part of each email](#before-you-go-back-to-an-older-console) and cannot match the
  person.
- [**Company sign-in**](company-sign-in.md). Without it there are no people to link.
- **CPA** v8.1.29 or later on Linux (amd64 or arm64), in a build that supports plugins. CPA's
  container image does.
- **A release of the plugin**, from its
  [releases page](https://github.com/jrmatherly/cpa-gateway-identity/releases).
- **The gateway** on Claude Code v2.1.277 or later.

## Before you start

- **Choose an email claim that people cannot change themselves.** The console reads it from
  `OMCPA_OIDC_EMAIL_CLAIM`, and the gateway from `oidc.email_claim`. Both are `email` by default, and
  both must name the same claim. Somebody who can set it to a colleague's address sees that
  colleague's past requests, unless the colleague has signed in to the console since you updated it.
- **Remove each CPA plugin that you do not trust with the emails and the secret.** Every plugin in
  CPA can read the headers of a request, and both are in them. Some plugins store the caller's name.
- **Keep CPA's plugin folder on a volume.** In CPA's container it is `/CLIProxyAPI/plugins`, and the
  full Compose file of Oh My CPA mounts it. Without a volume, the plugin is gone after the next update
  of CPA, and CPA refuses every request from the gateway.
- **Check the [terms of each provider](provider-terms.md)** whose account or key will serve the
  gateway's people. An account sign-in is usually for one person.
- **Check that CPA has at least one client key**, on the **Key Management** page. Without one, CPA
  lets everybody in whenever the plugin is off.

## Set it up

You need the Admin role in the console. If your gateway already sends requests to CPA with a client
key, do steps 1 to 4 and then [change it over](#if-the-gateway-already-uses-one-of-cpas-client-keys)
in place of steps 5 and 6.

1. Make a secret. The console saves one under 32 characters too, but CPA then refuses every request
   from the gateway.

   ```bash
   openssl rand -hex 32
   ```

2. Open **Plugin Management > Settings** and turn on **Enable the plugin system**. Under **Plugin
   sources**, press **Add source**, enter this address, and save.

   ```text
   https://raw.githubusercontent.com/jrmatherly/cpa-gateway-identity/main/registry.json
   ```

3. Install **Gateway identity** from the **Plugin Store**, where it shows as **Trusted**. Console
   v1.16.0 and older call it a third-party plugin and ask you to type `gateway-identity`. If the
   plugin shows **Not registered** right after the install, refresh the page after a moment. If it
   stays, restart CPA.
4. In **Plugin Management**, press **Configure** on the plugin, enter the secret under `secret`, and
   save. The plugin is already on after the install. To keep the secret out of CPA's configuration,
   leave `secret` empty, set `GATEWAY_IDENTITY_SECRET` in CPA's environment, and restart CPA. With
   Docker, add the variable under `environment` of the `cpa` service and recreate the container: a
   restart keeps the old environment. The plugin does not see a variable from CPA's own `.env` file.
   This needs the plugin's v0.2.0 or later.
5. Give the gateway the same secret in its environment, here as `CPA_GATEWAY_TOKEN`, and add CPA as
   its first upstream. A request goes to the first upstream that has the model.

   **The `api_key` must not be one of CPA's client keys.** The gateway needs a value there, and CPA
   ignores one that it does not know. With a real client key, every request counts for that key and
   not for the person who sent it.

   ```yaml
   upstreams:
     - provider: anthropic
       base_url: http://cpa:8317
       forward_user_identity: true
       headers:
         x-gateway-token: ${CPA_GATEWAY_TOKEN}
       auth:
         api_key: not-a-cpa-client-key
   ```

6. Restart the gateway so that it reads the new environment. With Docker, recreate the container.

### Check it

Send one message through the gateway. A token count leaves no usage record. Open the request in **Request Records**, and look at **Access path**
under **Raw fields**:

| Access path | Meaning |
| --- | --- |
| `plugin:gateway-identity:gateway` | The plugin works. Let the person who sent the request sign in to the console with their company account. The request is then on their **My Usage**. If it is not, compare the email claims, or [link the identity by hand](#link-somebody-by-hand) |
| `config-inline` | The gateway's `api_key` is one of CPA's client keys, and the request counts for that key. [Change it over](#if-the-gateway-already-uses-one-of-cpas-client-keys) |
| There is no such request | CPA refused it. Check that the plugin is running, that the secret is the same on both sides and has at least 32 characters, and that `forward_user_identity` is `true`. If the gateway has a second upstream, it serves the person there after a refusal, so they may notice nothing |

From v0.2.0 on, the plugin also writes the reason for a refusal to CPA's log, in a line that
contains `gateway-identity:`. The
[plugin's README](https://github.com/jrmatherly/cpa-gateway-identity#when-requests-are-refused)
explains each line. The console shows CPA's log while CPA writes its log to a file.

### If the gateway already uses one of CPA's client keys

While the gateway sends both, the client key wins. So a wrong secret shows only after the key is gone,
unless you test it first. If both sides have the same secret, no request is refused in this order:

1. Follow steps 1 to 4 above. Requests still count for the key.
2. Give the gateway the secret, and add `forward_user_identity` and `headers` from step 5 to **CPA's
   upstream only**. Another provider would get the secret and the emails. **Leave `api_key` as it
   is**, and restart the gateway. Send a message with a model for which CPA is the first upstream: it
   works, and its access path is still `config-inline`.
3. Test the secret without the key, from a machine that reaches CPA. First run this, paste the value
   that the gateway has, and press Enter. If your terminal shows the value, clear the screen after:

   ```bash
   read -rs CPA_GATEWAY_TOKEN
   ```

   Then run this. The answer must be `200`. With `401`, the plugin is off, or the secret is wrong or
   too short: do not go on.

   ```bash
   curl -s -o /dev/null -w '%{http_code}\n' http://cpa:8317/v1/models \
     -H "x-gateway-token: $CPA_GATEWAY_TOKEN" \
     -H 'x-claude-gateway-user-email: test@example.com'
   ```

4. If only the gateway uses this client key, delete it on the **Key Management** page, and in any
   template that writes CPA's configuration. If the template then has no client key left, put a new
   random one there, or CPA lets everybody in whenever the plugin is off. If something else uses the
   key too, keep it, set the gateway's `api_key` to `not-a-cpa-client-key`, and restart the gateway.
5. Send a message again. Its access path is now `plugin:gateway-identity:gateway`, and it counts for
   the person. If it fails, or **Request Records** does not show it, go back at once. Then compare the
   secret in the gateway's environment with the plugin's, because step 3 does not test what the
   gateway itself sends.

To go back, add the deleted key again with the same value, on the **Key Management** page and in the
template. Requests then count for the key at once. If you changed `api_key` instead, put the client
key back there and restart the gateway. Go back **before** you take the two settings out of the
gateway or turn the plugin off. Otherwise CPA refuses every request from the gateway.

## Who sees what

The link is made when somebody signs in to the console, and it covers their past requests too.
Somebody who was already signed in when you updated the console is linked at their next sign-in.
Somebody who uses the gateway and never signs in to the console is never linked.

| Role | Gateway requests |
| --- | --- |
| Everybody with a company account | Their own, on **My Usage**, with "Claude apps gateway" in the key column |
| Admin, Auditor | Everybody's, with the person's name |
| Operator | Everybody's, with a mask such as `plugin••••••••1a2b` in place of the name |

The mask hides the name and usually tells two people apart. Do not rely on it to keep a person secret
from an Operator. A caller that nobody is linked to shows as the mask for every role.

The names are also in the exports that an Admin or an Auditor makes: the CSV file of **Insights**,
the export of requests, and the copied log of one request. The receipt image of the Dashboard
names no person unless **Show people's names** is on, and that switch is off each time the receipt
opens. The agent and
external tools get the mask. An agent that reads the audit trail can still find names there.

A new display name can take 30 minutes to appear on the usage pages.

## Link somebody by hand

An Admin links an identity on the **People** page with **Link gateway identity**. The person must
have signed in to the console before, have a role, and not be disabled. The page has this button and
the number of gateway identities only while the kept request records hold at least one gateway request,
so send one first. You need a link by hand in these cases:

- Your provider sends the gateway no email. Enter `subject:` and the ID that the provider gives the
  gateway, for example `subject:00u1a2b3c4`. The ID is the `sub` field of the person's
  `session.mint` event in the gateway's
  [audit log](https://code.claude.com/docs/en/claude-apps-gateway-deploy#logs).
- Somebody got a new email and never signs in with the old one again. Enter the old email. If they
  signed in with the old one after you updated the console, both are linked already.

The person then sees all past requests of that identity.

### An email moves to somebody else

An identity belongs to one person. When somebody signs in with an email that is linked to a
colleague, the console changes nothing, and the People page shows **Email linked to** that
colleague. Until an Admin presses **Move identity**, the new holder's gateway requests count for
the earlier one. All past requests go with a move, and the earlier holder no longer sees them.

- **The earlier holder left:** disable them and do not delete them. After a delete, the next person
  who signs in with the email gets the past requests without a question. Once the earlier holder is
  disabled, decide whether the new holder may see those requests. If so, press **Move identity**. If
  not, leave the link: the new holder's gateway requests then count for the disabled person, and the new
  holder does not see them. You cannot give the new holder only their own.
- **The earlier holder is still here under a new email:** let the new holder sign in to the console
  first, then move the identity **before** they use the gateway. Until you move it, the new holder's
  requests show on the earlier holder's page.

After a restore of the console's database, check the identities that you moved. The links are as
they were when the backup was made.

## When somebody leaves

**Disabling a person in the console does not end their use of the gateway.** Disabling ends only their
sessions in the console and their client keys. Disable them at your sign-in provider and revoke their
refresh token there. Their gateway session then ends within the gateway's
[`session.ttl_hours`](https://code.claude.com/docs/en/claude-apps-gateway-config#session).

## Limit what people spend

Set limits in the gateway, with its own
[spend limits](https://code.claude.com/docs/en/claude-apps-gateway-spend-limits). They need an
`admin:` block in the gateway's configuration. Set a default for the whole organization first. The
default applies to each person and is not a shared budget. It holds from the first request, also for
somebody without an email.

- A limit for a group or a person replaces the default only for the same period. A weekly limit
  does not lift a monthly default.
- Limits cap estimated dollars for a day, a week or a month. Requests that one person sends at the
  same moment can together go over a limit.
- While the gateway cannot reach its database, it lets requests through, unless you set
  `enforcement.fail_closed_on_error`.

### Beside cpa-key-billing

The billing plugin `cpa-key-billing` counts each person too, but its quotas are weaker for them. It
knows somebody only after their first request. When a quota is used up, CPA answers 429. The gateway
passes that on to somebody with an email, and tries its next upstream for somebody without one.

- **Prices:** by default it refuses a model without a price, and the person sees only "all upstreams
  failed". If the gateway has a second upstream, the person is served there, and CPA counts nothing.
  It loads prices from models.dev, so CPA must reach that site. Set a price by hand for a model that
  is not there. Send one request to each model before people use the gateway.
- **Logs:** when it refuses a request, CPA writes an error log with the person's full email. Its own
  database holds no full email.
- **Its own usage page** does not open with a gateway identity. My Usage is the page for that.

## What is stored where

- **The console** stores a fingerprint of each identity. For everybody who signs in, its database
  also holds the email in plain text ([who sees it](company-sign-in.md#stored-data)). The encrypted
  copy of each raw usage record holds the email too, and is kept for 7 days by default
  ([`OMCPA_USAGE_INBOX_RETENTION_DAYS`](../reference/environment.md)).
- **CPA's request and error logs hold the email in plain text.** On the console's
  **Gateway Configuration** page, which holds CPA's settings, keep **Request logging** off and set **Error log max files** to a low number. 0 means no limit. CPA
  writes an error log for a failed request even while request logging is off.
- **CPA's configuration holds the secret in plain text**, unless you set it in CPA's environment.
  Whoever can read it can send a request in anybody's name. In the console, only an Admin can read
  CPA's configuration. Every plugin in CPA can read its environment.

### Change the secret

Change it in the plugin and in the gateway's environment, then restart the gateway. If the plugin
reads it from CPA's environment, change it there and restart CPA too. With Docker, recreate both
containers. Until both have the new one, CPA refuses the gateway's requests. The console still counts
each person as one. Sessions and prompt caches in CPA start again once. `cpa-key-billing` knows
everybody as somebody new, without their plan and the quota they had used.

After a leak, also delete the old records in `cpa-key-billing`. Whoever has the old secret and knows
an email can still read that person's earlier usage there.

## Before you go back to an older console

Turn the plugin off before you go back to v1.14.0 or older. While it is off, CPA refuses every request
from the gateway. With the plugin on, an older console stores the first 8 characters of each email as
the mask, and it cannot link the request to the person. Both stay that way after the next update, and
a link by hand does not change them.
