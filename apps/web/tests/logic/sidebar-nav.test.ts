/**
 * Logic-level tests for the console rail's layout: which entries it shows, and in what order.
 *
 * What is decided without a DOM is asserted here: which stored values count as a hidden set or an
 * order, what hiding and showing do to the former, what dragging and stepping do to the latter, that
 * the entry owning the rail can never be hidden but can be moved, that a move across a group heading
 * changes nothing, and that the projection the rail and the settings panel both read drops exactly
 * the hidden entries - after ordering, so a hidden entry keeps its place - and the group headings
 * they leave empty, and which stored values count as the folded groups. That the rail actually redraws without them, and that both choices survive a
 * reload, is the `sidebar-customization` browser probe's claim.
 */
import assert from 'node:assert/strict';
import {
  DEFAULT_FOLDED_NAV,
  DEFAULT_HIDDEN_NAV,
  DEFAULT_NAV_ORDER,
  LOCKED_NAV_KEYS,
  applyNavOrder,
  buildNavGroupSpecs,
  hiddenNavSet,
  hideNavKey,
  isHideableNavKey,
  moveNavEntry,
  navEntryLabel,
  navGroupsFor,
  parseFoldedNavGroups,
  parseHiddenNavKeys,
  parseNavOrder,
  parseSiderWidth,
  retainVisibleGroups,
  setNavGroupFolded,
  showNavKey,
  stepNavEntry,
  type NavGroup,
  type NavOrder,
} from '../../src/shared/types/sidebarNav.ts';
import { can, canVisit, homePath, setRole, type Role } from '../../src/shared/access/role.ts';
import { omcSettingsSectionsFor } from '../../src/shared/types/omcSettings.ts';
import { resolveApiDocsUrl } from '../../src/shared/types/config.ts';
import { test, vi } from 'vitest';

test('sidebar nav', () => {
  const group = (key: string, labelKey: NavGroup['labelKey'], keys: string[]): NavGroup => ({
    key,
    labelKey,
    items: keys.map((itemKey) => ({ key: itemKey, labelKey: `nav.${itemKey}`, isLiteralLabel: true as const, icon: null })),
  });

  const model = (): NavGroup[] => [
    group('operate', 'nav.group.operate', ['/dashboard', '/agent', '/playground']),
    group('records', 'nav.group.records', ['/logs', '/audit']),
    group('control', 'nav.group.control', ['/omc-settings']),
  ];

  const keysOf = (groups: NavGroup[]) => groups.flatMap((entry) => entry.items.map((item) => item.key));

  // ── the stored value is input, not state ────────────────────────────────────

  assert.equal(parseHiddenNavKeys([])?.length, 0, 'an empty document is an empty hidden set');
  assert.deepEqual(parseHiddenNavKeys(['/agent']), ['/agent']);
  assert.deepEqual(parseHiddenNavKeys(['/agent', '/agent']), ['/agent'], 'a repeated key is stored once');
  assert.equal(parseHiddenNavKeys('[/agent]'), undefined, 'a string is not a hidden set');
  assert.equal(parseHiddenNavKeys({ hidden: ['/agent'] }), undefined, 'an object is not a hidden set');
  assert.equal(parseHiddenNavKeys(null), undefined);
  assert.equal(parseHiddenNavKeys(undefined), undefined);
  assert.deepEqual(
    parseHiddenNavKeys(['/agent', 7, '', '   ', null, { key: '/logs' }, '/logs', 'x'.repeat(129), '/audit']),
    ['/agent', '   ', '/logs', '/audit'],
    'every value that is not a bounded non-empty string is dropped rather than trusted',
  );
  assert.deepEqual(parseHiddenNavKeys(['/omc-settings']), [], 'the entry that owns the rail is not hideable');

  // ── what the rail can and cannot lose ───────────────────────────────────────

  assert.equal(isHideableNavKey('/agent'), true);
  assert.equal(isHideableNavKey('/omc-settings'), false);
  assert.ok(LOCKED_NAV_KEYS.has('/omc-settings'), 'the settings entry is the locked one');
  assert.equal(DEFAULT_HIDDEN_NAV.length, 0, 'nothing is hidden until the operator hides it');
  assert.ok(Object.isFrozen(DEFAULT_HIDDEN_NAV), 'the fallback is module-scope and frozen for reference stability');

  // ── hiding and showing ──────────────────────────────────────────────────────

  assert.deepEqual(hideNavKey([], '/agent'), ['/agent']);
  assert.deepEqual(hideNavKey(['/logs'], '/agent'), ['/agent', '/logs'], 'the hidden set is kept sorted');
  assert.deepEqual(hideNavKey(['/agent'], '/agent'), ['/agent'], 'hiding a hidden entry changes nothing');
  assert.deepEqual(hideNavKey([], '/omc-settings'), [], 'a locked entry cannot enter the hidden set');
  assert.deepEqual(showNavKey(['/agent', '/logs'], '/agent'), ['/logs']);
  assert.deepEqual(showNavKey([], '/agent'), [], 'showing a visible entry changes nothing');

  const original = hideNavKey([], '/agent');
  const next = hideNavKey(original, '/logs');
  assert.deepEqual(original, ['/agent'], 'hiding returns a new set rather than mutating the current one');
  assert.deepEqual(next, ['/agent', '/logs']);

  // ── the filter the rail and the panel both read ─────────────────────────────

  assert.deepEqual(keysOf(retainVisibleGroups(model(), hiddenNavSet([]))), keysOf(model()), 'nothing hidden means every entry');
  assert.deepEqual(
    keysOf(retainVisibleGroups(model(), hiddenNavSet(['/agent']))),
    ['/dashboard', '/playground', '/logs', '/audit', '/omc-settings'],
    'a hidden entry leaves the rail and its group keeps the rest',
  );
  const thinned = retainVisibleGroups(model(), hiddenNavSet(['/logs', '/audit']));
  assert.deepEqual(thinned.map((entry) => entry.key), ['operate', 'control'], 'a group with nothing left goes with its entries');
  assert.deepEqual(thinned.map((entry) => entry.labelKey), ['nav.group.operate', 'nav.group.control'], 'the remaining groups keep their own order');
  const untouched = model();
  retainVisibleGroups(untouched, hiddenNavSet(['/agent']));
  assert.deepEqual(keysOf(untouched), keysOf(model()), 'filtering does not mutate the model it is given');
  // The filter itself knows nothing about the lock - it drops whatever set it is handed, which is
  // why the lock has to hold where a set is built, at the stored document and at the toggle.
  assert.deepEqual(
    retainVisibleGroups(model(), hiddenNavSet(parseHiddenNavKeys(['/omc-settings']) ?? [])).map((entry) => entry.key),
    ['operate', 'records', 'control'],
    'the entry that owns the rail cannot be filtered out, because no stored document can name it',
  );

  // ── the label a row and a rail entry share ──────────────────────────────────

  const t = (key: string) => `t:${key}`;
  assert.equal(navEntryLabel({ key: '/agent', labelKey: 'nav.agent', icon: null }, t), 't:nav.agent');
  assert.equal(
    navEntryLabel({ key: '/x', labelKey: 'Weather', isLiteralLabel: true, icon: null },
    t),
    'Weather',
    'a plugin registers its own page label, which is not a translation key',
  );

  // ── the stored order is input, not state ────────────────────────────────────

  assert.deepEqual(parseNavOrder({}), {}, 'an empty document is no stored order');
  assert.deepEqual(
    parseNavOrder({ operate: ['/agent', '/dashboard'] }),
    { operate: ['/agent', '/dashboard'] },
  );
  assert.deepEqual(
    parseNavOrder({ operate: ['/agent', '/agent', '/dashboard'] }),
    { operate: ['/agent', '/dashboard'] },
    'a repeated key keeps its first position',
  );
  assert.deepEqual(
    parseNavOrder({
      operate: ['/agent', 7, '', 'x'.repeat(129), '/dashboard'],
      records: 'not-an-array',
      gateway: [],
      '': ['/logs'],
      ['g'.repeat(129)]: ['/audit'],
    }),
    { operate: ['/agent', '/dashboard'] },
    'a group that is not an array, an empty group, and a key that is not a bounded route key are dropped',
  );
  assert.equal(parseNavOrder([]), undefined, 'an array is not an order');
  assert.equal(parseNavOrder('{"operate":[]}'), undefined, 'a string is not an order');
  assert.equal(parseNavOrder(null), undefined);
  assert.equal(parseNavOrder(undefined), undefined);
  assert.deepEqual(
    parseNavOrder({ control: ['/system', '/omc-settings'] }),
    { control: ['/system', '/omc-settings'] },
    'the entry that owns the rail can be ordered - only hiding it is refused',
  );

  // ── the rail in the operator's order ────────────────────────────────────────

  const noOrder: NavOrder = {};
  const ordered = (order: NavOrder) =>
    applyNavOrder(model(), order).flatMap((entry) => entry.items.map((item) => item.key));

  assert.deepEqual(ordered(noOrder), keysOf(model()), 'no stored order reads the model as written');
  assert.deepEqual(
    applyNavOrder(model(), noOrder).map((entry) => entry.key),
    ['operate', 'records', 'control'],
    'the groups keep their own order',
  );
  assert.deepEqual(
    ordered({ operate: ['/playground', '/dashboard', '/agent'] }),
    ['/playground', '/dashboard', '/agent', '/logs', '/audit', '/omc-settings'],
    'a group is reordered inside itself and the other groups are untouched',
  );
  assert.deepEqual(
    ordered({ operate: ['/playground'] }),
    ['/playground', '/dashboard', '/agent', '/logs', '/audit', '/omc-settings'],
    'a destination the document does not name is appended in the model\'s own order',
  );
  assert.deepEqual(
    ordered({ operate: ['/gone', '/dashboard'] }),
    ['/dashboard', '/agent', '/playground', '/logs', '/audit', '/omc-settings'],
    'a stored key that names no destination in the model is skipped, not drawn',
  );
  assert.deepEqual(
    ordered({ nowhere: ['/agent'] }),
    keysOf(model()),
    'a group the model does not have is not a group the rail draws',
  );
  assert.ok(Object.isFrozen(DEFAULT_NAV_ORDER), 'the fallback is module-scope and frozen for reference stability');
  assert.equal(Object.keys(DEFAULT_NAV_ORDER).length, 0, 'nothing is ordered until the operator orders it');

  // ── moving an entry ─────────────────────────────────────────────────────────

  const moved = moveNavEntry(model(), noOrder, '/playground', '/dashboard', 'before');
  assert.deepEqual(moved.operate, ['/playground', '/dashboard', '/agent'], 'a drop before a row lands before it');
  assert.deepEqual(
    Object.keys(moved),
    ['operate'],
    'only the group the entry moved in is written; the others stay as the model draws them',
  );
  assert.equal(
    moveNavEntry(model(), noOrder, '/dashboard', '/agent', 'before'),
    noOrder,
    'a drop that lands where the row already sits changes nothing at all',
  );

  const originalOrder: NavOrder = { operate: ['/playground', '/dashboard', '/agent'] };
  const stepped = moveNavEntry(model(), originalOrder, '/agent', '/playground', 'before');
  assert.deepEqual(stepped.operate, ['/agent', '/playground', '/dashboard']);
  assert.deepEqual(originalOrder.operate, ['/playground', '/dashboard', '/agent'], 'moving returns a new document');
  assert.equal(
    moveNavEntry(model(), originalOrder, '/dashboard', '/playground', 'after'),
    originalOrder,
    'a document that would come out identical is not replaced',
  );
  // A destination in another group cannot be a target: the groups say what an entry is, so a drop
  // across a heading is not an ordering choice and leaves the document exactly as it was.
  assert.equal(moveNavEntry(model(), originalOrder, '/agent', '/logs', 'before'), originalOrder, 'a cross-group move changes nothing at all');
  assert.equal(moveNavEntry(model(), originalOrder, '/agent', '/agent', 'before'), originalOrder, 'a drop onto itself changes nothing');
  assert.equal(moveNavEntry(model(), originalOrder, '/gone', '/agent', 'before'), originalOrder, 'a move naming no destination changes nothing');

  // A plugin page whose plugin stopped keeps its exact place, including when the operator moves an
  // entry in another group: the groups the move does not touch are carried over as they are, rather
  // than re-derived and having their unavailable keys pushed to the end.
  const withPlugins = (): NavGroup[] => [
    ...model().slice(0, 2),
    group('plugins', 'nav.group.plugins', ['/plugins', '/plugins/store']),
    ...model().slice(2),
  ];
  const stoppedFirst: NavOrder = { plugins: ['/plugin-pages/gone/0', '/plugins/store', '/plugins'] };
  const afterAnotherMove = moveNavEntry(withPlugins(), stoppedFirst, '/playground', '/dashboard', 'before');
  assert.equal(afterAnotherMove.plugins, stoppedFirst.plugins, 'a group the move does not touch is carried over as it is');
  assert.deepEqual(afterAnotherMove.operate, ['/playground', '/dashboard', '/agent']);
  assert.deepEqual(
    moveNavEntry(withPlugins(), stoppedFirst, '/plugins', '/plugins/store', 'before').plugins,
    ['/plugin-pages/gone/0', '/plugins', '/plugins/store'],
    'a move inside the group keeps a stopped destination where it was',
  );
  assert.deepEqual(
    moveNavEntry(withPlugins(), { plugins: ['/plugin-pages/gone/0', '/plugins'] }, '/plugins/store', '/plugins', 'before').plugins,
    ['/plugin-pages/gone/0', '/plugins/store', '/plugins'],
    'a destination the document does not name yet is appended, then moved',
  );

  // ── stepping an entry ───────────────────────────────────────────────────────

  assert.deepEqual(stepNavEntry(model(), noOrder, '/dashboard', 1).operate, ['/agent', '/dashboard', '/playground']);
  assert.equal(stepNavEntry(model(), noOrder, '/dashboard', -1), noOrder, 'the first entry cannot step earlier');
  assert.equal(stepNavEntry(model(), noOrder, '/playground', 1), noOrder, 'the last entry cannot step later');
  assert.equal(stepNavEntry(model(), noOrder, '/gone', 1), noOrder, 'stepping a destination the model does not have changes nothing');

  // ── ordering and hiding are independent ─────────────────────────────────────

  const rearranged = applyNavOrder(model(), { operate: ['/playground', '/dashboard', '/agent'] });
  assert.deepEqual(
    retainVisibleGroups(rearranged, hiddenNavSet(['/dashboard'])).flatMap((entry) => entry.items.map((item) => item.key)),
    ['/playground', '/agent', '/logs', '/audit', '/omc-settings'],
    'the hidden entry leaves the ordered rail and the entries around it keep their places',
  );
  assert.deepEqual(
    keysOf(model()),
    ['/dashboard', '/agent', '/playground', '/logs', '/audit', '/omc-settings'],
    'ordering does not mutate the model it is given',
  );

  // ── folding groups ──────────────────────────────────────────────────────────

  assert.deepEqual([...DEFAULT_FOLDED_NAV], [], 'every group starts open');
  assert.ok(Object.isFrozen(DEFAULT_FOLDED_NAV));
  assert.deepEqual(parseFoldedNavGroups([]), [], 'an empty document unfolds every group');
  assert.deepEqual(parseFoldedNavGroups(['records', 'records', 7, '']), ['records'], 'repeats and non-keys are dropped');
  assert.deepEqual(parseFoldedNavGroups(['operate', 'plugins']), ['operate', 'plugins'], 'every captioned group can stay folded');
  assert.equal(parseFoldedNavGroups('records'), undefined, 'a string is not a fold set');
  assert.deepEqual(setNavGroupFolded(['plugins'], 'records', true), ['plugins', 'records'], 'the fold set is kept sorted');
  assert.deepEqual(setNavGroupFolded(['plugins', 'records'], 'plugins', false), ['records']);
  assert.deepEqual(setNavGroupFolded([], 'records', false), [], 'unfolding an open group changes nothing');
  assert.equal(parseSiderWidth(260.4), 260);
  assert.equal(parseSiderWidth(900), 320, 'a stored width past the ceiling is pulled back into range');
  assert.equal(parseSiderWidth(120), 200);
  assert.equal(parseSiderWidth('260'), undefined);

  // ── demo header API documentation target ────────────────────────────────────

  assert.equal(resolveApiDocsUrl('/demo'), '/api-reference/');
  assert.equal(resolveApiDocsUrl(''), 'https://github.com/jrmatherly/oh-my-cpa/blob/main/docs/openapi/swagger.json');
  assert.equal(resolveApiDocsUrl('/'), 'https://github.com/jrmatherly/oh-my-cpa/blob/main/docs/openapi/swagger.json');
  assert.equal(resolveApiDocsUrl('/omc'), 'https://github.com/jrmatherly/oh-my-cpa/blob/main/docs/openapi/swagger.json');
});

test('saved API Connections visibility and order accept the legacy route key', () => {
  assert.deepEqual(parseHiddenNavKeys(['/ai-providers']), ['/api-connections']);
  assert.deepEqual(parseHiddenNavKeys(['/ai-providers', '/api-connections']), ['/api-connections']);
  assert.deepEqual(
    parseNavOrder({ gateway: ['/routing', '/ai-providers', '/api-keys', '/api-connections'] }),
    { gateway: ['/routing', '/api-connections', '/api-keys'] },
  );
});

// A new page fails here until somebody decides who may open it.
const ADMIN_PAGES = ['/agent', '/playground', '/logs', '/plugins', '/plugins/store', '/config'];
const OPERATOR_PAGES = ['/omc-settings'];
const AUDITOR_PAGES = ['/people'];
const SHARED_PAGES = [
  '/dashboard', '/my-usage', '/model-square', '/api-connections', '/oauth-management', '/api-keys', '/routing', '/usage/events',
  '/audit', '/insights', '/trends', '/ranking', '/pricing', '/system',
];

test('the navigation of each role holds the pages it may open', () => {
  vi.stubGlobal('window', { __OMCPA_CONFIG__: { companySignIn: 'https://omc.example.test/api/auth/oidc/start' } });
  setRole('admin', 'Ana'); // a person is signed in, so they have a usage of their own
  const pagesOf = (role: Role) => navGroupsFor(role, buildNavGroupSpecs()).flatMap((group) => group.items.map((item) => item.key)).sort();
  assert.deepEqual(pagesOf('admin'), [...ADMIN_PAGES, ...OPERATOR_PAGES, ...AUDITOR_PAGES, ...SHARED_PAGES].sort());
  assert.deepEqual(pagesOf('operator'), [...OPERATOR_PAGES, ...SHARED_PAGES].sort());
  assert.deepEqual(pagesOf('auditor'), [...AUDITOR_PAGES, ...SHARED_PAGES].sort());
  assert.deepEqual(pagesOf('user'), ['/my-usage']);
  assert.deepEqual(navGroupsFor('admin', buildNavGroupSpecs()), buildNavGroupSpecs(), 'an Admin keeps the whole rail');
  assert.deepEqual(
    navGroupsFor('auditor', buildNavGroupSpecs()).map((group) => group.key),
    ['operate', 'gateway', 'records', 'observe', 'control'],
    'a group without pages is left out',
  );
  vi.unstubAllGlobals();
  assert.equal(pagesOf('admin').includes('/people'), false, 'without company sign-in there are no people');
  setRole('admin');
  assert.equal(pagesOf('admin').includes('/my-usage'), false, 'the management key has no usage of its own');
});

test('a User has one page, and it is their first', () => {
  setRole('user', ''); // a person without a name
  assert.equal(homePath('user'), '/my-usage');
  for (const role of ['admin', 'operator', 'auditor'] as const) assert.equal(homePath(role), '/dashboard');
  for (const path of ['/', '/my-usage', '/my-usage/?x=1']) assert.equal(canVisit('user', path), true, path);
  for (const path of ['/dashboard', '/usage/events', '/api-keys', '/people', '/quota', '/ai-providers', '/omc-settings', '/authorize/op-1', '/not-a-page']) {
    assert.equal(canVisit('user', path), false, path);
  }
  setRole('admin');
});

test('a page nobody classified is for Admins', () => {
  for (const path of ['/', '/ai-providers', '/auth-files', '/oauth', '/quota', '/usage/events/', '/model-square?model=x']) {
    assert.equal(canVisit('auditor', path), true, path);
  }
  for (const path of ['/config', '/config?field=x', '/authorize/op-1', '/plugins/settings', '/plugin-store', '/plugin-pages/a/0', '/not-a-page', '/usage', 'constructor']) {
    assert.equal(canVisit('auditor', path), false, path);
    assert.equal(canVisit('operator', path), false, path);
    assert.equal(canVisit('admin', path), true, path);
  }
  assert.equal(canVisit('operator', '/omc-settings#theme'), true);
  assert.equal(canVisit('auditor', '/omc-settings'), false);
});

test('what each role may do', () => {
  const abilitiesOf = (role: Role) => (['operate', 'administer', 'export-audit'] as const).filter((ability) => can(role, ability));
  assert.deepEqual(abilitiesOf('admin'), ['operate', 'administer', 'export-audit']);
  assert.deepEqual(abilitiesOf('operator'), ['operate']);
  assert.deepEqual(abilitiesOf('auditor'), ['export-audit']);
});

// A new setting is an Operator's until it is marked, so this list makes somebody decide.
test('the OMC settings an Operator may change', () => {
  assert.deepEqual(omcSettingsSectionsFor('operator').flatMap((section) => section.settings.map((setting) => setting.id)), [
    'theme-mode', 'palette-light', 'palette-dark', 'font-ui', 'font-mono', 'font-library', 'sidebar-entries',
    'request-model-icons', 'reduced-motion',
    'timezone', 'display-currency', 'exchange-rates', 'token-style', 'tps-calculation', 'trend-color',
    'quota-refresh', 'quota-refresh-on-reset', 'pricing-sync',
  ]);
});
