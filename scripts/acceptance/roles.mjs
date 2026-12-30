/**
 * What each role finds in the console. The server refuses what a role may not do; these checks hold
 * the console to not offering it, and to not asking for it by itself.
 */
const ADMIN = ['admin'];
const OPERATORS = ['admin', 'operator'];
const AUDITORS = ['admin', 'auditor'];
const EVERYBODY = ['admin', 'operator', 'auditor'];

/** `[route, settled selector, roles, mayShowProviderKeys]`. The roles repeat the server's rules on purpose. */
const ROUTES = [
  ['/dashboard', '.dashboard-page:has(.heatmap-panel .heatmap-stage):has([data-testid="dashboard-credential-quota"] .quota-row):has(.dashboard-providers-section .provider-list-panel) .tile-head', EVERYBODY],
  ['/trends', '[data-testid="trends-page"]:has([data-testid="trends-quota"]:not([aria-busy])):has([data-testid="trends-mover"]) [data-testid="trends-lane-other_failures"]', EVERYBODY],
  ['/agent', '[data-testid="agent-page"]', ADMIN],
  ['/playground', '[data-testid="playground-empty"]', ADMIN],
  ['/model-square', '.model-square-page [data-model-identity]', EVERYBODY],
  // API Connections and client key management show plaintext keys to an Admin by contract.
  ['/api-connections', '.api-connections-page [data-testid="api-connection-facts"]', EVERYBODY, true],
  ['/oauth-management', '.oauth-management-page [data-testid="oauth-credential-record"]', EVERYBODY],
  ['/api-keys', '[data-testid="keys-count"]', EVERYBODY, true],
  ['/routing', '[data-testid="routing-page"] [data-member]', EVERYBODY],
  ['/usage/events', '.usage-events-page .request-row', EVERYBODY],
  ['/pricing', '[data-testid="pricing-page"] [data-row-key]', EVERYBODY],
  ['/insights', '[data-testid="insights-page"]:not([aria-busy]) [data-testid="insights-keys"]', EVERYBODY],
  ['/ranking', '[data-testid="ranking-page"] [data-testid="ranking-participation-state"]', EVERYBODY],
  ['/logs', '.logs-page .log-line', ADMIN],
  ['/audit', '[data-testid="audit-page"]', EVERYBODY],
  ['/people', '[data-testid="people-page"]', AUDITORS],
  ['/plugins', '.plugins-page [data-plugin-panel="installed"]', ADMIN],
  ['/plugins/store', '[data-plugin-panel="store"]', ADMIN],
  ['/plugins/settings', '[data-plugin-panel="settings"]', ADMIN],
  ['/config', '.config-page .config-workbench', ADMIN, true],
  ['/omc-settings', '.omc-settings-page .terminal-title', OPERATORS],
  ['/omc-settings#data', '#omc-setting-pricing-sync', OPERATORS],
  ['/system', '.system-page [data-testid="sys-card-storage"]', EVERYBODY],
  // Retired paths redirect every role alike, so only Admin opens them here.
  ['/ai-providers', '.api-connections-page', ADMIN, true],
  ['/oauth', '.oauth-management-page', ADMIN],
  ['/quota', '.oauth-management-page', ADMIN],
  ['/auth-files', '.oauth-management-page', ADMIN],
];

/** Controls that show without a click, one selector each, and the roles that may use them. */
const CONTROLS = {
  '/dashboard': [
    ['[data-testid="dashboard-layout-arrange"]', OPERATORS],
    ['.quota-refresh', OPERATORS],
  ],
  '/model-square': [['.model-square-page button[aria-label="Refresh catalogs"]', OPERATORS]],
  '/api-connections': [
    ['.api-connections-page button:has-text("Add API connection")', ADMIN],
    ['.api-connections-page button[aria-label^="Edit: "]', ADMIN],
    ['.api-connections-page button[aria-label^="Delete: "]', ADMIN],
    ['[data-testid="api-connection-rename"]', OPERATORS],
    ['.api-connections-page [aria-label^="Change icon: "]', OPERATORS],
    ['.api-connections-page [role="switch"]', OPERATORS],
    ['.api-connections-page [data-reorder-handle]', OPERATORS],
  ],
  '/oauth-management': [
    ['[data-testid="oauth-add-menu"]', ADMIN],
    ['.oauth-management-page button:has-text("OAuth sign-in")', OPERATORS],
    ['[data-testid="oauth-model-rules"]', OPERATORS],
    ['[data-testid="oauth-warmup-settings"]', OPERATORS],
    ['[data-testid="oauth-auto-pause-settings"]', OPERATORS],
    ['[data-testid="oauth-select-mode"]', OPERATORS],
    ['[data-testid="oauth-refresh-quota"]', OPERATORS],
    ['[data-testid="oauth-credential-configure"]', OPERATORS],
    ['[data-testid="oauth-credential-refresh"]', OPERATORS],
    ['[data-testid="oauth-credential-rename"]', OPERATORS],
    ['[data-testid="oauth-credential-record"] [role="switch"]', OPERATORS],
    ['[data-testid="oauth-credential-record"] [role="checkbox"]', OPERATORS],
  ],
  '/api-keys': [
    ['.keys-page button[aria-label^="Reveal secret: "]', ADMIN],
    ['.keys-page button[aria-label="Copy"]', ADMIN],
    ['.keys-page button:has-text("Add API key")', OPERATORS],
    ['.keys-page button[aria-label^="Edit: "]', OPERATORS],
    ['.keys-page button[aria-label^="Delete: "]', OPERATORS],
  ],
  '/routing': [['[data-testid="routing-page"] button[aria-label="Change tier"]', OPERATORS]],
  '/usage/events': [
    ['.request-actions button[aria-label="Refresh"]', OPERATORS],
    ['[data-testid="request-set-price"]', OPERATORS],
  ],
  '/pricing': [['[data-testid="pricing-row-edit"]', OPERATORS]],
  '/ranking': [
    ['[data-testid="ranking-join-btn"]', ADMIN],
    ['[data-testid="ranking-manage-btn"]', ADMIN],
  ],
  '/audit': [['[data-testid="audit-page"] button[aria-label="Export"]', AUDITORS]],
  '/omc-settings': [
    ['.omc-settings-page button:has-text("Updates & plugins")', ADMIN],
    ['.omc-settings-page button:has-text("Network")', ADMIN],
  ],
  '/omc-settings#data': [['#omc-setting-data-retention', ADMIN]],
  '/system': [
    ['.system-page button[aria-label="Check for updates"]', ADMIN],
    ['[data-testid="sys-card-maintenance"]', ADMIN],
    ['[data-testid="sys-card-storage"] button:has-text("Manage")', ADMIN],
  ],
};

/** The routes a role may open, in the shape of the suite's `auditRoutes`. */
export function roleRoutes(role, pageSecrets) {
  return ROUTES
    .filter(([, , roles]) => roles.includes(role))
    .map(([route, selector, , mayShowProviderKeys]) => [route, selector, mayShowProviderKeys ? {} : { pageSecrets }]);
}

export function controlsFor(role, route) {
  return (CONTROLS[route] ?? []).map(([selector, roles]) => ({ selector, isExpected: roles.includes(role) }));
}

/** What only shows after a click or behind an address: the command palette, a request's diagnostics and links that open an editor. */
export async function runRoleAcceptance({ role, appURL, page, check, checkEventually }) {
  const isAdmin = role === 'admin';
  const canOperate = OPERATORS.includes(role);
  const open = async (path, settled) => {
    await page.goto(`${appURL}${path}`, { waitUntil: 'domcontentloaded' });
    await page.locator(settled).first().waitFor({ state: 'visible', timeout: 15_000 });
  };

  if (!isAdmin) {
    await open('/config', '[data-testid="page-refused"]');
    check(`${role} is refused CPA Configuration`, await page.locator('.config-page').count() === 0);
  }

  // Each link is spent by the page, which is the moment an editor would open.
  const isSpent = (parameter) => page.waitForURL((url) => !url.searchParams.has(parameter), { timeout: 15_000 });
  const dialog = page.getByRole('dialog');
  for (const [path, parameter, settled, isOpened] of [
    ['/api-connections?action=add', 'action', '[data-testid="api-connection-facts"]', isAdmin],
    ['/api-connections?provider=codex-0', 'provider', '[data-testid="api-connection-facts"]', isAdmin],
    ['/oauth-management?action=connect&connect_provider=anthropic', 'action', '[data-testid="oauth-credential-record"]', canOperate],
  ]) {
    await open(path, settled);
    await isSpent(parameter);
    if (isOpened) {
      await checkEventually(`${path} opens for ${role}`, () => dialog.isVisible());
    } else {
      await page.waitForLoadState('networkidle');
      check(`${path} opens nothing for ${role}`, await dialog.count() === 0);
    }
  }

  if (canOperate) {
    await open('/api-keys', '[data-testid="keys-count"]');
    await page.locator('.keys-page button[aria-label^="Edit: "]').first().click();
    await page.locator('#gateway-key-alias').waitFor({ state: 'visible' });
    check(`the key editor ${isAdmin ? 'offers' : 'leaves out'} the key itself for ${role}`,
      (await page.locator('#gateway-key-value').count() > 0) === isAdmin);
  }

  await open('/usage/events', '.request-row');
  await page.locator('.request-row').first().click();
  await page.getByRole('tab', { name: /^Diagnostics/ }).click();
  await page.getByRole('heading', { name: 'Upstream response headers', exact: true }).waitFor({ state: 'visible' });
  check(`a request's diagnostics ${isAdmin ? 'offer' : 'leave out'} the raw log for ${role}`,
    (await page.getByRole('heading', { name: 'Raw request log', exact: true }).count() > 0) === isAdmin);

  await open('/audit', '[data-testid="audit-page"]');
  await page.keyboard.press('ControlOrMeta+k');
  const palette = page.getByTestId('command-palette');
  await palette.waitFor({ state: 'visible' });
  for (const [query, isOffered] of [
    ['Sign in with OAuth', canOperate],
    ['Add an API connection', isAdmin],
    ['Connect an external agent', isAdmin],
    ['GitHub token', isAdmin],
  ]) {
    await palette.getByRole('combobox').fill(query);
    const option = palette.getByRole('option').filter({ hasText: query });
    if (isOffered) await checkEventually(`the palette offers "${query}" to ${role}`, async () => await option.count() > 0);
    else check(`the palette leaves "${query}" out for ${role}`, await option.count() === 0);
  }
  await page.keyboard.press('Escape');
}
