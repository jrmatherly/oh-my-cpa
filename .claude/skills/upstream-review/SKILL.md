---
name: upstream-review
description: Review what changed in upstream WizisCool/oh-my-cpa since our last review, decide per commit whether this fork adopts, adapts or skips it, check with GitHub and a local dry run whether it merges cleanly, and bring it in without disturbing our deviations. Use for "sync from upstream", "sync fork", "what changed upstream", "review upstream", "did oh-my-cpa release", "are we behind upstream", "bring upstream commit X in", or any periodic upstream check. Encodes the merge-first rule, the release-tag window, the watermark, the per-file divergence markers, the validation batch and the deviations table.
argument-hint: "[--stat | --urls | --tip | --show <sha> | --diverged | --dry-run-merge | --github | --advance <sha>]"
---

# Upstream review

This repo is the GitHub fork `jrmatherly/oh-my-cpa` of `WizisCool/oh-my-cpa` and shares history with it. That gives three things a copied repo never has, and the method leans on all of them:

1. **A real merge-base.** `git merge-base HEAD upstream/main` is the last upstream commit our tree carries wholesale. Our deviation footprint is `git diff <merge-base> HEAD` (`--diverged`), and `git merge upstream/main` is a legal operation.
2. **A dry run that cannot touch the tree.** `git merge-tree --write-tree HEAD <end>` merges in memory and lists conflicting files (`--dry-run-merge`).
3. **GitHub's fork compare.** `gh api repos/jrmatherly/oh-my-cpa/compare/WizisCool:main...main` reports `ahead_by`, `behind_by` and `status` (`--github`). GitHub counts **commits, not patches**: a cherry-pick leaves the fork reading "behind" until a merge records the ancestry, and the "Sync fork" button is a merge.

Three reference files sit beside this one. Read each when its case comes up:

- [deviations.md](deviations.md): the deviations table. Read it before giving an ADAPT or SKIP verdict or resolving a conflict, and add a row for every new lasting deviation.
- [english-only.md](english-only.md): what each kind of upstream hunk that carries Chinese becomes, and the steps after a merge. Read it before classifying a commit in the areas named under "Rules for this repo", and before every merge.
- [release-identity.md](release-identity.md): the fork's image, key, repository and version line. Read it when a commit touches the release pipeline, the updater or the Compose files.

## Sync policy: merge first, cherry-pick for the exceptions

- **Default is a merge.** When the window's verdicts are all ADOPT and `--dry-run-merge` is clean, `git merge <end>` on a branch, run the validation batch, push when asked. GitHub's "Sync fork" does the same merge into `main` directly; use it only after the local dry run is clean, since it runs no local validation.
- **A SKIP is a revert on our side, not a withheld merge.** Withholding a merge for one unwanted commit forces cherry-pick-forever and a permanently misleading GitHub compare. Merge, then `git revert <sha>` (subject `revert(upstream): <original subject>`), and add a row to the table in `deviations.md`. The revert is the deviation; a later upstream change to the same lines conflicts on purpose and gets read.
- **An ADAPT is a conflict resolved per the deviations table.** Take upstream's logic everywhere the table does not name; keep ours where it does.
- **Cherry-pick (`git cherry-pick -x`)** takes a single fix early, ahead of the next merge. The merge that follows absorbs the pick (patch ids match; the listing tags it `[picked]`).

## The window

A window runs from `lastReviewedSha` to the **newest upstream release tag past it**; when no tag is newer, to `upstream/main`. `--tip` forces the tip. Upstream tags about every few days and squashes each PR into one commit, so a release window is a coherent unit and `docs/releases/v*.md` (upstream's release note, in the tree after the merge) summarizes it. Upstream's `v*` tags are fetched into `refs/remotes/upstream/tags/`, never into `refs/tags/`, because this fork cuts its own tags. The driver sets `remote.upstream.tagOpt --no-tags` and `remote.upstream.pruneTags false` on every run, so a plain `git fetch upstream` or `git fetch --all` cannot copy them into `refs/tags/` either. Both are needed: `tagOpt` stops tag auto-following, and `pruneTags` overrides a global `fetch.pruneTags=true`, which mirrors a remote's `refs/tags/*` and would also delete this fork's own tags locally. Without them, `push.followTags` publishes the copies on the next branch push, which is how `v0.4.0` to `v0.4.5` reached the fork on 2026-11-15 (kept, beside the `v0.1.0` to `v0.3.26` the fork was created with). A global `fetch.prune=true` still empties `refs/remotes/upstream/tags/` on a plain fetch; the driver refetches it on every run.

## Tooling

| Piece | Path |
| --- | --- |
| Driver | `.claude/skills/upstream-review/scripts/upstream-review.sh` (needs `jq`; `--github` needs `gh`) |
| Watermark (tracked) | `.upstream-review/watermark.json` (`forkPointSha` fixed, `lastReviewedSha` advances) |
| Decision logs (tracked) | `.upstream-review/reviews/<YYYY-MM-DD>-review.md` |
| Check picker | `.claude/skills/verify-change/scripts/pick-checks.sh <sha-before-merge> --run` runs the repo checks the merged files reach |
| Backend phrase translator | `.claude/skills/upstream-review/scripts/english-strings.py` rewrites upstream's hardcoded Chinese phrases to this fork's English in Go source, tests, golden files and acceptance fixtures, and lists the files whose Chinese it has no phrase for; `--check` changes nothing and exits 1 if it would; run it after every merge |
| English-only converger | `.claude/skills/upstream-review/scripts/english-only.sh` removes the catalogs this fork does not ship and makes the English files the typed source again; run it after every merge, conflicts and all |
| Daily unattended run | `.claude/skills/upstream-review/scripts/upstream-sync.sh`, run by `.github/workflows/upstream-sync.yml`; see "The daily draft" below |

```bash
S=.claude/skills/upstream-review/scripts/upstream-review.sh
$S                   # fetch, list un-reviewed commits oldest first, window end, merge-base
$S --stat            # + each touched file with a divergence marker
$S --urls            # + github commit URL per commit (for the log)
$S --show <sha>      # one commit's diff against its upstream parent
$S --diverged        # our footprint vs the merge-base
$S --dry-run-merge   # merge-tree against the window end; exit 1 on conflict
$S --github          # GitHub compare for main and the current branch
$S --advance <end>   # after the log names <end>; refuses to move backward or without a log
```

`gh` ranks a remote named `upstream` above `origin`, so `gh repo set-default jrmatherly/oh-my-cpa` is set in this clone's git config (`remote.origin.gh-resolved`); a fresh clone needs it again or `gh pr create` targets WizisCool.

Tags on a listed commit: `[merge]`, `[picked]`, `[merged]` (already an ancestor of HEAD; classify it anyway, revert if SKIP), `[release vX]`. Markers in `--stat`, our HEAD against the commit's parent:

| | Meaning | In a merge |
| --- | --- | --- |
| `=` | ours equals the pre-image | clean |
| `<` | ours equals the merge-base, not the pre-image | an earlier un-reviewed upstream commit touched it; both come |
| `~` | ours differs from both | we changed it; likely conflict, resolve per the table |
| `x` | we removed it | check the table |
| `+` | new upstream file | created |
| `bin` | binary | inspect by hand |

## The daily draft

The `Upstream sync` workflow runs `upstream-sync.sh` once a day (its cron comment says when and why) and on demand with `gh workflow run upstream-sync.yml`. It does the Method steps that need no judgment and stops there:

- **One issue**, labelled `upstream-sync`, holds the `--stat --tip` listing (cut when very long) and is rewritten on every run. It closes itself when the watermark reaches upstream's tip. The script finds it by that label alone, so the label goes on no other issue.
- **One draft pull request** from the rolling branch `sync/upstream-auto`: `main` merged with upstream's tip, then `english-only.sh` and `english-strings.py`. The script rebuilds and force-pushes the branch when upstream or `main` has moved, while every commit on it is its own, judged by committer email. A commit from anyone else makes the branch yours: later runs leave it alone, and say so in the issue while there are commits to review, until its pull request is merged with a merge commit or the branch is deleted. Closing the draft without deleting the branch does not stop it: the next run opens another.
- **No draft** when the window changes a file under `.github/workflows/`, when the merge fails or conflicts outside what `english-only.sh` settles, when that script fails, when the push is refused, or when `main` already carries the tip. The issue says which, with the files or the last lines of the error. A workflow file is refused because a branch that holds one runs it with this repository's secrets before anyone has read it. An upstream `chore(release)` commit conflicts on the three `version` lines (see the release rule below), so a window that holds one is merged in a session.
- **A draft nobody touched is closed** and its branch deleted once the watermark or `main` has passed it some other way.

It never merges into `main`, never marks the pull request ready and never advances the watermark. The window ends at the tip, so a review that starts from the draft runs the method's steps 1 to 6 on `main` with `--tip`, then checks out `sync/upstream-auto` for step 7 onward. Step 7's merge and two scripts have already run there: the pull request says whether the English gate passes, quotes what it reported, and names any English catalog file where upstream's side was taken. The script's header says what `DRY_RUN=1` does in a scratch clone.

Which token the workflow holds decides how much of this is hands-off:

| | `UPSTREAM_SYNC_TOKEN` secret set | the workflow's own token |
| --- | --- | --- |
| Opening the draft | works | needs the repository setting "Allow GitHub Actions to create and approve pull requests"; with it off the branch is pushed and the issue links the compare page |
| CI on the draft | starts by itself | waits for "Approve workflows to run" in the merge box |

The secret is optional and unset. If you set it, make it a fine-grained token for this repository alone with Contents, Issues and Pull requests write, and no Workflows permission. CI then runs the merged upstream code before a person has read it, on `ci.yml` as `main` holds it, which reads no repository secret; one step hands the read-only workflow token to `pnpm check:bundle`.

## Method

1. Run `--stat` and `--github`. Group commits by upstream's conventional scope: `feat(web)`, `fix(api)`, `fix(cpa)`, `docs`, `chore(release)`, `i18n`.
2. For each non-merge, non-`[picked]` commit, `--show <sha>` and read the diff against its parent. For a window over about 20 commits, dispatch one reviewer subagent per scope with the SHAs and marker output, and synthesize one log.
3. Classify our state from the markers and the diff: ALREADY-HAVE, ABSENT, DIVERGED, PARTIAL.
4. Verdict: `ADOPT`, `ADAPT` (resolve `~` per the table), `SKIP` (merge then revert), `MONITOR` (comparison review of an upstream feature that overlaps one of ours; default SKIP for its files, record what it does better).
5. Run `--dry-run-merge`. Conflicts should be the `~` files the ADAPT verdicts already name; a surprise conflict is a deviation nobody recorded, so record it first.
6. Write every verdict with file-level evidence and the commit URL to the dated decision log (template below).
7. On a branch: `git merge <end>`, run `english-only.sh` (it settles every conflict under `apps/web/src/shared/i18n/locales/`), resolve the remaining conflicts per `deviations.md` and `english-only.md`, run `english-strings.py` until it exits 0, apply SKIP reverts, run the validation batch. Push only when asked.
8. `--advance <end>` and commit `.upstream-review/` with the merge. `--github` should then read `behind_by=0`.

### Validation batch

A merge commit runs no hook, so run the checks by hand. `pick-checks.sh` reads the diff since the pre-merge SHA and selects the lanes from docs/dev/testing.md; `pnpm test:fast` is the floor.

```bash
before=$(git rev-parse HEAD)   # record before the merge
# ... merge ...
.claude/skills/verify-change/scripts/pick-checks.sh "$before" --run
pnpm test:fast
git diff --name-only "$before"..HEAD -- .claude .upstream-review .gitignore AGENTS.md CLAUDE.md
```

The last line lists fork-local files the merge touched. It should be empty except what the log predicted; anything else means an upstream hunk landed on our automation and needs reading. A window that changes console read DTOs needs `pnpm demo:generate && pnpm check:demo`; one that changes the embedded SPA or auth flow earns `pnpm verify:browser:smoke`.

## Rules for this repo

- **`chore(release): prepare vX` commits are ADAPT.** The fork keeps its own version line, `v1.x` (owner's decision, 2026-11-16). Take `docs/releases/vX.md` and its entry in `docs/releases/README.md`, which are upstream's notes. Keep the fork's `version` in `package.json`, `apps/web/package.json` and `apps/site/docs/package.json`: the bump conflicts on those three lines and resolves to ours.
- **An upstream file under `.claude/` is ADAPT, never taken blind.** Upstream has none today. Ours is the fork's automation; read theirs for a rule or hook worth having, port the idea, resolve keeping ours.
- **This fork is English only** (owner's decision, 2026-11-15). No upstream change that carries Chinese, or another reading language, is adopted as written. `english-only.md` says what each kind of upstream hunk becomes; read it before classifying any commit that touches `apps/web/src/shared/i18n/`, `internal/quota/`, the demo recordings, a test fixture, `docs/`, `README*.md`, `apps/site/` or the site scripts under `scripts/`.
- **Migrations run in file-name order** (`migrations/NNN_*.sql`; the schema version is the highest number). A fork migration at upstream's next number collides on the next merge, and an upstream table rebuild can drop a column the fork added. `.claude/rules/migrations.md` holds what the engine does and what each numbering scheme costs; read it before the fork's first migration and whenever a sync brings a migration.
- **Generated artefacts are regenerated, never merged by hand**: `internal/web/dist` (from `pnpm build`), `deploy/cloudflare/data/*` (from `pnpm demo:generate`), lucide icon catalog, the OpenUI prompt (`pnpm check:openui-prompt`). A conflict in one means its source changed; resolve the source and regenerate.
- **Keep `-x` on every cherry-pick** and keep upstream's subject including its `(#NNN)`. GitHub resolves those numbers against this fork's own PR list, so the decision log carries the `--urls` link for every adopted commit.
- **The fork files no upstream issue or pull request** (owner's decision, 2026-11-17). A defect found in upstream code is acted on only when it reaches something the fork builds, ships or deploys; then it is fixed here and recorded as a deviation. Otherwise it is written in the review log under what was left alone, and nothing more.
- **A watermark advance without a decision log is a lost review.** Never advance past commits you did not classify; `--advance` refuses when no log names the SHA.

### Open questions

Each names the check that settles it.

- **Fork migration numbering.** The engine is read and the options are weighed in `.claude/rules/migrations.md`. No scheme is safe as the engine stands: a reserved range breaks backup restore unless the validation changes with it. The owner settles it when the fork needs its first migration.

## Decision log template

```markdown
# Upstream review - <YYYY-MM-DD>

Window: `<from>..<full end sha>` (<tip | release vX>), N commits (M merges, P already picked). Driver: `--stat`, `--dry-run-merge` (clean | conflicts in ...), `--github` (status, ahead_by, behind_by before).

## Headline
One paragraph: merge or cherry-pick, what the window is about, anything that needs a human decision.

## Verdicts
| # | Commit | Scope | Our state | Markers | Verdict | Evidence |
|---|--------|-------|-----------|---------|---------|----------|
| 1 | <short> | feat(web) | ABSENT | `= +` | ADOPT | what it changes, where; <commit url> |

## Landed
Branch, merge or picks, reverts, validation batch results, fork-local diff check, `--github` after.

## Red flags
Anything upstream did that this fork must watch (a changed security boundary, a generated artefact, a renamed path).
```
