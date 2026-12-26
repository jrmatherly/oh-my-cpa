// Load test: the real binary and a fake CPA, with stored history, live requests and open consoles.
//
//   node scripts/verify/load-test.mjs --binary <omc> --data <dir with oh-my-cpa.db> \
//     --per-day 50000 --consoles 100 --seconds 20
//
// Seed the directory first with `seed-usage -db <dir>/oh-my-cpa.db -master-key <MASTER_KEY> -rows <n>`.
// A console follows the live signal as the browser does: one read at a time, signals merged while busy.
import { execFileSync, spawn } from 'node:child_process';
import fs from 'node:fs';
import { once } from 'node:events';
import { createServer } from 'node:net';
import path from 'node:path';
import { parseArgs } from 'node:util';
import { createFakeCpaServer, FAKE_CPA_MANAGEMENT_KEY } from '../dev/fake-cpa.mjs';

const MASTER_KEY = 'load-test-master-key-for-throwaway-data';
// A day's requests are assumed to arrive within eight working hours.
const WORKDAY_SECONDS = 8 * 3600;

const { values } = parseArgs({ options: {
  binary: { type: 'string' }, data: { type: 'string' },
  'per-day': { type: 'string', default: '10000' }, consoles: { type: 'string', default: '10' },
  seconds: { type: 'string', default: '20' },
  // Consoles open evenly over this many seconds; 0 opens them all at once, as after a restart.
  'open-over': { type: 'string', default: '0' },
} });
const perDay = Number(values['per-day']);
const consoleCount = Number(values.consoles);
const seconds = Number(values.seconds);
const openOver = Number(values['open-over']);
if (!values.binary || !values.data || !(perDay > 0) || !(consoleCount > 0) || !(seconds > 0) || !(openOver >= 0)) {
  throw new Error('--binary and --data are required; --per-day, --consoles and --seconds must be positive, and --open-over 0 or more');
}
const databasePath = path.join(values.data, 'oh-my-cpa.db');
if (!fs.existsSync(databasePath)) throw new Error(`seed ${databasePath} first`);

const queue = [];
let produced = 0;
function produce() {
  const index = produced++;
  queue.push({
    accounting_version: 1, timestamp: new Date().toISOString(), latency_ms: 900, ttft_ms: 90,
    source: 'load', auth_index: `load-auth-${index % 8}`, provider: 'claude', executor_type: 'claude',
    model: 'claude-sonnet-5-6', alias: 'claude-sonnet-5-6', endpoint: 'POST /v1/messages', auth_type: 'oauth',
    api_key: `sk-load-${index % 200}`, request_id: `live-${process.pid}-${index}`, user_agent: 'claude-cli/2.1.357',
    failed: false, generate: true, stream: true, fail: { status_code: 200, body: '' },
    tokens: { input_tokens: 900, output_tokens: 300, total_tokens: 1200 },
  });
}

const { server: fakeCpa } = createFakeCpaServer();
const [serveFakeCpa] = fakeCpa.listeners('request');
fakeCpa.removeAllListeners('request');
fakeCpa.on('request', (request, response) => {
  const url = new URL(request.url, 'http://fake');
  if (!url.pathname.endsWith('/observability/usage/queue')) return void serveFakeCpa(request, response);
  response.setHeader('Content-Type', 'application/json');
  response.end(JSON.stringify(queue.splice(0, Number(url.searchParams.get('count')) || 1)));
});
fakeCpa.listen(0, '127.0.0.1');
await once(fakeCpa, 'listening');

const portProbe = createServer().listen(0, '127.0.0.1');
await once(portProbe, 'listening');
const port = portProbe.address().port;
await new Promise((resolve) => portProbe.close(resolve));

const base = `http://127.0.0.1:${port}/omc/api`;
const log = [];
const app = spawn(values.binary, [], {
  env: {
    PATH: process.env.PATH, HOME: process.env.HOME, TMPDIR: process.env.TMPDIR,
    OMCPA_LISTEN_ADDR: `127.0.0.1:${port}`, OMCPA_BASE_PATH: '/omc', OMCPA_DATA_DIR: values.data,
    OMCPA_MASTER_KEY: MASTER_KEY, OMCPA_CPA_BASE_URL: `http://127.0.0.1:${fakeCpa.address().port}`,
    OMCPA_CPA_MANAGEMENT_KEY: FAKE_CPA_MANAGEMENT_KEY, OMCPA_USAGE_INGEST_MODE: 'http_pull',
    OMCPA_UPDATE_CHECK_ENABLED: 'false', OMCPA_UPDATE_CHECK_ON_PAGE_LOAD: 'false',
  },
  stdio: ['ignore', 'pipe', 'pipe'],
});
for (const stream of [app.stdout, app.stderr]) stream.on('data', (chunk) => log.push(String(chunk)));

const samples = new Map();
let peakMemoryMB = 0;
const failures = new Map();
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const fail = (name) => failures.set(name, (failures.get(name) ?? 0) + 1);

async function read(cookie, name, target) {
  const started = performance.now();
  try {
    const response = await fetch(base + target, { headers: { cookie } });
    await response.arrayBuffer();
    if (!response.ok) return fail(`${name} ${response.status}`);
    if (!samples.has(name)) samples.set(name, []);
    samples.get(name).push(performance.now() - started);
  } catch (error) {
    fail(`${name} ${error.cause?.code ?? error.name}`);
  }
}

async function signIn() {
  const login = await fetch(`${base}/auth/login`, {
    method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ password: FAKE_CPA_MANAGEMENT_KEY }),
  });
  if (!login.ok) throw new Error(`login ${login.status}`);
  await login.arrayBuffer();
  return login.headers.getSetCookie().map((value) => value.split(';')[0]).join('; ');
}

async function runConsole(index, signal) {
  await sleep((index * openOver * 1000) / consoleCount);
  // Each console is its own session: the server's dashboard cache is private to one.
  const cookie = await signIn().catch((error) => { fail(error.message); });
  if (!cookie) return;
  const isDashboard = index % 2 === 0;
  const preset = ['24h', '7d', '30d', '90d'][index % 4];
  if (isDashboard) {
    await Promise.all([
      read(cookie, `dashboard ${preset}`, `/v1/management/dashboard?preset=${preset}`),
      read(cookie, `models ${preset}`, `/v1/management/dashboard/models?preset=${preset}&group_by=model`),
    ]);
  } else {
    await Promise.all([
      read(cookie, 'request list', `/v1/usage/events?preset=${preset}&limit=50`),
      read(cookie, `filters ${preset}`, `/v1/usage/facets?preset=${preset}`),
    ]);
  }
  // On a desktop, most pages then load these, for the frame or as an idle preload of other pages.
  await Promise.all([
    read(cookie, 'quota', '/v1/management/quota'),
    read(cookie, 'warmup', '/v1/management/quota/warmup/settings?include_catalog=false'),
    read(cookie, 'identities', '/v1/management/identity-directory'),
    read(cookie, 'updates', '/v1/management/system/updates'),
    read(cookie, 'clients', '/v1/management/insights/clients?preset=7d'),
  ]);
  const refresh = () => (isDashboard
    ? read(cookie, 'live dashboard', `/v1/management/dashboard/tail?preset=${preset}`)
    : read(cookie, 'live request list', `/v1/usage/events?preset=${preset}&limit=50`));
  let isBusy = false;
  let isPending = false;
  const onSignal = async () => {
    if (isBusy) { isPending = true; return; }
    isBusy = true;
    do { isPending = false; await refresh(); } while (isPending && !signal.aborted);
    isBusy = false;
  };
  try {
    const live = await fetch(`${base}/v1/usage/live`, { headers: { cookie }, signal });
    if (!live.ok) {
      fail(`live stream ${live.status}`);
      while (!signal.aborted) { await sleep(10_000); if (!signal.aborted) await refresh(); }
      return;
    }
    for await (const chunk of live.body) if (Buffer.from(chunk).includes('event: usage')) void onSignal();
  } catch (error) {
    if (!signal.aborted) fail(`live stream ${error.name}`);
  }
}

try {
  const started = performance.now();
  for (;;) {
    if (app.exitCode !== null) throw new Error('the app exited');
    try { if ((await fetch(`${base}/healthz`)).ok) break; } catch { /* still starting */ }
    if (performance.now() - started > 60_000) throw new Error('the app did not become healthy');
    await sleep(100);
  }
  const startupMS = Math.round(performance.now() - started);
  const usageOf = () => {
    const [rss, cpu] = execFileSync('ps', ['-o', 'rss=,time=', '-p', String(app.pid)], { encoding: 'utf8' }).trim().split(/\s+/);
    peakMemoryMB = Math.max(peakMemoryMB, Math.round(Number(rss) / 1024));
    return cpu.split(':').reduce((total, part) => total * 60 + Number(part), 0);
  };
  const cpuBefore = usageOf();
  const measuredFrom = performance.now();
  const stop = new AbortController();
  const perSecond = perDay / WORKDAY_SECONDS;
  const producer = setInterval(produce, 1000 / perSecond);
  const monitor = setInterval(usageOf, 1000);
  const consoles = Array.from({ length: consoleCount }, (_, index) => runConsole(index, stop.signal));
  await sleep(seconds * 1000);
  clearInterval(producer);
  stop.abort();
  await Promise.all(consoles);
  clearInterval(monitor);
  const cpuCores = ((usageOf() - cpuBefore) * 1000) / (performance.now() - measuredFrom);

  const percentile = (sorted, share) => Math.round(sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * share))]);
  console.log(JSON.stringify({
    perDay, consoleCount, seconds, openOver, startupMS, databaseMB: Math.round(fs.statSync(databasePath).size / 2 ** 20),
    peakMemoryMB, cpuCores: Number(cpuCores.toFixed(2)), produced, uncollected: queue.length, failures: Object.fromEntries(failures),
  }));
  const errors = new Map();
  for (const line of log.join('').split('\n')) {
    const reason = /level=ERROR|"level":"ERROR"/.test(line) && (/(?:error|err)"?[=:]\s*("[^"]*"|\S+)/.exec(line)?.[1] ?? line.slice(0, 160));
    if (reason) errors.set(reason, (errors.get(reason) ?? 0) + 1);
  }
  if (errors.size > 0) console.log('app errors', Object.fromEntries(errors));
  console.table(Object.fromEntries([...samples].sort().map(([name, list]) => {
    const sorted = list.sort((a, b) => a - b);
    return [name, { reads: sorted.length, p50: percentile(sorted, 0.5), p95: percentile(sorted, 0.95), max: percentile(sorted, 1) }];
  })));
} catch (error) {
  console.error(log.join('').slice(-3000));
  throw error;
} finally {
  // The next run may use the same database, so this one ends only when the app has let go of it.
  if (app.exitCode === null && app.signalCode === null) {
    const exited = once(app, 'exit');
    app.kill('SIGTERM');
    await exited;
  }
  fakeCpa.closeAllConnections();
  fakeCpa.close();
}
