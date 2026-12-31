import React from 'react';
import { useMutation } from '@tanstack/react-query';
import { Outlet, useMatches } from 'react-router-dom';
import { usePersonName } from '../../shared/access/role';
import { api, describeError } from '../../shared/api/client';
import { clearPersistedQueryCache } from '../../shared/api/queryPersistence';
import { BrandArtwork } from '../../shared/components/common/BrandArtwork';
import { HeaderAction } from '../../shared/components/common/HeaderAction';
import { MetaLine } from '../../shared/components/common/MetaLine';
import { PreferenceMenus } from '../../shared/components/common/PreferenceMenus';
import { RoleGate } from '../../shared/components/common/RoleGate';
import { LogoutOutlined } from '../../shared/components/icons';
import { useToast } from '../../shared/components/feedback';
import { useDocumentTitle } from '../../shared/hooks/useDocumentTitle';
import { useT } from '../../shared/i18n';
import { clearReloadRecoveryState } from '../../shared/utils/reloadRecovery';
import { clearMirroredCPAMCCredential } from '../plugins/components/pluginHostCredential';
import styles from './me.module.css';

/** The frame of the one page a User has: no navigation, no search and no live updates. */
export const UserShell: React.FC = () => {
  const t = useT();
  const toast = useToast();
  const name = usePersonName();
  useDocumentTitle(t('nav.my_usage'));
  // An address that no page has matches the `*` route, which leads home. The gate would refuse it.
  const isUnknown = useMatches().at(-1)?.params['*'] !== undefined;
  const signOut = useMutation({
    mutationFn: api.logout,
    onSuccess: async () => {
      clearMirroredCPAMCCredential();
      clearReloadRecoveryState();
      await clearPersistedQueryCache();
      window.location.reload();
    },
    onError: (error) => toast.error(t('shell.logout_failed', { msg: describeError(error) })),
  });

  return (
    <div className={styles['shell']} data-testid="user-shell">
      <header className="app-header">
        <div className="app-header-frame">
          <BrandArtwork shape="wordmark" height={20} className={`app-brand-logo ${styles['brand']}`} />
          <div className={`app-header-actions ${styles['actions']}`}>
            {name && <MetaLine className="header-person"><b data-tip={name} data-tip-overflow="">{name}</b></MetaLine>}
            <PreferenceMenus />
            <HeaderAction
              className="header-logout"
              tone="muted"
              label={t('header.logout')}
              icon={<LogoutOutlined />}
              loading={signOut.isPending}
              onClick={() => signOut.mutate()}
            />
          </div>
        </div>
      </header>
      <main className="app-content" data-scroll-root>
        {isUnknown ? <Outlet /> : <RoleGate><Outlet /></RoleGate>}
      </main>
    </div>
  );
};
