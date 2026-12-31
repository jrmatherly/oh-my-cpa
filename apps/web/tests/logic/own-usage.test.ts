import { expect, test } from 'vitest';
import type { OwnUsage, OwnUsageNumbers } from '../../src/shared/api/client.ts';
import { ownIntervals, ownParts } from '../../src/features/me/ownUsageSeries.ts';

const numbers = (overrides: Partial<OwnUsageNumbers> = {}): OwnUsageNumbers => ({
  requests: 5, failed: 2, input_tokens: 100, cached_tokens: 30, output_tokens: 7, total_tokens: 107, cost_usd: 0.5, unpriced_requests: 0, ...overrides,
});
const usage = (from: number, to: number, starts: number[]): OwnUsage => ({
  window: { preset: '24h', from, to }, bucket_ms: 10, totals: numbers(), models: [], keys: [],
  buckets: starts.map((start_ms) => ({ start_ms, ...numbers() })),
});

test('an interval without requests is drawn as nothing instead of being left out', () => {
  // The window starts inside its first interval, as "the last 24 hours" does.
  const intervals = ownIntervals(usage(23, 55, [20, 40]));
  expect(intervals.map((interval) => [interval.start_ms, interval.requests])).toEqual([[20, 5], [30, 0], [40, 5], [50, 0]]);
  expect(ownIntervals(usage(23, 55, [])).every((interval) => interval.total_tokens === 0)).toBe(true);
});

test('the input is split into what came from the cache and what is new', () => {
  const parts = (metric: Parameters<typeof ownParts>[0]) => Object.fromEntries(ownParts(metric, numbers()).map((part) => [part.id, part.value]));
  expect(parts('tokens')).toEqual({ cached: 30, input: 70, output: 7 });
  expect(parts('requests')).toEqual({ succeeded: 3, failed: 2 });
  expect(parts('cost')).toEqual({ cost: 0.5 });
  expect(ownParts('cost', numbers({ cost_usd: 0, unpriced_requests: 5 }))).toEqual([{ id: 'cost', value: null }]);
  expect(ownParts('cost', numbers({ cost_usd: 0, requests: 0, failed: 0 }))).toEqual([{ id: 'cost', value: 0 }]);
});
