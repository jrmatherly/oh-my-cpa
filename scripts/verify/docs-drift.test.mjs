/** Exercises the checks that the environment guide and the scripts inventory match the code. */
import assert from 'node:assert/strict';
import test from 'node:test';
import { findEnvironmentDrift, findInventoryDrift } from './docs-drift.mjs';

test('the environment guide is compared with Go and the deployment files, both ways', () => {
  const go = ['os.Getenv("OMCPA_READ"); errors.New("set OMCPA_MENTIONED first"); const last = "OMCPA_UPDATER_LAST_JOB"'];
  const deploy = ['image: ${OMCPA_IMAGE:-x}\nOMCPA_FORWARDED: ${OMCPA_FORWARDED:-}\nOMCPA_QUOTED: "${OMCPA_QUOTED:-}"\n# OMCPA_COMMENTED'];
  assert.deepEqual(findEnvironmentDrift('| `OMCPA_READ` | `OMCPA_IMAGE` | the `OMCPA_IMAGE_*` family |', go, deploy), []);
  assert.deepEqual(findEnvironmentDrift('| `OMCPA_READ` | `OMCPA_FORWARDED` | `OMCPA_GONE` |', go, deploy), [
    'docs/reference/environment.md does not list OMCPA_IMAGE',
    'docs/reference/environment.md lists OMCPA_FORWARDED, which nothing reads',
    'docs/reference/environment.md lists OMCPA_GONE, which nothing reads',
  ]);
});

test('the scripts inventory is compared with the files, both ways', () => {
  const readme = '- `not-an-entry.mjs`: above the inventory\n### `scripts/dev/`\n\n- `a.mjs`: A.\n- `b/c.json`: C.\n';
  assert.deepEqual(findInventoryDrift(readme, ['scripts/README.md', 'scripts/dev/a.mjs', 'scripts/dev/b/c.json']), []);
  assert.deepEqual(findInventoryDrift(readme, ['scripts/dev/a.mjs', 'scripts/dev/new.mjs']), [
    'scripts/README.md does not list scripts/dev/new.mjs',
    'scripts/README.md lists scripts/dev/b/c.json, which does not exist',
  ]);
});
