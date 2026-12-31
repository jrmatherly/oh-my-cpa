import React from 'react';
import { useMutation, useQueryClient, type UseQueryResult } from '@tanstack/react-query';
import { Button } from '@/shared/components/ui/button';
import { Field } from '@/shared/components/ui/field';
import { Input } from '@/shared/components/ui/input';
import type { ColumnsType } from '@/shared/components/common/DataTable';
import { api, ApiError, describeError, type OwnKey } from '../../shared/api/client';
import { QUERY_KEYS } from '../../shared/api/queryKeys';
import { AppModal } from '../../shared/components/common/AppModal';
import { ConfirmAction } from '../../shared/components/common/ConfirmAction';
import { CopyButton } from '../../shared/components/common/CopyButton';
import { ResponsiveList } from '../../shared/components/common/ResponsiveList';
import { SectionHeading } from '../../shared/components/common/SectionHeading';
import { Tooltip } from '../../shared/components/common/Tooltip';
import { LoadFailure, Notice, useToast } from '../../shared/components/feedback';
import { PlusOutlined } from '../../shared/components/icons';
import { useT } from '../../shared/i18n';
import dayjs from '../../shared/utils/time';
import styles from './me.module.css';

const MAX_NAME_LENGTH = 64;
const PHONE_LAYOUT = { identity: 'name', actions: ['actions'] } as const;

/**
 * Asks for a name, then shows the key once. The key lives in the state of this dialog alone, so the
 * request is no mutation, whose reply the query client would keep. Mount it while a key is created.
 */
const CreateKeyModal: React.FC<{ onClose: () => void; onSettled: () => void }> = ({ onClose, onSettled }) => {
  const t = useT();
  const [name, setName] = React.useState('');
  const [secret, setSecret] = React.useState<string>();
  const [error, setError] = React.useState<string>();
  const [isCreating, setIsCreating] = React.useState(false);

  const create = async () => {
    if (!name.trim() || isCreating) return;
    setIsCreating(true);
    setError(undefined);
    try {
      setSecret((await api.createOwnKey(name.trim())).secret);
    } catch (cause) {
      // Only a refusal proves that no key was made. A lost reply or a failed undo can leave one.
      const isRefused = cause instanceof ApiError && cause.status >= 400 && cause.status < 500;
      setError(t(isRefused ? 'me.create_failed' : 'me.create_unknown', { err: describeError(cause) }));
    } finally {
      setIsCreating(false);
      onSettled();
    }
  };

  if (secret !== undefined) {
    return (
      // Only the button closes it: a stray key press would lose the key for good.
      <AppModal open size="small" title={t('me.key_created')} isDismissible={false} footer={<Button variant="primary" onClick={onClose}>{t('common.done')}</Button>}>
        <Notice tone="warning" description={t('me.copy_now')} />
        <div className={styles['secret']}>
          <code>{secret}</code>
          <CopyButton size="default" text={secret} label={t('me.copy_key')} />
        </div>
      </AppModal>
    );
  }
  return (
    <AppModal
      open
      size="small"
      title={t('me.create_key')}
      okText={t('me.create_key')}
      confirmLoading={isCreating}
      isDismissible={!isCreating}
      okButtonProps={{ disabled: !name.trim() }}
      cancelButtonProps={{ disabled: isCreating }}
      onOk={() => void create()}
      onCancel={onClose}
    >
      <Field label={t('me.col_name')} htmlFor="own-key-name" error={error}>
        <Input
          id="own-key-name"
          value={name}
          placeholder={t('me.key_name_placeholder')}
          maxLength={MAX_NAME_LENGTH}
          autoFocus
          onChange={(event) => setName(event.target.value)}
          onPressEnter={() => void create()}
        />
      </Field>
    </AppModal>
  );
};

/** The person's working keys. `requestsOf` is undefined until the usage of the window is known. */
export const OwnKeys: React.FC<{ query: UseQueryResult<{ keys: OwnKey[]; limit: number }>; requestsOf?: ReadonlyMap<string, number> }> = ({ query, requestsOf }) => {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [isCreateOpen, setIsCreateOpen] = React.useState(false);
  const refresh = () => queryClient.invalidateQueries({ queryKey: QUERY_KEYS.ownKeys });
  const revoke = useMutation({
    mutationFn: (id: string) => api.revokeOwnKey(id),
    onError: (error) => toast.error(t('me.revoke_failed', { err: describeError(error) })),
    onSettled: refresh,
  });
  const nameOf = (key: OwnKey) => key.name || key.mask;
  const isFull = query.data !== undefined && query.data.keys.length >= query.data.limit;

  const columns: ColumnsType<OwnKey> = [
    { key: 'name', title: t('me.col_name'), render: (_, key) => nameOf(key) },
    { key: 'mask', title: t('me.col_key'), render: (_, key) => <code className="font-mono">{key.mask}</code> },
    { key: 'since', title: t('me.col_since'), width: 170, render: (_, key) => <span className="tabular-nums">{dayjs(key.since_ms).format('YYYY-MM-DD HH:mm')}</span> },
    { key: 'requests', title: t('me.requests'), width: 120, align: 'right', render: (_, key) => <span className="tabular-nums">{requestsOf ? (requestsOf.get(key.id) ?? 0).toLocaleString('en') : '—'}</span> },
    {
      key: 'actions',
      title: t('common.actions'),
      width: 110,
      align: 'right',
      render: (_, key) => (
        <ConfirmAction
          title={t('me.revoke_title', { name: nameOf(key) })}
          description={t('me.revoke_desc')}
          confirmLabel={t('me.revoke')}
          isDanger
          disabled={revoke.isPending}
          onConfirm={() => revoke.mutateAsync(key.id).catch(() => undefined)}
        >
          <Button variant="ghost" size="sm" disabled={revoke.isPending} aria-label={`${t('me.revoke')}: ${nameOf(key)}`}>{t('me.revoke')}</Button>
        </ConfirmAction>
      ),
    },
  ];

  return (
    <section className={styles['section']} aria-labelledby="own-keys-title">
      <SectionHeading
        id="own-keys-title"
        level="section"
        as="h2"
        title={t('me.keys')}
        count={query.data?.keys.length}
        extra={(
          <Tooltip title={isFull ? t('me.key_limit', { n: query.data.limit }) : undefined}>
            <Button variant="primary" icon={<PlusOutlined />} disabled={!query.data || isFull} focusableWhenDisabled={isFull} onClick={() => setIsCreateOpen(true)}>{t('me.create_key')}</Button>
          </Tooltip>
        )}
      />
      {query.isError && <LoadFailure tone={query.data ? 'warning' : 'error'} title={t('me.keys_failed')} error={query.error} onRetry={() => void query.refetch()} />}
      <ResponsiveList<OwnKey>
        columns={columns}
        dataSource={query.data?.keys ?? []}
        rowKey="id"
        isLoading={query.isPending}
        isBlocked={query.isError && !query.data}
        emptyText={t('me.keys_empty')}
        phone={PHONE_LAYOUT}
      />
      {isCreateOpen && <CreateKeyModal onClose={() => setIsCreateOpen(false)} onSettled={() => void refresh()} />}
    </section>
  );
};
