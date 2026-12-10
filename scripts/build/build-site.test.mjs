import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { runInNewContext } from 'node:vm';
import { resolveSiteVersion, stageApiReference, stageSite } from './build-site.mjs';
import { syncDocsSite, listDocsPages, DOCS_SECTIONS } from './sync-docs-site.mjs';
import { renderLanding } from '../../apps/site/landing/render.mjs';
import { fontPlatformOf } from '../../apps/web/src/shared/types/fonts.ts';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

function cssProperty(css, selector, property) {
  const source = css.replace(/\/\*[\s\S]*?\*\//g, '');
  for (const [, selectors, declarations] of source.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (!selectors.split(',').some((candidate) => candidate.trim() === selector)) continue;
    const value = declarations.match(new RegExp(`(?:^|;)\\s*${property}:\\s*([^;]+)`))?.[1].trim();
    if (value) return value;
  }
  return undefined;
}

test('landing page uses the console platform font stacks and text roles', () => {
  const landingCss = fs.readFileSync(path.join(ROOT, 'apps/site/landing/site.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(ROOT, 'apps/web/src/index.css'), 'utf8');
  for (const selector of [':root', ":root[data-font-platform='windows']"]) {
    for (const property of ['--font-system-ui', '--font-system-mono']) {
      const actual = cssProperty(landingCss, selector, property);
      const expected = cssProperty(consoleCss, selector, property);
      assert.ok(expected, `console is missing ${selector} ${property}`);
      assert.equal(actual, expected, `landing ${selector} ${property} must match the console`);
    }
  }
  assert.equal(cssProperty(landingCss, 'body', '--font-ui'), 'var(--font-system-ui)');
  assert.equal(cssProperty(landingCss, 'body', '--font-mono'), 'var(--font-system-mono)');
  for (const selector of ['body', '.console', '.mini']) {
    assert.equal(cssProperty(landingCss, selector, 'font-family'), 'var(--font-ui)', selector);
  }
  assert.equal(cssProperty(landingCss, '.c-chip', 'font-family'), undefined, 'chat mode inherits the UI face');
  for (const selector of ['.c-cmp-row .c-cmp-num', '.c-cmp-rate b', '.c-route-row b', '.c-model', '.r-time', '.r-model', '.r-row .r-num', '.cost-value', '.m-name', '.m-cost', '.m-share', '.o-track', '.rc-paper']) {
    assert.equal(cssProperty(landingCss, selector, 'font-family'), 'var(--font-mono)', selector);
  }
});

test('the landing page chooses the same platform as the console before loading the stylesheet', () => {
  for (const lang of ['en']) {
    const html = renderLanding(lang, { version: '0.0.0' });
    const boot = html.match(/<script>([\s\S]*?)<\/script>/)?.[1];
    assert.ok(boot, `${lang} is missing its inline boot script`);
    assert.ok(html.indexOf('<script>') < html.indexOf('<link rel="stylesheet"'), 'platform must be selected before the stylesheet loads');
    for (const navigator of [
      { userAgent: '', userAgentData: { platform: 'Windows' } },
      { userAgent: '', platform: 'Win32' },
      { userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)' },
      { userAgent: 'Darwin', platform: 'MacIntel' },
      { userAgent: '', userAgentData: { platform: 'macOS' } },
      { userAgent: '', platform: 'Linux x86_64' },
    ]) {
      const root = { dataset: {}, classList: { add() {}, contains() { return true; }, remove() {} } };
      const storage = { getItem() { return null; } };
      runInNewContext(boot, {
        document: { documentElement: root, querySelector() { return {}; } },
        localStorage: storage,
        sessionStorage: storage,
        location: { pathname: '/' },
        navigator,
        setTimeout() {},
      });
      assert.equal(root.dataset.fontPlatform, fontPlatformOf(navigator), `${lang}: ${JSON.stringify(navigator)}`);
    }
  }
});

test('docs site manifest points every page to existing canonical repository files', () => {
  const slugs = new Set();
  for (const page of listDocsPages()) {
    assert.ok(fs.existsSync(path.join(ROOT, page.source.en)), `missing EN source: ${page.source.en}`);
    assert.ok(page.title.en && page.description.en, `untitled page: ${page.slug}`);
    assert.equal(slugs.has(page.slug), false, `duplicate slug: ${page.slug}`);
    slugs.add(page.slug);
  }
  assert.equal(DOCS_SECTIONS[0].dir, 'start', 'the first section is the beginner path');
});

test('syncDocsSite generates MDX, agent Markdown and llms.txt with rewritten links', async () => {
  const docsAppDir = fs.mkdtempSync(path.join(os.tmpdir(), 'omc-docs-sync-'));
  try {
    const staleDir = path.join(docsAppDir, 'public', 'zh');
    fs.mkdirSync(staleDir, { recursive: true });
    fs.writeFileSync(path.join(staleDir, 'llms.txt'), 'left by an older build\n');
    const result = await syncDocsSite({ repoRoot: ROOT, docsAppDir });
    assert.equal(fs.existsSync(staleDir), false, 'output of a retired language is removed');
    assert.equal(result.pageCount, listDocsPages().length);
    for (const file of ['index.mdx', 'start/quickstart.mdx', 'install/index.mdx']) {
      assert.ok(fs.existsSync(path.join(result.contentDir, file)), `missing ${file}`);
    }

    const enQuickstart = fs.readFileSync(path.join(result.contentDir, 'start', 'quickstart.mdx'), 'utf8');
    assert.ok(enQuickstart.includes('source: "docs/quickstart.md"'));
    assert.ok(enQuickstart.includes('](/en/install/standalone/)'));

    const remote = fs.readFileSync(path.join(result.contentDir, 'install', 'remote-access.mdx'), 'utf8');
    assert.ok(!remote.includes('```caddyfile'), 'unsupported caddyfile language must be normalized for Shiki');

    const publicDir = path.join(docsAppDir, 'public');
    const agentMarkdown = fs.readFileSync(path.join(publicDir, 'en', 'start', 'quickstart.md'), 'utf8');
    assert.ok(agentMarkdown.startsWith('# Quickstart'));
    assert.ok(agentMarkdown.includes('](https://omc.junze.dev/docs/en/install/standalone/)'), 'agent Markdown links are absolute');
    const llms = fs.readFileSync(path.join(publicDir, 'llms.txt'), 'utf8');
    assert.ok(llms.includes('https://omc.junze.dev/docs/en/start/quickstart.md'));
  } finally {
    fs.rmSync(docsAppDir, { recursive: true, force: true });
  }
});

test('stageApiReference emits self-contained assets and hashed Scalar bundle', async () => {
  const outDir = fs.mkdtempSync(path.join(os.tmpdir(), 'omc-api-reference-'));
  try {
    const { scalarFile } = await stageApiReference({ outDir });
    assert.match(scalarFile, /^scalar\.[a-f0-9]{8}\.js$/);

    const files = fs.readdirSync(outDir).sort();
    assert.deepEqual(files, ['favicon.svg', 'index.html', scalarFile, 'swagger.json']);

    const html = fs.readFileSync(path.join(outDir, 'index.html'), 'utf8');
    assert.ok(html.includes(`./${scalarFile}`), 'HTML must load the hashed local Scalar bundle');
    assert.ok(html.includes('./swagger.json'), 'HTML must load the local swagger.json');
    assert.equal(html.includes('cdn.jsdelivr.net'), false);
    assert.equal(html.includes('unpkg.com'), false);

    const committedSpec = fs.readFileSync(path.join(ROOT, 'docs', 'openapi', 'swagger.json'), 'utf8');
    const stagedSpec = fs.readFileSync(path.join(outDir, 'swagger.json'), 'utf8');
    assert.equal(stagedSpec, committedSpec);

    const headersText = fs.readFileSync(path.join(ROOT, 'apps', 'site', '_headers'), 'utf8');
    const catchAllPos = headersText.indexOf('\n/*\n');
    const docsRulePos = headersText.indexOf('/docs/_next/static/*');
    const scalarRulePos = headersText.indexOf('/api-reference/scalar.*.js');
    const demoRulePos = headersText.indexOf('/demo/assets/*');
    assert.ok(
      catchAllPos >= 0 && docsRulePos > catchAllPos && scalarRulePos > catchAllPos && demoRulePos > catchAllPos,
      'catch-all /* rule must precede asset overrides',
    );
    assert.equal(headersText.match(/!\s*Cache-Control/g)?.length, 3, 'each asset override must detach inherited Cache-Control');
  } finally {
    fs.rmSync(outDir, { recursive: true, force: true });
  }
});

test('stageSite composes replaceable landing root, /docs, /api-reference, and /demo with path ownership checks', async () => {
  const sandbox = fs.mkdtempSync(path.join(os.tmpdir(), 'omc-site-'));
  try {
    const customLanding = path.join(sandbox, 'custom-landing');
    const fakeDocsDist = path.join(sandbox, 'docs-dist');
    const fakeConsoleDist = path.join(sandbox, 'console-dist');
    const outDir = path.join(sandbox, 'dist');

    fs.mkdirSync(customLanding, { recursive: true });
    fs.writeFileSync(path.join(customLanding, 'index.html'), '<!doctype html><html><body>Custom Landing</body></html>\n');
    fs.writeFileSync(path.join(customLanding, 'copy.mjs'), 'export const x = 1;\n');

    fs.mkdirSync(path.join(fakeDocsDist, 'en'), { recursive: true });
    fs.writeFileSync(path.join(fakeDocsDist, 'index.html'), '<html>docs entry</html>');
    fs.writeFileSync(path.join(fakeDocsDist, 'en', 'index.html'), '<html>en docs</html>');
    fs.writeFileSync(path.join(fakeDocsDist, 'search-index.json'), '{"type":"advanced"}');

    fs.mkdirSync(path.join(fakeConsoleDist, 'assets'), { recursive: true });
    fs.writeFileSync(
      path.join(fakeConsoleDist, 'index.html'),
      '<!doctype html><html><head><script>window.__OMCPA_CONFIG__ = {};</script></head><body><div id="root"></div></body></html>\n',
    );
    fs.writeFileSync(path.join(fakeConsoleDist, 'assets', 'app.js'), 'console.log("ok");\n');

    const { scalarFile, hasDocs, hasDemo } = await stageSite({
      outDir,
      landingDir: customLanding,
      docsSourceDir: fakeDocsDist,
      consoleSourceDir: fakeConsoleDist,
    });
    assert.equal(hasDocs, true);
    assert.equal(hasDemo, true);
    assert.equal(fs.readFileSync(path.join(outDir, 'index.html'), 'utf8'), '<!doctype html><html><body>Custom Landing</body></html>\n');
    assert.ok(fs.existsSync(path.join(outDir, 'copy.mjs')), 'unrendered custom landing copies all files as-is');
    assert.ok(fs.existsSync(path.join(outDir, '_headers')));
    assert.ok(fs.existsSync(path.join(outDir, 'favicon.svg')));
    assert.ok(fs.existsSync(path.join(outDir, 'wordmark-light.svg')));
    assert.ok(fs.existsSync(path.join(outDir, 'wordmark-dark.svg')));
    assert.ok(fs.existsSync(path.join(outDir, 'api-reference', scalarFile)));
    assert.ok(fs.existsSync(path.join(outDir, 'api-reference', 'swagger.json')));
    assert.ok(fs.existsSync(path.join(outDir, 'docs', 'index.html')));
    assert.ok(fs.existsSync(path.join(outDir, 'docs', 'en', 'index.html')));
    assert.ok(fs.existsSync(path.join(outDir, 'docs', 'search-index.json')));

    const demoHtml = fs.readFileSync(path.join(outDir, 'demo', 'index.html'), 'utf8');
    assert.ok(demoHtml.includes('<base href="/demo/">'));
    assert.ok(demoHtml.includes('"basePath":"/demo"'));
    assert.ok(demoHtml.includes('"apiBaseUrl":"/demo/api/v1"'));
    assert.ok(demoHtml.includes('"mediaBaseUrl":"/demo/media"'));
    assert.ok(demoHtml.includes('"demo":true'));
    assert.equal(fs.existsSync(path.join(outDir, 'demo', '_headers')), false);

    const sitemap = fs.readFileSync(path.join(outDir, 'sitemap.xml'), 'utf8');
    assert.ok(sitemap.includes('<loc>https://omc.junze.dev/docs/en/install/standalone/</loc>'));
    assert.ok(sitemap.includes('hreflang="en" href="https://omc.junze.dev/docs/en/start/quickstart/"'));
    assert.equal(sitemap.includes('<loc>https://omc.junze.dev/</loc>'), false, 'a copied landing has no known pages');
    assert.ok(fs.readFileSync(path.join(outDir, 'robots.txt'), 'utf8').includes('Sitemap: https://omc.junze.dev/sitemap.xml'));

    const renderedOut = path.join(sandbox, 'dist-rendered');
    await stageSite({ outDir: renderedOut, includeDocs: false, includeDemo: false });
    assert.equal(fs.existsSync(path.join(renderedOut, 'render.mjs')), false, 'the renderer is build input, not a published file');
    assert.equal(fs.existsSync(path.join(renderedOut, 'copy.mjs')), false, 'landing copy module is build input, not a published file');
    const enLanding = fs.readFileSync(path.join(renderedOut, 'index.html'), 'utf8');
    assert.ok(enLanding.includes('<link rel="canonical" href="https://omc.junze.dev/">'));
    assert.ok(enLanding.includes('hreflang="en" href="https://omc.junze.dev/"'));
    assert.ok(enLanding.includes('content="https://omc.junze.dev/og/home-en.png"'));
    assert.ok(enLanding.includes('"@type":"SoftwareApplication"'));
    assert.equal(fs.existsSync(path.join(renderedOut, 'zh')), false, 'the fork publishes one language');
    for (const asset of ['site.css', 'site.js', 'images/hero-split.en.webp', 'og/home-en.png', 'og/docs-en.png']) {
      assert.ok(fs.existsSync(path.join(renderedOut, asset)), `missing ${asset}`);
    }
    assert.ok(fs.readFileSync(path.join(renderedOut, 'sitemap.xml'), 'utf8').includes('<loc>https://omc.junze.dev/</loc>'));

    const apiOnlyOut = path.join(sandbox, 'dist-api-only');
    const apiOnlyResult = await stageSite({
      outDir: apiOnlyOut,
      landingDir: customLanding,
      includeDocs: false,
      includeDemo: false,
    });
    assert.equal(apiOnlyResult.hasDocs, false);
    assert.equal(apiOnlyResult.hasDemo, false);
    assert.equal(fs.existsSync(path.join(apiOnlyOut, 'docs')), false);
    assert.equal(fs.existsSync(path.join(apiOnlyOut, 'demo')), false);

    const conflictingApiLanding = path.join(sandbox, 'conflicting-api-landing');
    fs.mkdirSync(path.join(conflictingApiLanding, 'api-reference'), { recursive: true });
    await assert.rejects(
      () => stageSite({ outDir, landingDir: conflictingApiLanding, includeDocs: false, includeDemo: false }),
      /must not contain api-reference/,
    );

    const conflictingDocsLanding = path.join(sandbox, 'conflicting-docs-landing');
    fs.mkdirSync(path.join(conflictingDocsLanding, 'docs'), { recursive: true });
    await assert.rejects(
      () => stageSite({ outDir, landingDir: conflictingDocsLanding, docsSourceDir: fakeDocsDist, includeDemo: false }),
      /must not contain docs/,
    );

    const conflictingDemoLanding = path.join(sandbox, 'conflicting-demo-landing');
    fs.mkdirSync(path.join(conflictingDemoLanding, 'demo'), { recursive: true });
    await assert.rejects(
      () => stageSite({ outDir, landingDir: conflictingDemoLanding, includeDocs: false, consoleSourceDir: fakeConsoleDist }),
      /must not contain demo/,
    );
  } finally {
    fs.rmSync(sandbox, { recursive: true, force: true });
  }
});

test('resolveSiteVersion prefers stable GitHub latest release tag and falls back to package.json', async () => {
  const pkgVersion = JSON.parse(fs.readFileSync(path.join(ROOT, 'package.json'), 'utf8')).version;

  assert.equal(
    await resolveSiteVersion({
      repoRoot: ROOT,
      fetchImpl: async () =>
        new Response(null, {
          status: 302,
          headers: { Location: 'https://github.com/jrmatherly/oh-my-cpa/releases/tag/v0.4.3' },
        }),
    }),
    '0.4.3',
  );

  assert.equal(
    await resolveSiteVersion({
      repoRoot: ROOT,
      fetchImpl: async () => new Response(JSON.stringify({ tag_name: 'v0.9.1' }), { status: 200 }),
    }),
    '0.9.1',
  );

  assert.equal(
    await resolveSiteVersion({
      repoRoot: ROOT,
      fetchImpl: async () => new Response(JSON.stringify({ tag_name: 'v1.0.0-rc.1' }), { status: 200 }),
    }),
    pkgVersion,
  );

  assert.equal(
    await resolveSiteVersion({
      repoRoot: ROOT,
      fetchImpl: async () => {
        throw new Error('network down');
      },
    }),
    pkgVersion,
  );
});
