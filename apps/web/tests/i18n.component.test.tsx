/**
 * Which reading language the console keeps for a browser.
 *
 * A visit reads the language the deployment pinned (`OMCPA_DEFAULT_LANGUAGE`), or its own when the
 * deployment pinned none, until the reader chooses one - and only that choice is stored. Storing
 * the language a visit arrived in would pin this browser to what happened to be in force at the
 * time, so neither a changed default nor the reader's own browser could reach it again.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import { I18nProvider, LANGUAGES, useI18n, type Lang } from '../src/shared/i18n';
import { ConsoleDirectionProvider } from '../src/shared/i18n/ConsoleDirectionProvider';
import type { LanguageOption } from '../src/shared/i18n/language';
import { Tabs, TabsList, TabsTrigger } from '../src/shared/components/ui/tabs';
import { Popover, PopoverContent, PopoverTrigger } from '../src/shared/components/ui/popover';
import { Sheet, SheetContent, SheetTitle } from '../src/shared/components/ui/sheet';
import { MaskedText } from '../src/shared/components/common/MaskedText';
import { PasswordInput } from '../src/shared/components/ui/input';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, MenuPrimitive } from '../src/shared/components/ui/dropdown-menu';
import { DirectionSetting } from '../src/features/settings/components/DirectionSetting';
import { DIRECTION_STORAGE_KEY } from '../src/shared/i18n/directionPreference';
import { useDirection } from '../src/shared/components/ui/direction';
import { SignInStage } from '../src/shared/components/common/SignInStage';
import { ThemeProvider } from '../src/shared/theme/ThemeContext';
import * as signalPainter from '../src/shared/components/common/signalPainter';

/** The language the console is reading, and the switch a reader would use to leave it. */
function Probe() {
  const { lang, setLang } = useI18n();
  return (
    <button type="button" onClick={() => setLang('en')}>
      {lang}
    </button>
  );
}

describe('the reading language a visit starts in', () => {
  beforeEach(() => {
    // The suite's shared default, so a test that stores nothing starts with no saved choice.
    window.localStorage.removeItem('omc-lang');
  });

  it('reads the deployment pin without storing it', () => {
    window.__OMCPA_CONFIG__ = { defaultLanguage: 'en' };
    render(<I18nProvider><Probe /></I18nProvider>);

    expect(screen.getByRole('button').textContent).toBe('en');
    expect(document.documentElement.lang).toBe('en');
    expect(window.localStorage.getItem('omc-lang')).toBeNull();
  });

  it('reads the browser language when the deployment pins none', () => {
    vi.stubGlobal('navigator', { languages: ['en-GB', 'en'], language: 'en-GB' });
    render(<I18nProvider><Probe /></I18nProvider>);

    expect(screen.getByRole('button').textContent).toBe('en');
    expect(window.localStorage.getItem('omc-lang')).toBeNull();
  });

  it('stores the language the reader picks', () => {
    window.__OMCPA_CONFIG__ = { defaultLanguage: 'en' };
    render(<I18nProvider><Probe /></I18nProvider>);

    fireEvent.click(screen.getByRole('button'));

    expect(screen.getByRole('button').textContent).toBe('en');
    expect(window.localStorage.getItem('omc-lang')).toBe('en');
  });

});

/** Exercise production resolution without registering a fake locale or shipping a debug switch. */
function rtlLanguageForTest(id: Lang, registry: readonly LanguageOption[] = LANGUAGES) {
  const row = registry.find(language => language.id === id)!;
  const original = Object.getOwnPropertyDescriptor(row, 'dir')!;
  Object.defineProperty(row, 'dir', { ...original, value: 'rtl' satisfies LanguageOption['dir'] });
  onTestFinished(() => { Object.defineProperty(row, 'dir', original); });
}

/** A saved direction is read only when the Direction setting is offered, which takes a second language. */
function secondLanguageForTest() {
  const registry = LANGUAGES as unknown as LanguageOption[];
  registry.push({ id: 'test', name: 'Test', code: 'TT', locale: 'en', dir: 'ltr' });
  onTestFinished(() => { registry.pop(); });
}

describe('effective reading direction', () => {
  it('ignores a saved direction while one language leaves no setting to undo it', () => {
    localStorage.setItem(DIRECTION_STORAGE_KEY, JSON.stringify({ en: 'rtl' }));
    render(<I18nProvider><Probe /></I18nProvider>);
    expect(document.documentElement.dir).toBe('ltr');
  });

  it('remeasures the sign-in artwork when direction moves its unchanged stage', async () => {
    const resize = vi.fn();
    vi.spyOn(signalPainter, 'createSignalPainter').mockReturnValue({ resize, paint: vi.fn(), setInks: vi.fn(), dispose: vi.fn() });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const left = document.documentElement.dir === 'rtl' ? 0 : 600;
      return { left, right: left + 800, top: 0, bottom: 900, width: 800, height: 900, x: left, y: 0, toJSON: () => ({}) };
    });
    function StageProbe() {
      const { setDirection } = useI18n();
      return <><button onClick={() => setDirection('rtl')}>Switch direction</button><SignInStage state="idle" failures={0} isKeyVisible={false} /></>;
    }
    render(<I18nProvider><ThemeProvider><StageProbe /></ThemeProvider></I18nProvider>);
    await waitFor(() => expect(resize).toHaveBeenCalledWith(expect.objectContaining({ centreX: 1000, quietEdge: 600, isRtl: false })));
    fireEvent.click(screen.getByRole('button', { name: 'Switch direction' }));
    await waitFor(() => expect(resize).toHaveBeenLastCalledWith(expect.objectContaining({ centreX: 400, quietEdge: 800, isRtl: true })));
    vi.restoreAllMocks();
  });
  it.each(LANGUAGES.flatMap(language => (['ltr', 'rtl'] as const).map(direction => ({ language, direction }))))(
    'loads $language.id with a $direction override without changing the reading language',
    async ({ language, direction }) => {
      secondLanguageForTest();
      localStorage.removeItem('omc-lang');
      localStorage.setItem(DIRECTION_STORAGE_KEY, JSON.stringify({ [language.id]: direction }));
      window.__OMCPA_CONFIG__ = { defaultLanguage: language.id };
      function CompatibilityProbe() {
        const { lang } = useI18n();
        return <output aria-label="Language and direction">{lang}:{useDirection()}</output>;
      }
      render(<I18nProvider><ConsoleDirectionProvider><CompatibilityProbe /></ConsoleDirectionProvider></I18nProvider>);
      await waitFor(() => expect(screen.getByLabelText('Language and direction').textContent).toBe(`${language.id}:${direction}`), { timeout: 5000 });
      expect(document.documentElement.lang).toBe(language.locale);
      expect(document.documentElement.dir).toBe(direction);
      expect(localStorage.getItem('omc-lang')).toBeNull();
    },
  );

  it('changes the real setting immediately, preserves focus and drafts, and remembers the choice', async () => {
    secondLanguageForTest();
    function PreferenceProbe() {
      const { setDirection } = useI18n();
      const direction = useDirection();
      return <>
        <DirectionSetting />
        <input aria-label="Draft" defaultValue="unchanged" />
        <output aria-label="Base UI direction">{direction}</output>
        <button onClick={() => setDirection(undefined)}>Restore language default</button>
      </>;
    }
    const tree = <I18nProvider><ConsoleDirectionProvider><PreferenceProbe /></ConsoleDirectionProvider></I18nProvider>;
    const view = render(tree);
    const group = screen.getByRole('radiogroup', { name: 'Direction' });
    const rtl = within(group).getByRole('radio', { name: 'Right to left' });
    const ltr = within(group).getByRole('radio', { name: 'Left to right' });
    expect(ltr.getAttribute('aria-checked')).toBe('true');
    const draft = screen.getByRole('textbox', { name: 'Draft' });
    fireEvent.change(draft, { target: { value: 'unfinished work' } });
    act(() => ltr.focus());
    fireEvent.keyDown(ltr, { key: 'ArrowLeft' });
    await waitFor(() => expect(rtl.getAttribute('aria-checked')).toBe('true'));
    expect(document.documentElement.dir).toBe('rtl');
    expect(screen.getByLabelText('Base UI direction').textContent).toBe('rtl');
    expect(document.activeElement).toBe(rtl);
    expect(screen.getByRole('textbox', { name: 'Draft' })).toBe(draft);
    fireEvent.keyDown(rtl, { key: 'ArrowLeft' });
    await waitFor(() => expect(ltr.getAttribute('aria-checked')).toBe('true'));
    expect(document.documentElement.dir).toBe('ltr');
    fireEvent.click(rtl);
    expect(JSON.parse(localStorage.getItem(DIRECTION_STORAGE_KEY)!)).toEqual({ en: 'rtl' });
    expect((draft as HTMLInputElement).value).toBe('unfinished work');
    view.unmount();
    render(tree);
    expect(document.documentElement.dir).toBe('rtl');
    expect(screen.getByRole('radio', { name: 'Right to left' }).getAttribute('aria-checked')).toBe('true');
    fireEvent.click(screen.getByRole('radio', { name: 'Left to right' }));
    expect(document.documentElement.dir).toBe('ltr');
    fireEvent.click(screen.getByRole('button', { name: 'Restore language default' }));
    expect(localStorage.getItem(DIRECTION_STORAGE_KEY)).toBeNull();
  });

  it.each(['invalid JSON', '{"en":"auto","stale":"rtl"}', '[]'])('ignores malformed stored preferences: %s', stored => {
    secondLanguageForTest();
    localStorage.setItem(DIRECTION_STORAGE_KEY, stored);
    render(<I18nProvider><ConsoleDirectionProvider><DirectionSetting /></ConsoleDirectionProvider></I18nProvider>);
    expect(document.documentElement.dir).toBe('ltr');
    expect(screen.getByRole('radio', { name: 'Left to right' }).getAttribute('aria-checked')).toBe('true');
  });

  it('honors a future RTL registry default and an explicit override of that default', () => {
    secondLanguageForTest();
    rtlLanguageForTest('en');
    const tree = <I18nProvider><ConsoleDirectionProvider><DirectionSetting /></ConsoleDirectionProvider></I18nProvider>;
    const view = render(tree);
    expect(document.documentElement.dir).toBe('rtl');
    expect(screen.getByRole('radio', { name: 'Right to left' }).getAttribute('aria-checked')).toBe('true');
    fireEvent.click(screen.getByRole('radio', { name: 'Left to right' }));
    expect(document.documentElement.dir).toBe('ltr');
    view.unmount();
    render(tree);
    expect(document.documentElement.dir).toBe('ltr');
  });

  it('keeps the setting usable when browser storage refuses reads and writes', () => {
    secondLanguageForTest();
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked fixture storage'); });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked fixture storage'); });
    window.__OMCPA_CONFIG__ = { defaultLanguage: 'en' };
    render(<I18nProvider><ConsoleDirectionProvider><DirectionSetting /></ConsoleDirectionProvider></I18nProvider>);
    fireEvent.click(screen.getByRole('radio', { name: 'Right to left' }));
    expect(document.documentElement.dir).toBe('rtl');
    fireEvent.click(screen.getByRole('radio', { name: 'Left to right' }));
    expect(document.documentElement.dir).toBe('ltr');
  });

  it('opens an RTL submenu toward inline-end with ArrowLeft and returns with ArrowRight', async () => {
    rtlLanguageForTest('en');
    window.localStorage.setItem('omc-lang', 'en');
    render(<I18nProvider><ConsoleDirectionProvider>
      <DropdownMenu><DropdownMenuTrigger>Actions</DropdownMenuTrigger><DropdownMenuContent>
        <DropdownMenuItem>First action</DropdownMenuItem>
        <MenuPrimitive.SubmenuRoot>
          <MenuPrimitive.SubmenuTrigger>More actions</MenuPrimitive.SubmenuTrigger>
          <DropdownMenuContent side="left"><DropdownMenuItem>Nested action</DropdownMenuItem></DropdownMenuContent>
        </MenuPrimitive.SubmenuRoot>
      </DropdownMenuContent></DropdownMenu>
    </ConsoleDirectionProvider></I18nProvider>);
    fireEvent.click(screen.getByRole('button', { name: 'Actions' }));
    const more = await screen.findByRole('menuitem', { name: 'More actions' });
    act(() => more.focus());
    fireEvent.keyDown(more, { key: 'ArrowLeft' });
    const nested = await screen.findByRole('menuitem', { name: 'Nested action' });
    await waitFor(() => expect(document.activeElement).toBe(nested));
    fireEvent.keyDown(nested, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(more));
    expect(screen.queryByRole('menuitem', { name: 'Nested action' })).toBeNull();
  });

  it('switches document and Base UI keyboard direction together without remounting the controls', async () => {
    window.localStorage.setItem('omc-lang', 'en');
    function Controls() {
      const { direction, setDirection } = useI18n();
      return <>
        <button onClick={() => setDirection(direction === 'ltr' ? 'rtl' : 'ltr')}>Switch direction</button>
        <Tabs defaultValue="a"><TabsList>
          <TabsTrigger value="a">First</TabsTrigger><TabsTrigger value="b">Second</TabsTrigger>
        </TabsList></Tabs>
        <Popover><PopoverTrigger>Open popover</PopoverTrigger><PopoverContent>Popup body</PopoverContent></Popover>
      </>;
    }
    render(<I18nProvider><ConsoleDirectionProvider><Controls /></ConsoleDirectionProvider></I18nProvider>);
    const first = screen.getByRole('tab', { name: 'First' });
    const second = screen.getByRole('tab', { name: 'Second' });
    expect(document.documentElement.dir).toBe('ltr');
    act(() => first.focus());
    fireEvent.keyDown(first, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(second));

    fireEvent.click(screen.getByRole('button', { name: 'Switch direction' }));
    expect(document.documentElement.dir).toBe('rtl');
    expect(screen.getByRole('tab', { name: 'First' })).toBe(first);
    act(() => first.focus());
    fireEvent.keyDown(first, { key: 'ArrowLeft' });
    await waitFor(() => expect(document.activeElement).toBe(second));

    fireEvent.click(screen.getByRole('button', { name: 'Open popover' }));
    const popup = await screen.findByText('Popup body');
    expect(popup.closest('body')).toBe(document.body);
    expect(document.documentElement.dir).toBe('rtl');
    fireEvent.keyDown(popup, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByText('Popup body')).toBeNull());
    fireEvent.click(screen.getByRole('button', { name: 'Switch direction' }));
    expect(document.documentElement.dir).toBe('ltr');
    expect(window.localStorage.getItem('omc-lang')).toBe('en');
  });

  it('opens logical sheets on the opposite physical side and preserves exact secret text on reveal', async () => {
    rtlLanguageForTest('en');
    window.localStorage.setItem('omc-lang', 'en');
    render(<I18nProvider><ConsoleDirectionProvider>
      <Sheet open><SheetContent side="end"><SheetTitle>Credential</SheetTitle>
        <PasswordInput defaultValue="fixture/key-42" aria-label="Key" />
        <MaskedText masked="fixture/**42" value="fixture/key-42" revealLabel="Reveal" hideLabel="Hide" />
      </SheetContent></Sheet>
    </ConsoleDirectionProvider></I18nProvider>);
    const dialog = await screen.findByRole('dialog', { name: 'Credential' });
    expect(dialog.getAttribute('data-side')).toBe('left');
    expect(document.documentElement.dir).toBe('rtl');
    fireEvent.click(screen.getByRole('button', { name: 'Show password' }));
    const field = screen.getByRole('textbox', { name: 'Key' }) as HTMLInputElement;
    expect(field.dir).toBe('ltr');
    expect(field.value).toBe('fixture/key-42');
    fireEvent.click(screen.getByRole('button', { name: 'fixture/**42' }));
    const token = screen.getByText('fixture/key-42');
    expect(token.tagName).toBe('BDI');
    expect(token.getAttribute('dir')).toBe('ltr');
    expect(token.textContent).toBe('fixture/key-42');
  });
});
