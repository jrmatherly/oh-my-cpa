import type { Person, PersonKey } from '../../shared/api/client';

const DAY_MS = 86_400_000;

/** After this long without a sign-in, somebody may have left without anybody telling the console. */
const IDLE_DAYS = 90;

export type KeyWarning =
  /** CPA could not be read, so keys of somebody without access may still work. */
  | { kind: 'unread' }
  /** Somebody without access still has this many working keys. */
  | { kind: 'working'; count: number }
  /** Somebody with working keys has not signed in for this many days. */
  | { kind: 'idle'; days: number };

export const hasAccess = (person: Person): boolean => !person.is_disabled && Boolean(person.role);

/** What an administrator should know about a person's keys. */
export function keyWarningOf(person: Person, nowMS: number): KeyWarning | undefined {
  if (person.keys === null) return hasAccess(person) ? undefined : { kind: 'unread' };
  if (person.keys.length === 0) return undefined;
  if (!hasAccess(person)) return { kind: 'working', count: person.keys.length };
  const days = Math.floor((nowMS - person.last_sign_in_ms) / DAY_MS);
  return days >= IDLE_DAYS ? { kind: 'idle', days } : undefined;
}

/** The keys by name, or by mask for a key without one. */
export const keyNames = (keys: readonly PersonKey[]): string => keys.map((key) => key.name || key.mask).join(', ');
