/**
 * The translation gate: structural and formatting checks for the i18n catalogs.
 *
 * This fork reads English only, and the English catalog is the typed source of every message id.
 * What this automated gate verifies:
 *
 * - The registry and the locale directories agree, so a catalog directory other than `en` fails;
 * - No id is defined in multiple domain files (preventing silent overwrite during catalog assembly);
 * - Balanced braces, valid ICU plural structures (mandatory `other` branch, valid category names);
 * - Empty, whitespace-padded, or structurally malformed translation values are rejected;
 * - Every key in the source catalog is referenced somewhere in codebase or through a computed prefix;
 * - Every registered Agent capability has localized copy;
 * - Enforced GLOSSARY.md terms and the nav/page-title casing contract from STYLE.md hold;
 * - No `.ts` or `.tsx` source file under apps/web/src outside the catalog holds a Chinese character
 *   (`pnpm check:english` covers every other tracked file).
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { messagePlaceholders, pluralBranches } from '../../apps/web/src/shared/i18n/format.ts';
import { LANGUAGES } from '../../apps/web/src/shared/i18n/language.ts';
import { isEntryPoint } from '../build/is-entry-point.mjs';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const I18N = path.join(ROOT, 'apps', 'web', 'src', 'shared', 'i18n');
const LOCALES = path.join(I18N, 'locales');
const SOURCE_LANG = 'en';

type Messages = Record<string, string>;

export interface Problem {
  kind: string;
  message: string;
}

async function loadModule(file: string): Promise<Messages> {
  return (await import(pathToFileURL(file).href)).default as Messages;
}

function domainFiles(lang: string): string[] {
  return fs.readdirSync(path.join(LOCALES, lang)).filter((name) => name.endsWith('.ts') && name !== 'index.ts').sort();
}

function sourceFiles(directory: string): string[] {
  const files: string[] = [];
  for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
    const fullPath = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      if (fullPath !== LOCALES) files.push(...sourceFiles(fullPath));
    } else if (/\.(?:ts|tsx)$/.test(entry.name) && !entry.name.includes('.test.')) {
      files.push(fullPath);
    }
  }
  return files;
}

/** Strips comments so a key mentioned in prose does not count as code. */
function withoutComments(text: string): string {
  // Newlines inside a block comment are kept, so a reported line number is still the file's.
  return text
    .replace(/\/\*[\s\S]*?\*\//g, (comment) => comment.replace(/[^\n]/g, ''))
    .replace(/(^|[^:'"`\\])\/\/.*$/gm, '$1');
}

function validateTemplateFormat(template: string): string | undefined {
  let depth = 0;
  for (let i = 0; i < template.length; i++) {
    if (template[i] === '{') depth++;
    else if (template[i] === '}') {
      depth--;
      if (depth < 0) return 'unmatched closing brace `}`';
    }
  }
  if (depth !== 0) return 'unclosed opening brace `{`';

  let index = 0;
  while (index < template.length) {
    const open = template.indexOf('{', index);
    if (open < 0) break;
    let d = 0;
    let close = -1;
    for (let j = open; j < template.length; j++) {
      if (template[j] === '{') d++;
      else if (template[j] === '}') {
        d--;
        if (d === 0) {
          close = j;
          break;
        }
      }
    }
    if (close < 0) break;
    const body = template.slice(open + 1, close);
    const pluralHead = /^\s*([A-Za-z0-9_]+)\s*,\s*plural\s*,/.exec(body);
    if (pluralHead) {
      const remainder = body.slice(pluralHead[0].length);
      const branches = pluralBranches(remainder);
      if (!branches.has('other')) return 'a plural form needs an `other` branch';
      for (const [category, text] of branches.entries()) {
        if (!/^(=[0-9]+|zero|one|two|few|many|other)$/.test(category)) {
          return `invalid plural category: "${category}"`;
        }
        const inner = validateTemplateFormat(text);
        if (inner) return `inside plural branch "${category}": ${inner}`;
      }
    }
    index = close + 1;
  }
  return undefined;
}

export async function checkCatalogs(): Promise<{ problems: Problem[] }> {
  const problems: Problem[] = [];
  const fail = (kind: string, message: string) => problems.push({ kind, message });

  // Registry and locale directories.
  const registered = LANGUAGES.map((language) => language.id as string);
  const directories = fs.readdirSync(LOCALES, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => entry.name);
  for (const id of registered) {
    if (!directories.includes(id)) fail('registry', `language "${id}" is registered but apps/web/src/shared/i18n/locales/${id} is not a directory`);
  }
  for (const id of directories) {
    if (!registered.includes(id)) fail('registry', `apps/web/src/shared/i18n/locales/${id} is not registered in apps/web/src/shared/i18n/language.ts`);
  }

  // The source catalog: ids are unique across its files.
  const sourceDomains = domainFiles(SOURCE_LANG);
  const sourceDomainSet = new Set(sourceDomains);
  const owners = new Map<string, string>();
  const source: Messages = {};
  const sourceOrderByFile = new Map<string, string[]>();
  const sourceModules = await Promise.all(
    sourceDomains.map(async (file) => [file, await loadModule(path.join(LOCALES, SOURCE_LANG, file))] as const),
  );
  for (const [file, messages] of sourceModules) {
    sourceOrderByFile.set(file, Object.keys(messages));
    for (const [key, value] of Object.entries(messages)) {
      const owner = owners.get(key);
      if (owner) fail('duplicate', `"${key}" is defined in both ${owner} and ${file}`);
      owners.set(key, file);
      source[key] = value;
    }
  }

  // Every language, against the source.
  const catalogs = new Map<string, Messages>();
  catalogs.set(SOURCE_LANG, source);
  await Promise.all(
    registered.map(async (lang) => {
      // A registered language with no directory is already a registry problem; reading the missing
      // directory would throw instead of reporting it.
      if (!directories.includes(lang)) return;
      const files = domainFiles(lang);
      for (const file of sourceDomains) if (!files.includes(file)) fail('structure', `locales/${lang}/ has no ${file}`);
      for (const file of files) if (!sourceDomainSet.has(file)) fail('structure', `locales/${lang}/${file} has no source file in locales/${SOURCE_LANG}/`);
      const index = fs.readFileSync(path.join(LOCALES, lang, 'index.ts'), 'utf8');
      for (const file of files) {
        if (!index.includes(`from './${file.replace(/\.ts$/, '')}'`)) fail('structure', `locales/${lang}/index.ts does not import ${file}`);
      }
      if (lang === SOURCE_LANG) return;
      // Files are kept in the source's order, so a reviewer can read two languages side by side.
      const commonFiles = files.filter((name) => sourceDomainSet.has(name));
      const loaded = await Promise.all(
        commonFiles.map(async (file) => [file, await loadModule(path.join(LOCALES, lang, file))] as const),
      );
      const assembled: Messages = {};
      for (const [file, messages] of loaded) {
        const sourceOrder = sourceOrderByFile.get(file) ?? [];
        const order = Object.keys(messages);
        const misplaced = order.findIndex((key, idx) => key !== sourceOrder[idx]);
        if (misplaced >= 0 && order.length === sourceOrder.length) {
          fail('order', `locales/${lang}/${file}: "${order[misplaced]}" is out of order; the source has "${sourceOrder[misplaced]}" there`);
        }
        Object.assign(assembled, messages);
      }
      catalogs.set(lang, assembled);
    }),
  );

  for (const lang of registered) {
    const catalog = catalogs.get(lang);
    if (!catalog) continue;
    for (const [key, sourceValue] of Object.entries(source)) {
      const value = catalog[key];
      if (typeof value !== 'string') {
        fail('missing', `${lang}: "${key}" has no translation`);
        continue;
      }
      if (value.trim() === '' && sourceValue.trim() !== '') fail('empty', `${lang}: "${key}" is empty`);
      if (value !== value.trim() && sourceValue === sourceValue.trim()) fail('whitespace', `${lang}: "${key}" has leading or trailing whitespace`);
      const expected = messagePlaceholders(sourceValue).join(', ');
      const actual = messagePlaceholders(value).join(', ');
      if (expected !== actual) fail('placeholder', `${lang}: "${key}" reads {${actual}} but the source reads {${expected}}`);
      const formatProblem = validateTemplateFormat(value);
      if (formatProblem) fail('format', `${lang}: "${key}": ${formatProblem}`);
    }
  }

  // Every id is referenced, by its literal or by a computed prefix such as `insights.metric.${...}`.
  const webRoot = path.join(ROOT, 'apps', 'web');
  const strippedSources = sourceFiles(path.join(webRoot, 'src')).map((file) => ({
    relative: path.relative(webRoot, file).split(path.sep).join('/'),
    stripped: withoutComments(fs.readFileSync(file, 'utf8')),
  }));
  const code = strippedSources.map((entry) => entry.stripped).join('\n');
  const literals = new Set(code.match(/['"`][A-Za-z0-9_.-]+['"`]/g)?.map((literal) => literal.slice(1, -1)) ?? []);
  const prefixes = [
    ...[...code.matchAll(/`([a-z_]+\.[A-Za-z0-9_.-]*)\$\{/g)].map((match) => match[1]),
    // `prefixedKey('audit.cat.', value)`: the prefix is spelled out on its own, and the runtime
    // suffix is what `hasMessage` answers for.
    ...[...code.matchAll(/prefixedKey\('([A-Za-z0-9_.-]+)'/g)].map((match) => match[1]),
  ];
  for (const key of Object.keys(source)) {
    if (literals.has(key)) continue;
    if (prefixes.some((prefix) => key.startsWith(prefix))) continue;
    if (key.startsWith(CAPABILITY_PREFIX)) continue;
    fail('unused', `"${key}" (${owners.get(key)}) is not referenced by any source file`);
  }

  // Capability copy is looked up by computed id, so the reference scan cannot see a missing one.
  // Kept synchronized with Registry.List(agent.PRINCIPAL) by TestOpenUICapabilityCatalogue.
  const capabilityNamesPath = path.join(ROOT, 'internal', 'agent', 'openui', 'registered_capabilities.json');
  const names = new Set<string>(JSON.parse(fs.readFileSync(capabilityNamesPath, 'utf8')) as string[]);
  for (const name of names) {
    for (const key of [`${CAPABILITY_PREFIX}${name}`, `${CAPABILITY_PREFIX}${name}.description`]) {
      if (!(key in source)) fail('capability', `capability "${name}" has no copy "${key}"`);
    }
  }
  for (const key of Object.keys(source)) {
    if (key.startsWith(CAPABILITY_PREFIX) && !names.has(key.slice(CAPABILITY_PREFIX.length).replace(/\.description$/, ''))) {
      fail('capability', `"${key}" names no registered capability`);
    }
  }

  // Spellings GLOSSARY.md has settled. The table is prose for a reader and a block at the end of the
  // same file for this check, so the two cannot drift into disagreeing about what is enforced.
  const glossaryPath = path.join(I18N, 'GLOSSARY.md');
  const glossary = fs.existsSync(glossaryPath) ? fs.readFileSync(glossaryPath, 'utf8') : '';
  const enforcedBlock = /```glossary-enforced\n([\s\S]*?)```/.exec(glossary)?.[1];
  // An absent block is a glossary problem, not a pass: removing the fence would otherwise switch
  // every spelling check off while `GLOSSARY.md` still reads as though it enforced them.
  if (!enforcedBlock?.trim()) fail('glossary', 'GLOSSARY.md has no glossary-enforced block');
  for (const line of (enforcedBlock ?? '').split('\n')) {
    if (!line.trim()) continue;
    const [lang, rejected, preferred] = line.split('\t');
    if (!lang || !rejected || !preferred) {
      fail('glossary', `GLOSSARY.md line "${line}" is not "language<TAB>rejected<TAB>preferred"`);
      continue;
    }
    const catalog = catalogs.get(lang);
    if (!catalog) {
      fail('glossary', `GLOSSARY.md enforces a spelling for "${lang}", which is not a registered language`);
      continue;
    }
    for (const [key, value] of Object.entries(catalog)) {
      if (value.toLowerCase().includes(rejected.toLowerCase())) fail('glossary', `${lang}: "${key}" writes ${rejected}; GLOSSARY.md says ${preferred}`);
    }
  }

  // Capitalization contract (STYLE.md): navigation entries and page titles use Title Case, and
  // dedicated page-title keys must agree with their sidebar `nav.*` entry so the sidebar,
  // top bar, and page heading never drift apart.
  for (const lang of TITLE_CASE_LOCALES) {
    const catalog = catalogs.get(lang);
    if (!catalog) continue;
    for (const [key, value] of Object.entries(catalog)) {
      const isNavEntry = key.startsWith('nav.') && !TITLE_CASE_EXCLUDED_NAV.has(key);
      if (!isNavEntry && !PAGE_TITLE_KEYS.has(key)) continue;
      if (!isTitleCase(value)) {
        fail('casing', `${lang}: "${key}" = "${value}" must use Title Case (see apps/web/src/shared/i18n/STYLE.md)`);
      }
    }
  }
  for (const [lang, catalog] of catalogs.entries()) {
    for (const [navKey, pageTitleKey] of NAV_PAGE_TITLE_PARITY) {
      const navValue = catalog[navKey];
      const pageValue = catalog[pageTitleKey];
      if (navValue && pageValue && navValue !== pageValue) {
        fail('casing', `${lang}: "${pageTitleKey}" ("${pageValue}") must match "${navKey}" ("${navValue}")`);
      }
    }
  }

  // This fork reads English only, so no source file here may hold a Chinese character, in code or
  // in a comment. A label that has to match Chinese data is written with escapes.
  const CJK = /[\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]/;
  for (const file of sourceFiles(path.join(webRoot, 'src'))) {
    const relative = path.relative(webRoot, file).split(path.sep).join('/');
    const lines = fs.readFileSync(file, 'utf8').split('\n');
    for (const [index, line] of lines.entries()) {
      if (CJK.test(line)) fail('hardcoded', `${relative}:${index + 1} holds Chinese text`);
    }
  }

  return { problems };
}

const CAPABILITY_PREFIX = 'agent.capability.';

const TITLE_CASE_LOCALES = ['en'] as const;
const TITLE_CASE_EXCLUDED_NAV = new Set(['nav.update_available']);
const PAGE_TITLE_KEYS = new Set([
  'pro.connections_title',
  'keys.title',
  'orch.title',
  'ranking.title',
  'pricing.title',
  'omc.title',
  'sys.title',
  'events.title',
]);
// Dedicated page-title keys that must match their sidebar `nav.*` entry in every locale.
// (`nav.ranking` vs `ranking.title` is intentionally excluded: the sidebar uses the short label
// "Ranking" while the page heading uses "Community Ranking".)
const NAV_PAGE_TITLE_PARITY: ReadonlyArray<readonly [string, string]> = [
  ['nav.api_connections', 'pro.connections_title'],
  ['nav.api_keys', 'keys.title'],
  ['nav.routing', 'orch.title'],
  ['nav.pricing', 'pricing.title'],
  ['nav.omc_settings', 'omc.title'],
  ['nav.system', 'sys.title'],
  ['nav.usage_events', 'events.title'],
];
const TITLE_CASE_MINOR_WORDS = new Set([
  'a', 'an', 'and', 'as', 'at', 'by', 'for', 'from', 'in', 'of', 'on', 'or', 'the', 'to', 'via', 'with',
]);
const CANONICAL_TITLE_TOKENS: Readonly<Record<string, string>> = {
  api: 'API',
  cpa: 'CPA',
  github: 'GitHub',
  oauth: 'OAuth',
  omc: 'OMC',
};

function isTitleCase(value: string): boolean {
  const tokens = value
    .replace(/\{[^}]*\}/g, '')
    .split(/[\s/]+/)
    .map((token) => token.replace(/^[^A-Za-z0-9]+|[^A-Za-z0-9]+$/g, ''))
    .filter(Boolean);
  return tokens.every((token, index) => {
    if (!/^[A-Za-z]/.test(token)) return true;
    const lower = token.toLowerCase();
    const canonical = CANONICAL_TITLE_TOKENS[lower];
    if (canonical) return token === canonical;
    if (index > 0 && TITLE_CASE_MINOR_WORDS.has(lower)) return token === lower;
    return /^[A-Z]/.test(token);
  });
}

if (isEntryPoint(import.meta.url)) {
  const { problems } = await checkCatalogs();
  for (const problem of problems) console.error(`${problem.kind.toUpperCase()}: ${problem.message}`);
  console.log(problems.length === 0 ? `i18n: ${LANGUAGES.length} languages consistent` : `i18n: ${problems.length} problems`);
  if (problems.length > 0) process.exitCode = 1;
}
