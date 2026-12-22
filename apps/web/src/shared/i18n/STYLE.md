# Style

How a sentence in the catalog reads. These rules describe the copy that is already there, so a
reviewer can tell a mistake from a choice, and so a new sentence looks like the ones beside it.

## Voice

Second person, addressed to the operator who runs the deployment. The console says what a screen
does and what a control changes. It does not congratulate, apologise, or explain itself.

Title Case for navigation entries (`nav.*`), page titles, and references to named console pages;
sentence case for labels, section headings, tooltips, buttons, and prose. A label, tooltip or button
has no trailing period. A full sentence that explains a consequence keeps its period.

Spelling is US English (`color`, `itemized`, `authorize`, `behavior`). No courtesy filler: no
"Please", no "successfully". Name what the operator sees, not the internals: "interval", not
"bucket"; "Protocol", not "Driver / protocol".

## What a sentence may contain

- **A placeholder, a unit, or a proper noun.** Nothing else that is not words. An id, a JSON field
  name, or a raw HTTP status in the middle of a sentence belongs in a code span beside it, not in
  the sentence.
- **Each placeholder exactly once.** A sentence that drops `{n}` silently loses the number.
- **An ICU plural wherever a count changes the noun.** English takes `one` and `other`:
  `{n, plural, one {# key} other {# keys}}`. Every plural keeps `other`.
- **No leading or trailing whitespace**, and no double space. The layout owns spacing.
- **No middle dot (`·`) between parts.** A catalog sentence relates its parts in words, a
  comma or parentheses: `Page {page} of {n} records`, `Auto ({model})`, `Cache write (5 min)`. Two
  facts that are not one phrase are two catalog entries the layout sets apart (`MetaLine`, a
  tooltip card). `pnpm check:feedback` refuses the dot in the catalog too.

## Names of things

A surface is named once and keeps that name: the same word for the page title, the menu entry, the
breadcrumb and the empty state. `GLOSSARY.md` is where the name for a concept is decided. This file
is only about how a sentence around it is written.

### Capitalization contract

- **Navigation entries & page titles use Title Case.** Every sidebar group/item (`nav.*`, excluding
  non-navigation status strings like `nav.update_available`) and every route's `PageHeader` title
  uses Title Case (e.g. `Key Management`, `OAuth Management`, `Audit Trail`, `Plugin Store`). Minor
  connectors (`and`, `of`, `in`, `for`) stay lowercase unless first;
  acronyms and brand names (`API`, `OAuth`, `OMC`, `CPA`, `GitHub`) keep their canonical casing.
- **Sidebar, breadcrumb, and page heading must agree.** Never write Title Case in the sidebar and
  sentence case in the page heading (or vice versa). When a page has its own `*.title` key instead
  of reusing `nav.*`, it must match the corresponding `nav.*` casing and wording. Ranking is the one exception:
  its page heading is `Community Ranking`.
- **Cross-references keep the page's canonical name.** Buttons, hints, and empty states that refer
  to a console page by name preserve its Title Case name inside an otherwise sentence-case phrase
  (e.g. `Open Key Management`, `Go to OAuth Management`).
- **Ordinary UI chrome stays in sentence case.** Form labels, tooltips, buttons, empty states,
  status text, and sibling section headings on a page use sentence case (never mix Title Case and
  sentence case across sibling sections on the same screen).
- **Automated gate.** `pnpm check-i18n` enforces Title Case on `nav.*` and registered page-title
  keys, as well as nav-to-page-title parity.

## Errors

An error sentence says what happened and, where the operator can act, what to do. It never shows a
stack, an exception type, or an upstream's raw body as the sentence. Those are quoted underneath,
in a code frame. A refused action names the rule it broke:

> This backup comes from an older version and cannot be restored directly.

rather than "Operation failed".

## Length

Copy is design, and less is more. Assume an implicit UI: an operator should understand a control
from its label, options, placeholder, unit, and surrounding group without a sentence beneath it.

A label has one line. When a sentence does not fit in a control, the answer is a shorter sentence,
not a wider control: the mobile console renders the same catalog. When a specific console setting
needs an explanation, attach it to an `InfoHint` icon button beside the label instead of printing
inline prose underneath. A tooltip never repeats the control's own label or explains how to press
it ("Click to filter"). See `docs/dev/design.md`, Interface copy and Tooltips.

## Subtitles, hints, and secondary copy (Captions)

Secondary copy (on-demand `InfoHint` tooltips, backend field subtitles, group descriptions, table
footers) exists to help the operator act with clarity and confidence. It supports the interface
quietly. It is not a legal disclaimer, an architecture manual, or an agent safety cushion.

### Where secondary copy belongs

- **Field- and section-level explanations (every surface across the console — OMC Settings, CPA Configuration, plugin settings, drawers, modals, and forms):** Default to **no description**. When a control or subsection has non-obvious scope, protocol mechanics, precedence, trigger rules, syntax constraints, or caveats, move the explanation onto an `InfoHint` icon button beside the label or heading via the shared primitives (`SettingRow`'s `hint`, `Field`'s `hint`, or `SectionHeading`'s `hint`) rather than printing inline prose underneath. On searchable configuration pages, reveal a matched hint inline only while the active search query hits that hint rather than the label.
- **Inline visible copy:** Reserve inline text strictly for (1) one-line group orientation on `SectionHeading`'s `description`, (2) dynamic live values/state (`SettingRow`'s `description`, `Field`'s `extra` for live state or interactive links), and (3) active warnings, validation errors, or destructive consequences (`Notice`, active `.is-warn` text, `Field`'s `error`, or confirmation copy) — never hide hazards inside tooltips.

### Invariants for secondary copy

1. **Direct, natural phrasing.** Lead with what the setting changes, accepts, or affects. Avoid
   mechanical filler openers ("Sets…", "Controls…", "Configure…") when a direct phrase reads more
   cleanly.
2. **Consistent punctuation and casing.**
   - Ordinary labels, group headings, and single-clause captions/subtitles carry **no trailing
     period**.
   - Full multi-clause sentences explaining a consequence, warning, notice, or confirmation keep
     their period.
   - Field labels, buttons, dialog/drawer headings, table headers, and group headings use sentence
     case (Title Case is reserved for `nav.*`, page titles, and explicit references to named console
     pages).
   - `pnpm check-i18n` enforces glossary spellings and `nav.*`/page-title casing.
3. **User necessity over agent defense.** State what the field does, what format it accepts, or
   what its immediate effect is. Never write defensive disclaimers ("This does not lift every
   restriction", "Proceed with caution to avoid irreversible loss"), passive-aggressive warnings, or
   gateway version lectures ("This priority needs CPA v8.0.33 or later; upgrade older gateways
   before relying on credential overrides"). If an old gateway version is incompatible, enforce that
   through API or feature detection or validation, not by lecturing the user in the caption.
4. **Concise precision on complex rules.** When a real hazard or intricate backend rule exists
   (data deletion, override precedence, crash durability, a required restart, non-obvious sentinel
   values), explain it clearly and explicitly in one or two calm, tight sentences. Never sacrifice
   clarity on a complex setting just to shave a word.
5. **Typographic budget and visual rhythm.**
   - A caption or `InfoHint` is usually one concise clause or sentence, and at most two short
     sentences for genuinely complex backend mechanics.
   - Secondary copy never takes more height or attention than the control itself.
6. **No negative preemption and no fallback enumeration.**
   - Do not write what something is *not* unless users regularly and dangerously mistake it for
     something destructive. State positive ownership directly: "Path inside the CPA runtime" rather
     than "Not a path on the Oh My CPA host".
   - Do not enumerate obvious default or empty states ("When empty, X; when set, Y", "0 means
     default"). Let placeholders, control defaults and unit labels carry ordinary fallbacks. When a
     sentinel value has non-obvious meaning (`0` meaning "keep for the life of the session" rather
     than "zero days"), state that specific meaning concisely.
7. **Omission beats redundancy.** If the label, placeholder, unit, or options already explain the
   setting ("Port", "TLS certificate path", "Debug mode", "Enable connection pool", "TPS
   calculation" beside "Include first-token latency / Exclude first-token latency"), omit both
   subtitle and hint.

### Bad and good examples

- **Bad (defensive and bloated):**
  > Separate model IDs with commas or new lines. A non-empty list replaces the provider's exclusion rules (including *). Clearing the list restores the provider's inherited rules and does not lift every restriction. This priority needs CPA v8.0.33 or later; upgrade older gateways before relying on credential overrides.
- **Good (direct and actionable):**
  > Separate model IDs with commas or new lines. A non-empty list replaces the provider's exclusion rules (including *), and clearing it restores the inherited rules.

- **Bad (defensive "not X" and filesystem trivia):**
  > A file path in the CPA runtime, not a path on the Oh My CPA host. Leave empty to use <auth-dir>/kv.db.
- **Good (positive identity, placeholder shows the default):**
  > Path inside the CPA runtime *(Placeholder: `<auth-dir>/kv.db`)*

- **Bad (empty-state enumeration and an operational command):**
  > Proxy IPs or CIDRs allowed to send forwarded client IP headers. When empty, forwarded headers are not trusted. Restart after changing.
- **Good (calm statement of capability with the required action):**
  > Proxy IPs or CIDRs allowed to send the real client IP header (applies after a gateway restart)

- **Bad (caption restating the label):**
  > Port: the TCP port the service listens on
- **Good (self-explanatory label, no subtitle):**
  > Port *(No subtitle needed)*

- **Bad (anxious disclaimer):**
  > Warning: this is a high-risk action that may invalidate existing authentication settings and affect production traffic. Back up your configuration before changing it.
- **Good (calm statement of consequence):**
  > Takes effect immediately; existing connections re-authenticate with the new settings.
