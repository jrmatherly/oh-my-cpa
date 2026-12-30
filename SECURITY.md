# Security Policy

Oh My CPA takes the security of credentials, proxy configurations, and administrative access seriously.

## Supported Versions

Only the latest commit on the `main` branch and the most recent release tag receive security patches.

| Version / Branch | Supported |
| --- | --- |
| `main` | Yes |
| Older releases | No (please upgrade to latest) |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues, discussions, or pull requests.**

If you discover a potential vulnerability in Oh My CPA, please report it through **GitHub Private Vulnerability Reporting**:

1. Navigate to the [Security tab](https://github.com/jrmatherly/oh-my-cpa/security) of the repository.
2. Click **Report a vulnerability** under "Advisories".
3. Provide a detailed report including:
   - Type of issue (e.g., SSRF, auth bypass, secret disclosure, SQL injection).
   - Clear step-by-step instructions or proof-of-concept (PoC) to reproduce.
   - Affected components, endpoints, or versions.
   - Potential impact of exploitation.

## Response Process

- **Acknowledgment**: We aim to acknowledge receipt of your report within 48 hours.
- **Triage & Assessment**: We will verify the issue and determine severity and impact.
- **Fix & Patch**: A fix will be developed, reviewed, and tested in a private branch or security advisory draft.
- **Public Disclosure**: Once patched, a public release will be published alongside security advisory release notes crediting the researcher (unless anonymity is requested).

## Security Model & Design Invariants

When evaluating potential vulnerabilities, please keep the following security boundaries in mind:

- **Single System Credential**: The only administrator login credential is the CPA Management Key (`OMCPA_CPA_MANAGEMENT_KEY`). Entering the key at login derives an HMAC-signed `HttpOnly` session cookie (`SameSite=Strict`).
- **External Agents Hold the Same Credential**: The management key is also accepted as a bearer token, only on the capability endpoints (`/api/v1/capabilities`) and the MCP endpoint (`/api/mcp`), with the login throttle applied. That caller can read and prepare operations but never approve one, submit a secret or complete OAuth: approval requires a browser session and refuses requests carrying an `Authorization` header.
- **Secret Separation**: The storage encryption key (`OMCPA_MASTER_KEY`) encrypts credentials and raw usage payloads at rest via AES-GCM. Losing it permanently prevents decryption.
- **Sanitized Projections**: Ordinary API responses use strict DTO allowlists and redact secrets (displaying only fingerprints or masks).
- **Audited Administrative Surfaces**: Operations that intentionally access or modify secrets (such as viewing raw YAML source or revealing client API keys) require active admin sessions, CSRF / same-origin validation, and are recorded to the append-only `audit_events` log.
- **The Updater Holds the Docker Socket, the Console Does Not**: In a container deployment, console updates are applied by a separate `oh-my-cpa-updater` container that mounts the Docker socket and is therefore equivalent to control of Docker on its host. It publishes no port, authenticates the console with an HMAC of `OMCPA_MASTER_KEY` or with `OMCPA_UPDATER_TOKEN`, accepts a product name (`omc` or `cpa`), the signed release manifest and an outbound route but never an image or container, replaces Oh My CPA only with the image named by an Ed25519-signed release manifest, and refuses pinned images. Reports that make it pull or run an image of the caller's choosing, or reach it without the token, are in scope; that a host administrator can remove or impersonate it is not. An updater installed with `--cpa-only` publishes a port, `127.0.0.1:8090` by default, and has its own token.
- **A Native Console Replaces Executables**: A native install holds no Docker socket. It replaces its own executable only with an archive that the signed release manifest names by SHA-256, and a local CLIProxyAPI executable with an archive checked against upstream's `checksums.txt`, which is not signed. CLIProxyAPI never receives the console's `OMCPA_*` settings. Reports that make it install anything else are in scope.
- **No Arbitrary Upstream Proxying**: Generic `/api-call` forwarding is disabled for browser traffic to prevent SSRF.

## Dependency Security Overrides

Workspace-wide overrides in `pnpm-workspace.yaml` keep transitive dependencies on
patched releases even when their parent packages still request vulnerable versions.
`pnpm-lock.yaml` records the resolved dependency graph; regenerate it with
`pnpm install` whenever an override changes. The workspace file holds the versions; this
table says why each override with a recorded advisory exists.

| Dependency | Advisory | Dependency path |
| --- | --- | --- |
| KaTeX | GHSA-238p-pmpm-9mq7 | Markdown math rendering through OpenUI |
| parse5 | GHSA-wp8c-jm64-5g84 | jsdom, the DOM the component tests render into, and `rehype-katex` outside a browser |
| semver 6 and 7 | GHSA-rfgr-cjwv-66j6 | `@babel/core` and sharp build tooling |
| sharp | GHSA-wq5f-xc86-pv6w | Wrangler / Miniflare demonstration tooling and the Next.js docs site |
| source-map-js | GHSA-68fv-2mgg-jv7q | Vite / PostCSS source-map processing |
| undici 7 | GHSA-xjj6-f33q-929c | Wrangler / Miniflare demonstration tooling |
| undici 8 | GHSA-xjj6-f33q-929c, GHSA-4qv8-2p9j-2685, GHSA-f72v-6w45-q472 | jsdom, the DOM the component tests render into |
| ws | GHSA-37g9-w4hg-h9qr | Wrangler / Miniflare demonstration tooling |
| zod | GHSA-mrhx-c7xc-m3w5 | Agent and Playground event schemas through OpenUI's `@ag-ui/core` 0.0.x |

These overrides apply to every consumer in the workspace. Remove one only after
all parent packages resolve to a patched version without it. Use
`pnpm why <package> --recursive` to inspect consumers and `pnpm audit` to inspect
the resolved graph. The KaTeX override crosses the minor version requested by its
parents, so check their mathematical rendering when changing it. The zod override
crosses the major version the same way — `@ag-ui/core@0.0.53` asks for `^3.22.4` —
so Agent and Playground event parsing is what to exercise when changing it. parse5
is held at its patched 8.x, and `hast-util-from-html` at the 2.1 release that asks for 8.x; run
`pnpm test:components` when changing either. They do not reach the console, which parses with the browser's own
`DOMParser`, or the API reference page, which ships Scalar's prebuilt bundle.

## Trusted plugin pages

Installing a plugin authorizes its same-origin page to act as the signed-in operator.
The authenticated Plugin Host intentionally exposes native v0/v8 management responses,
including provider and client secrets. A plugin page written for CPAMC expects the
management credential in browser storage, so the console mirrors the stored key into
CPAMC's own connection entry (`cli-proxy-auth`) before the frame loads. Sign-out, a
refused session check and the next sign-in withdraw it; a session that expires while no
console tab is open leaves the entry in browser storage until the console is next opened.
That entry is the only copy of the key the browser holds. An
explicit page management credential is compared with the stored key inside OMC and
never forwarded, so a wrong one cannot spend CPA's failed-attempt ban;
model-directory requests receive only the page's client Authorization. All API reads and
writes are audited without request payloads, path suffixes or queries, and are uncached.
Native config writes share serialization and encrypted pre-write backups. Both outbound
`api-call` bridges are denied. This exception does not alter ordinary DTO projections,
Agent/MCP capabilities or demo restrictions.
