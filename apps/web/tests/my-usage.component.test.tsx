import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { createMemoryRouter, Navigate, RouterProvider } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MyUsagePage } from '../src/features/me/MyUsagePage';
import { UserShell } from '../src/features/me/UserShell';
import { setRole } from '../src/shared/access/role';
import { api, ApiError, type OwnKey, type OwnRequest, type OwnUsage, type OwnUsageNumbers } from '../src/shared/api/client';
import { ShellLoading } from '../src/shared/components/common/ShellLoading';
import * as clipboard from '../src/shared/utils/clipboard';
import { ThemeProvider } from '../src/shared/theme/ThemeContext';
import { preferReducedMotionForTest, renderWithOmc } from './support/render';

const numbers: OwnUsageNumbers = { requests: 12, failed: 2, input_tokens: 900, output_tokens: 100, cached_tokens: 300, total_tokens: 1000, cost_usd: 1.25, unpriced_requests: 3 };
const laptop: OwnKey = { id: 'hmac:a', name: 'Laptop', mask: 'sk-cpa••••0001', since_ms: 1_800_000_000_000 };
const SECRET = `sk-cpa-${'f'.repeat(32)}`;
const usage = (): OwnUsage => ({
  window: { preset: '7d', from: Date.now() - 3_600_000, to: Date.now() }, bucket_ms: 900_000, totals: numbers,
  buckets: [], models: [{ model: 'claude-x', ...numbers }, { model: 'mystery', ...numbers, unpriced_requests: 12, cost_usd: 0 }], keys: [{ id: 'hmac:a', ...numbers }],
});
const aRequest = (model: string): OwnRequest => ({
  request_id: 'same', timestamp_ms: Date.now(), model, failed: true, fail_status_code: 429, input_tokens: 1, output_tokens: 2, cached_tokens: 0,
  total_tokens: 3, cost_usd: null, latency_ms: 1500, key_id: 'hmac:a', key_name: 'Laptop', is_gateway: false,
});

beforeEach(() => {
  preferReducedMotionForTest();
  setRole('user', 'Uma');
  vi.spyOn(api, 'getOwnUsage').mockImplementation(async () => usage());
  vi.spyOn(api, 'getOwnRequests').mockResolvedValue({ items: [], next_cursor: '', has_more: false });
  vi.spyOn(api, 'getOwnKeys').mockResolvedValue({ keys: [laptop], limit: 10 });
});
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

/** Reaches a control with the keyboard, which opens its tooltip. */
const explain = (control: HTMLElement) => {
  fireEvent.keyDown(document, { key: 'Tab' });
  act(() => control.focus());
};

const mount = () => renderWithOmc(<ThemeProvider><MyUsagePage /></ThemeProvider>);

it('shows the usage of the window, and calls the cost an estimate', async () => {
  mount();
  const cost = await screen.findByRole('button', { name: /Estimated cost/ });
  await waitFor(() => expect(cost.textContent).toContain('3 requests without a price'));
  explain(cost);
  expect((await screen.findByRole('tooltip')).textContent).toContain('Based on list prices. This is not a bill.');
  expect(screen.getByRole('button', { name: /^Requests/ }).textContent).toContain('2 failed');
  expect((await screen.findByText('claude-x')).closest('tr')?.textContent).toContain('$1.25');
  expect(screen.getByText('mystery').closest('tr')?.textContent).not.toContain('$');

  fireEvent.click(screen.getByRole('radio', { name: '30 days' }));
  await waitFor(() => expect(api.getOwnUsage).toHaveBeenLastCalledWith('30d', expect.anything()));
  expect(api.getOwnRequests).toHaveBeenLastCalledWith('30d', '', expect.anything());
});

it('lists every request, also those that share an ID, and loads more', async () => {
  vi.mocked(api.getOwnRequests).mockImplementation(async (_preset, cursor) => (
    cursor === '' ? { items: [aRequest('first'), aRequest('second')], next_cursor: 'c-1', has_more: true } : { items: [aRequest('third')], next_cursor: '', has_more: false }
  ));
  const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  mount();
  expect((await screen.findByText('first')).closest('tr')?.textContent).toContain('Failed (429)');
  expect(screen.getByText('second')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Load more' }));
  await screen.findByText('third');
  expect(screen.getByText('first')).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull());
  expect(log.mock.calls.flat().join(' ')).not.toContain('same key');
});

it.each([1280, 390])('names the gateway once in place of a key at %i pixels', async (width) => {
  vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
    matches: width <= Number(/max-width: (\d+)px/.exec(query)?.[1] ?? 0), media: query, onchange: null,
    addEventListener: () => undefined, removeEventListener: () => undefined, addListener: () => undefined, removeListener: () => undefined, dispatchEvent: () => false,
  }));
  vi.mocked(api.getOwnRequests).mockResolvedValue({ items: [{ ...aRequest('first'), key_id: 'hmac:jane', key_name: '', is_gateway: true }], next_cursor: '', has_more: false });
  mount();
  const row = (await screen.findByText('first')).closest(width > 640 ? 'tr' : 'article');
  expect(row?.textContent?.split('Claude apps gateway')).toHaveLength(2);
  expect(screen.getAllByText('Claude apps gateway')).toHaveLength(1);
});

it('says beside the list when more cannot be loaded, and starts over', async () => {
  let isStale = true;
  vi.mocked(api.getOwnRequests).mockImplementation(async (_preset, cursor) => {
    if (cursor && isStale) throw new ApiError('the pagination cursor is no longer valid', 409);
    return { items: [{ ...aRequest(cursor ? 'later' : 'first'), key_name: '' }], next_cursor: cursor ? '' : 'c-1', has_more: !cursor };
  });
  mount();
  fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
  expect(await screen.findByText('More requests could not be loaded')).toBeTruthy();
  expect(screen.queryByText('Your requests could not be loaded')).toBeNull();
  expect(screen.getByText('first').closest('tr')?.textContent).toContain(laptop.mask);
  isStale = false;
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
  expect(await screen.findByText('later')).toBeTruthy();
});

it('does not show the figures of one range under another', async () => {
  mount();
  await waitFor(() => expect(screen.getByRole('button', { name: /^Requests/ }).textContent).toContain('2 failed'));
  vi.mocked(api.getOwnUsage).mockReturnValue(new Promise(() => undefined));
  fireEvent.click(screen.getByRole('radio', { name: '24 hours' }));
  await waitFor(() => expect(screen.getByRole('button', { name: /^Requests/ }).textContent).not.toContain('2 failed'));
  expect(screen.queryByText('claude-x')).toBeNull();
});

it('shows no cost when no request has a price', async () => {
  vi.mocked(api.getOwnUsage).mockImplementation(async () => ({ ...usage(), totals: { ...numbers, unpriced_requests: 12, cost_usd: 0 }, models: [] }));
  mount();
  const cost = await screen.findByRole('button', { name: /Estimated cost/ });
  await waitFor(() => expect(cost.textContent).toContain('12 requests without a price'));
  expect(cost.textContent).toContain('—');
  expect(cost.textContent).not.toContain('$');
});

describe('own keys', () => {
  const openDialog = async () => {
    const button = await screen.findByRole('button', { name: 'Create key' });
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(button);
    return screen.findByRole('dialog', { name: 'Create key' });
  };

  it('shows a new key once and keeps it nowhere', async () => {
    const create = vi.spyOn(api, 'createOwnKey').mockResolvedValue({ secret: SECRET, key: laptop });
    const { client } = mount();
    const dialog = await openDialog();
    const submit = within(dialog).getByRole('button', { name: 'Create key' });
    expect((submit as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: ' Laptop ' } });
    fireEvent.click(submit);

    const created = await screen.findByRole('dialog', { name: 'Key created' });
    expect(create).toHaveBeenCalledWith('Laptop');
    expect(created.textContent).toContain(SECRET);
    expect(created.textContent).toContain('Copy this key now. It can\'t be shown again.');
    const copy = vi.spyOn(clipboard, 'copyText').mockResolvedValue(true);
    fireEvent.click(within(created).getByRole('button', { name: 'Copy key' }));
    expect(copy).toHaveBeenCalledWith(SECRET);
    fireEvent.keyDown(created, { key: 'Escape' });
    expect(screen.getByText(SECRET)).toBeTruthy();
    await waitFor(() => expect(api.getOwnKeys).toHaveBeenCalledTimes(2));

    fireEvent.click(within(created).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.documentElement.outerHTML).not.toContain(SECRET);
    const kept = [
      client.getQueryCache().getAll().map((query) => query.state), client.getMutationCache().getAll().map((mutation) => mutation.state),
      { ...localStorage }, { ...sessionStorage },
    ];
    expect(JSON.stringify(kept)).not.toContain(SECRET);
  });

  it('creates one key for two quick submits, and stays open until the reply', async () => {
    const create = vi.spyOn(api, 'createOwnKey').mockReturnValue(new Promise(() => undefined));
    mount();
    const dialog = await openDialog();
    const name = within(dialog).getByLabelText('Name');
    fireEvent.change(name, { target: { value: 'Laptop' } });
    fireEvent.keyDown(name, { key: 'Enter' });
    fireEvent.keyDown(name, { key: 'Enter' });
    expect(create).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(dialog, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Create key' })).not.toBeNull();
  });

  it.each([
    ['a refusal', new ApiError('Too many keys', 409), /could not be created: Too many keys/],
    ['a lost reply', new ApiError('CPA is away', 502), /may or may not exist: CPA is away/],
  ])('keeps the name after %s, says what is known, and reads the keys again', async (_, cause, message) => {
    vi.spyOn(api, 'createOwnKey').mockRejectedValue(cause);
    mount();
    const dialog = await openDialog();
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Laptop' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Create key' }));
    expect(await within(dialog).findByText(message)).toBeTruthy();
    expect((within(dialog).getByLabelText('Name') as HTMLInputElement).value).toBe('Laptop');
    await waitFor(() => expect(api.getOwnKeys).toHaveBeenCalledTimes(2));
  });

  it('offers no key beyond the limit, and says why', async () => {
    vi.mocked(api.getOwnKeys).mockResolvedValue({ keys: Array.from({ length: 10 }, (_, index) => ({ ...laptop, id: `hmac:${index}` })), limit: 10 });
    mount();
    await screen.findAllByText('sk-cpa••••0001');
    const button = screen.getByRole('button', { name: 'Create key' });
    expect(button.getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(button);
    expect(screen.queryByRole('dialog')).toBeNull();
    explain(button);
    expect((await screen.findByRole('tooltip')).textContent).toContain('You can have 10 working keys. Revoke one to create another.');
  });

  it('says when a key could not be revoked', async () => {
    vi.spyOn(api, 'revokeOwnKey').mockRejectedValue(new Error('CPA is away'));
    mount();
    fireEvent.click(await screen.findByRole('button', { name: 'Revoke: Laptop' }));
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Revoke' }));
    expect(await screen.findByText(/could not be revoked: CPA is away/)).toBeTruthy();
  });

  it('asks before it revokes, and names the key', async () => {
    const revoke = vi.spyOn(api, 'revokeOwnKey').mockResolvedValue(undefined);
    mount();
    fireEvent.click(await screen.findByRole('button', { name: 'Revoke: Laptop' }));
    const confirm = await screen.findByRole('dialog', { name: 'Revoke Laptop?' });
    expect(revoke).not.toHaveBeenCalled();
    fireEvent.click(within(confirm).getByRole('button', { name: 'Revoke' }));
    await waitFor(() => expect(revoke).toHaveBeenCalledWith('hmac:a'));
    await waitFor(() => expect(api.getOwnKeys).toHaveBeenCalledTimes(2));
  });
});

it('says when nothing can be read, instead of calling it empty', async () => {
  for (const read of [api.getOwnUsage, api.getOwnRequests, api.getOwnKeys]) vi.mocked(read).mockRejectedValue(new Error('CPA is away'));
  mount();
  for (const title of ['usage', 'requests', 'keys']) expect(await screen.findByText(`Your ${title} could not be loaded`)).toBeTruthy();
  expect(screen.queryByText('You have no keys yet')).toBeNull();
  expect(screen.queryByText('No requests in this time range')).toBeNull();
});

it('reads again once a minute, and not while the tab is hidden', async () => {
  vi.useFakeTimers();
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  mount();
  await act(() => vi.advanceTimersByTimeAsync(100));
  const reads = () => [api.getOwnUsage, api.getOwnRequests, api.getOwnKeys].map((read) => vi.mocked(read).mock.calls.length);
  expect(reads()).toEqual([1, 1, 1]);
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(reads()).toEqual([2, 2, 2]);
  visibility.mockReturnValue('hidden');
  document.dispatchEvent(new Event('visibilitychange'));
  await act(() => vi.advanceTimersByTimeAsync(180_000));
  expect(reads()).toEqual([2, 2, 2]);
  visibility.mockReturnValue('visible');
  document.dispatchEvent(new Event('visibilitychange'));
});

describe('the shell of a User', () => {
  it('has no sidebar while it loads', () => {
    const { container } = renderWithOmc(<ThemeProvider><ShellLoading /></ThemeProvider>);
    expect(container.querySelector('.app-header')).not.toBeNull();
    expect(container.querySelector('.app-sider')).toBeNull();
  });

  const mountShell = (path: string) => {
    const router = createMemoryRouter([{ path: '/', element: <UserShell />, children: [
      { path: 'my-usage', element: <p>own page</p> },
      { path: 'dashboard', element: <p>everybody</p> },
      { path: '*', element: <Navigate to="/my-usage" replace /> },
    ] }], { initialEntries: [path] });
    renderWithOmc(<ThemeProvider><RouterProvider router={router} /></ThemeProvider>);
  };

  it('has a name, the theme and Sign out, and nothing to navigate', async () => {
    mountShell('/my-usage');
    expect(await screen.findByText('own page')).toBeTruthy();
    expect(screen.getByText('Uma')).toBeTruthy();
    expect(screen.queryByRole('navigation')).toBeNull();
    expect(screen.getAllByRole('button').map((button) => button.getAttribute('aria-label'))).toEqual([expect.stringMatching(/^Theme/), 'Sign out']);
  });

  it('leads from a refused page to their own', async () => {
    mountShell('/dashboard');
    fireEvent.click(within(await screen.findByTestId('page-refused')).getByRole('button'));
    expect(await screen.findByText('own page')).toBeTruthy();
    expect(screen.queryByText('everybody')).toBeNull();
  });

  it('follows the redirect of an address that no page has', async () => {
    mountShell('/not-a-page');
    expect(await screen.findByText('own page')).toBeTruthy();
  });

  it('clears what this browser kept when they sign out, and keeps it when that fails', async () => {
    const logout = vi.spyOn(api, 'logout').mockRejectedValueOnce(new ApiError('no', 502)).mockResolvedValue(undefined as never);
    localStorage.setItem('omc:standalone-route:v1', '{}');
    sessionStorage.setItem('omc:auth-shell-hint:v1', '1');
    mountShell('/my-usage');
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out' }));
    expect(await screen.findByText(/Sign out failed/)).toBeTruthy();
    expect(sessionStorage.getItem('omc:auth-shell-hint:v1')).toBe('1');
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }));
    await waitFor(() => expect(sessionStorage.getItem('omc:auth-shell-hint:v1')).toBeNull());
    expect(localStorage.getItem('omc:standalone-route:v1')).toBeNull();
    expect(logout).toHaveBeenCalledTimes(2);
  });
});
