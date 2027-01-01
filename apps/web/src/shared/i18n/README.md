# The console's copy

The console's copy lives in `apps/web/src/shared/i18n/locales/en/`, one file per product area. This fork reads
English only, and that catalog is the typed source of every message id. Adding or changing a
sentence is a text edit in one file, with no build step beyond the checks below.

```
locales/
  en/<area>.ts    the catalog: its ids are the message ids
  en/index.ts     assembles the area files into one catalog
```

## Changing a sentence

1. Find the id. `grep -rn "the sentence" apps/web/src/shared/i18n/locales/en` names the file and the id, and
   `grep -rn "id.you.found" apps/web/src --include='*.ts' --include='*.tsx'` shows where it is rendered.
2. Edit the value, keeping the id.
3. Run `pnpm check-i18n`.

`pnpm check-i18n` is the gate. It checks that no id is defined twice, that braces and ICU plural
forms are well formed, that every id is referenced by some source file, that every registered Agent
capability has copy, that the spellings `GLOSSARY.md` has settled are the ones in use, and that no
`.ts` or `.tsx` source file under `apps/web/src` outside the catalog holds a Chinese character. It cannot decide whether a sentence reads well.
That is `STYLE.md` and a reviewer.

## Adding a sentence

1. Add the id and the sentence to the area file that holds its siblings. A prefix can span files
   (`af.*` lives in `authFiles.ts`, `pg.*` in `agent.ts`), so place an id beside the ones it belongs
   with rather than guessing from its prefix.
2. Write it where it is rendered with `t('your.id')`. The key is a `MessageKey`, so a typo does not
   compile.
3. Run `pnpm check-i18n`, which refuses an id nothing references, and `pnpm type-check`.

## Copy chosen at runtime

Not every id is a literal. A server reports a category, a permission class, a warmup reason, and
the console has a sentence for the ones it knows:

- `prefixedKey('audit.cat.', category)` and `messageKey(id)` answer a `MessageKey` or `undefined`;
- `translateOr(t, id, fallback)` renders the fallback when the console has no sentence.

A new value the server starts reporting therefore needs a new catalog entry under the same prefix,
and until then it reads as itself rather than as a lookup key. `pnpm check-i18n` checks that
completeness against the list the server publishes for Agent capabilities only. Other families are
not checked, so adding the sentence is part of the server change.

## Other languages

This fork does not support adding a language. `language.ts` registers English alone.

## Direction and bidirectional content

`LanguageOption.dir` is the default direction of each language; never infer it from a language id.
Console Settings offers a two-option Direction control only when more than one language is registered,
so this fork does not show it: English text reorders in a right-to-left page (`$3 / $15` reads
`$15 / $3`), and a choice already saved in the browser is ignored.
Where it is shown, an explicit choice overrides the active language's default in this browser only,
stored per language in `omc-directions` alongside the browser-owned `omc-lang` choice. Missing, stale or malformed values use the registry default.
`I18nProvider` resolves the effective direction once and exposes `direction` and `setDirection`
through `useI18n`; `setDirection(undefined)` clears the current language's override. No server
preference or demo sandbox mutation is involved, and blocked storage leaves the live choice usable.
`I18nProvider` writes the rendered language's `lang` and `dir` together before paint.
While a deferred switch loads, the previous language and direction remain active; an initial
load failure renders the bundled fallback without replacing the reader's saved choice.
`ConsoleDirectionProvider` supplies the context's same effective direction to Base UI, including portals
and directional keyboard navigation. Keep new overlays under this provider.

Use logical spacing, alignment, borders and insets for reading-order layout. Keep physical
coordinates for SVG/canvas drawings, pointer geometry and selection-thumb offsets; charts that
mirror their horizontal axes in RTL (sparklines, stacked columns, Trends time-series charts and
Traffic Flow Sankey) adapt axis orientation, coordinates and keyboard navigation while preserving
the underlying chronological data order, whereas the 2D/3D token heatmap stage stays LTR. Sheets
accept `start`/`end`; panel resize handles resolve these logical edges before passing physical
coordinates to the drag engine. Mirror only opted-in directional icons and horizontal fill bars
with `rtl-mirror`, never brands or status marks.

Keep exact technical values LTR and isolated on the value element (`<bdi dir="ltr">`,
`<code>`, `.terminal-mono`, or `font-mono`), not on the surrounding translated row.
Code, Monaco, secret/URL fields and machine tokens retain their original values: never insert
Unicode directional controls into data to repair presentation. Free-form conversation prose uses
`dir="auto"`; numerical formatting is independent of layout direction.

The i18n component tests exercise registry defaults, browser overrides, document synchronization,
direction provider propagation, portals and keyboard interactions without a fake production locale
or a runtime test setting.

## Files

| File | What it holds |
| --- | --- |
| `catalog.ts` | `MessageKey`, `Catalog`, `TFunc`, and the helpers that answer a key or `undefined` |
| `format.ts` | Placeholder filling and ICU plural selection |
| `language.ts` | The registry of reading languages, which holds English only |
| `resources.ts` | Where the catalog comes from |
| `index.tsx` | The provider, the translator, and the `hasMessage`/`messageKey`/`translateOr` helpers |
| `GLOSSARY.md` | The word for each concept, and the variants the gate refuses |
| `STYLE.md` | How a sentence reads |
