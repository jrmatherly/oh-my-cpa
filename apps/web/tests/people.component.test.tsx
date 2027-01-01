import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithOmc } from './support/render';
import { setRole } from '../src/shared/access/role';
import { api, ApiError, type Person } from '../src/shared/api/client';
import { PeoplePage } from '../src/features/people/PeoplePage';

const ana: Person = { id: 'p-1', name: 'Ana', email: 'ana@example.test', role: 'operator', is_disabled: false, last_sign_in_ms: Date.now(), keys: [], gateway_identities: 0 };
const ben: Person = { id: 'p-2', email: 'ben@example.test', is_disabled: true, last_sign_in_ms: Date.now(), keys: [], gateway_identities: 0 };

beforeEach(() => { vi.spyOn(api, 'getPeople').mockResolvedValue({ people: [ana, ben], has_gateway: false }); });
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
  vi.mocked(api.getPeople).mockResolvedValue({ people: [{ ...ana, keys: [laptop, unnamed] }], has_gateway: false });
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
  vi.mocked(api.getPeople).mockResolvedValue({ people: [{ ...ana, keys: null }], has_gateway: false });
  renderWithOmc(<PeoplePage />);
  fireEvent.click(await screen.findByRole('button', { name: 'Delete: Ana' }));
  expect((await screen.findByRole('dialog', { name: 'Delete Ana?' })).textContent).toContain('this disables the person and does not delete them');
});

describe('warnings about keys', () => {
  const show = async (person: Partial<Person>) => {
    vi.mocked(api.getPeople).mockResolvedValue({ people: [{ ...ana, ...person }], has_gateway: false });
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

describe('the Claude apps gateway', () => {
  const jane: Person = { ...ana, id: 'p-3', name: 'Jane', email: 'jane@example.test', gateway_email_owner_id: 'p-1' };
  const CONTINUES = 'They can still use the Claude apps gateway. End their access at your sign-in provider.';
  const REUSED = 'The next person who signs in with this email sees these requests. If the email may be used again, disable this person instead.';
  let hasGateway = true;
  beforeEach(() => { hasGateway = true; });
  const show = async (...people: Person[]) => {
    vi.mocked(api.getPeople).mockResolvedValue({ people, has_gateway: hasGateway });
    renderWithOmc(<PeoplePage />);
    return (await screen.findByText(people[people.length - 1].name!)).closest('tr')!;
  };
  const expectMoveText = (dialog: HTMLElement, identity: string) => {
    expect(dialog.textContent).toContain(`Ana no longer sees the requests of ${identity}`);
    expect(dialog.textContent).toContain('All past requests move to Jane too');
  };

  it('moves the email of somebody after a confirmation that names both people', async () => {
    const link = vi.spyOn(api, 'linkGatewayIdentity').mockResolvedValue(jane);
    const row = await show({ ...ana, gateway_identities: 3 }, jane);
    expect(within(screen.getByText('Ana').closest('tr')!).getByText('3')).toBeTruthy();
    expect(row.textContent).toContain('Email linked to Ana');
    fireEvent.click(within(row).getByRole('button', { name: 'Move identity: Jane' }));
    const dialog = await screen.findByRole('dialog', { name: 'Move the gateway identity to Jane?' });
    expectMoveText(dialog, 'jane@example.test');
    expect(link).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Move identity' }));
    await waitFor(() => expect(link).toHaveBeenCalledWith('p-3', 'jane@example.test', true));
    await waitFor(() => expect(api.getPeople).toHaveBeenCalledTimes(2));
  });

  it.each([['disabled', { is_disabled: true }], ['without a role', { role: undefined }]])('offers nothing to somebody %s', async (_, state) => {
    const row = await show(ana, { ...jane, ...state });
    expect(row.textContent).not.toContain('Email linked');
    expect(within(row).queryByRole('button', { name: /identity/ })).toBeNull();
  });

  it('links an identity by hand, keeps the text after a refusal and asks before a move', async () => {
    const link = vi.spyOn(api, 'linkGatewayIdentity')
      .mockRejectedValueOnce(new Error('the disk is full'))
      .mockRejectedValueOnce(new ApiError('the identity belongs to Ana', 409, { code: 'gateway_identity_owned', owner_id: 'p-1' }))
      .mockResolvedValue(jane);
    const row = await show(ana, { ...jane, gateway_email_owner_id: undefined });
    fireEvent.click(within(row).getByRole('button', { name: 'Link gateway identity: Jane' }));
    const dialog = await screen.findByRole('dialog', { name: 'Link a gateway identity to Jane' });
    expect(dialog.textContent).toContain('the email, or subject: and the ID, that the provider gives the Claude apps gateway');
    expect(dialog.textContent).toContain('will see all past requests of that identity');
    const submit = within(dialog).getByRole('button', { name: 'Link' }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    const field = within(dialog).getByRole('textbox') as HTMLInputElement;
    fireEvent.change(field, { target: { value: 'subject:Person-1' } });
    fireEvent.click(submit);
    expect(await within(dialog).findByText(/the disk is full/)).toBeTruthy();
    expect(field.value).toBe('subject:Person-1');

    await waitFor(() => expect(submit.disabled).toBe(false));
    fireEvent.click(submit);
    const confirm = await screen.findByRole('dialog', { name: 'Move the gateway identity to Jane?' });
    expectMoveText(confirm, 'subject:Person-1');
    expect(field.value).toBe('subject:Person-1');
    expect(link.mock.calls).toEqual([['p-3', 'subject:Person-1', false], ['p-3', 'subject:Person-1', false]]);
    fireEvent.click(within(confirm).getByRole('button', { name: 'Move identity' }));
    await waitFor(() => expect(link).toHaveBeenLastCalledWith('p-3', 'subject:Person-1', true));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(api.getPeople).toHaveBeenCalledTimes(4)); // at first, and after each attempt
  });

  it('says what goes on after somebody is disabled or deleted', async () => {
    const row = await show({ ...ana, gateway_identities: 1 });
    for (const action of ['Disable', 'Delete']) {
      fireEvent.click(within(row).getByRole('button', { name: `${action}: Ana` }));
      const dialog = await screen.findByRole('dialog', { name: `${action} Ana?` });
      expect(dialog.textContent).toContain(CONTINUES);
      expect(dialog.textContent?.includes(REUSED)).toBe(action === 'Delete');
      fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    }
  });

  it('says nothing about a gateway that the install does not have', async () => {
    hasGateway = false;
    const row = await show({ ...ana, gateway_identities: 1 }, { ...jane, gateway_identities: 1 });
    expect(screen.queryByText('Gateway identities')).toBeNull();
    expect(row.textContent).not.toContain('Email linked');
    expect(within(row).queryByRole('button', { name: /identity/ })).toBeNull();
    fireEvent.click(within(row).getByRole('button', { name: 'Delete: Jane' }));
    expect((await screen.findByRole('dialog')).textContent).not.toContain('gateway');
  });

  it('asks again after the text has changed', async () => {
    const link = vi.spyOn(api, 'linkGatewayIdentity').mockRejectedValue(new ApiError('the identity belongs to Ana', 409, { code: 'gateway_identity_owned', owner_id: 'p-1' }));
    const row = await show(ana, { ...jane, gateway_email_owner_id: undefined });
    fireEvent.click(within(row).getByRole('button', { name: 'Link gateway identity: Jane' }));
    const field = within(await screen.findByRole('dialog')).getByRole('textbox');
    fireEvent.change(field, { target: { value: 'a@example.test' } });
    fireEvent.keyDown(field, { key: 'Enter' });
    await screen.findByRole('dialog', { name: 'Move the gateway identity to Jane?' });
    fireEvent.change(field, { target: { value: 'b@example.test' } });
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Move the gateway identity to Jane?' })).toBeNull());
    expect(link.mock.calls).toEqual([['p-3', 'a@example.test', false]]);
  });

  it('takes no other text while the server looks for the owner', async () => {
    vi.spyOn(api, 'linkGatewayIdentity').mockReturnValue(new Promise(() => undefined));
    const row = await show(ana, { ...jane, gateway_email_owner_id: undefined });
    fireEvent.click(within(row).getByRole('button', { name: 'Link gateway identity: Jane' }));
    const field = within(await screen.findByRole('dialog')).getByRole('textbox') as HTMLInputElement;
    fireEvent.change(field, { target: { value: 'a@example.test' } });
    expect(field.readOnly).toBe(false);
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.readOnly).toBe(true));
  });

  it('shows a refusal without waiting for the list', async () => {
    vi.spyOn(api, 'linkGatewayIdentity').mockRejectedValue(new Error('the disk is full'));
    const row = await show(ana, { ...jane, gateway_email_owner_id: undefined });
    vi.mocked(api.getPeople).mockReturnValue(new Promise(() => undefined));
    fireEvent.click(within(row).getByRole('button', { name: 'Link gateway identity: Jane' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'a@example.test' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Link' }));
    expect(await within(dialog).findByText(/the disk is full/)).toBeTruthy();
  });

  it('starts in the field and gives the focus back', async () => {
    const row = await show(ana, { ...jane, gateway_email_owner_id: undefined });
    const opener = within(row).getByRole('button', { name: 'Link gateway identity: Jane' });
    opener.focus();
    fireEvent.click(opener);
    const dialog = await screen.findByRole('dialog');
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole('textbox')));
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(document.activeElement).toBe(opener));
  });

  it('says nothing about the gateway for somebody without an identity', async () => {
    const row = await show(ana);
    fireEvent.click(within(row).getByRole('button', { name: 'Delete: Ana' }));
    expect((await screen.findByRole('dialog')).textContent).not.toContain('gateway');
  });

  it('shows an Auditor the number and the warning without a button', async () => {
    setRole('auditor');
    const row = await show({ ...ana, gateway_identities: 3 }, jane);
    expect(within(screen.getByText('Ana').closest('tr')!).getByText('3')).toBeTruthy();
    expect(row.textContent).toContain('Email linked to Ana');
    expect(screen.queryByRole('button')).toBeNull();
  });
});
