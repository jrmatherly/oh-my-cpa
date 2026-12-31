/**
 * An OpenID Connect provider with one button for each person, for the browser suite and for trying
 * company sign-in by hand. Run by itself it prints the settings the console needs:
 *
 *   node scripts/dev/fake-oidc.mjs [port] [console address]
 *
 * It answers on `localhost` while the console is opened on `127.0.0.1`, which makes them two sites
 * for a browser, as a real provider is.
 */
import { createHash, generateKeyPairSync, randomUUID, sign } from 'node:crypto';
import http from 'node:http';

import { isEntryPoint } from '../build/is-entry-point.mjs';

export const FAKE_OIDC_CLIENT = { id: 'omc-acceptance', secret: 'fake-oidc-client-secret' };

export const FAKE_OIDC_PEOPLE = {
  admin: { name: 'Acceptance admin', groups: ['everyone', 'omc-admins'] },
  operator: { name: 'Acceptance operator', groups: ['everyone', 'omc-operators'] },
  auditor: { name: 'Acceptance auditor', groups: ['omc-auditors'] },
  user: { name: 'Acceptance user', groups: ['everyone', 'omc-users'] },
  nobody: { name: 'Acceptance nobody', groups: ['everyone', 'sales'] },
};

/** The console's settings for this provider. */
export function fakeOidcEnvironment(issuer) {
  return {
    OMCPA_OIDC_ISSUER: issuer,
    OMCPA_OIDC_CLIENT_ID: FAKE_OIDC_CLIENT.id,
    OMCPA_OIDC_CLIENT_SECRET: FAKE_OIDC_CLIENT.secret,
    OMCPA_OIDC_ADMIN_GROUPS: 'omc-admins',
    OMCPA_OIDC_OPERATOR_GROUPS: 'omc-operators',
    OMCPA_OIDC_AUDITOR_GROUPS: 'omc-auditors',
    OMCPA_OIDC_USER_GROUPS: 'omc-users',
  };
}

const encode = (value) => Buffer.from(typeof value === 'string' ? value : JSON.stringify(value)).toString('base64url');

export function createFakeOidcServer() {
  const { publicKey, privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048 });
  const codes = new Map();
  const server = http.createServer(async (request, response) => {
    const issuer = `http://localhost:${server.address().port}`;
    const url = new URL(request.url, issuer);
    const reply = (status, body, type = 'application/json') => {
      response.writeHead(status, { 'Content-Type': type, 'Cache-Control': 'no-store' });
      response.end(type === 'application/json' ? JSON.stringify(body) : body);
    };
    if (url.pathname === '/.well-known/openid-configuration') {
      return reply(200, {
        issuer,
        authorization_endpoint: `${issuer}/authorize`,
        token_endpoint: `${issuer}/token`,
        jwks_uri: `${issuer}/keys`,
        id_token_signing_alg_values_supported: ['RS256'],
      });
    }
    if (url.pathname === '/keys') return reply(200, { keys: [{ ...publicKey.export({ format: 'jwk' }), kid: 'fake', use: 'sig', alg: 'RS256' }] });
    if (url.pathname === '/authorize') {
      const buttons = Object.entries(FAKE_OIDC_PEOPLE).map(([id, { name }]) => {
        const code = randomUUID();
        codes.set(code, { person: id, query: url.searchParams });
        const back = new URL(url.searchParams.get('redirect_uri'));
        back.search = new URLSearchParams({ code, state: url.searchParams.get('state') }).toString();
        return `<p><a data-person="${id}" href="${back.href.replaceAll('&', '&amp;')}">${name}</a></p>`;
      });
      return reply(200, `<!doctype html><link rel="icon" href="data:,"><title>Fake provider</title><h1>Sign in as</h1>${buttons.join('')}`, 'text/html; charset=utf-8');
    }
    if (url.pathname === '/token' && request.method === 'POST') {
      let body = '';
      for await (const chunk of request) body += chunk;
      const form = new URLSearchParams(body);
      const grant = codes.get(form.get('code'));
      codes.delete(form.get('code'));
      const isClient = request.headers.authorization === `Basic ${Buffer.from(`${FAKE_OIDC_CLIENT.id}:${FAKE_OIDC_CLIENT.secret}`).toString('base64')}`;
      const challenge = createHash('sha256').update(form.get('code_verifier') ?? '').digest('base64url');
      if (!grant || !isClient || grant.query.get('code_challenge') !== challenge || grant.query.get('redirect_uri') !== form.get('redirect_uri')) {
        return reply(400, { error: 'invalid_grant' });
      }
      const { name, groups } = FAKE_OIDC_PEOPLE[grant.person];
      const now = Math.floor(Date.now() / 1000);
      const unsigned = `${encode({ alg: 'RS256', kid: 'fake' })}.${encode({
        iss: issuer, aud: FAKE_OIDC_CLIENT.id, sub: grant.person, iat: now, exp: now + 300, nonce: grant.query.get('nonce'),
        name, email: `${grant.person}@example.test`, email_verified: true, groups,
      })}`;
      return reply(200, { access_token: randomUUID(), token_type: 'Bearer', id_token: `${unsigned}.${sign('sha256', Buffer.from(unsigned), privateKey).toString('base64url')}` });
    }
    return reply(404, { error: 'not_found' });
  });
  return server;
}

if (isEntryPoint(import.meta.url)) {
  const [port = '5557', consoleURL = 'http://127.0.0.1:8080'] = process.argv.slice(2);
  createFakeOidcServer().listen(Number(port), 'localhost', () => {
    const settings = { OMCPA_PUBLIC_URL: consoleURL, ...fakeOidcEnvironment(`http://localhost:${port}`) };
    console.log(Object.entries(settings).map(([key, value]) => `${key}=${value}`).join('\n'));
  });
}
