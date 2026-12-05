// "How you're connected" (GET /api/connection) and the exposure bar's rules.
import { signal } from '@preact/signals';
import { get } from './api';

export type CheckState = 'ok' | 'warn' | 'bad' | 'info' | 'unknown';

export interface Check {
  key: 'https' | 'proxy' | 'twofactor' | 'port';
  state: CheckState;
  title: string;
  detail: string;
}

export interface Connection {
  ip: string;
  proxy?: string;
  /** The client IP is on the internet: not loopback, private, link-local or CGNAT. */
  public: boolean;
  secure: boolean;
  twoFactor: boolean;
  checks: Check[];
}

/** The last answer, shared by Security and the exposure bar. */
export const connection = signal<Connection | null>(null);

export async function loadConnection() {
  const c = await get<Connection>('/api/connection');
  connection.value = c;
  return c;
}

export type Exposure = 'http' | '2fa';

/** What the exposure bar warns about, if anything: only from a public IP. */
export function exposure(c: Connection | null): Exposure | null {
  if (!c || !c.public) return null;
  if (!c.secure) return 'http';
  if (!c.twoFactor) return '2fa';
  return null;
}

const DISMISS = 'docklet.exposure.dismissed';
export const DISMISS_DAYS = 30;

/** Whether this browser dismissed the warning of this kind in the last 30 days. */
export function dismissed(kind: Exposure, now = Date.now()): boolean {
  try {
    const until = (JSON.parse(localStorage.getItem(DISMISS) ?? '{}') as Record<string, number>)[kind];
    return !!until && until > now;
  } catch {
    return false;
  }
}

export function dismiss(kind: Exposure, now = Date.now()) {
  let all: Record<string, number> = {};
  try {
    all = JSON.parse(localStorage.getItem(DISMISS) ?? '{}');
  } catch {
    all = {};
  }
  all[kind] = now + DISMISS_DAYS * 86400_000;
  localStorage.setItem(DISMISS, JSON.stringify(all));
}
