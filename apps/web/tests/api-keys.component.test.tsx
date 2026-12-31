import { fireEvent, screen, waitFor } from '@testing-library/react';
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
  api.on('GET', '/management/api-keys', () => json({ error: 'CPA is down' }, 502));
  api.on('GET', /^\/management\/client-key-usage/, () => ({ usage: [] }));
  renderWithOmc(<MemoryRouter><ApiKeysPage /></MemoryRouter>);
  await screen.findByText('Failed to load configuration baseline');
  expect(screen.queryByText(OPEN_GATEWAY)).toBeNull();
});
