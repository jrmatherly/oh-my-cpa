import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeAll, afterAll, expect, it } from 'vitest';
import { ApiKeysPage } from '../src/features/keys/ApiKeysPage';
import { setRole } from '../src/shared/access/role';
import { installOmcApi, json } from './support/omcApi';
import { renderWithOmc } from './support/render';

// The rolling count drives a custom element that jsdom does not upgrade.
const rollingElement = HTMLElement.prototype as unknown as Record<'willUpdate' | 'didUpdate', (() => void) | undefined>;
beforeAll(() => { rollingElement.willUpdate = rollingElement.didUpdate = () => {}; });
afterAll(() => { delete rollingElement.willUpdate; delete rollingElement.didUpdate; });

it('keeps a new key in reach of an Operator when only its name failed to save', async () => {
  setRole('operator');
  const api = installOmcApi();
  api.on('GET', '/management/people', () => ({ people: [] }));
  let keys: object[] = [];
  api.on('GET', '/management/api-keys', () => ({ keys, total: keys.length }));
  api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
  api.on('POST', '/management/api-keys', () => {
    keys = [{ index: 0, key: '••••', fingerprint: 'fp-0', usage_fingerprint: 'use-0', length: 24, alias_version: 0 }];
    return { status: 'ok', index: 0, key: '••••', fingerprint: 'fp-0', usage_fingerprint: 'use-0' };
  });
  api.on('PUT', '/management/client-key-aliases', () => json({ error: 'the name was not saved' }, 500));
  renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);

  const add = (await screen.findAllByRole('button', { name: 'Add API key' }))[0] as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(false));
  fireEvent.click(add);
  fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Laptop' } });
  const field = () => document.getElementById('gateway-key-value') as HTMLInputElement | null;
  fireEvent.change(field()!, { target: { value: 'sk-cpa-the-new-key-itself' } });
  fireEvent.click(screen.getByRole('button', { name: 'Create key' }));

  await screen.findByRole('button', { name: 'Save' });
  expect(field()?.value).toBe('sk-cpa-the-new-key-itself');
  expect(field()?.readOnly).toBe(true);
});

it('names the key that was opened when another key has the same mask', async () => {
  setRole('operator');
  const api = installOmcApi();
  api.on('GET', '/management/people', () => ({ people: [] }));
  const keys = [0, 1].map((index) => ({ index, key: '••••', fingerprint: `fp-${index}`, usage_fingerprint: `use-${index}`, alias: `Key ${index}`, length: 4, alias_version: 1 }));
  api.on('GET', '/management/api-keys', () => ({ keys, total: 2 }));
  api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
  api.on('PUT', '/management/client-key-aliases', () => ({ status: 'ok', version: 2 }));
  renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit: Key 1' }));
  const name = await screen.findByLabelText('Name') as HTMLInputElement;
  expect(name.value).toBe('Key 1');
  fireEvent.change(name, { target: { value: 'Laptop' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(JSON.stringify(api.writes('/management/client-key-aliases')[0]?.body)).toContain('use-1'));
});

const OPEN_GATEWAY = 'CPA has no client key. Unless a plugin checks requests, anybody who can reach CPA can use it.';

it('warns that CPA is open only while CPA really has no key', async () => {
  setRole('admin');
  const api = installOmcApi();
  api.on('GET', '/management/people', () => ({ people: [] }));
  let keys: object[] = [];
  api.on('GET', '/management/api-keys', () => ({ keys, total: keys.length }));
  api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
  let finishDelete = () => {};
  api.on('DELETE', /^\/management\/api-keys\/0/, () => new Promise<Response>((resolve) => {
    finishDelete = () => {
      keys = [{ index: 0, key: 'sk-cpa-closed-1', fingerprint: 'fp-1', usage_fingerprint: 'use-1', alias: 'Keeps the gateway closed', length: 15, alias_version: 1 }];
      resolve(json({ status: 'ok', deleted: 0 }));
    };
  }));
  const blank = { index: 0, key: '', fingerprint: '', length: 0, alias_version: 0 };
  for (const none of [[], [blank]]) {
    keys = none;
    const open = renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);
    await screen.findByText(OPEN_GATEWAY);
    open.unmount();
  }

  keys = [{ index: 0, key: 'sk-last', fingerprint: 'fp-0', usage_fingerprint: 'use-0', alias: 'Last', length: 7, alias_version: 1 }];
  renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);
  fireEvent.click(await screen.findByRole('button', { name: /^Delete/ }));
  expect(screen.queryByText(OPEN_GATEWAY)).toBeNull();
  fireEvent.click((await screen.findAllByRole('button', { name: 'Delete' })).at(-1)!);
  await waitFor(() => expect(screen.queryByText('Last')).toBeNull());
  expect(screen.queryByText(OPEN_GATEWAY)).toBeNull();
  finishDelete();
  await screen.findByText('Keeps the gateway closed');
  expect(screen.queryByText(OPEN_GATEWAY)).toBeNull();
});

it('does not call CPA open when its keys could not be read', async () => {
  setRole('admin');
  const api = installOmcApi();
  api.on('GET', '/management/people', () => ({ people: [] }));
  api.on('GET', '/management/api-keys', () => json({ error: 'CPA is down' }, 502));
  api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
  renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);
  await screen.findByText('Failed to load configuration baseline');
  expect(screen.queryByText(OPEN_GATEWAY)).toBeNull();
});

const person = (id: string, name: string, state: object = {}) => ({ id, name, role: 'user', is_disabled: false, last_sign_in_ms: 1, keys: [], ...state });
const ownedKeys = [
  { index: 0, key: 'sk-shared', fingerprint: 'fp-0', usage_fingerprint: 'use-0', alias: 'Shared', length: 9, alias_version: 1 },
  { index: 1, key: 'sk-owned', fingerprint: 'fp-1', usage_fingerprint: 'use-1', alias: 'Owned', length: 8, alias_version: 1, owner_id: 'p-1', owner_name: 'Ana', is_owned_by_other: true },
];

it('names the owner of a key and lets an Admin set or remove one', async () => {
  setRole('admin');
  const api = installOmcApi();
  api.on('GET', '/management/api-keys', () => ({ keys: ownedKeys, total: 2 }));
  api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
  api.on('GET', '/management/people', () => ({ people: [person('p-1', 'Ana'), person('p-2', 'Ben', { is_disabled: true }), person('p-3', 'Cleo', { role: undefined })] }));
  api.on('PUT', '/management/client-key-owners', () => new Response(null, { status: 204 }));
  renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);

  expect(await screen.findByText('Belongs to Ana')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Assign to a person: Owned' })).toBeNull();
  fireEvent.click(await screen.findByRole('button', { name: 'Assign to a person: Shared' }));
  const dialog = await screen.findByRole('dialog', { name: 'Assign Shared to a person' });
  expect(dialog.textContent).toContain('all past requests of this key, also those of others who used it');
  fireEvent.click(within(dialog).getByRole('combobox', { name: 'Person' }));
  const options = await screen.findAllByRole('option');
  expect(options.map((option) => option.textContent)).toEqual(['Ana']);
  fireEvent.click(options[0]);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Assign' }));
  await waitFor(() => expect(api.writes('/management/client-key-owners')[0]?.body).toEqual({ key_fingerprint: 'use-0', person_id: 'p-1' }));

  fireEvent.click(await screen.findByRole('button', { name: 'Remove the owner: Owned' }));
  fireEvent.click(within(await screen.findByRole('dialog', { name: 'Remove the owner of this key?' })).getByRole('button', { name: 'Remove the owner' }));
  await waitFor(() => expect(api.writes('/management/client-key-owners')[1]?.body).toEqual({ key_fingerprint: 'use-1', person_id: '' }));
});

it('offers no owner without people, and none to an Auditor', async () => {
  for (const [role, people] of [['admin', []], ['auditor', [person('p-1', 'Ana')]]] as const) {
    setRole(role);
    const api = installOmcApi();
    api.on('GET', '/management/api-keys', () => ({ keys: ownedKeys, total: 2 }));
    api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
    api.on('GET', '/management/people', () => ({ people }));
    const page = renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);
    await screen.findByText('Belongs to Ana');
    await waitFor(() => expect(api.requests.some((request) => request.path === '/management/people')).toBe(role === 'admin'));
    expect(screen.queryByRole('button', { name: /Assign to a person/ })).toBeNull();
    page.unmount();
  }
});
