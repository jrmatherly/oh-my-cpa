# Provider Terms Guide Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The owner of an install can find, on one page, which provider rules to check before other people send requests through it.

**Architecture:** One new guide, `docs/operate/provider-terms.md`. It covers the account sign-ins and the API keys of five providers: Anthropic, OpenAI, Google, Kimi and xAI. For every other provider it gives questions to ask. Nothing in the console or the server changes.

**Tech Stack:** Markdown, and two lists in scripts: the navigation of the docs site and the documents in the native archives.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 7 (section "Design: provider terms").

**Status:** proposed on 2027-01-02 and reviewed against the code and the providers' pages the same day. Task 1 is drafted in a local checkout, on the branch `docs/provider-terms`. It is not committed, and the owner has not approved the text.

## Global Constraints

- O8: "Provider terms are documented. No code checks, warns about or blocks a type of provider account."
- The guide links each rule to the provider's own page, shows the date it was read, and says that it is not legal advice.
- It paraphrases the terms, and it does not say whether an install is allowed.

## Where this plan differs from the spec

- **Five providers, not two.** The first spec named Anthropic and OpenAI. The console has ten built-in sign-ins (`OAuthProviders` in `internal/cpa/management/oauth_providers.go`), and plugins add more. Google and Kimi have rules about exactly this use. Kimi International, Devin, Meta Muse, GitHub Copilot and Google AI Ultra get no row, because nobody has read their terms. The guide names them and points to the questions.
- **Another Anthropic rule comes first.** The first spec cited the sentence on ordinary, individual use. The same page has a rule on requests that go through one person's plan for somebody else.
- **L3 stays out.** More than 64 live consoles fall back to reading every 10 to 15 seconds. No install has reported that it needs more.
- **"Published" means merged and in a release.** This fork deploys no docs site (`docs/ops/cloudflare-demo.md`). People read the guide on GitHub and in the native archives.

## Review Focus

- Somebody with one personal account and no colleagues: the guide says which rules still concern them.
- Somebody who reads only the first screen: it says that an account sign-in is usually for one person.
- Somebody whose sign-in has no row: the guide says so, and they do not conclude that no rule applies.
- Somebody who reads it in a year: the date is on the page, and the provider's page counts.
- Somebody with a native archive: `docs/operations.md` is in it and links to the guide, so the guide must be in it too.

### Task 1: The guide

**Files:**
- Create: `docs/operate/provider-terms.md`
- Modify: `docs/operations.md` (one row in the table of tasks)
- Modify: `docs/operate/claude-apps-gateway.md` (one item under "Before you start")
- Modify: `scripts/build/sync-docs-site.mjs` (one page in the `operate` section, after `claude-apps-gateway`)
- Modify: `scripts/release/native-release.mjs` (`ARCHIVE_FILES`)
- Test: `scripts/release/native-release.test.mjs` (`ARCHIVE_DOCUMENTS`)

- [x] **Step 1:** Add the guide to `ARCHIVE_DOCUMENTS`. Run `node --test scripts/release/native-release.test.mjs`. The archive test fails.
- [x] **Step 2:** Write the guide in this order: who an account is for, rules for account sign-ins, rules for API keys, questions for any other provider, what to do in the console, and when to read the terms again.
- [x] **Step 3:** Add the guide to `ARCHIVE_FILES` and to the other three files. Run the same test. It passes.
- [x] **Step 4:** A fresh reader compares each sentence about a provider with its source, and each sentence about the console with the code. Correct what you can confirm.
- [x] **Step 5:** Run `pnpm verify:docs`, `pnpm check:english` and `pnpm check:feedback`. All pass.
- [ ] **Step 6:** The owner approves the text.

### Task 2: Merge and close the phase

- [ ] **Step 1:** In the same branch, mark phase 7 as done in the spec and move this plan to `completed/`.
- [ ] **Step 2:** Commit, and open a pull request with the title `docs: add a guide to provider terms` and the label `docs`. That label keeps it out of the generated release notes, so the next release note names the guide by hand.
- [ ] **Step 3:** After the next release, check that a native archive holds `docs/operate/provider-terms.md`.
