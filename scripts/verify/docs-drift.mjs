/** Set by an updater for the one that replaces it, never by an operator. */
const INTERNAL_VARIABLES = ['OMCPA_UPDATER_LAST_JOB'];

/** Compares the environment guide with the names in Go source and in the deployment files. */
export function findEnvironmentDrift(guide, goSources, deployFiles) {
  const names = (texts, pattern) => new Set(texts.flatMap(text => [...text.matchAll(pattern)].map(match => match[1])));
  // shortcut: any mention counts, so a lost table row passes while prose still names the
  // variable. Ask for a row once every variable has one.
  const documented = names([guide], /\b(OMCPA_[A-Z0-9_]*[A-Z0-9])\b/g);
  // A whole string literal is a name the program reads or sets. A name inside a longer
  // string is a message about one.
  const inGo = names(goSources, /"(OMCPA_[A-Z0-9_]*[A-Z0-9])"/g);
  // `OMCPA_X: ${OMCPA_X:-}` only passes a name on to the console, so it does not count as a use.
  const inDeploy = names(deployFiles.map(text => text.replace(/\b(OMCPA_[A-Z0-9_]+): "?\$\{\1\b/g, '')), /\$\{(OMCPA_[A-Z0-9_]+)/g);
  const used = new Set([...inGo, ...inDeploy].filter(name => !INTERNAL_VARIABLES.includes(name)));
  return [
    ...[...used].filter(name => !documented.has(name)).map(name => `docs/reference/environment.md does not list ${name}`),
    ...[...documented].filter(name => !used.has(name)).map(name => `docs/reference/environment.md lists ${name}, which nothing reads`),
  ].sort();
}

/** Compares the inventory in scripts/README.md with the files under scripts/. */
export function findInventoryDrift(readme, files) {
  const listed = new Set();
  let directory = '';
  for (const line of readme.split(/\r?\n/)) {
    if (line.startsWith('#')) directory = line.match(/^### `(scripts\/.+\/)`$/)?.[1] ?? '';
    const file = line.match(/^- `([^`]+)`:/)?.[1];
    if (directory && file) listed.add(directory + file);
  }
  const present = new Set(files.filter(file => file !== 'scripts/README.md'));
  return [
    ...[...present].filter(file => !listed.has(file)).map(file => `scripts/README.md does not list ${file}`),
    ...[...listed].filter(file => !present.has(file)).map(file => `scripts/README.md lists ${file}, which does not exist`),
  ].sort();
}
