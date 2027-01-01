import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ReceiptShowcase from '../src/features/dashboard/components/receipt/ReceiptShowcase';
import * as receiptImages from '../src/features/dashboard/components/receipt/receiptImage';
import * as exportImages from '../src/features/usage/components/requestExportImage';
import { ThemeProvider } from '../src/shared/theme/ThemeContext';
import type { DashboardResponse } from '../src/shared/types/dashboard';
import type { InsightsCubeResponse, InsightsKey } from '../src/shared/types/insights';
import { installOmcApi, type OmcApi } from './support/omcApi';
import { preferReducedMotionForTest, renderWithOmc } from './support/render';

const COLUMNS = [
  'bucket', 'key', 'call_point', 'model', 'provider', 'credential', 'requests', 'failures', 'input_tokens', 'output_tokens',
  'reasoning_tokens', 'total_tokens', 'latency_sum_ms', 'ttft_sum_ms', 'ttft_count', 'cost_nanos', 'priced_requests', 'costed_requests',
];

const DASHBOARD: DashboardResponse = {
  window: { preset: '24h', from: 0, to: 86_399_999, minutes: 1440, bucket_ms: 3_600_000, complete: true, open_end: true },
  requests: { total: 3, success: 3, failed: 0, success_rate: 100, series: [] },
  tokens: { total: 30, input: 20, output: 10, reasoning: 0, cached: 0, cache_read: 0, cache_creation: 0, series: [] },
  metrics: { rpm: 1, tpm: 1, cache_rate: 0, cost: 3, cost_source: 'estimated', cost_note: '', avg_latency_ms: null, avg_ttft_ms: null },
  coverage: { rollup_requests: 3, detail_requests: 0, pending_inbox: 0, has_usage: true },
  partial_errors: [],
};

const KEY: InsightsKey = { id: 'hmac:key', alias: 'Build server', mask: 'sk-b••••0001', is_client_key: true };
const PERSON: InsightsKey = { id: 'hmac:jane', alias: 'Jane Doe', mask: 'plugin••••••••1a2b', is_client_key: true, is_person: true };

const cubeOf = (keys: InsightsKey[]): InsightsCubeResponse => ({
  window: { preset: '24h', from: 0, to: 86_399_999, open_end: true, bucket: 'day', timezone: 'UTC', widened: false },
  compare_window: null,
  bucket_starts: [0],
  dims: { keys, call_points: ['m'], models: ['m'], providers: ['p'], credentials: [{ auth_index: 'c', auth_type: 'oauth' }] },
  columns: COLUMNS,
  rows: keys.map((_key, index) => [0, index, 0, 0, 0, 0, 1, 0, 10, 5, 0, 15, 0, 0, 0, 1_000_000_000, 1, 1]),
  previous_rows: [],
  coverage: { fact_requests: 2, detail_requests: 0 },
});

let api: OmcApi;

beforeEach(() => {
  preferReducedMotionForTest();
  api = installOmcApi();
  api.on('GET', '/management/dashboard', () => DASHBOARD);
  api.on('GET', '/custom-icons', () => ({ icons: [] }));
});
afterEach(() => { vi.restoreAllMocks(); });

const open = (keys: InsightsKey[]) => {
  api.on('GET', '/management/insights/cube', () => cubeOf(keys));
  return renderWithOmc(<ThemeProvider><ReceiptShowcase range={{ preset: '24h' }} onClose={() => undefined} /></ThemeProvider>);
};
const paper = () => screen.getByRole('dialog').querySelector('.omc-receipt')!.textContent!;
const peopleSwitch = () => screen.queryByRole('switch', { name: 'Show people’s names' });

it('has no switch when nobody is named', async () => {
  open([KEY]);
  await waitFor(() => expect(paper()).toContain('Build server'));
  expect(peopleSwitch()).toBeNull();
});

it('names a person only while the switch is on, and every opening starts with it off', async () => {
  const { unmount } = open([KEY, PERSON]);
  await waitFor(() => expect(paper()).toContain('plugin••••••••1a2b'));
  expect(paper()).toContain('Build server');
  expect(paper()).not.toContain('Jane Doe');
  expect(peopleSwitch()!.getAttribute('aria-checked')).toBe('false');

  fireEvent.click(peopleSwitch()!);
  expect(paper()).toContain('Jane Doe');
  unmount();

  open([KEY, PERSON]);
  await waitFor(() => expect(paper()).toContain('plugin••••••••1a2b'));
  expect(paper()).not.toContain('Jane Doe');
  expect(peopleSwitch()!.getAttribute('aria-checked')).toBe('false');
});

it('copies and exports what the paper shows', async () => {
  const drawn: string[] = [];
  vi.spyOn(receiptImages, 'receiptImage').mockImplementation(async (element) => { drawn.push(element.textContent!); return new Blob(); });
  vi.spyOn(exportImages, 'canCopyImage').mockReturnValue(true);
  vi.spyOn(exportImages, 'copyImage').mockResolvedValue();
  vi.spyOn(exportImages, 'downloadBlob').mockImplementation(() => undefined);
  open([PERSON]);
  const press = async (testId: string) => {
    const button = screen.getByTestId(testId) as HTMLButtonElement;
    await waitFor(() => expect(button.disabled).toBe(false));
    const count = drawn.length;
    fireEvent.click(button);
    await waitFor(() => expect(drawn).toHaveLength(count + 1));
    await waitFor(() => expect(button.disabled).toBe(false));
  };
  await waitFor(() => expect(paper()).toContain('plugin••••••••1a2b'));
  await press('receipt-copy');
  await press('receipt-download');
  fireEvent.click(peopleSwitch()!);
  await press('receipt-copy');
  await press('receipt-download');
  expect(drawn.map((text) => text.includes('Jane Doe'))).toEqual([false, false, true, true]);
  expect(within(screen.getByRole('toolbar')).getByRole('switch')).toBe(peopleSwitch());
});
