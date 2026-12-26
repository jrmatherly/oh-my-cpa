import fs from 'node:fs';
import { fileURLToPath } from 'node:url';

/**
 * Reports whether Node was started with this module, rather than importing it. Pass `import.meta.url`.
 *
 * Node resolves symlinks in `import.meta.url` but not in `argv[1]` (and in neither with
 * `--preserve-symlinks-main`), so both are resolved here. Comparing them as given makes a gate
 * started through a symlink check nothing and still pass. `import.meta.main` is not used because
 * some CI jobs run on the runner's own Node, where an older one leaves it undefined.
 */
export function isEntryPoint(moduleUrl) {
  const started = process.argv[1];
  return started !== undefined && fs.existsSync(started) && fs.realpathSync(started) === fs.realpathSync(fileURLToPath(moduleUrl));
}
