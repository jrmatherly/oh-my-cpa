import React from 'react';
import type { MessageKey } from '../i18n/catalog';
import { getAppConfig } from '../types/config';
import { registerTestResetter } from '../utils/testReset';

/**
 * Who the console is shown to, and what that role may use.
 *
 * The server decides every request; this module only keeps the console from offering what would be
 * refused. The role is module state rather than a React context, because the start-up code of
 * `App.tsx` and the route prefetches need it outside React.
 */
export type Role = 'admin' | 'operator' | 'auditor' | 'user';
export type Ability = 'operate' | 'administer' | 'export-audit';

export const ROLE_LABELS: Readonly<Record<Role, MessageKey>> = {
  admin: 'access.role_admin',
  operator: 'access.role_operator',
  auditor: 'access.role_auditor',
  user: 'access.role_user',
};

/** Everybody but a User, who has one page of their own. */
const CONSOLE_ROLES: readonly Role[] = ['admin', 'operator', 'auditor'];
const EVERYBODY: readonly Role[] = [...CONSOLE_ROLES, 'user'];
const OPERATORS: readonly Role[] = ['admin', 'operator'];

const ABILITY_ROLES: Readonly<Record<Ability, readonly Role[]>> = {
  operate: OPERATORS,
  administer: ['admin'],
  'export-audit': ['admin', 'auditor'],
};

const MY_USAGE_PAGE = '/my-usage';

/** The page a role starts on. */
export function homePath(role: Role): string {
  return role === 'user' ? MY_USAGE_PAGE : '/dashboard';
}

/** Who may open a page. One that is not listed is for Admins, so a new page starts closed. */
const PAGE_ROLES: ReadonlyMap<string, readonly Role[]> = new Map([
  // These lead to another page.
  ['/', EVERYBODY],
  ['/ai-providers', CONSOLE_ROLES],
  ['/auth-files', CONSOLE_ROLES],
  ['/oauth', CONSOLE_ROLES],
  ['/quota', CONSOLE_ROLES],

  ['/dashboard', CONSOLE_ROLES],
  ['/model-square', CONSOLE_ROLES],
  ['/api-connections', CONSOLE_ROLES],
  ['/oauth-management', CONSOLE_ROLES],
  ['/api-keys', CONSOLE_ROLES],
  ['/routing', CONSOLE_ROLES],
  ['/usage/events', CONSOLE_ROLES],
  ['/audit', CONSOLE_ROLES],
  ['/insights', CONSOLE_ROLES],
  ['/trends', CONSOLE_ROLES],
  ['/ranking', CONSOLE_ROLES],
  ['/pricing', CONSOLE_ROLES],
  ['/system', CONSOLE_ROLES],
  ['/omc-settings', OPERATORS],
  ['/people', ABILITY_ROLES['export-audit']],
  [MY_USAGE_PAGE, EVERYBODY],
]);

export function can(role: Role, ability: Ability): boolean {
  return ABILITY_ROLES[ability].includes(role);
}

/** Whether a role may open a console path, which may carry a query or a hash. An install without company sign-in has no people, and the management key has no usage of its own. */
export function canVisit(role: Role, path: string): boolean {
  const page = path.split(/[?#]/, 1)[0].replace(/\/+$/, '') || '/';
  if (page === '/people' && !getAppConfig().companySignIn) return false;
  if (page === MY_USAGE_PAGE && activeName === undefined) return false;
  return (PAGE_ROLES.get(page) ?? ABILITY_ROLES.administer).includes(role);
}

let activeRole: Role = 'admin';
let activeName: string | undefined;
const listeners = new Set<() => void>();

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function currentRole(): Role {
  return activeRole;
}

function currentPersonName(): string | undefined {
  return activeName;
}

/** `personName` is empty for a person without a name, and absent for the management key. */
export function setRole(role: Role, personName?: string): void {
  if (role === activeRole && personName === activeName) return;
  activeRole = role;
  activeName = personName;
  for (const listener of listeners) listener();
}

export function useRole(): Role {
  return React.useSyncExternalStore(subscribe, currentRole, currentRole);
}

/** The name of the signed-in person, or undefined when nobody in particular holds the session. */
export function usePersonName(): string | undefined {
  return React.useSyncExternalStore(subscribe, currentPersonName, currentPersonName);
}

export function useCan(ability: Ability): boolean {
  return can(useRole(), ability);
}

registerTestResetter(() => setRole('admin'));
