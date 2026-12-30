import fs from 'node:fs';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { findEnvironmentDrift, findInventoryDrift } from './docs-drift.mjs';
import { ensureTool } from './pinned-tools.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');
const listFiles = (...patterns) => execFileSync('git',
  ['ls-files', '-z', '--cached', '--others', '--exclude-standard', '--', ...patterns], { cwd: root, encoding: 'utf8' })
  .split('\0').filter(file => file && fs.existsSync(path.join(root, file)));
const drift = [
  ...findEnvironmentDrift(read('docs/reference/environment.md'),
    listFiles('cmd/*.go', 'internal/*.go').filter(file => !file.endsWith('_test.go')).map(read),
    listFiles('deploy/compose').map(read)),
  ...findInventoryDrift(read('scripts/README.md'), listFiles('scripts')),
];

const executable = await ensureTool('lychee');
const result = spawnSync(executable, [
  '--offline', '--include-fragments', '--no-progress',
  '*.md', 'docs/**/*.md', 'scripts/README.md', 'apps/web/src/shared/i18n/*.md',
], { cwd: root, stdio: 'inherit' });
if (result.error) throw result.error;
for (const problem of drift) console.error(problem);
process.exitCode = drift.length > 0 ? 1 : result.status ?? 1;
