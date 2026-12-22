---
paths:
  - "apps/web/src/**"
---

# Editing the console (apps/web/src)

- Reuse a shared primitive from `apps/web/src/shared/components/common/` or `components/feedback/` before writing a page-local control; `ls` those directories first.
- Action outcomes are toasts through `useToast`; region conditions (failed read, stale data, disabled feature) are inline through `Notice` or `LoadFailure`. `pnpm check:feedback` refuses the retired Ant Design packages, raw Base UI or `ui/` toast, dialog, sheet and tooltip primitives outside their wrappers, and a middle dot (`·`) between facts.
- CSS module classes are kebab-case and read as `styles['class-name']`; `pnpm check-css-modules` fails on a class the module does not export, which `tsc` cannot catch.
- User-visible copy goes in the English catalog under `apps/web/src/shared/i18n/locales/en/`, never inline; `pnpm check-i18n` checks the catalog, not inline strings.
- Finishing a UI change: light and dark mode, narrow viewport, keyboard flow, loading/error/empty states (docs/dev/design.md, "Finishing a UI change").
- Checks: `pnpm type-check`, `pnpm exec vitest run --config apps/web/vitest.config.ts <file>`, then the three gates above. Logic goes in `apps/web/tests/logic/*.test.ts`; jsdom only for stateful interaction (docs/dev/testing.md).
