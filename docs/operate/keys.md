# Keys

Two secrets hold a deployment together. Keep both out of chat logs, screenshots and
shell history.

## The master key

`OMCPA_MASTER_KEY` encrypts credentials, captured payloads and backups inside OMC's
database. Generate it once (`openssl rand -hex 32`), back it up with `.env`, and never
change it once data exists: without it the stored data is unreadable. The
[backup runbook](../ops/sqlite-operations.md#4-omcpa_master_key-governance--disaster-prevention)
covers what a backup needs to stay restorable.

## Client keys

Clients send a client key to CPA with each request. The **Key Management** page adds,
names and deletes these keys. People who sign in with a company account can also create and
revoke [their own](company-sign-in.md#users-their-own-usage-and-keys).

CPA accepts requests without any key once its list of client keys is empty, unless a
plugin checks them. Deleting the last key on this page or through the agent, and revoking
the last key of a person, therefore puts a random key in its place, listed as "Keeps the
gateway closed". No client has this key, and new keys work beside it. You can delete it
once another key exists.

Nothing else does this. The [quickstart](../quickstart.md) starts with an empty list, and a
list can also become empty when you edit the CPA configuration, restore a backup without
keys, or delete keys in a plugin's page. CPA is then open to everybody who can reach it, and the Key
Management page shows a warning.

## Rotating the CPA management key

The CPA management key is deployment-owned: it authenticates OMC's management
clients and usage collector, signs console sessions, and authorizes remote MCP
calls. The visual configuration editor shows it read-only; OMC refuses ordinary
configuration writes or backup restores that would change it. A CPA-only write
would leave the running clients and login verifier on the old value, and an
unchanged `OMCPA_CPA_MANAGEMENT_KEY` would restore that value on the next start.

Trusted plugin pages are the native-response exception. A Plugin Host request can
reach CPA's native configuration tree, including `/v8/management/config.yaml`, so
it can change the management key without this check. Do not rotate the management
key through a plugin.

Rotate both processes from one deployment change:

1. Back up the environment file and OMC's data directory.
2. Set CPA's management key and OMC's `OMCPA_CPA_MANAGEMENT_KEY` to the same new
   value. In the full-stack Compose file, set `CPA_MANAGEMENT_KEY` once: it supplies
   both CPA's `MANAGEMENT_PASSWORD` and OMC.
3. Stop OMC first with `docker compose stop oh-my-cpa`, so it does not send the old
   key to the new CPA. Then recreate both Compose containers so they load the updated
   environment: `docker compose up -d --force-recreate cpa oh-my-cpa`. `docker compose restart`
   keeps the old container environment and is not sufficient.
4. Sign in with the new key. Sessions signed with the old key are invalid, and so are those of people with a [company account](company-sign-in.md).

For an existing CPA on separate hosts, stop OMC, update CPA's
`management.secret-key` (or `MANAGEMENT_PASSWORD`) and OMC's environment in the same
maintenance window, restart CPA, then start OMC.

### If CPA rejects the key

CPA bans a client address for 30 minutes after five rejected keys, and during a ban
it refuses the right key too. To stay under that limit, OMC holds a rejected key back
for 5 minutes, then 15, then about 3 hours at a time. Several requests rejected
together can start the long wait at once. The log names the time of the next attempt.
During a ban OMC tries every 5 minutes, so with the right key it reconnects within 5
minutes of the ban ending; usage collection can take 5 minutes more. Restarting OMC does
not shorten a ban, but restarting CPA clears it.

After correcting the key on CPA, restart OMC to try it at once. If you corrected it in
OMC's environment, recreate the container instead:
`docker compose up -d --force-recreate oh-my-cpa`. Each restart with a wrong
key uses one attempt, so five restarts in a row can still cause a ban.
