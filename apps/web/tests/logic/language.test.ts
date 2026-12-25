/**
 * The reading language a visit starts in.
 *
 * This fork reads English only. The resolution order upstream built stays - a saved choice, then
 * the deployment's `OMCPA_DEFAULT_LANGUAGE`, then the browser - and every path through it has to
 * land on a language the console has, whatever a stale profile or another deployment left behind.
 */
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'vitest';
import {
  DEFAULT_LANG,
  LANGUAGES,
  languageExonym,
  languageDirection,
  languageLocale,
  type Lang,
  matchBrowserLanguage,
  matchesLanguageQuery,
  resolveInitialLang,
} from '../../src/shared/i18n/language.ts';
import { formatMessage } from '../../src/shared/i18n/format';
import { parseDirectionPreferences } from '../../src/shared/i18n/directionPreference';

test('a plural count is grouped while a supplied value prints as given', () => {
  assert.equal(formatMessage('{n, plural, one {# item} other {# items}}', { n: 1234 }, 'en'), '1,234 items');
  assert.equal(formatMessage('{n} ms', { n: 1234 }, 'en'), '1234 ms');
});

test('direction preferences accept only registered languages with explicit LTR or RTL values', () => {
  assert.deepEqual(
    parseDirectionPreferences({ en: 'rtl', zh: 'ltr', fr: 'rtl', ms: null }),
    { en: 'rtl' },
  );
  assert.deepEqual(parseDirectionPreferences({ en: 'auto' }), {});
  for (const raw of [null, undefined, 'rtl', [], 42]) assert.deepEqual(parseDirectionPreferences(raw), {});
});

test('English reads left to right, and so does a language the registry does not know', () => {
  assert.equal(languageDirection('en'), 'ltr');
  assert.equal(languageDirection('unknown' as Lang), 'ltr');
});

test('the console registers English and nothing else', () => {
  assert.deepEqual(LANGUAGES.map((language) => language.id), ['en']);
  assert.equal(DEFAULT_LANG, 'en');
});

test('the document ships the language a first visit reads', () => {
  const indexHTML = readFileSync(new URL('../../index.html', import.meta.url), 'utf8');
  assert.equal(/<html lang="([^"]+)">/.exec(indexHTML)?.[1], languageLocale(DEFAULT_LANG));
});

test('a language the console no longer reads falls through to English', () => {
  // A browser profile from before the fork dropped the other catalogs still stores one of these.
  for (const stale of ['zh', 'zh-Hant', 'ms', 'vi', 'klingon', 'toString', null, '']) {
    assert.equal(resolveInitialLang(stale, undefined, []), 'en', String(stale));
    assert.equal(resolveInitialLang(null, stale, ['zh-CN', 'ja-JP']), 'en', String(stale));
  }
});

test('a browser tag is matched by its primary subtag', () => {
  assert.equal(matchBrowserLanguage(['en-GB']), 'en');
  assert.equal(matchBrowserLanguage(['ja-JP', 'en-US']), 'en', 'the order of preference decides');
  assert.equal(matchBrowserLanguage(['zh-CN', 'ms-MY', 'vi']), undefined);
});

test('languageExonym omits the active language', () => {
  for (const language of LANGUAGES) {
    assert.equal(languageExonym(language, language.id), undefined);
  }
});

test('matchesLanguageQuery searches the endonym, id, code and locale', () => {
  const english = LANGUAGES[0];
  assert.equal(matchesLanguageQuery(english, 'english', 'en'), true);
  assert.equal(matchesLanguageQuery(english, 'EN', 'en'), true);
  assert.equal(matchesLanguageQuery(english, '  ', 'en'), true);
  assert.equal(matchesLanguageQuery(english, 'vi', 'en'), false);
});
