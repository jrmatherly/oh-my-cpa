import React from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { Button } from '@/shared/components/ui/button';
import { canVisit, homePath, useRole } from '../../access/role';
import { useT } from '../../i18n';
import { EmptyState } from './EmptyState';

/** Mounts a page only for a role that may open it, so a refused page requests no data. */
export function RoleGate({ children }: { readonly children: React.ReactNode }) {
  const t = useT();
  const role = useRole();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  if (canVisit(role, pathname)) return <>{children}</>;
  return (
    <div className="terminal-page">
      <EmptyState title={t('access.page_refused')} testId="page-refused">
        <Button variant="primary" onClick={() => void navigate(homePath(role))}>{t('route_error.home')}</Button>
      </EmptyState>
    </div>
  );
}
