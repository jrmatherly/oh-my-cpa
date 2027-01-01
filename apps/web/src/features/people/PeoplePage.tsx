import React from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnsType } from '@/shared/components/common/DataTable';
import { api, describeError, type Person } from '../../shared/api/client';
import { ROLE_LABELS, useCan } from '../../shared/access/role';
import { useT } from '../../shared/i18n';
import { ConfirmAction } from '../../shared/components/common/ConfirmAction';
import { Button } from '@/shared/components/ui/button';
import { DeleteOutlined, LinkOutlined, PlayCircleOutlined, StopOutlined } from '../../shared/components/icons';
import { PageHeader } from '../../shared/components/common/PageHeader';
import { ResponsiveList } from '../../shared/components/common/ResponsiveList';
import { StatusLabel } from '../../shared/components/common/StatusLabel';
import { ToolButton } from '../../shared/components/common/ToolButton';
import { LoadFailure, useToast } from '../../shared/components/feedback';
import { useTimeZone } from '../../shared/utils/TimeZoneProvider';
import dayjs from '../../shared/utils/time';
import { useVisibleNow } from '../../shared/hooks/useVisibleNow';
import { QUERY_KEYS } from '../../shared/api/queryKeys';
import { ConfirmMove, LinkGatewayModal } from './LinkGatewayModal';
import { hasAccess, keyNames, keyWarningOf } from './personKeys';

const PHONE_LAYOUT = { identity: 'name', actions: ['actions'] } as const;

/** Everybody who signed in with a company account. Their role comes from the provider at each sign-in. */
export const PeoplePage: React.FC = () => {
  useTimeZone();
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const canAdminister = useCan('administer');
  const query = useQuery({ queryKey: QUERY_KEYS.people, queryFn: api.getPeople, staleTime: 10_000, meta: { silent: true } });
  const people = query.data?.people;
  const hasGateway = Boolean(query.data?.has_gateway);
  const [linking, setLinking] = React.useState<Person>();
  const refresh = () => Promise.all([
    queryClient.invalidateQueries({ queryKey: QUERY_KEYS.people }),
    queryClient.invalidateQueries({ queryKey: QUERY_KEYS.clientKeysPrefix }),
  ]);
  const change = useMutation({
    mutationFn: (send: () => Promise<unknown>) => send(),
    onError: (error) => toast.error(t('people.change_failed', { err: describeError(error) })),
    onSettled: refresh,
  });

  const nameOf = (person: Person) => person.name || person.email || person.id;
  const nameOfID = (id: string) => {
    const person = people?.find((candidate) => candidate.id === id);
    return person ? nameOf(person) : id;
  };
  const isBlocked = query.isError && !query.data;
  const nowMS = useVisibleNow();
  const confirmChange = (send: () => Promise<unknown>) => change.mutateAsync(send).catch(() => undefined);

  /** What a confirmation adds about the keys that end with it. */
  const keysEnding = (person: Person, unread = t('people.keys_unread')) => {
    if (person.keys === null) return unread;
    return person.keys.length > 0 ? t('people.keys_stop', { names: keyNames(person.keys) }) : undefined;
  };
  const paragraphs = (...texts: (string | undefined)[]) => texts.map((text) => text && <p key={text}>{text}</p>);
  const isOnGateway = (person: Person) => hasGateway && person.gateway_identities > 0;
  const gatewayContinues = (person: Person) => (isOnGateway(person) ? t('people.gateway_continues') : undefined);

  const emailCell = (person: Person) => {
    const email = <span className="inline-block min-w-[170px] [overflow-wrap:anywhere]">{person.email || '—'}</span>;
    const ownerID = person.gateway_email_owner_id;
    // Nobody can move an identity to somebody without access.
    if (!hasGateway || !ownerID || !hasAccess(person)) return email;
    return (
      <div className="flex flex-wrap items-center gap-2">
        {email}
        <StatusLabel tone="warn">{t('people.email_owned', { name: nameOfID(ownerID) })}</StatusLabel>
        {canAdminister && (
          <ConfirmMove
            name={nameOf(person)}
            ownerName={nameOfID(ownerID)}
            identity={person.email ?? ''}
            disabled={change.isPending}
            onConfirm={() => confirmChange(() => api.linkGatewayIdentity(person.id, person.email ?? '', true))}
          >
            <Button variant="ghost" size="sm" disabled={change.isPending} aria-label={`${t('people.move')}: ${nameOf(person)}`}>{t('people.move')}</Button>
          </ConfirmMove>
        )}
      </div>
    );
  };

  const keysCell = (person: Person) => {
    const warning = keyWarningOf(person, nowMS);
    if (!warning) return person.keys === null ? '—' : <span className="tabular-nums">{person.keys.length}</span>;
    const text = warning.kind === 'unread' ? t('people.keys_may_work')
      : warning.kind === 'working' ? t('people.keys_still_work', { n: warning.count })
        : t('people.no_sign_in_days', { n: warning.days });
    return (
      <div className="flex flex-wrap items-center gap-2">
        <StatusLabel tone="warn">{text}</StatusLabel>
        {canAdminister && (
          <ConfirmAction
            title={t('people.revoke_title', { name: nameOf(person) })}
            description={keysEnding(person)}
            confirmLabel={t('people.revoke_keys')}
            isDanger
            disabled={change.isPending}
            onConfirm={() => confirmChange(() => api.revokePersonKeys(person.id))}
          >
            <Button variant="ghost" size="sm" disabled={change.isPending} aria-label={`${t('people.revoke_keys')}: ${nameOf(person)}`}>{t('people.revoke_keys')}</Button>
          </ConfirmAction>
        )}
      </div>
    );
  };

  const gatewayColumns: ColumnsType<Person> = [
    { key: 'gateway', title: <span className="whitespace-normal">{t('people.col_gateway')}</span>, width: 110, render: (_, person) => <span className="tabular-nums">{person.gateway_identities}</span> },
  ];
  const columns: ColumnsType<Person> = [
    { key: 'name', title: t('people.col_name'), render: (_, person) => nameOf(person) },
    { key: 'email', title: t('people.col_email'), render: (_, person) => emailCell(person) },
    { key: 'role', title: t('people.col_role'), width: 120, render: (_, person) => (person.role ? t(ROLE_LABELS[person.role]) : t('people.no_role')) },
    {
      key: 'last_sign_in',
      title: t('people.col_last_sign_in'),
      width: 170,
      render: (_, person) => <span className="tabular-nums">{dayjs(person.last_sign_in_ms).format('YYYY-MM-DD HH:mm')}</span>,
    },
    {
      key: 'state',
      title: t('people.col_state'),
      width: 120,
      render: (_, person) => (
        <StatusLabel tone={person.is_disabled ? 'warn' : 'success'}>{t(person.is_disabled ? 'people.disabled' : 'people.active')}</StatusLabel>
      ),
    },
    { key: 'keys', title: t('people.col_keys'), width: 260, render: (_, person) => keysCell(person) },
    ...(hasGateway ? gatewayColumns : []),
  ];
  const actionColumns: ColumnsType<Person> = [
    {
      key: 'actions',
      title: t('common.actions'),
      width: 132,
      align: 'right',
      render: (_, person) => (
        <div className="row-actions">
          {hasGateway && hasAccess(person) && (
            <ToolButton
              variant="ghost"
              size="sm"
              icon={<LinkOutlined />}
              label={`${t('people.link')}: ${nameOf(person)}`}
              tooltip={t('people.link')}
              disabled={change.isPending}
              onClick={() => setLinking(person)}
            />
          )}
          {person.is_disabled ? (
            <ToolButton
              variant="ghost"
              size="sm"
              icon={<PlayCircleOutlined />}
              label={`${t('people.enable')}: ${nameOf(person)}`}
              tooltip={t('people.enable')}
              disabled={change.isPending}
              onClick={() => change.mutate(() => api.setPersonDisabled(person.id, false))}
            />
          ) : (
            <ConfirmAction
              title={t('people.disable_title', { name: nameOf(person) })}
              description={paragraphs(t('people.disable_desc'), keysEnding(person), gatewayContinues(person))}
              confirmLabel={t('people.disable')}
              isDanger
              disabled={change.isPending}
              onConfirm={() => confirmChange(() => api.setPersonDisabled(person.id, true))}
            >
              <ToolButton variant="ghost" size="sm" icon={<StopOutlined />} disabled={change.isPending} label={`${t('people.disable')}: ${nameOf(person)}`} tooltip={t('people.disable')} />
            </ConfirmAction>
          )}
          <ConfirmAction
            title={t('people.delete_title', { name: nameOf(person) })}
            description={paragraphs(
              t('people.delete_desc'), keysEnding(person, t('people.keys_unread_delete')),
              gatewayContinues(person), isOnGateway(person) ? t('people.gateway_reused') : undefined,
            )}
            confirmLabel={t('common.delete')}
            isDanger
            disabled={change.isPending}
            onConfirm={() => confirmChange(() => api.deletePerson(person.id))}
          >
            <ToolButton variant="ghost" size="sm" danger icon={<DeleteOutlined />} disabled={change.isPending} label={`${t('common.delete')}: ${nameOf(person)}`} tooltip={t('common.delete')} />
          </ConfirmAction>
        </div>
      ),
    },
  ];

  return (
    <div className="terminal-page" data-testid="people-page">
      <PageHeader title={t('nav.people')} />
      {query.isError && <LoadFailure title={t('people.load_failed')} error={query.error} onRetry={() => void query.refetch()} />}
      <ResponsiveList<Person>
        columns={canAdminister ? [...columns, ...actionColumns] : columns}
        dataSource={people ?? []}
        rowKey="id"
        isLoading={query.isPending}
        isBlocked={isBlocked}
        emptyText={t('people.empty')}
        pageSize={50}
        phone={PHONE_LAYOUT}
      />
      {linking && (
        <LinkGatewayModal
          name={nameOf(linking)}
          nameOfID={nameOfID}
          onLink={(identity, isMove) => api.linkGatewayIdentity(linking.id, identity, isMove).finally(() => void refresh())}
          onClose={() => setLinking(undefined)}
        />
      )}
    </div>
  );
};
