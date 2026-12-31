import type { OwnUsage, OwnUsageNumbers } from '../../shared/api/client';

export type OwnMetric = 'tokens' | 'requests' | 'cost';

const NOTHING: OwnUsageNumbers = {
  requests: 0, failed: 0, input_tokens: 0, output_tokens: 0, cached_tokens: 0, total_tokens: 0, cost_usd: 0, unpriced_requests: 0,
};

/** Every interval of the window, because the server names only those with requests. */
export function ownIntervals(usage: OwnUsage): OwnUsage['buckets'] {
  const { bucket_ms: width, window } = usage;
  if (width <= 0) return usage.buckets;
  const known = new Map(usage.buckets.map((bucket) => [bucket.start_ms, bucket]));
  const intervals: OwnUsage['buckets'] = [];
  for (let start = Math.floor(window.from / width) * width; start <= window.to; start += width) {
    intervals.push(known.get(start) ?? { ...NOTHING, start_ms: start });
  }
  return intervals;
}

/** The cost, or null when no request has a price: a sum of zero would read as free. */
export function pricedCost(numbers: OwnUsageNumbers): number | null {
  return numbers.requests > 0 && numbers.unpriced_requests === numbers.requests ? null : numbers.cost_usd;
}

/** What a metric stacks, foot first. The input of a request includes what came from the cache. */
export function ownParts(metric: OwnMetric, numbers: OwnUsageNumbers): readonly { id: string; value: number | null }[] {
  switch (metric) {
    case 'tokens':
      return [
        { id: 'cached', value: numbers.cached_tokens },
        { id: 'input', value: Math.max(0, numbers.input_tokens - numbers.cached_tokens) },
        { id: 'output', value: numbers.output_tokens },
      ];
    case 'requests':
      return [
        { id: 'succeeded', value: numbers.requests - numbers.failed },
        { id: 'failed', value: numbers.failed },
      ];
    case 'cost':
      return [{ id: 'cost', value: pricedCost(numbers) }];
  }
}
