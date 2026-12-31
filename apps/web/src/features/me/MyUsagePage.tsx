import React from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Button } from '@/shared/components/ui/button';
import { Segmented } from '@/shared/components/ui/segmented';
import type { ColumnsType } from '@/shared/components/common/DataTable';
import { api, type OwnRequest, type OwnUsage, type OwnUsagePreset } from '../../shared/api/client';
import { QUERY_KEYS } from '../../shared/api/queryKeys';
import { StackedColumns, type StackedSeries } from '../../shared/charts/StackedColumns';
import { evenTickIndices } from '../../shared/charts/stackedColumnsLayout';
import { PageHeader } from '../../shared/components/common/PageHeader';
import { ResponsiveList } from '../../shared/components/common/ResponsiveList';
import { RollingNumber } from '../../shared/components/common/RollingNumber';
import { SectionHeading } from '../../shared/components/common/SectionHeading';
import { StatTiles } from '../../shared/components/common/StatTiles';
import { StatusLabel } from '../../shared/components/common/StatusLabel';
import { LoadFailure } from '../../shared/components/feedback';
import { useT, type MessageKey } from '../../shared/i18n';
import { useTheme } from '../../shared/theme/ThemeContext';
import { useDisplayCurrency } from '../../shared/types/CurrencyDisplayContext';
import { currencyReadout, formatCurrency } from '../../shared/types/currencyDisplay';
import { formatLatency } from '../../shared/types/insightsFormat';
import { formatTokens, formatTokensFull, resolveTokenFlowReadout } from '../../shared/types/tokenDisplay';
import { useTokenDisplayStyle } from '../../shared/types/tokenDisplayContext';
import { useTimeZone } from '../../shared/utils/TimeZoneProvider';
import dayjs from '../../shared/utils/time';
import { OwnKeys } from './OwnKeys';
import { ownIntervals, ownParts, pricedCost, type OwnMetric } from './ownUsageSeries';
import styles from './me.module.css';

/** The page has no live updates, so that hundreds of people take no live connection. */
const POLL_MS = 60_000;
const PRESETS: readonly { value: OwnUsagePreset; label: MessageKey }[] = [
  { value: '24h', label: 'me.window_24h' },
  { value: '7d', label: 'me.window_7d' },
  { value: '30d', label: 'me.window_30d' },
];
const PART_LABELS: Readonly<Record<string, MessageKey>> = {
  cached: 'me.part_cached',
  input: 'me.part_input',
  output: 'me.part_output',
  succeeded: 'me.part_succeeded',
  failed: 'me.part_failed',
  cost: 'me.cost',
};
const METRIC_LABELS: Readonly<Record<OwnMetric, MessageKey>> = { tokens: 'me.tokens', requests: 'me.requests', cost: 'me.cost' };

type ModelUsage = OwnUsage['models'][number];
/** A request ID can repeat, so a row is named by its place. */
type RequestRow = OwnRequest & { row: number };

/** The signed-in person's own usage, keys and requests. */
export const MyUsagePage: React.FC = () => {
  const zone = useTimeZone();
  const t = useT();
  const { theme } = useTheme();
  const { style } = useTokenDisplayStyle();
  const { currency } = useDisplayCurrency();
  const [preset, setPreset] = React.useState<OwnUsagePreset>('7d');
  const [metric, setMetric] = React.useState<OwnMetric>('tokens');

  const usage = useQuery({
    queryKey: QUERY_KEYS.ownUsage(preset),
    queryFn: ({ signal }) => api.getOwnUsage(preset, signal),
    refetchInterval: POLL_MS,
    meta: { silent: true },
  });
  const requests = useInfiniteQuery({
    queryKey: QUERY_KEYS.ownRequests(preset),
    queryFn: ({ pageParam, signal }) => api.getOwnRequests(preset, pageParam, signal),
    initialPageParam: '',
    getNextPageParam: (page) => (page.has_more ? page.next_cursor : undefined),
    refetchInterval: POLL_MS,
    meta: { silent: true },
  });

  // `OwnKeys` keeps this one fresh. It names the requests of a key that has only a mask.
  const keys = useQuery({ queryKey: QUERY_KEYS.ownKeys, queryFn: ({ signal }) => api.getOwnKeys(signal), meta: { silent: true } });
  const maskOf = new Map(keys.data?.keys.map((key) => [key.id, key.mask]));

  const totals = usage.data?.totals;
  const requestsOf = React.useMemo(() => usage.data && new Map(usage.data.keys.map((key) => [key.id, key.requests])), [usage.data]);
  const intervals = React.useMemo(() => (usage.data ? ownIntervals(usage.data) : []), [usage.data]);
  const rows = React.useMemo<RequestRow[]>(
    () => (requests.data?.pages ?? []).flatMap((page) => page.items).map((item, row) => ({ ...item, row })),
    [requests.data],
  );

  const formatFigure = (value: number | null) => (metric === 'cost' ? formatCurrency(value, currency) : formatTokens(value ?? 0, metric === 'tokens' ? style : 'full'));
  const colorOf = (id: string, index: number) => (id === 'failed' ? theme.palette.danger : theme.palette.series[index] ?? theme.palette.accent);
  const parts = intervals.map((interval) => ownParts(metric, interval));
  const series: StackedSeries[] = (parts[0] ?? []).map(({ id }, index) => ({ id, key: id, color: colorOf(id, index) }));

  const number = (value: number) => <span className="tabular-nums" data-tip={formatTokensFull(value)}>{formatTokens(value, style)}</span>;
  const count = (value: number) => <span className="tabular-nums">{formatTokensFull(value)}</span>;
  const cost = (value: number | null) => <span className="tabular-nums">{formatCurrency(value, currency)}</span>;

  const modelColumns: ColumnsType<ModelUsage> = [
    { key: 'model', title: t('me.col_model'), render: (_, model) => <span className="font-mono">{model.model}</span> },
    { key: 'requests', title: t('me.requests'), width: 110, align: 'right', render: (_, model) => count(model.requests) },
    { key: 'failed', title: t('me.part_failed'), width: 90, align: 'right', render: (_, model) => count(model.failed) },
    { key: 'input', title: t('me.col_input'), width: 110, align: 'right', render: (_, model) => number(model.input_tokens) },
    { key: 'output', title: t('me.col_output'), width: 110, align: 'right', render: (_, model) => number(model.output_tokens) },
    { key: 'cost', title: t('me.cost'), width: 130, align: 'right', render: (_, model) => cost(pricedCost(model)) },
  ];
  const requestColumns: ColumnsType<RequestRow> = [
    { key: 'time', title: t('me.col_time'), width: 150, render: (_, item) => <span className="tabular-nums">{dayjs(item.timestamp_ms).format('MM-DD HH:mm:ss')}</span> },
    { key: 'model', title: t('me.col_model'), render: (_, item) => <span className="font-mono">{item.model}</span> },
    {
      key: 'result',
      title: t('me.col_result'),
      width: 130,
      render: (_, item) => (
        <StatusLabel tone={item.failed ? 'danger' : 'success'}>
          {!item.failed ? t('me.succeeded') : item.fail_status_code > 0 ? t('me.failed_status', { status: item.fail_status_code }) : t('me.failed')}
        </StatusLabel>
      ),
    },
    { key: 'key', title: t('me.col_key'), width: 140, render: (_, item) => item.key_name || maskOf.get(item.key_id) || '—' },
    { key: 'input', title: t('me.col_input'), width: 100, align: 'right', render: (_, item) => number(item.input_tokens) },
    { key: 'output', title: t('me.col_output'), width: 100, align: 'right', render: (_, item) => number(item.output_tokens) },
    { key: 'cost', title: t('me.cost'), width: 130, align: 'right', render: (_, item) => cost(item.cost_usd) },
    { key: 'duration', title: t('me.col_duration'), width: 100, align: 'right', render: (_, item) => <span className="tabular-nums">{formatLatency(item.latency_ms)}</span> },
  ];

  return (
    <div className="terminal-page" data-testid="my-usage-page" data-time-zone={zone}>
      <PageHeader
        title={t('nav.my_usage')}
        actions={(
          <Segmented<OwnUsagePreset>
            aria-label={t('me.window')}
            value={preset}
            onChange={setPreset}
            options={PRESETS.map(({ value, label }) => ({ value, label: t(label) }))}
          />
        )}
      />
      {usage.isError && <LoadFailure title={t('me.usage_failed')} error={usage.error} onRetry={() => void usage.refetch()} />}
      <StatTiles<OwnMetric>
        ariaLabel={t('me.metric')}
        phoneLayout="grid"
        selected={metric}
        onSelect={setMetric}
        tiles={[
          { key: 'tokens', label: t('me.tokens'), value: totals && <span data-tip={formatTokensFull(totals.total_tokens)}><RollingNumber readout={resolveTokenFlowReadout(totals.total_tokens, style)} /></span>, foot: null },
          { key: 'requests', label: t('me.requests'), value: totals?.requests, foot: totals && totals.failed > 0 ? t('me.failed_count', { n: totals.failed }) : null },
          {
            key: 'cost',
            label: t('me.cost'),
            hint: t('me.cost_hint'),
            value: totals && <RollingNumber readout={currencyReadout(pricedCost(totals), currency)} />,
            foot: totals && totals.unpriced_requests > 0 ? t('me.unpriced_count', { n: totals.unpriced_requests }) : null,
          },
        ]}
      />
      <div className={styles['chart']}>
        <StackedColumns
          label={t('me.chart_label', { metric: t(METRIC_LABELS[metric]) })}
          height={220}
          series={series}
          values={parts.map((column) => column.map((part) => part.value))}
          tickIndices={evenTickIndices(intervals.length, 6)}
          tickLabel={(index) => dayjs(intervals[index]?.start_ms).format(preset === '24h' ? 'HH:mm' : 'MM-DD')}
          formatValue={formatFigure}
          readout={(index) => {
            const interval = intervals[index];
            if (!interval) return null;
            const drawn = parts[index].map((part, place) => ({ key: part.id, name: t(PART_LABELS[part.id]), color: colorOf(part.id, place), value: formatFigure(part.value) }));
            const sum = metric === 'tokens' ? interval.total_tokens : interval.requests;
            return {
              heading: dayjs(interval.start_ms).format('MM-DD HH:mm'),
              rows: metric === 'cost' ? drawn : [...drawn, { key: 'total', name: t('me.total'), value: formatFigure(sum), isTotal: true }],
            };
          }}
        />
      </div>

      <section className={styles['section']} aria-labelledby="own-models-title">
        <SectionHeading id="own-models-title" level="section" as="h2" title={t('me.models')} />
        <ResponsiveList<ModelUsage>
          columns={modelColumns}
          dataSource={usage.data?.models ?? []}
          rowKey="model"
          isLoading={usage.isPending}
          isBlocked={usage.isError && !usage.data}
          emptyText={t('me.models_empty')}
          pageSize={10}
          pageResetKey={preset}
          phone={{ identity: 'model' }}
        />
      </section>

      <OwnKeys requestsOf={requestsOf} pollMS={POLL_MS} />

      <section className={styles['section']} aria-labelledby="own-requests-title">
        <SectionHeading id="own-requests-title" level="section" as="h2" title={t('me.requests')} />
        {requests.isError && !requests.isFetchNextPageError && <LoadFailure title={t('me.requests_failed')} error={requests.error} onRetry={() => void requests.refetch()} />}
        <ResponsiveList<RequestRow>
          columns={requestColumns}
          dataSource={rows}
          rowKey={(item) => item.row}
          isLoading={requests.isPending}
          isBlocked={requests.isError && !requests.data}
          emptyText={t('me.requests_empty')}
          phone={{ identity: 'model' }}
        />
        {/* Reads the list from its start, because a cursor that no longer counts would fail again. */}
        {requests.isFetchNextPageError && <LoadFailure title={t('me.more_failed')} error={requests.error} onRetry={() => void requests.refetch()} />}
        {requests.hasNextPage && !requests.isFetchNextPageError && (
          <div className={styles['more']}>
            <Button loading={requests.isFetchingNextPage} onClick={() => void requests.fetchNextPage()}>{t('me.load_more')}</Button>
          </div>
        )}
      </section>
    </div>
  );
};
