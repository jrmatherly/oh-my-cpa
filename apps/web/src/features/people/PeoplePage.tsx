import React from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnsType } from '@/shared/components/common/DataTable';
import { api, describeError, type Person } from '../../shared/api/client';
import { ROLE_LABELS, useCan } from '../../shared/access/role';
import { useT } from '../../shared/i18n';
import { ConfirmAction } from '../../shared/components/common/ConfirmAction';
import { DeleteOutlined, PlayCircleOutlined, StopOutlined } from '../../shared/components/icons';
import { PageHeader } from '../../shared/components/common/PageHeader';
import { ResponsiveList } from '../../shared/components/common/ResponsiveList';
import { StatusLabel } from '../../shared/components/common/StatusLabel';
import { ToolButton } from '../../shared/components/common/ToolButton';
import { LoadFailure, useToast } from '../../shared/components/feedback';
import { useTimeZone } from '../../shared/utils/TimeZoneProvider';
import dayjs from '../../shared/utils/time';

const PEOPLE_QUERY_KEY = ['people'] as const;

const PHONE_LAYOUT = { identity: 'name', actions: ['actions'] } as const;

/** Everybody who signed in with a company account. Their role comes from the provider at each sign-in. */
export const PeoplePage: React.FC = () => {
  useTimeZone();
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const canAdminister = useCan('administer');
  const query = useQuery({ queryKey: PEOPLE_QUERY_KEY, queryFn: api.getPeople, staleTime: 10_000, meta: { silent: true } });
  const change = useMutation({
    mutationFn: ({ person, isDisabled }: { person: Person; isDisabled?: boolean }): Promise<unknown> => (
      isDisabled === undefined ? api.deletePerson(person.id) : api.setPersonDisabled(person.id, isDisabled)
    ),
    onError: (error) => toast.error(t('people.change_failed', { err: describeError(error) })),
    onSettled: () => queryClient.invalidateQueries({ queryKey: PEOPLE_QUERY_KEY }),
  });

  const nameOf = (person: Person) => person.name || person.email || person.id;
  const isBlocked = query.isError && !query.data;

  const columns: ColumnsType<Person> = [
    { key: 'name', title: t('people.col_name'), render: (_, person) => nameOf(person) },
    { key: 'email', title: t('people.col_email'), render: (_, person) => person.email || '—' },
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
  ];
  const actionColumns: ColumnsType<Person> = [
    {
      key: 'actions',
      title: t('common.actions'),
      width: 96,
      align: 'right',
      render: (_, person) => (
        <div className="row-actions">
          {person.is_disabled ? (
            <ToolButton
              variant="ghost"
              size="sm"
              icon={<PlayCircleOutlined />}
              label={`${t('people.enable')}: ${nameOf(person)}`}
              tooltip={t('people.enable')}
              disabled={change.isPending}
              onClick={() => change.mutate({ person, isDisabled: false })}
            />
          ) : (
            <ConfirmAction
              title={t('people.disable_title', { name: nameOf(person) })}
              description={t('people.disable_desc')}
              confirmLabel={t('people.disable')}
              isDanger
              disabled={change.isPending}
              onConfirm={() => change.mutateAsync({ person, isDisabled: true }).catch(() => undefined)}
            >
              <ToolButton variant="ghost" size="sm" icon={<StopOutlined />} disabled={change.isPending} label={`${t('people.disable')}: ${nameOf(person)}`} tooltip={t('people.disable')} />
            </ConfirmAction>
          )}
          <ConfirmAction
            title={t('people.delete_title', { name: nameOf(person) })}
            description={t('people.delete_desc')}
            confirmLabel={t('common.delete')}
            isDanger
            disabled={change.isPending}
            onConfirm={() => change.mutateAsync({ person }).catch(() => undefined)}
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
        dataSource={query.data ?? []}
        rowKey="id"
        isLoading={query.isPending}
        isBlocked={isBlocked}
        emptyText={t('people.empty')}
        pageSize={50}
        phone={PHONE_LAYOUT}
      />
    </div>
  );
};
