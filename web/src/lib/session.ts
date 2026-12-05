// Who is signed in, from GET /api/session.
import { signal } from '@preact/signals';
import { get } from './api';

export interface Account {
  email: string;
  twoFactor: boolean;
  twoFactorAddedAt?: string;
  recoveryLeft: number;
  recoveryTotal: number;
  passwordChangedAt: string;
  preset: boolean;
}

export type Session =
  | { authenticated: true; email: string; account: Account; hostName: string; displayName?: string }
  | { authenticated: false; needsSetup: boolean; hostName: string; displayName?: string };

/** undefined while loading. */
export const session = signal<Session | undefined>(undefined);

export async function loadSession(): Promise<Session> {
  const s = await get<Session>('/api/session', { public: true });
  session.value = s;
  return s;
}
