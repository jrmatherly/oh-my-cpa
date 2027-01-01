# Company sign-in

People can sign in to the console with their company account, over OpenID Connect. Their
groups at the provider decide their role. The CPA management key keeps working beside it and
always gives the Admin role, so a wrong setting here cannot lock you out.

Company sign-in is off until you set an issuer.

## Set it up

1. Register the console at your provider as a confidential web application that uses the
   authorization code flow. Its redirect address is the scheme and host of `OMCPA_PUBLIC_URL`,
   then `OMCPA_BASE_PATH` if you set one, then `/api/auth/oidc/callback`. For example:
   `https://omc.example.com/api/auth/oidc/callback`.
2. Make the provider put the person's groups into the **ID token**. The console does not ask
   the user-info endpoint. See [Providers](#providers).
3. Set these variables and restart the console. The full list with defaults is in
   [Environment variables](../reference/environment.md#company-sign-in).

   ```ini
   OMCPA_PUBLIC_URL=https://omc.example.com
   OMCPA_OIDC_ISSUER=https://id.example.com
   OMCPA_OIDC_CLIENT_ID=oh-my-cpa
   OMCPA_OIDC_CLIENT_SECRET=...
   OMCPA_OIDC_ADMIN_GROUPS=omc-admins
   OMCPA_OIDC_OPERATOR_GROUPS=omc-operators
   OMCPA_OIDC_AUDITOR_GROUPS=omc-auditors
   OMCPA_OIDC_USER_GROUPS=omc-users
   ```

Copy the issuer exactly as the provider writes it, with or without a slash at its end. When a
setting is missing or malformed, the console starts without company sign-in and its log names the
variable. A value that only the provider can check, such as a wrong client secret, fails at the
first sign-in, and the log names the step that failed.

Everybody signs in at `OMCPA_PUBLIC_URL`, even when they opened the console at another address.
If that address starts with `https://`, a sign-in over plain `http://` stops working, also with
the management key.

The console reaches the provider through its [network proxy](../operations.md#external-requests).
A provider in your internal network may need an exception there.

## What each role may do

Somebody with groups for several roles gets the highest one. Somebody without any is refused,
and the page lists up to 20 of the groups that the provider sent.

| | Admin | Operator | Auditor |
| --- | --- | --- | --- |
| Usage, cost, quota, pricing and routing | Change | Change | Read |
| Credentials | Everything | Sign in, switch, name, refresh, delete and edit, but not the proxy or the headers | Read |
| API connections | Everything | Name, switch, refresh balances | Read |
| Client keys | Everything, with the raw key | Add, name, delete | Read masks |
| Error text of requests and credentials | Yes | Yes | No, only the status |
| Audit trail | Read and export | Read | Read and export |
| People | Disable, delete, revoke their keys, and link or move gateway identities | No | Read |
| Console Settings, which apply to the whole install | Everything | All but updates, plugins, network and data retention | No |
| Agent, Playground, logs, plugins, Gateway Configuration, backups, updates, joining the usage ranking | Yes | No | No |

A fourth role, **User**, sees nothing in this table. Users have one page, described
[below](#users-their-own-usage-and-keys).

An Operator is trusted with accounts: they can sign in an account of their own, and requests can
then run through it.

## Users: their own usage and keys

Somebody whose only role is User gets one page, **My Usage**. The other roles have the same page
in their navigation when they sign in with a company account. It shows the person's own usage, requests and client keys, and nothing of
anybody else. The page reads again once a minute.

- **Usage** covers the last 24 hours, 7 days or 30 days. The cost is an estimate from list
  prices and not a bill. Only the newest 200 keys that a person ever had count. Identities at the
  Claude apps gateway always count, and they take places among the 200.
- **Keys:** a person creates and revokes their own. They can create one while fewer than 10 of
  their keys work, and keys that an Admin assigned count too. A new key is shown once. The console keeps its fingerprint. The key itself is in CPA's configuration, and so in
  the encrypted copies of it that the console makes before each change.
- **Requests through the Claude apps gateway** appear there too, with "Claude apps gateway" in
  the key column, once you have [connected the gateway](claude-apps-gateway.md). The console links them by
  the person's email at each sign-in.

A key of a person is for that person's own tools. For a server or a shared service, let an
Operator add a key on the Key Management page. That key has no owner, so it keeps working when
somebody leaves. An Admin can give a key without an owner to a person there. The person then
sees all past requests of that key.

### When somebody leaves

**Make "disable the person on the People page" a step of how your company handles somebody who
leaves.** Disabling ends their sessions and revokes their keys. Then check that the People page lists
no working key of theirs: while CPA cannot be reached, their keys keep working, and the page has a
**Revoke keys** button for later. The console asks the provider
only at a sign-in, so somebody who loses their groups or their account there keeps working keys
until an Admin disables them. The People page warns about the working keys of somebody without a
role, and of somebody who has not signed in for 90 days.

**Disabling does not end somebody's use of the Claude apps gateway.** End that
[at your sign-in provider](claude-apps-gateway.md#when-somebody-leaves). If their email may be used
again, disable them and do not delete them.

CPA refuses a revoked key from the next request on, also on an open WebSocket. An answer that is
already on its way finishes.

### After a restore or a downgrade

- A backup of the **CPA configuration** brings back the keys it holds. The People page shows
  those of a disabled person. Those of a deleted person come back without an owner, so look for
  them on the Key Management page.
- A backup of the **console's database** brings back who owned which key at that time. A key that
  was created later still works and has no owner.
- After going back to v1.13.1 or older, a person loses the ownership of their keys as soon as they sign
  in or out, or an Admin disables or enables them. The keys keep working.
- Before you go back to v1.14.0 or older, turn off the plugin for the Claude apps gateway
  ([why](claude-apps-gateway.md#before-you-go-back-to-an-older-console)).

## Sessions

- A company session lasts 12 hours at most. The console reads groups only at sign-in, so a
  change of groups counts from the next one. There is no limit on inactivity.
- Changing the issuer, the client ID, the groups claim or the groups of a role in the console's
  settings refuses every company session from the restart on. A new client secret does not.
  Putting the old settings back lets a session that is younger than 12 hours work again.
- **Disabling a person** on the People page counts at once for new requests. A live connection
  that is already open ends at its next event, or within 5 minutes. One exception: an Agent or
  Playground run that an Admin started goes on until it finishes, and a page that already shows
  it keeps receiving its answer.
- **Signing out** ends the person's sessions in every browser. So does disabling and enabling
  them again.
- Changing the CPA management key ends every company session. Turning company sign-in off
  refuses them while it is off: one that is younger than 12 hours works again if you turn it back
  on with the same settings. To end somebody's sessions for good, disable them before you turn it
  off, because the People page is hidden while it is off.
- After a change of role, a tab that is already open shows the old controls until it is
  reloaded. The server uses the new role at once.

**On a shared computer, sign out at the provider too.** The console does not end the provider's
own session. While that is open, the button can sign the same person in again without asking.

## Stored data

The console stores the provider's address, the account's ID there, the name, the email, the role
and the time of the last sign-in. For each client key of the person it stores a fingerprint,
its name and the time from which the key was theirs, also after the key is revoked. For each identity of the person at the
Claude apps gateway it stores a fingerprint and the time of the link. It does not store groups or
tokens. The keys themselves are only in the encrypted copies of the CPA configuration.

The full email appears on the People page. For a person without a name, Admins and Auditors also see it on the
Key Management page as the owner of a key, and in a masked form on the usage pages. Requests through the gateway [leave the email in more places](claude-apps-gateway.md#what-is-stored-where).

Disabling or deleting a person revokes their client keys for good. Deleting also removes
the person and the record of which keys and gateway identities were theirs. The names of the keys and the usage of those keys
stay, and the audit trail keeps the person's name on past entries. Older backups still contain the
person. Restoring one also restores its people, so somebody you disabled since then is enabled again.

A deleted person can sign in again while one of their groups has a role. Disable them to keep them out.

## Providers

| Provider | What to know |
| --- | --- |
| Authelia | Since 4.39, the ID token holds no groups by default. Add a claims policy that puts `groups` into the ID token, and request the `groups` scope |
| authentik | The issuer ends with a slash. The provider needs a signing key, because the console refuses tokens signed with the client secret |
| Dex, Pocket ID | Add `groups` to `OMCPA_OIDC_SCOPES` |
| Google Workspace | Google sends no groups. Put a provider in between that adds them, such as Dex or Keycloak |
| Keycloak | Add a Group Membership mapper with "Add to ID token" on. With "Full group path" on, a group is named `/omc-admins` |
| Microsoft Entra ID | Use the issuer of your tenant, `https://login.microsoftonline.com/<tenant>/v2.0`. Entra sends object IDs of groups, not names, and none above 200 groups. Limit the claim to the groups assigned to the application, or use app roles with `OMCPA_OIDC_GROUPS_CLAIM=roles` |
| Okta | Request the `groups` scope, and filter the groups claim to the groups of this console |
