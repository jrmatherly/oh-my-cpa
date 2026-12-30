import fs from 'node:fs';
import path from 'node:path';

// Every place outside tools-versions.json that names a toolchain version. CI installs Node from
// package.json engines and Go from tools-versions.json, so a pin left behind elsewhere (the
// release workflow, the image build) stays green in PR CI and only fails a release.
const PIN_SITES = [
  { tool: 'node', file: '.node-version', pattern: /^(\S+)\s*$/gm },
  { tool: 'node', file: 'package.json', read: (text) => [JSON.parse(text).engines?.node] },
  { tool: 'node', file: 'Dockerfile', pattern: /^FROM\s.*\bnode:([^\s-]+)-alpine\b/gm },
  { tool: 'node', file: '.github/workflows/release.yml', pattern: /\bnode-version:[ \t]*["']?([^\s"'#]*)/g },
  { tool: 'go', file: 'Dockerfile', pattern: /^FROM\s.*\bgolang:([^\s-]+)-alpine\b/gm },
  { tool: 'go', file: '.github/workflows/release.yml', pattern: /\bgo-version:[ \t]*(?:\$\{\{[^}\n]*\|\|[ \t]*)?["']?([^\s"'#]*)/g },
  { tool: 'go', file: '.github/workflows/release.yml', pattern: /\bgo_version=(\d[\d.]*)/g },
  { tool: 'pnpm', file: 'package.json', read: (text) => [JSON.parse(text).packageManager?.replace(/^pnpm@/, '')] },
  { tool: 'pnpm', file: 'package.json', read: (text) => [JSON.parse(text).engines?.pnpm] },
];

/** Lists each pin site whose version differs from tools-versions.json, or that names none. */
export function findPinDisagreements(root, versions) {
  const problems = [];
  for (const site of PIN_SITES) {
    const text = fs.readFileSync(path.join(root, site.file), 'utf8');
    const found = site.read ? site.read(text) : [...text.matchAll(site.pattern)].map((match) => match[1]);
    const expected = versions[site.tool].version;
    if (found.length === 0 || found.some((value) => value === undefined)) {
      problems.push(`${site.file} names no ${site.tool} version (tools-versions.json says ${expected})`);
      continue;
    }
    for (const value of new Set(found)) {
      if (value !== expected) problems.push(`${site.file} pins ${site.tool} ${value}, tools-versions.json says ${expected}`);
    }
  }
  return problems;
}
