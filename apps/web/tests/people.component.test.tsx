import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithOmc } from './support/render';
import { setRole } from '../src/shared/access/role';
import { api, type Person } from '../src/shared/api/client';
import { PeoplePage } from '../src/features/people/PeoplePage';

const ana: Person = { id: 'p-1', name: 'Ana', email: 'ana@example.test', role: 'operator', is_disabled: false, last_sign_in_ms: Date.now(), keys: [] };
const ben: Person = { id: 'p-2', email: 'ben@example.test', is_disabled: true, last_sign_in_ms: Date.now(), keys: [] };

beforeEach(() => { vi.spyOn(api, 'getPeople').mockResolvedValue([ana, ben]); });
afterEach(() => { vi.restoreAllMocks(); });

it('disables, enables and deletes people, and asks first where access ends', async () => {
  const setDisabled = vi.spyOn(api, 'setPersonDisabled').mockResolvedValue(ana);
  const remove = vi.spyOn(api, 'deletePerson').mockRejectedValue(new Error('no'));
  renderWithOmc(<PeoplePage />);
  expect((await screen.findByText('Ana')).closest('tr')?.textContent).toContain('Operator');
  expect(screen.getByText('No role')).toBeTruthy();

  fireEvent.click(screen.getByRole('button', { name: 'Disable: Ana' }));
  const confirm = await screen.findByRole('dialog');
  expect(setDisabled).not.toHaveBeenCalled();
  fireEvent.click(within(confirm).getByRole('button', { name: 'Disable' }));
  await waitFor(() => expect(setDisabled).toHaveBeenCalledWith('p-1', true));
  await waitFor(() => expect(api.getPeople).toHaveBeenCalledTimes(2));

  // The list on screen is out of date when it cannot be read again after a change.
  vi.mocked(api.getPeople).mockRejectedValueOnce(new Error('offline'));
  fireEvent.click(await screen.findByRole('button', { name: 'Enable: ben@example.test' }));
  await waitFor(() => expect(setDisabled).toHaveBeenCalledWith('p-2', false));
  expect(await screen.findByText(/offline/)).toBeTruthy();
  expect(screen.getByText('Ana')).toBeTruthy();

  await waitFor(() => expect((screen.getByRole('button', { name: 'Delete: Ana' }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole('button', { name: 'Delete: Ana' }));
  fireEvent.click(within(await screen.findByRole('dialog', { name: 'Delete Ana?' })).getByRole('button', { name: 'Delete' }));
  await waitFor(() => expect(remove).toHaveBeenCalledWith('p-1'));
  expect(await screen.findByText('Change failed: no')).toBeTruthy();
});

it('lists people for an Auditor without any action', async () => {
  setRole('auditor');
  renderWithOmc(<PeoplePage />);
  await screen.findByText('Ana');
  expect(screen.queryByRole('button')).toBeNull();
});

const DAY_MS = 86_400_000;
const laptop = { id: 'hmac:a', name: 'Laptop', mask: 'sk-cpa••••0001' };
const unnamed = { id: 'hmac:b', name: '', mask: 'sk-cpa••••0002' };

it('says which keys stop working before access ends', async () => {
  vi.mocked(api.getPeople).mockResolvedValue([{ ...ana, keys: [laptop, unnamed] }]);
  renderWithOmc(<PeoplePage />);
  for (const action of ['Disable', 'Delete']) {
    fireEvent.click(await screen.findByRole('button', { name: `${action}: Ana` }));
    const dialog = await screen.findByRole('dialog', { name: `${action} Ana?` });
    expect(dialog.textContent).toContain('Laptop, sk-cpa••••0002');
    expect(dialog.textContent).toContain('Services that use them stop too');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  }
});

it('says what a delete does when CPA could not be read', async () => {
  vi.mocked(api.getPeople).mockResolvedValue([{ ...ana, keys: null }]);
  renderWithOmc(<PeoplePage />);
  fireEvent.click(await screen.findByRole('button', { name: 'Delete: Ana' }));
  expect((await screen.findByRole('dialog', { name: 'Delete Ana?' })).textContent).toContain('this disables the person and does not delete them');
});

describe('warnings about keys', () => {
  const show = async (person: Partial<Person>) => {
    vi.mocked(api.getPeople).mockResolvedValue([{ ...ana, ...person }]);
    renderWithOmc(<PeoplePage />);
    return (await screen.findByText('Ana')).closest('tr')!;
  };

  it.each([
    ['disabled', { is_disabled: true }],
    ['without a role', { role: undefined }],
  ])('of somebody %s', async (_, state) => {
    const revoke = vi.spyOn(api, 'revokePersonKeys').mockResolvedValue(ana);
    const row = await show({ ...state, keys: [laptop, unnamed] });
    expect(row.textContent).toContain('2 keys still work');
    fireEvent.click(within(row).getByRole('button', { name: 'Revoke keys: Ana' }));
    const dialog = await screen.findByRole('dialog', { name: 'Revoke the keys of Ana?' });
    expect(dialog.textContent).toContain('Laptop');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Revoke keys' }));
    await waitFor(() => expect(revoke).toHaveBeenCalledWith('p-1'));
  });

  it('that nobody could read, of a disabled person', async () => {
    const row = await show({ is_disabled: true, keys: null });
    expect(row.textContent).toContain('Keys may still work');
    expect(within(row).getByRole('button', { name: 'Revoke keys: Ana' })).toBeTruthy();
  });

  it('of somebody who has not signed in for 90 days', async () => {
    const row = await show({ keys: [laptop], last_sign_in_ms: Date.now() - 90 * DAY_MS });
    expect(row.textContent).toContain('No sign-in for 90 days');
    expect(within(row).getByRole('button', { name: 'Revoke keys: Ana' })).toBeTruthy();
  });

  it.each([
    ['89 days', { keys: [laptop], last_sign_in_ms: Date.now() - 89.9 * DAY_MS }],
    ['no working key', { keys: [], last_sign_in_ms: Date.now() - 200 * DAY_MS }],
    ['an unread list', { keys: null }],
    ['disabled without keys', { is_disabled: true, keys: [] }],
  ])('do not show with %s', async (_, person) => {
    const row = await show(person);
    expect(within(row).queryByRole('button', { name: /Revoke keys/ })).toBeNull();
    expect(row.textContent).not.toMatch(/No sign-in|still work/);
  });

  it('show to an Auditor without the button', async () => {
    setRole('auditor');
    const row = await show({ is_disabled: true, keys: [laptop] });
    expect(row.textContent).toContain('1 key still works');
    expect(within(row).queryByRole('button')).toBeNull();
  });
});
