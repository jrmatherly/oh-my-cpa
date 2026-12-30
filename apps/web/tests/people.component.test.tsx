import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { renderWithOmc } from './support/render';
import { setRole } from '../src/shared/access/role';
import { api, type Person } from '../src/shared/api/client';
import { PeoplePage } from '../src/features/people/PeoplePage';

const ana: Person = { id: 'p-1', name: 'Ana', email: 'ana@example.test', role: 'operator', is_disabled: false, last_sign_in_ms: 1_798_000_000_000 };
const ben: Person = { id: 'p-2', email: 'ben@example.test', is_disabled: true, last_sign_in_ms: 1_798_000_000_000 };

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
