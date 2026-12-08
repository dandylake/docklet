// Who is signed in, from GET /api/session.
import { signal } from '@preact/signals';
import { get, post } from './api';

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
  | { authenticated: false; needsSetup: boolean; passwordReset?: boolean; hostName: string; displayName?: string };

/** undefined while loading. */
export const session = signal<Session | undefined>(undefined);

export async function loadSession(): Promise<Session> {
  const s = await get<Session>('/api/session', { public: true });
  session.value = s;
  return s;
}

/** Ends this browser's session; the app then shows Sign in. */
export async function signOut() {
  await post('/api/logout');
  const s = session.peek();
  session.value = { authenticated: false, needsSetup: false, hostName: s?.hostName ?? '', displayName: s?.displayName };
}
