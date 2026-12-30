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
export type Role = 'admin' | 'operator' | 'auditor';
export type Ability = 'operate' | 'administer' | 'export-audit';

export const ROLE_LABELS: Readonly<Record<Role, MessageKey>> = {
  admin: 'access.role_admin',
  operator: 'access.role_operator',
  auditor: 'access.role_auditor',
};

const EVERY_ROLE: readonly Role[] = ['admin', 'operator', 'auditor'];
const OPERATORS: readonly Role[] = ['admin', 'operator'];

const ABILITY_ROLES: Readonly<Record<Ability, readonly Role[]>> = {
  operate: OPERATORS,
  administer: ['admin'],
  'export-audit': ['admin', 'auditor'],
};

/** Who may open a page. One that is not listed is for Admins, so a new page starts closed. */
const PAGE_ROLES: ReadonlyMap<string, readonly Role[]> = new Map([
  // These lead to another page.
  ['/', EVERY_ROLE],
  ['/ai-providers', EVERY_ROLE],
  ['/auth-files', EVERY_ROLE],
  ['/oauth', EVERY_ROLE],
  ['/quota', EVERY_ROLE],

  ['/dashboard', EVERY_ROLE],
  ['/model-square', EVERY_ROLE],
  ['/api-connections', EVERY_ROLE],
  ['/oauth-management', EVERY_ROLE],
  ['/api-keys', EVERY_ROLE],
  ['/routing', EVERY_ROLE],
  ['/usage/events', EVERY_ROLE],
  ['/audit', EVERY_ROLE],
  ['/insights', EVERY_ROLE],
  ['/trends', EVERY_ROLE],
  ['/ranking', EVERY_ROLE],
  ['/pricing', EVERY_ROLE],
  ['/system', EVERY_ROLE],
  ['/omc-settings', OPERATORS],
  ['/people', ABILITY_ROLES['export-audit']],
]);

export function can(role: Role, ability: Ability): boolean {
  return ABILITY_ROLES[ability].includes(role);
}

/** Whether a role may open a console path, which may carry a query or a hash. An install without company sign-in has no people. */
export function canVisit(role: Role, path: string): boolean {
  const page = path.split(/[?#]/, 1)[0].replace(/\/+$/, '') || '/';
  if (page === '/people' && !getAppConfig().companySignIn) return false;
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
