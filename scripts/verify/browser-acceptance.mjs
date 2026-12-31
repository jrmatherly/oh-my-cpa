#!/usr/bin/env node
import { guardBrowserContext } from '../acceptance/browser-guard.mjs';
import { launchBrowser, closeBrowser, stopProcess, closeServer, withinBudget } from '../acceptance/lifecycle.mjs';
// Deterministic browser acceptance against an isolated fake CPA by default.
// Set OMCPA_LIVE_CPA=1 to run the separately maintained live-system smoke.

import { isolatedAppEnvironment } from '../acceptance/environment.mjs';
import { execFile, execFileSync, spawn } from 'node:child_process';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout as delay } from 'node:timers/promises';
import { chromium } from 'playwright-core';
import {
  createFakeCpaServer,
  FAKE_ACCOUNT_SECRET,
  FAKE_CLIENT_SECRET,
  FAKE_CPA_MANAGEMENT_KEY,
  FAKE_PROVIDER_SECRET,
  FAKE_SECOND_PROVIDER_SECRET,
  FAKE_INSTALLED_PLUGIN_LOGO_URL,
  FAKE_UNINSTALLED_PLUGIN_LOGO_URL,
} from '../dev/fake-cpa.mjs';
import { createChecker, measureStable } from '../acceptance/harness.mjs';
import { controlsFor, roleRoutes, runRoleAcceptance, runUserAcceptance } from '../acceptance/roles.mjs';
import { runRequestListAcceptance } from '../acceptance/request-list.mjs';
import { runApiConnectionsAcceptance } from '../acceptance/api-connections.mjs';
import { runMcpAcceptance } from '../acceptance/mcp.mjs';
import { runTooltipHoverAcceptance } from '../acceptance/tooltip-hover.mjs';
import { auditGlyphAlignment } from '../acceptance/glyph-alignment.mjs';
import { auditShadowClipping } from '../acceptance/shadow-clipping.mjs';
import { auditNativePluginHostResponse, isNativePluginHostResponse, settleNativeResponseAudits, runPluginHostedPageAcceptance } from '../acceptance/plugin-host.mjs';
import { createFakeOidcServer, fakeOidcEnvironment } from '../dev/fake-oidc.mjs';
import { createFakeRankingServer, runRankingAcceptance } from '../acceptance/ranking.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const providerSecrets = [FAKE_PROVIDER_SECRET, FAKE_SECOND_PROVIDER_SECRET];
const smokeOnly = process.argv.includes('--smoke');

const temporary = fs.mkdtempSync(path.join(os.tmpdir(), 'omc-e2e-'));
const outputDir = path.join(root, 'tmp/browser-acceptance-failure', path.basename(temporary));
const fixtureVersion = `v0.1.0-e2e-${path.basename(temporary)}`;
const cancellation = new AbortController();
console.log(`Browser acceptance artifacts: ${outputDir}`);
// One master key for the whole run: the app, the seeder and the fingerprint
// assertions must all derive caller-key identities with the same key.
const MASTER_KEY = ['fixture', 'master', 'key', 'for', 'browser', 'acceptance', 'only'].join('-');
const configuredExecutable = process.env.OMCPA_BROWSER_BINARY?.trim();
const executable = configuredExecutable
  ? path.resolve(root, configuredExecutable)
  : path.join(temporary, process.platform === 'win32' ? 'oh-my-cpa.exe' : 'oh-my-cpa');
const configuredSeeder = process.env.OMCPA_SEED_USAGE_BINARY?.trim();
const appLog = [];
const appStderr = [];
const { check, checkEventually, checks, failures } = createChecker();
let appProcess;
let browser;
let network;
let fakeCpa;
let fakeRanking;
let fakeOidc;
let appURL;
let page;
const nativeResponseAudits = [];
const consoleErrors = [];
const pageErrors = [];
const requestFailures = [];
const diagnosticErrors = [];
let browserStop;
let appStop;
const stopBrowser = () => browser ? (browserStop ??= closeBrowser(browser)) : Promise.resolve();
const stopApp = () => appProcess ? (appStop ??= stopProcess(appProcess)) : Promise.resolve();
const onSignal = signal => {
  if (cancellation.signal.aborted) return;
  process.exitCode = signal === 'SIGINT' ? 130 : 143;
  const reason = new Error(`Browser acceptance interrupted by ${signal}`);
  failures.push(reason.message);
  cancellation.abort(reason);
  // Interrupt an active browser operation so the ordinary finally path owns the
  // same cleanup as a failed assertion; no signal-only success path is possible.
  void stopBrowser().catch(error => failures.push(`Browser shutdown: ${error.message}`));
  void stopApp().catch(error => failures.push(`App shutdown: ${error.message}`));
};
const onInterrupt = () => onSignal('SIGINT');
const onTerminate = () => onSignal('SIGTERM');
process.on('SIGINT', onInterrupt);
process.on('SIGTERM', onTerminate);

async function freePort() {
  return await new Promise((resolve, reject) => {
    const server = http.createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      server.close((error) => error ? reject(error) : resolve(address.port));
    });
  });
}

async function waitFor(url, timeoutMs = 30000) {
  const deadline = Date.now() + timeoutMs;
  let lastError;
  while (Date.now() < deadline) {
    cancellation.signal.throwIfAborted();
    if (appProcess && (!appProcess.pid || appProcess.exitCode !== null || appProcess.signalCode !== null)) {
      throw new Error(`Acceptance app exited before readiness: ${appProcess.signalCode ?? appProcess.exitCode}`);
    }
    try {
      const response = await fetch(url, { redirect: 'manual', signal: AbortSignal.any([cancellation.signal, AbortSignal.timeout(1000)]) });
      if (response.status > 0) return response;
    } catch (error) {
      lastError = error;
    }
    await delay(150, undefined, { signal: cancellation.signal });
  }
  throw new Error(`timed out waiting for ${url}: ${lastError?.message ?? 'no response'}`);
}

/**
 * The secret sweep: every console route renders on the built binary, lays out within
 * the viewport, and neither its DOM, its browser storage nor any response it read
 * carries the management key or OAuth credential material. Routes whose contract does
 * not include plaintext provider keys also exclude those (`pageSecrets`).
 *
 * A plugin page is the one surface that receives the gateway credential, in the storage
 * entry a CPAMC-native page reads; that contract is asserted in acceptance/plugin-host.mjs,
 * and no console route swept here mirrors it.
 *
 * `routes` is a list of `[route, selector, options?]`.
 */
/**
 * Attaches console, pageerror, requestfailed, and response-body secret-sweep listeners to a page.
 * Each browser tab owns an isolated response audit buffer so parallel route audits never cross-talk.
 */
function attachPageListeners(targetPage, { auditedAssetURLs, isHeatmap503Allowed }) {
  const responseBodies = [];
  const pendingResponseReads = new Map();
  let responseAuditEpoch = 0;
  const responseAudit = {
    bodies: responseBodies,
    async flush(timeoutMs = 5000) {
      const targetEpoch = responseAuditEpoch;
      const deadline = Date.now() + timeoutMs;
      while (Date.now() < deadline) {
        const currentTasks = [];
        for (const [task, meta] of pendingResponseReads) {
          if (meta.epoch === targetEpoch) currentTasks.push(task);
        }
        if (currentTasks.length === 0) return;
        const remaining = Math.max(1, deadline - Date.now());
        await Promise.race([
          Promise.allSettled(currentTasks),
          delay(remaining),
        ]);
      }
      const stuck = [...pendingResponseReads.values()]
        .filter((meta) => meta.epoch === targetEpoch)
        .map((meta) => `${meta.status} ${meta.type} ${meta.url}`);
      if (stuck.length > 0) {
        console.warn(`[responseAudit] timed out waiting for ${stuck.length} response body read(s): ${stuck.join(', ')}`);
      }
    },
    reset() {
      responseAuditEpoch += 1;
      responseBodies.length = 0;
      pendingResponseReads.clear();
    },
  };
  targetPage.on('console', (message) => {
    if (message.type() !== 'error') return;
    if (/status of 401 \(Unauthorized\)/i.test(message.text())) return;
    if (isHeatmap503Allowed()
      && /status of 503/i.test(message.text())
      && /\/assets\/TokenHeatmap3D-[^/?#]+\.js(?:$|\?)/.test(message.location()?.url ?? '')) return;
    consoleErrors.push(message.text());
  });
  targetPage.on('pageerror', (error) => pageErrors.push(error.message));
  targetPage.on('requestfailed', (request) => {
    if (request.failure()?.errorText === 'net::ERR_ABORTED') return;
    requestFailures.push(`${request.method()} ${request.url()} ${request.failure()?.errorText ?? ''}`);
  });
  targetPage.on('response', (response) => {
    if (!response.url().startsWith(appURL)) return;
    if (isNativePluginHostResponse(response.url(), appURL)) {
      const audit = auditNativePluginHostResponse(response, [FAKE_CPA_MANAGEMENT_KEY, FAKE_ACCOUNT_SECRET], check);
      nativeResponseAudits.push(audit);
      return;
    }
    const status = response.status();
    if (status < 200 || status === 204 || status === 304 || (status >= 300 && status < 400)) return;
    const type = response.headers()['content-type'] ?? '';
    if (/event-stream/i.test(type)) return;
    if (!/(json|text|html|yaml|javascript)/i.test(type)) return;
    const url = response.url();
    const isImmutableAsset = url.includes('/assets/');
    if (isImmutableAsset && auditedAssetURLs.has(url)) return;
    const epoch = responseAuditEpoch;
    const readTask = (async () => {
      try {
        const text = await response.text();
        if (epoch === responseAuditEpoch) responseBodies.push(text);
        if (isImmutableAsset && response.ok()) auditedAssetURLs.add(url);
      } catch { /* navigation may dispose a response */ }
    })();
    pendingResponseReads.set(readTask, { epoch, status, type, url });
    readTask.finally(() => pendingResponseReads.delete(readTask));
  });
  return responseAudit;
}

async function auditOneRoute(targetPage, responseAudit, [route, selector, options]) {
  responseAudit.reset();
  await targetPage.goto(`${appURL}${route}`, { waitUntil: 'domcontentloaded' });
  // Wait past ShellLoading and match a settled page selector rather than outer layout
  // wrappers shared with route skeletons (.dashboard-page, .logs-page, .plugins-page,
  // .config-page, .omc-settings-page, .system-page).
  await targetPage.locator('.app-shell:not(.shell-loading)').waitFor({ state: 'visible', timeout: 15000 });
  await targetPage.locator(selector).first().waitFor({ state: 'visible', timeout: 15000 });
  // The route's loading skeleton carries the same marker and no text, so wait for the page itself;
  // a route that never draws text still fails the check below.
  await targetPage.waitForFunction(() => document.body.innerText.trim().length > 0, null, { timeout: 15000 }).catch(() => {});
  const overflow = await measureStable(
    () => targetPage.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
    { page: targetPage, label: `the ${route} overflow measurement` },
  );
  const alignmentViolations = await auditGlyphAlignment(targetPage);
  const shadowClipViolations = await auditShadowClipping(targetPage);
  for (const { selector: control, isExpected } of options?.controls ?? []) {
    if (isExpected) {
      const isThere = await targetPage.locator(control).first().waitFor({ state: 'attached', timeout: 10000 }).then(() => true, () => false);
      check(`${route} shows ${control} to ${options.role}`, isThere);
    } else {
      check(`${route} hides ${control} from ${options.role}`, await targetPage.locator(control).count() === 0);
    }
  }
  await responseAudit.flush();
  const { bodyText, stored } = await targetPage.evaluate(async () => {
    const local = Object.fromEntries(Object.entries(localStorage));
    const session = Object.fromEntries(Object.entries(sessionStorage));
    const cacheNames = 'caches' in window ? await caches.keys() : [];
    const indexedDBNames = 'databases' in indexedDB ? (await indexedDB.databases()).map((item) => item.name) : [];
    return {
      bodyText: document.body.innerText,
      stored: JSON.stringify({ local, session, cacheNames, indexedDBNames }),
    };
  });
  check(`${route} renders`, bodyText.length > 0, selector);
  check(`${route} has no document overflow`, overflow <= 1, `overflow=${overflow}`);
  check(`${route} keeps glyph labels cap-band aligned without clipping`,
    alignmentViolations.length === 0,
    alignmentViolations.slice(0, 5).join('; '));
  check(`${route} keeps outset edge shadows unclipped`,
    shadowClipViolations.length === 0,
    shadowClipViolations.slice(0, 5).join('; '));
  const strictSecrets = [FAKE_CPA_MANAGEMENT_KEY, FAKE_ACCOUNT_SECRET];
  for (const value of strictSecrets) {
    check(`${route} excludes management and OAuth credentials`, !bodyText.includes(value) && !stored.includes(value) && !responseAudit.bodies.some((body) => body.includes(value)));
  }
  for (const value of options?.pageSecrets ?? []) {
    check(`${route} excludes fixture credentials`, !bodyText.includes(value) && !stored.includes(value) && !responseAudit.bodies.some((body) => body.includes(value)));
  }
  responseAudit.reset();
}

/** A page with the suite's listeners, in a context of its own that reaches only the allowed origins. */
async function openGuardedPage(storageState, listenerOptions, { allowedOrigins, registerLogoRoutes }) {
  const ownedContext = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    serviceWorkers: 'block',
    storageState,
  });
  const workerNetwork = await guardBrowserContext(ownedContext, allowedOrigins);
  await registerLogoRoutes(ownedContext);
  const targetPage = await ownedContext.newPage();
  return { targetPage, responseAudit: attachPageListeners(targetPage, listenerOptions), ownedContext, workerNetwork };
}

async function auditRoutes(context, primaryPage, primaryResponseAudit, routes, listenerOptions, { allowedOrigins, registerLogoRoutes }) {
  const workerCount = Math.min(4, routes.length);
  const workers = [{ targetPage: primaryPage, responseAudit: primaryResponseAudit, ownedContext: null, workerNetwork: null }];
  try {
    if (workerCount > 1) {
      const storageState = await context.storageState();
      const extraWorkers = await Promise.all(
        Array.from({ length: workerCount - 1 }, () => openGuardedPage(storageState, listenerOptions, { allowedOrigins, registerLogoRoutes })),
      );
      workers.push(...extraWorkers);
    }
    let nextIndex = 0;
    await Promise.all(
      workers.map(async ({ targetPage, responseAudit }) => {
        while (nextIndex < routes.length) {
          const entry = routes[nextIndex];
          nextIndex += 1;
          await auditOneRoute(targetPage, responseAudit, entry);
        }
      }),
    );
  } finally {
    await Promise.all(workers.filter((w) => w.ownedContext).map(async (w) => {
      if (w.workerNetwork?.problems?.length && network?.problems) {
        network.problems.push(...w.workerNetwork.problems);
      }
      await w.ownedContext.close().catch(() => {});
    }));
  }
}

/**
 * Opens the routes `roles.mjs` lists for a role, with the audits above, and requires each listed control to be
 * there for the roles that may use it and absent for the rest. The same list runs as Admin, so a
 * selector that no longer matches anything fails. Any 403 a page asked for is a console error,
 * which fails the run.
 *
 * `context` is signed in as the role, and `primary` is a page in it with its listeners.
 */
async function sweepAs(role, { context, primary, listenerOptions, contextOptions }) {
  const secrets = role === 'admin' ? undefined : [...providerSecrets, FAKE_CLIENT_SECRET];
  const routes = roleRoutes(role, providerSecrets).map(([route, selector, options]) => [route, selector, {
    ...options,
    ...(secrets && { pageSecrets: secrets }),
    role,
    controls: controlsFor(role, route),
  }]);
  await auditRoutes(context, primary.page, primary.responseAudit, routes, listenerOptions, contextOptions);
  await runRoleAcceptance({ role, appURL, page: primary.page, check, checkEventually });
}

/** Signs in as one of the fake provider's people, from a page that is not the first one. */
async function signInWithCompany(targetPage, person) {
  await targetPage.goto(`${appURL}/trends`, { waitUntil: 'domcontentloaded' });
  await targetPage.getByText('Sign in with your company account').click();
  await targetPage.locator(`[data-person="${person}"]`).click();
}

async function captureFailureDiagnostics(failedPage, name = 'failure') {
  if (!fs.existsSync(outputDir)) console.error(`Browser acceptance diagnostics: ${outputDir}`);
  fs.mkdirSync(outputDir, { recursive: true });
  if (failedPage && !failedPage.isClosed()) {
    for (const [part, capture] of [
      ['screenshot', () => failedPage.screenshot({ path: path.join(outputDir, `${name}.png`), fullPage: true, timeout: 2000 })],
      ['DOM', async () => fs.writeFileSync(path.join(outputDir, `${name}.html`), await withinBudget(failedPage.content(), 2000, 'failure DOM capture'))],
    ]) {
      try { await capture(); }
      catch (error) { diagnosticErrors.push(`${part}: ${error.message}`); }
    }
  }
  fs.writeFileSync(path.join(outputDir, 'app.log'), appLog.join(''));
  fs.writeFileSync(path.join(outputDir, 'failure.json'), JSON.stringify({
    appURL, failures, consoleErrors, pageErrors, requestFailures,
    faults: network?.problems ?? [], diagnosticErrors,
    interrupted: cancellation.signal.aborted,
    interruption: cancellation.signal.reason?.message,
  }, null, 2));
}

try {
  cancellation.signal.throwIfAborted();
  fakeCpa = createFakeCpaServer();
  await new Promise((resolve, reject) => {
    fakeCpa.server.once('error', reject);
    fakeCpa.server.listen(0, '127.0.0.1', resolve);
  });
  const cpaPort = fakeCpa.server.address().port;
  fakeRanking = createFakeRankingServer();
  await new Promise((resolve, reject) => {
    fakeRanking.server.once('error', reject);
    fakeRanking.server.listen(0, '127.0.0.1', resolve);
  });
  const rankingPort = fakeRanking.server.address().port;
  const fakeRankingURL = `http://127.0.0.1:${rankingPort}`;
  fakeOidc = createFakeOidcServer();
  await new Promise((resolve, reject) => {
    fakeOidc.once('error', reject);
    fakeOidc.listen(0, 'localhost', resolve);
  });
  const fakeOidcURL = `http://localhost:${fakeOidc.address().port}`;
  const appPort = await freePort();
  appURL = `http://127.0.0.1:${appPort}/omc`;

  // Acceptance runs with ingestion disabled, so the request list would be empty
  // and every list behaviour untestable. Seed a deterministic window through the
  // repository itself (see the fixture's own doc comment) before the app opens
  // the database.
  const seeder = configuredSeeder
    ? path.resolve(root, configuredSeeder)
    : path.join(temporary, process.platform === 'win32' ? 'seed-usage.exe' : 'seed-usage');
  if (configuredExecutable && !fs.existsSync(executable)) {
    throw new Error(`OMCPA_BROWSER_BINARY does not exist: ${executable}`);
  }
  if (configuredSeeder && !fs.existsSync(seeder)) {
    throw new Error(`OMCPA_SEED_USAGE_BINARY does not exist: ${seeder}`);
  }
  const goBuildEnv = { ...process.env, CGO_ENABLED: '0' };
  const [, , launchedBrowser] = await Promise.all([
    configuredExecutable
      ? Promise.resolve()
      : execFileAsync('go', ['build', '-trimpath', '-o', executable, './cmd/oh-my-cpa'], { cwd: root, env: goBuildEnv }),
    configuredSeeder
      ? Promise.resolve()
      : execFileAsync('go', ['build', '-trimpath', '-o', seeder, './scripts/fixture/seed-usage'], { cwd: root, env: goBuildEnv }),
    launchBrowser(chromium, { headless: true }),
  ]);
  browser = launchedBrowser;
  const seedUsage = () => {
    const output = execFileSync(
      seeder,
      [
        '-db',
        path.join(temporary, 'data', 'oh-my-cpa.db'),
        // The seeder must fingerprint with the same master key the app runs with,
        // or a caller-key identity it writes would not be one the app can derive.
        '-master-key',
        MASTER_KEY,
      ],
      { cwd: root, encoding: 'utf8' },
    );
    if (!output.includes('SEED_USAGE_OK')) throw new Error(`seed usage failed: ${output}`);
  };
  seedUsage();
  cancellation.signal.throwIfAborted();
  appProcess = spawn(executable, [], {
    cwd: root,
    env: isolatedAppEnvironment({
      OMCPA_LISTEN_ADDR: `127.0.0.1:${appPort}`,
      OMCPA_BASE_PATH: '/omc',
      OMCPA_DATA_DIR: path.join(temporary, 'data'),
      // The console would otherwise read in whatever language Chromium asks for, which is the
      // runner's locale rather than anything this suite asserts. Pinning it keeps a run
      // reproducible on a developer's machine and in CI alike.
      OMCPA_DEFAULT_LANGUAGE: 'en',
      // The fork builds the ranking service only when asked; this suite drives it against a local fake.
      OMCPA_RANKING_ENABLED: 'true',
      OMCPA_RANKING_SERVICE_URL: fakeRankingURL,
      OMCPA_MASTER_KEY: MASTER_KEY,
      OMCPA_CPA_BASE_URL: `http://127.0.0.1:${cpaPort}`,
      OMCPA_CPA_MANAGEMENT_KEY: FAKE_CPA_MANAGEMENT_KEY,
      OMCPA_CPA_USAGE_ADDR: '',
      OMCPA_USAGE_INGEST_ENABLED: 'false',
      // Release checking is off, for the reason every other outbound integration is off here:
      // this suite must be hermetic. The app would otherwise fetch published versions from
      // `api.github.com`, which spends an allowance shared per address, makes the run depend on a
      // third party being reachable, and leaves whoever runs the gate reading a rate-limit error
      // where a version should be.
      //
      // Both switches are set, and that is the correction of an earlier mistake: disabling the
      // sweep alone does not stop the traffic. The sweep's first run is a full interval away and
      // never fires inside a two-minute run, while this suite does visit `/system`
      // (`configuration-plugins.mjs`), whose page checks on open. The second switch turns that
      // check off, which is what actually makes the run hermetic.
      OMCPA_UPDATE_CHECK_ENABLED: 'false',
      OMCPA_UPDATE_CHECK_ON_PAGE_LOAD: 'false',
      OMCPA_PUBLIC_URL: new URL(appURL).origin,
      ...fakeOidcEnvironment(fakeOidcURL),
      OMCPA_VERSION: fixtureVersion,
    }),
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  appProcess.stdout.on('data', (chunk) => appLog.push(chunk.toString()));
  appProcess.stderr.on('data', (chunk) => {
    const text = chunk.toString();
    appLog.push(text);
    appStderr.push(text);
  });
  appProcess.once('exit', (code) => {
    if (code !== null && code !== 0) appLog.push(`app exited with ${code}`);
  });

  const appExited = new Promise((_, reject) => {
    appProcess.once('error', reject);
    appProcess.once('exit', (code, signal) => reject(new Error(`Acceptance app exited: ${signal ?? code}`)));
  });
  const health = await Promise.race([waitFor(`${appURL}/api/healthz`), appExited]);
  const identity = await health.json();
  if (identity.version !== fixtureVersion) throw new Error('Acceptance port is served by an unrelated process');
  check('console API sends report-only CSP permitting external HTTP(S) images and no enforced global CSP',
    health.headers.get('content-security-policy-report-only')?.includes("img-src 'self' data: blob: http: https:")
    && !health.headers.get('content-security-policy')
    && health.headers.get('referrer-policy') === 'no-referrer');
  const faviconResponse = await fetch(`${appURL}/favicon.svg`, { signal: cancellation.signal });
  check('console serves same-origin /favicon.svg',
    faviconResponse.status === 200 && (faviconResponse.headers.get('content-type') ?? '').includes('image/svg+xml'),
    `status=${faviconResponse.status}`);
  cancellation.signal.throwIfAborted();
  const redirect = await fetch(appURL, { redirect: 'manual', signal: cancellation.signal });
  check('startup prints build info banner on stderr', appStderr.join('').includes(`Oh My CPA Version: ${fixtureVersion}, Commit: `));
  check('fixture startup ignores operator dotenv files', !appLog.join('').includes('loaded environment file'));
  check('/omc redirects to /omc/', redirect.status === 308 && redirect.headers.get('location') === '/omc/', `status=${redirect.status}`);

  cancellation.signal.throwIfAborted();
  const allowedOrigins = [appURL, fakeOidcURL, fakeRankingURL, FAKE_INSTALLED_PLUGIN_LOGO_URL, FAKE_UNINSTALLED_PLUGIN_LOGO_URL];
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: 'block' });
  network = await guardBrowserContext(context, allowedOrigins);
  page = await context.newPage();
  const externalImageReferers = new Map();
  // These two declared images are synthetic; no publisher is contacted by acceptance.
  const registerLogoRoutes = async (targetContext) => {
    for (const logoURL of [FAKE_INSTALLED_PLUGIN_LOGO_URL, FAKE_UNINSTALLED_PLUGIN_LOGO_URL]) {
      await targetContext.route(logoURL, (route) => {
        externalImageReferers.set(logoURL, route.request().headers().referer ?? '');
        return route.fulfill({
          contentType: 'image/svg+xml',
          body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" fill="#2a78d6"/></svg>',
        });
      });
    }
  };
  await registerLogoRoutes(context);
  const auditedAssetURLs = new Set();
  let allowInjectedHeatmap503 = false;
  const listenerOptions = { auditedAssetURLs, isHeatmap503Allowed: () => allowInjectedHeatmap503 };
  const responseAudit = attachPageListeners(page, listenerOptions);

  const legacyConnectionTarget = '?provider=codex-0&source=acceptance%20login#details';
  const initialDocument = await page.goto(`${appURL}/ai-providers${legacyConnectionTarget}`, { waitUntil: 'domcontentloaded' });
  const initialHeaders = initialDocument?.headers() ?? {};
  check('console document sends report-only CSP allowing external HTTP(S) images',
    (initialHeaders['content-security-policy-report-only'] ?? '').includes("img-src 'self' data: blob: http: https:")
    && !initialHeaders['content-security-policy']
    && initialHeaders['referrer-policy'] === 'no-referrer',
    `report-only=${initialHeaders['content-security-policy-report-only'] ?? ''} enforced=${initialHeaders['content-security-policy'] ?? ''} referrer=${initialHeaders['referrer-policy'] ?? ''}`);
  await page.locator('input[type="password"]').waitFor({ state: 'visible' });
  check('unauthenticated route shows sign-in', await page.locator('input[type="password"]').isVisible());

  await page.locator('input[type="password"]').fill('wrong-fixture-key');
  await page.locator('button[type="submit"]').click();
  await page.locator('.auth-alert').waitFor({ state: 'visible' });
  check('invalid sign-in is rejected', await page.locator('.auth-alert').isVisible());
  await page.locator('input[type="password"]').fill(FAKE_CPA_MANAGEMENT_KEY);
  // The page spends `?provider=` as it opens the connection, so the address is caught as it passes.
  const canonicalTarget = page.waitForURL(({ href }) => href === `${appURL}/api-connections${legacyConnectionTarget}`, { waitUntil: 'commit', timeout: 15000 })
    .then(() => true, () => false);
  await page.locator('button[type="submit"]').click();
  await page.locator('.app-shell:not(.shell-loading)').waitFor({ state: 'visible', timeout: 15000 });
  check('valid sign-in creates an administrator session', await page.locator('.app-shell:not(.shell-loading)').isVisible());
  check('sign-in from an old connection bookmark preserves the canonical target, query, and hash', await canonicalTarget);
  await checkEventually('sign-in from an old bookmark opens the requested connection',
    async () => {
      const endpoint = page.getByRole('dialog').getByRole('textbox', { name: /Endpoint Base URL/ });
      return await endpoint.isVisible() && (await endpoint.inputValue()) === 'https://provider.example.test';
    });

  // The signed-in connection editor is allowed to read its own keys. Keep those
  // responses out of the subsequent per-route audit.
  responseAudit.reset();

  const contextOptions = { allowedOrigins, registerLogoRoutes };
  // Run pure-HTTP MCP acceptance in parallel with the read-only route sweep.
  await Promise.all([
    sweepAs('admin', { context, primary: { page, responseAudit }, listenerOptions, contextOptions }),
    runMcpAcceptance({ appURL, page, check }),
  ]);
  await Promise.all(['operator', 'auditor', 'admin', 'nobody'].map(async (role) => {
    const startedAt = Date.now();
    const opened = await openGuardedPage(undefined, listenerOptions, contextOptions);
    const primary = { page: opened.targetPage, responseAudit: opened.responseAudit };
    try {
      await signInWithCompany(primary.page, role);
      if (role === 'nobody') {
        await primary.page.getByText('The provider sent: everyone, sales').waitFor({ state: 'visible', timeout: 15_000 });
        check('a person without a role stays outside and sees their groups', await primary.page.locator('input[type="password"]').isVisible());
        return;
      }
      await primary.page.locator('.app-shell:not(.shell-loading)').waitFor({ state: 'visible', timeout: 15_000 });
      // The page consumes the snapshot as it starts, and its script stays in the document.
      const html = await primary.page.content();
      check(`the first page after a company sign-in knows the ${role}`, html.includes(`"role":"${role}","name":"Acceptance ${role}"`));
      check(`a company sign-in returns the ${role} to the page they asked for`, new URL(primary.page.url()).pathname === '/omc/trends', primary.page.url());
      // The management key already swept the console as an Admin.
      if (role === 'admin') return;
      primary.responseAudit.reset();
      await sweepAs(role, { context: opened.ownedContext, primary, listenerOptions, contextOptions });
    } catch (error) {
      await captureFailureDiagnostics(primary.page, `failure-${role}`);
      throw error;
    } finally {
      network.problems.push(...opened.workerNetwork.problems);
      await opened.ownedContext.close();
    }
    console.log(`Swept the console as ${role} in ${((Date.now() - startedAt) / 1000).toFixed(1)}s`);
  }));

  // By itself, because it changes the client keys that the sweeps above look at.
  const userPage = await openGuardedPage(undefined, listenerOptions, contextOptions);
  try {
    await signInWithCompany(userPage.targetPage, 'user');
    await userPage.targetPage.getByTestId('page-refused').waitFor({ state: 'visible', timeout: 15_000 });
    await runUserAcceptance({
      appURL, page: userPage.targetPage, check, checkEventually,
      adminRequest: async (method, route, body) => {
        const reply = await context.request.fetch(`${appURL}/api/v1${route}`, { method, data: body, headers: { Origin: new URL(appURL).origin } });
        if (!reply.ok()) throw new Error(`${method} ${route} answered ${reply.status()}`);
        return reply.status() === 204 ? null : reply.json();
      },
      modelsStatus: async (key) => (await fetch(`http://127.0.0.1:${cpaPort}/v1/models`, { headers: { Authorization: `Bearer ${key}` } })).status,
      foreignTexts: [
        FAKE_CPA_MANAGEMENT_KEY, FAKE_ACCOUNT_SECRET, FAKE_CLIENT_SECRET, ...providerSecrets, 'owner@example.test', 'Acceptance operator',
        'fixture-list-', 'fixture-agent-slow', 'fixture-auth-index', 'fixture-workbuddy',
      ],
    });
  } catch (error) {
    await captureFailureDiagnostics(userPage.targetPage, 'failure-user');
    throw error;
  } finally {
    network.problems.push(...userPage.workerNetwork.problems);
    await userPage.ownedContext.close();
  }

  await page.goto(`${appURL}/plugins/store`, { waitUntil: 'domcontentloaded' });
  // Both cards draw the artwork their registry publishes: a store is how an operator picks a
  // plugin, so its marks cannot be a privilege of the entries already installed.
  for (const [storeID, logoURL] of [['official/fixture-logger', FAKE_INSTALLED_PLUGIN_LOGO_URL], ['official/fixture-limiter', FAKE_UNINSTALLED_PLUGIN_LOGO_URL]]) {
    const cardArtwork = page.locator(`[data-store-id="${storeID}"] img`);
    await cardArtwork.waitFor({ state: 'visible' });
    await cardArtwork.evaluate((image) => image.decode());
    check(`the ${storeID} store card loads the artwork its registry publishes`,
      await cardArtwork.getAttribute('src') === logoURL);
    check(`external plugin artwork ${storeID} loads without a Referer header`,
      externalImageReferers.has(logoURL) && externalImageReferers.get(logoURL) === '',
      `referer=${externalImageReferers.get(logoURL)}`);
  }
  const frameCsp = await page.locator('meta[http-equiv="Content-Security-Policy"]').getAttribute('content');
  check('console document retains enforced frame-src CSP meta policy', frameCsp === "frame-src 'self' blob:", frameCsp ?? '');

  await runRequestListAcceptance({ appURL, page, check });
  await runTooltipHoverAcceptance({ appURL, page, check });

  // Controlled optional-chunk fault injection (Three.js / WebGL software render in headless Chromium)
  // runs in full acceptance on main/release/full-ci; smoke verifies the route sweep and core flows.
  if (!smokeOnly) {
    const heatmap3DRoute = /\/assets\/TokenHeatmap3D-[^/?#]+\.js(?:$|\?)/;
    let failHeatmap3D = true;
    let heatmap3DRequests = 0;
    let heatmap3D503Hits = 0;
    let dashboardDocRequests = 0;
    let mainFrameNavigations = 0;
    const onDocumentRequest = (request) => {
      if (request.resourceType() === 'document') dashboardDocRequests += 1;
    };
    const onMainFrameNavigated = (frame) => {
      if (frame === page.mainFrame()) mainFrameNavigations += 1;
    };
    allowInjectedHeatmap503 = true;
    await page.route(heatmap3DRoute, (route) => {
      heatmap3DRequests += 1;
      if (failHeatmap3D) {
        heatmap3D503Hits += 1;
        return route.fulfill({
          status: 503,
          contentType: 'text/plain; charset=utf-8',
          headers: { 'cache-control': 'no-store' },
          body: 'Service Unavailable',
        });
      }
      return route.continue();
    });
    try {
      await page.goto(`${appURL}/dashboard`, { waitUntil: 'domcontentloaded' });
      await page.locator('.app-shell:not(.shell-loading)').waitFor({ state: 'visible', timeout: 15_000 });
      const heatmapGrid = page.locator('.heatmap-panel .heatmap-grid');
      await heatmapGrid.waitFor({ state: 'visible', timeout: 15_000 });
      check('cold dashboard Grid render keeps the 3D heatmap module deferred', heatmap3DRequests === 0, `requests=${heatmap3DRequests}`);

      const originBefore = await page.evaluate(() => performance.timeOrigin);
      page.on('request', onDocumentRequest);
      page.on('framenavigated', onMainFrameNavigated);

      const radio3d = page.locator('.heatmap-view-toggle').getByRole('radio', { name: '3D', exact: true });
      const checkedBeforeFocus = await radio3d.getAttribute('aria-checked');
      const prefetch503 = page.waitForResponse(
        (response) => /\/assets\/TokenHeatmap3D-[^/]+\.js/.test(response.url()) && response.status() === 503,
        { timeout: 15_000 },
      );
      await radio3d.focus();
      await prefetch503;
      await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));

      const originAfterFocus = await page.evaluate(() => performance.timeOrigin);
      const checkedAfterFocus = await radio3d.getAttribute('aria-checked');
      const focusRetained = await radio3d.evaluate((element) => document.activeElement === element);
      const alertCountAfterFocus = await page.locator('.heatmap-panel .heatmap-stale-alert').count();
      check(
        'failed 3D heatmap focus prefetch keeps the dashboard document, Grid view, and focus intact',
        heatmap3D503Hits === 1
          && dashboardDocRequests === 0
          && mainFrameNavigations === 0
          && originAfterFocus === originBefore
          && checkedBeforeFocus === 'false'
          && checkedAfterFocus === 'false'
          && focusRetained
          && await heatmapGrid.isVisible()
          && alertCountAfterFocus === 0,
        `hits=${heatmap3D503Hits} docs=${dashboardDocRequests} navs=${mainFrameNavigations} sameOrigin=${originAfterFocus === originBefore} before=${checkedBeforeFocus} after=${checkedAfterFocus} focused=${focusRetained} alerts=${alertCountAfterFocus}`,
      );

      const explicit503 = page.waitForResponse(
        (response) => /\/assets\/TokenHeatmap3D-[^/]+\.js/.test(response.url()) && response.status() === 503,
        { timeout: 15_000 },
      );
      await radio3d.click();
      await explicit503;
      const heatmapAlert = page.locator('.heatmap-panel .heatmap-stale-alert');
      await heatmapAlert.waitFor({ state: 'visible', timeout: 15_000 });
      await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));

      const originAfterClick = await page.evaluate(() => performance.timeOrigin);
      const stage3dCount = await page.locator('[data-testid="heatmap-3d-stage"]').count();
      const retryButton = heatmapAlert.getByRole('button');
      check(
        'explicit 3D switch during a chunk fault shows panel fallback and Retry without reloading',
        heatmap3D503Hits >= 2
          && dashboardDocRequests === 0
          && mainFrameNavigations === 0
          && originAfterClick === originBefore
          && await heatmapGrid.isVisible()
          && stage3dCount === 0
          && await retryButton.isVisible(),
        `hits=${heatmap3D503Hits} docs=${dashboardDocRequests} navs=${mainFrameNavigations} sameOrigin=${originAfterClick === originBefore} stage3d=${stage3dCount}`,
      );

      allowInjectedHeatmap503 = false;
      failHeatmap3D = false;
      const recovered200 = page.waitForResponse(
        (response) => /\/assets\/TokenHeatmap3D-[^/?#]+\.js\?retry=1(?:$|&)/.test(response.url()) && response.status() === 200,
        { timeout: 15_000 },
      );
      await retryButton.click();
      await recovered200;
      const canvas3d = page.locator('[data-testid="heatmap-3d-stage"] canvas.heatmap-3d-canvas');
      await canvas3d.waitFor({ state: 'visible', timeout: 15_000 });
      const originAfterRetry = await page.evaluate(() => performance.timeOrigin);
      check(
        'retrying 3D heatmap after fault recovery mounts the canvas in the same document',
        dashboardDocRequests === 0
          && mainFrameNavigations === 0
          && originAfterRetry === originBefore
          && (await heatmapAlert.count()) === 0
          && await canvas3d.isVisible(),
        `docs=${dashboardDocRequests} navs=${mainFrameNavigations} sameOrigin=${originAfterRetry === originBefore}`,
      );

      await page.locator('.heatmap-view-toggle').getByRole('radio', { name: /^Grid$/ }).click();
      await heatmapGrid.waitFor({ state: 'visible', timeout: 15_000 });
      await checkEventually(
        'switching back from recovered 3D heatmap persists locally and unmounts the 3D stage',
        async () => {
          const [stageCount, storedView] = await Promise.all([
            page.locator('[data-testid="heatmap-3d-stage"]').count(),
            page.evaluate(() => window.localStorage.getItem('omc:pref:omc_heatmap_view')),
          ]);
          return stageCount === 0 && storedView === '"grid"';
        },
      );
    } finally {
      allowInjectedHeatmap503 = false;
      page.off('request', onDocumentRequest);
      page.off('framenavigated', onMainFrameNavigated);
      await page.unroute(heatmap3DRoute);
    }
  }
  if (!smokeOnly) {
    await runRankingAcceptance({ appURL, page, check, checkEventually, fakeRanking, fakeRankingURL });
    await runApiConnectionsAcceptance({ appURL, page, check, checkEventually });
    await runPluginHostedPageAcceptance({ appURL, page, check });
  }

  // The installed page observes updates without a manual check. Replacing that
  // installed copy must withdraw both its row action and the shared navigation reminder.
  await page.goto(`${appURL}/plugins`, { waitUntil: 'domcontentloaded' });
  const loggerRow = page.locator('[data-plugin-id="fixture-logger"]');
  const updateAction = loggerRow.getByTestId('plugin-row-update');
  const pluginReminder = page.locator('[data-route-path="/plugins"] [data-testid="nav-update-dot"]');
  await checkEventually('installed plugins discover available updates automatically', () => updateAction.isVisible());
  await checkEventually('plugin navigation shows the observed update', () => pluginReminder.isVisible());
  const storeReadsBefore = fakeCpa.requests.filter(request => request.path === '/v8/management/plugins/store').length;
  await page.getByTestId('plugin-check-updates').click();
  await checkEventually('manual plugin checks reread the gateway store',
    () => fakeCpa.requests.filter(request => request.path === '/v8/management/plugins/store').length > storeReadsBefore);
  await updateAction.click();
  const updateDialog = page.getByRole('dialog');
  await updateDialog.getByRole('button', { name: /^Update$/ }).click();
  await checkEventually('updating a plugin withdraws its navigation reminder', () => pluginReminder.count().then(count => count === 0));
  await checkEventually('updated installed rows show the new version', async () =>
    await updateAction.count() === 0 && (await loggerRow.textContent()).includes('v1.1.0'));

  await Promise.all(nativeResponseAudits);

  await context.clearCookies();
  await page.goto(`${appURL}/dashboard`, { waitUntil: 'domcontentloaded' });
  // Waited for rather than read once: without the sign-in form in the DOM, the
  // assertion below would report the same failure whether the session expired or
  // the page simply had not booted yet.
  await checkEventually(
    'expired session returns to sign-in',
    () => page.locator('input[type="password"]').isVisible(),
    { timeoutMs: 15000 },
  );
  check('fake CPA received authenticated management calls', fakeCpa.requests.some((request) => request.path === '/v8/management/credentials'));
} catch (error) {
  console.error(error.stack || error.message);
  failures.push(error.message);
} finally {
  try {
    if (failures.length > 0 || cancellation.signal.aborted) await captureFailureDiagnostics(page);
  } finally {
    try {
      await stopBrowser().catch(error => { failures.push(`Browser teardown: ${error.message}`); throw error; });
      await settleNativeResponseAudits(nativeResponseAudits, check);
      if (network) check('built console makes no undeclared outbound network requests', !network.problems.some(problem => problem.kind === 'outbound'));
      if (page) {
        check('browser console has no unexplained errors', consoleErrors.length === 0, consoleErrors.join(' | '));
        check('browser has no page errors', pageErrors.length === 0, pageErrors.join(' | '));
        check('same-origin requests did not fail', requestFailures.length === 0, requestFailures.join(' | '));
      }
    }
    finally {
      try { await stopApp().catch(error => { failures.push(`App teardown: ${error.message}`); throw error; }); }
      finally {
        try {
          if (fakeCpa) await closeServer(fakeCpa.server).catch(error => { failures.push(`Fixture teardown: ${error.message}`); throw error; });
          if (fakeRanking) await closeServer(fakeRanking.server).catch(error => { failures.push(`Ranking fixture teardown: ${error.message}`); throw error; });
          if (fakeOidc) await closeServer(fakeOidc).catch(error => { failures.push(`Sign-in fixture teardown: ${error.message}`); throw error; });
        }
        finally {
          fs.rmSync(temporary, { recursive: true, force: true });
          process.removeListener('SIGINT', onInterrupt);
          process.removeListener('SIGTERM', onTerminate);
          // Teardown may expose a late network/native audit failure. Keep that
          // evidence too, even if all exercise steps had already passed.
          if (failures.length > 0 || cancellation.signal.aborted) await captureFailureDiagnostics();
        }
      }
    }
  }
}

if (failures.length > 0) {
  console.error(`\n${failures.length} acceptance check(s) failed.`);
  if (appLog.length > 0) console.error(appLog.join('').slice(-8000));
  process.exitCode ??= 1;
} else {
  const mode = smokeOnly ? ' (smoke)' : '';
  console.log(`\n${checks.length} deterministic browser checks passed${mode}.`);
}
