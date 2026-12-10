/** Exercises the check that every toolchain pin agrees with tools-versions.json. */
import assert from 'node:assert/strict';
import test from 'node:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { findPinDisagreements } from './toolchain-pins.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const versions = JSON.parse(fs.readFileSync(path.join(root, 'scripts', 'verify', 'tools-versions.json'), 'utf8'));
const PIN_FILES = ['.node-version', 'package.json', 'Dockerfile', '.github/workflows/release.yml'];

function sandbox(t, edit) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'omc-pins-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  for (const file of PIN_FILES) {
    fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
    fs.copyFileSync(path.join(root, file), path.join(dir, file));
  }
  edit(dir);
  return dir;
}

function rewrite(dir, file, from, to) {
  const target = path.join(dir, file);
  const text = fs.readFileSync(target, 'utf8');
  assert.ok(text.includes(from), `${file} holds ${from}`);
  fs.writeFileSync(target, text.replace(from, to));
}

test('the repository pins one version of each tool', () => {
  assert.deepEqual(findPinDisagreements(root, versions), []);
});

// A Renovate Node PR moves these three and leaves engines and tools-versions.json behind.
test('a Node bump that skips package.json engines is reported', (t) => {
  const node = versions.node.version;
  const dir = sandbox(t, (dir) => {
    rewrite(dir, '.node-version', node, '22.99.0');
    rewrite(dir, 'Dockerfile', `node:${node}-alpine`, 'node:22.99.0-alpine');
    rewrite(dir, '.github/workflows/release.yml', `node-version: ${node}`, 'node-version: 22.99.0');
  });
  const problems = findPinDisagreements(dir, versions);
  assert.ok(problems.some((problem) => problem.startsWith('.node-version pins node 22.99.0')), problems.join('\n'));
  assert.ok(problems.some((problem) => problem.startsWith('Dockerfile pins node 22.99.0')), problems.join('\n'));
  assert.ok(problems.some((problem) => problem.startsWith('.github/workflows/release.yml pins node 22.99.0')), problems.join('\n'));
});

test('a Go pin left behind in the image build is reported', (t) => {
  const dir = sandbox(t, (dir) => rewrite(dir, 'Dockerfile', `golang:${versions.go.version}-alpine`, 'golang:1.27.0-alpine'));
  assert.deepEqual(findPinDisagreements(dir, versions), [`Dockerfile pins go 1.27.0, tools-versions.json says ${versions.go.version}`]);
});

test('a pin site that names no version is reported rather than passed', (t) => {
  const dir = sandbox(t, (dir) => rewrite(dir, 'package.json', `"packageManager": "pnpm@${versions.pnpm.version}",`, ''));
  assert.deepEqual(findPinDisagreements(dir, versions), [`package.json names no pnpm version (tools-versions.json says ${versions.pnpm.version})`]);
});
