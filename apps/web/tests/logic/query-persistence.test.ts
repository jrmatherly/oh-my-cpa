import { QueryClient } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  MAX_PERSISTED_QUERY_AGE_MS,
  SWR_SESSION_EPOCH_KEY,
  SWR_SHELL_STORAGE_KEY,
  armAuthenticatedQueryPersistence,
  claimBrowser,
  clearPersistedQueryCache,
  currentPersistenceNamespace,
  hydrateIndexedDBQueryCache,
  hydrateShellQueryCache,
  isPersistableQueryData,
  isPersistableQueryKey,
  isShellPersistableQueryKey,
  markResponseNoStore,
  readStoredSessionEpoch,
  sanitizeShellEntryData,
  serializePersistedQueryId,
  writeShellEntry,
  type PersistedQueryEntry,
} from '../../src/shared/api/queryPersistence';
import type { Role } from '../../src/shared/access/role';
import { AUTH_SHELL_HINT_KEY, STANDALONE_ROUTE_STORAGE_KEY } from '../../src/shared/utils/reloadRecovery';
import { resolveOAuthSkeletonLayout } from '../../src/shared/types/oauth';
import { removeLocalPreferenceValue, writeLocalPreferenceValue } from '../../src/shared/hooks/useLocalPreference';

function createMemoryStorage(): Storage {
  const map = new Map<string, string>();
  return {
    get length() { return map.size; },
    clear() { map.clear(); },
    getItem(key: string) { return map.get(key) ?? null; },
    key(index: number) { return [...map.keys()][index] ?? null; },
    removeItem(key: string) { map.delete(key); },
    setItem(key: string, value: string) { map.set(key, value); },
  };
}

afterEach(async () => {
  await clearPersistedQueryCache(null);
  removeLocalPreferenceValue('oauth_management_view_v1');
});

describe('queryPersistence allowlist, session epoch, and shell hydration', () => {
  it('allows strictly secret-free projections and refuses all key-bearing, draft, and sensitive queries', () => {
    expect(isPersistableQueryKey(['preferences'])).toBe(true);
    expect(isPersistableQueryKey(['health'])).toBe(true);
    expect(isPersistableQueryKey(['management-identity-directory'])).toBe(true);
    expect(isPersistableQueryKey(['management-providers', false])).toBe(true);
    expect(isPersistableQueryKey(['management-client-keys', 'masked'])).toBe(true);
    expect(isPersistableQueryKey(['model-square'])).toBe(true);
    expect(isPersistableQueryKey(['pricing'])).toBe(true);
    expect(isPersistableQueryKey(['dashboard', 'preset=24h'])).toBe(true);
    expect(isPersistableQueryKey(['insights-cube', 'preset=7d'])).toBe(true);
    expect(isShellPersistableQueryKey(['preferences'])).toBe(true);
    expect(isShellPersistableQueryKey(['dashboard', 'preset=24h'])).toBe(false);

    // Default-deny security boundary: plaintext keys, raw config, credentials, backups, agent/playground.
    expect(isPersistableQueryKey(['management-providers', true])).toBe(false);
    expect(isPersistableQueryKey(['management-providers'])).toBe(false);
    expect(isPersistableQueryKey(['management-client-keys', 'with-keys'])).toBe(false);
    expect(isPersistableQueryKey(['management-client-keys'])).toBe(false);
    expect(isPersistableQueryKey(['management-config-source'])).toBe(false);
    expect(isPersistableQueryKey(['management-config-backups'])).toBe(false);
    expect(isPersistableQueryKey(['cpa-credential'])).toBe(false);
    expect(isPersistableQueryKey(['agent-session'])).toBe(false);
    expect(isPersistableQueryKey(['preference', 'playground_session'])).toBe(false);
    expect(isPersistableQueryKey(['audit-events', { range: '24h' }])).toBe(false);
    expect(isPersistableQueryKey(['dashboard', 'x'.repeat(600)])).toBe(false);
  });

  it('rejects degraded or incomplete catalog/overview payloads from browser persistence', () => {
    expect(isPersistableQueryData(['management-identity-directory'], {
      catalog_status: { providers_known: true, credentials_known: true, plugins_known: true },
    })).toBe(true);
    expect(isPersistableQueryData(['management-identity-directory'], {
      catalog_status: { providers_known: true, credentials_known: false, plugins_known: true },
    })).toBe(false);
    expect(isPersistableQueryData(['management-overview'], { status: 'connected', partial_errors: [] })).toBe(true);
    expect(isPersistableQueryData(['management-overview'], { status: 'degraded', partial_errors: [] })).toBe(false);
    expect(isPersistableQueryData(['management-overview'], { status: 'connected', partial_errors: ['quota'] })).toBe(false);
    expect(isPersistableQueryData(['exchange-rates'], { rates: [], last_error: '' })).toBe(true);
    expect(isPersistableQueryData(['exchange-rates'], { rates: [], last_error: 'upstream timeout' })).toBe(false);
    expect(isPersistableQueryData(['management-routing'], { partial: ['auth_files'] })).toBe(false);
    expect(isPersistableQueryData(['management-routing-models'], { unknown: ['m1'] })).toBe(false);
    expect(isPersistableQueryData(['dashboard-providers', 'preset=24h'], { partial_errors: ['upstream'] })).toBe(false);
    expect(isPersistableQueryData(['dashboard-providers', 'preset=24h'], { partial_errors: [] })).toBe(true);

    // Any response tagged with Cache-Control: no-store (e.g. degraded pricing or system-updates)
    // is automatically rejected from browser SWR persistence.
    const degradedUpdates = { omc_version: { state: 'indeterminate' } };
    markResponseNoStore(degradedUpdates);
    expect(isPersistableQueryData(['system-updates'], degradedUpdates)).toBe(false);
    const degradedPricing = { models: [], partial: [] };
    markResponseNoStore(degradedPricing);
    expect(isPersistableQueryData(['pricing'], degradedPricing)).toBe(false);
  });

  it('hydrates fresh shell entries bound to matching session epoch, ignores expired/mismatched namespaces, and never overwrites newer bootstrap data', () => {
    const storage = createMemoryStorage();
    const now = 1_700_000_000_000;
    const namespace = '/omc|0.5.2';
    const sessionEpoch = 'epoch-1';

    storage.setItem(SWR_SESSION_EPOCH_KEY, sessionEpoch);
    storage.setItem(SWR_SHELL_STORAGE_KEY, JSON.stringify({
      namespace,
      sessionEpoch,
      entries: {
        preferences: { queryKey: ['preferences'], data: { omc_token_style: 'compact' }, updatedAt: now - 5_000 },
        health: { queryKey: ['health'], data: { status: 'ok' }, updatedAt: now - 5_000 },
        'system-updates': { queryKey: ['system-updates'], data: { stale: true }, updatedAt: now - MAX_PERSISTED_QUERY_AGE_MS - 1 },
        secret: { queryKey: ['cpa-credential'], data: { management_key: 'leaked' }, updatedAt: now - 1_000 },
      },
    }));

    const client = new QueryClient();
    // Seed fresher server bootstrap data for `health` before hydrating localStorage.
    client.setQueryData(['health'], { status: 'fresh-bootstrap' }, { updatedAt: now });

    const count = hydrateShellQueryCache(client, { storage, now: () => now, namespace });
    expect(count).toBe(1);
    expect(client.getQueryData(['preferences'])).toEqual({ omc_token_style: 'compact' });
    expect(client.getQueryData(['health'])).toEqual({ status: 'fresh-bootstrap' });
    expect(client.getQueryData(['system-updates'])).toBeUndefined();
    expect(client.getQueryData(['cpa-credential'])).toBeUndefined();

    // Session epoch mismatch discards old-session snapshots even when namespace matches.
    const nextSessionClient = new QueryClient();
    expect(hydrateShellQueryCache(nextSessionClient, { storage, now: () => now, namespace, sessionEpoch: 'epoch-2' })).toBe(0);
    expect(storage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();
  });

  it('marks every hydrated entry stale for one background revalidation without clobbering fresher bootstrap preferences', async () => {
    const storage = createMemoryStorage();
    const now = 1_700_000_000_000;
    const namespace = '/omc|0.5.2';
    const sessionEpoch = 'epoch-reval';

    storage.setItem(SWR_SESSION_EPOCH_KEY, sessionEpoch);
    storage.setItem(SWR_SHELL_STORAGE_KEY, JSON.stringify({
      namespace,
      sessionEpoch,
      entries: {
        preferences: { queryKey: ['preferences'], data: { omc_token_style: 'compact' }, updatedAt: now - 5_000 },
        health: { queryKey: ['health'], data: { status: 'before-save' }, updatedAt: now - 5_000 },
      },
    }));

    const coldClient = new QueryClient();
    expect(hydrateShellQueryCache(coldClient, { storage, now: () => now, namespace })).toBe(2);
    expect(coldClient.getQueryData(['health'])).toEqual({ status: 'before-save' });
    expect(await coldClient.fetchQuery({
      queryKey: ['health'], queryFn: async () => ({ status: 'after-save' }), staleTime: Infinity,
    })).toEqual({ status: 'after-save' });
    expect(coldClient.getQueryData(['preferences'])).toEqual({ omc_token_style: 'compact' });
    let coldFetches = 0;
    const revalidated = await coldClient.fetchQuery({
      queryKey: ['preferences'],
      queryFn: async () => {
        coldFetches += 1;
        return { omc_token_style: 'full' };
      },
      staleTime: Infinity,
    });
    expect(coldFetches).toBe(1);
    expect(revalidated).toEqual({ omc_token_style: 'full' });

    const warmClient = new QueryClient();
    warmClient.setQueryData(['preferences'], { omc_token_style: 'bootstrap' }, { updatedAt: now });
    warmClient.setQueryData(['health'], { status: 'bootstrap' }, { updatedAt: now });
    expect(hydrateShellQueryCache(warmClient, { storage, now: () => now, namespace })).toBe(0);
    let warmFetches = 0;
    const kept = await warmClient.fetchQuery({
      queryKey: ['preferences'],
      queryFn: async () => {
        warmFetches += 1;
        return { omc_token_style: 'unexpected' };
      },
      staleTime: Infinity,
    });
    expect(warmFetches).toBe(0);
    expect(kept).toEqual({ omc_token_style: 'bootstrap' });
  });

  it('stops cross-tab shell writes immediately once another tab revokes SWR_SESSION_EPOCH_KEY on logout', async () => {
    const sharedStorage = createMemoryStorage();
    const client = new QueryClient();
    armAuthenticatedQueryPersistence(client, { storage: sharedStorage, allowInTest: true });
    const epoch = readStoredSessionEpoch(sharedStorage);
    expect(epoch).toBeTruthy();

    // Active session can write shell entries.
    expect(writeShellEntry('/|dev', ['health'], { status: 'ok' }, Date.now(), {
      storage: sharedStorage,
      expectedEpoch: epoch,
    })).toBe(true);
    expect(sharedStorage.getItem(SWR_SHELL_STORAGE_KEY)).toBeTruthy();

    // Simulate Tab A logging out (clearing shared epoch + shell envelope) while Tab B's
    // module state has not yet processed a storage event.
    sharedStorage.removeItem(SWR_SESSION_EPOCH_KEY);
    sharedStorage.removeItem(SWR_SHELL_STORAGE_KEY);

    // Tab B attempting to commit an in-flight response is rejected at commit time.
    expect(writeShellEntry('/|dev', ['health'], { status: 'late-tab-b' }, Date.now(), {
      storage: sharedStorage,
      expectedEpoch: epoch,
    })).toBe(false);
    expect(sharedStorage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();

    // Subsequent cache updates in Tab B are also ignored because it self-disarmed.
    client.setQueryData(['health'], { status: 'after-logout' });
    expect(sharedStorage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();
  });

  it('never persists a late network completion whose fetch started in an earlier session generation', async () => {
    const sharedStorage = createMemoryStorage();
    const client = new QueryClient();
    armAuthenticatedQueryPersistence(client, { storage: sharedStorage, allowInTest: true });

    let resolveEarlierFetch!: (value: { status: string }) => void;
    const earlierFetchPromise = client.fetchQuery({
      queryKey: ['health'],
      queryFn: () => new Promise<{ status: string }>((resolve) => {
        resolveEarlierFetch = resolve;
      }),
    });

    // Session rotates (401 -> sign-out -> fresh login re-arms with a new epoch).
    await clearPersistedQueryCache(sharedStorage);
    armAuthenticatedQueryPersistence(client, { storage: sharedStorage, allowInTest: true });
    expect(sharedStorage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();

    // Even if the earlier request ignored cancellation and resolves after re-arming,
    // its fetch started in an older generation so it must not be written under the new epoch.
    resolveEarlierFetch({ status: 'stale-earlier-session' });
    await earlierFetchPromise;
    expect(sharedStorage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();

    // A fresh request started in the current session persists normally.
    await client.fetchQuery({
      queryKey: ['system-repository'],
      queryFn: async () => ({ stargazers_count: 42 }),
    });
    const envelope = JSON.parse(sharedStorage.getItem(SWR_SHELL_STORAGE_KEY) || '{}') as { entries?: Record<string, unknown> };
    expect(envelope.entries?.['system-repository']).toBeDefined();
    expect(envelope.entries?.['health']).toBeUndefined();
  });

  it('strips playground conversation/preset documents defensively before persisting preferences to localStorage', () => {
    const raw = {
      omc_token_style: 'compact',
      playground_session: { turns: [{ id: 't1', prompt: 'secret prompt' }] },
      playground_presets: [{ id: 'p1', name: 'preset' }],
    };
    const sanitized = sanitizeShellEntryData(['preferences'], raw);
    expect(sanitized).toEqual({ omc_token_style: 'compact' });
    const health = { status: 'ok', playground_session: 'ignored' };
    expect(sanitizeShellEntryData(['health'], health)).toBe(health);
  });

  it('clears persisted shell storage and session epoch on sign-out / unauthorized reset', async () => {
    const storage = createMemoryStorage();
    storage.setItem(SWR_SESSION_EPOCH_KEY, 'epoch-active');
    storage.setItem(SWR_SHELL_STORAGE_KEY, JSON.stringify({ namespace: '/|dev', sessionEpoch: 'epoch-active', entries: {} }));
    await clearPersistedQueryCache(storage);
    expect(storage.getItem(SWR_SESSION_EPOCH_KEY)).toBeNull();
    expect(storage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();
  });

  it('resolves browser-local OAuth layout ahead of stale cached server preferences', () => {
    writeLocalPreferenceValue('oauth_management_view_v1', { layout: 'cards' });
    // Even when cached server preferences still say 'list', local layout wins.
    expect(resolveOAuthSkeletonLayout({ oauth_management_view_v1: { layout: 'list' } }, '')).toBe('cards');
    // Explicit URL query parameter still takes top priority.
    expect(resolveOAuthSkeletonLayout({ oauth_management_view_v1: { layout: 'list' } }, '?layout=list')).toBe('list');
  });
});

/** As much of IndexedDB as the query store uses, over a plain map. */
function createMemoryIndexedDB(records: Map<string, PersistedQueryEntry>) {
  const request = (result: unknown) => {
    const pending: { result: unknown; onsuccess?: () => void } = { result };
    queueMicrotask(() => pending.onsuccess?.());
    return pending;
  };
  const store = {
    getAll: () => request([...records.values()]),
    put: (entry: PersistedQueryEntry) => { records.set(entry.id, entry); },
    delete: (id: string) => { records.delete(id); },
    clear: () => { records.clear(); },
  };
  const db = {
    transaction: () => {
      const tx: { objectStore: () => typeof store; oncomplete?: () => void } = { objectStore: () => store };
      setTimeout(() => tx.oncomplete?.(), 0);
      return tx;
    },
  };
  return { open: () => request(db) };
}

// The module listens for storage events once, on the first window it meets.
const storageListeners: ((event: Partial<StorageEvent>) => void)[] = [];
const unloadListeners: ((event: Pick<Event, 'stopImmediatePropagation'>) => void)[] = [];

describe('claiming a shared browser', () => {
  const MIRRORED_KEY = 'cli-proxy-auth';
  let localStorage: Storage;
  let sessionStorage: Storage;
  let records: Map<string, PersistedQueryEntry>;
  const reload = vi.fn();

  beforeEach(() => {
    localStorage = createMemoryStorage();
    sessionStorage = createMemoryStorage();
    records = new Map();
    reload.mockClear();
    vi.stubGlobal('window', {
      localStorage,
      sessionStorage,
      indexedDB: createMemoryIndexedDB(records),
      location: { reload },
      addEventListener: (type: string, listener: (event: unknown) => void) => {
        if (type === 'storage') storageListeners.push(listener);
        if (type === 'beforeunload') unloadListeners.push(listener);
      },
    });
  });

  /** What a session leaves behind when nobody signs out. */
  async function leaveStoredQueries() {
    // The first claim of a browser clears IndexedDB in the background.
    await new Promise((resolve) => { setTimeout(resolve, 5); });
    const namespace = currentPersistenceNamespace();
    const sessionEpoch = 'epoch-before';
    const updatedAt = Date.now() - 1_000;
    localStorage.setItem(SWR_SESSION_EPOCH_KEY, sessionEpoch);
    localStorage.setItem(SWR_SHELL_STORAGE_KEY, JSON.stringify({
      namespace, sessionEpoch, entries: { health: { queryKey: ['health'], data: { status: 'theirs' }, updatedAt } },
    }));
    const queryKey = ['management-auth-files'];
    const id = serializePersistedQueryId(namespace, queryKey);
    records.set(id, { id, namespace, sessionEpoch, queryKey, data: { files: ['theirs'] }, updatedAt });
  }

  /** Starts the console the way both entry points do, and returns what reached the cache. */
  async function startAs(identity: string, role: Role) {
    const client = new QueryClient();
    claimBrowser(identity, role);
    hydrateShellQueryCache(client);
    armAuthenticatedQueryPersistence(client, { allowInTest: true });
    await hydrateIndexedDBQueryCache(client);
    return [client.getQueryData(['health']), client.getQueryData(['management-auth-files'])];
  }

  const THEIRS = [{ status: 'theirs' }, { files: ['theirs'] }];

  it('keeps the stored queries of the same identity', async () => {
    claimBrowser('management-key', 'admin');
    await leaveStoredQueries();
    expect(await startAs('management-key', 'admin')).toEqual(THEIRS);
  });

  it.each<[string, () => void, string, Role]>([
    ['another person', () => claimBrowser('management-key', 'admin'), 'p-1', 'auditor'],
    ['the same person with a lower role', () => claimBrowser('p-1', 'admin'), 'p-1', 'auditor'],
    ['a browser that never stored an identity', () => undefined, 'management-key', 'admin'],
  ])('drops the stored queries for %s', async (_case, before, identity, role) => {
    before();
    await leaveStoredQueries();
    expect(await startAs(identity, role)).toEqual([undefined, undefined]);
    expect(records.size).toBe(0);
    expect(localStorage.getItem(SWR_SHELL_STORAGE_KEY)).toBeNull();
  });

  it('forgets the last page of another identity and still knows the shell is signed in', () => {
    claimBrowser('management-key', 'admin');
    localStorage.setItem(STANDALONE_ROUTE_STORAGE_KEY, '{"path":"/config"}');
    claimBrowser('management-key', 'admin');
    expect(localStorage.getItem(STANDALONE_ROUTE_STORAGE_KEY)).not.toBeNull();
    claimBrowser('p-1', 'auditor');
    expect(localStorage.getItem(STANDALONE_ROUTE_STORAGE_KEY)).toBeNull();
    expect(sessionStorage.getItem(AUTH_SHELL_HINT_KEY)).toBe('1');
  });

  it('withdraws the mirrored management key from everybody but the Admin who left it', () => {
    claimBrowser('management-key', 'admin');
    localStorage.setItem(MIRRORED_KEY, 'key');
    claimBrowser('management-key', 'admin');
    expect(localStorage.getItem(MIRRORED_KEY)).toBe('key');
    claimBrowser('p-admin', 'admin');
    expect(localStorage.getItem(MIRRORED_KEY)).toBeNull();

    claimBrowser('p-1', 'auditor');
    localStorage.setItem(MIRRORED_KEY, 'key');
    claimBrowser('p-1', 'auditor');
    expect(localStorage.getItem(MIRRORED_KEY)).toBeNull();
  });

  it('withdraws the browser-local filters that belong to Admin pages', () => {
    const stored = (key: string) => localStorage.getItem(`omc:pref:${key}`);
    for (const key of ['log_filters', 'service_log_filters', 'agent_target', 'omc_sidebar_width']) writeLocalPreferenceValue(key, 260);
    claimBrowser('management-key', 'admin');
    expect(stored('log_filters')).toBe('260');
    claimBrowser('p-1', 'operator');
    expect(['log_filters', 'service_log_filters', 'agent_target'].map(stored)).toEqual([null, null, null]);
    expect(stored('omc_sidebar_width')).toBe('260');
  });

  it('reloads a tab once another tab signs somebody else in', () => {
    claimBrowser('management-key', 'admin');
    const key = 'omc:identity';
    const mine = localStorage.getItem(key);
    const send = (event: Partial<StorageEvent>) => storageListeners.forEach((listener) => listener(event));
    send({ key, newValue: mine });
    send({ key: `${key}/another-console`, newValue: 'auditor:p-1' });
    send({ key, newValue: null });
    expect(reload).not.toHaveBeenCalled();
    // A page may ask about unsaved work before every reload but the one for somebody else.
    const unload = { stopImmediatePropagation: vi.fn() };
    unloadListeners.forEach((listener) => listener(unload));
    expect(unload.stopImmediatePropagation).not.toHaveBeenCalled();
    send({ key, newValue: 'auditor:p-1' });
    expect(reload).toHaveBeenCalledOnce();
    unloadListeners.forEach((listener) => listener(unload));
    expect(unload.stopImmediatePropagation).toHaveBeenCalledOnce();
  });
});
