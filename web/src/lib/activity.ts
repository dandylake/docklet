// The activity log viewer's side of GET /api/activity: filters, pages, and how an
// entry reads in the table (board 15).
import { get } from './api';
import { bytes, date, fileSize, shortDate } from './format';

export type ActivityType = 'signin' | 'containers' | 'files' | 'hosts' | 'settings';

export interface ActivityEntry {
  time: string;
  who: string;
  type: ActivityType | string;
  action: string;
  /** ok, failed, warning, locked, cancelled */
  result: string;
  target?: string;
  host?: string;
  ip?: string;
  detail?: string;
}

export interface ActivityPage {
  entries: ActivityEntry[];
  total: number;
  next?: string;
  file: { path: string; size: number; cap: number; oldest?: string };
  hosts: string[];
}

export const TYPES: { value: '' | ActivityType; label: string }[] = [
  { value: '', label: 'All' },
  { value: 'signin', label: 'Sign-in' },
  { value: 'containers', label: 'Containers' },
  { value: 'files', label: 'Files' },
  { value: 'hosts', label: 'Hosts' },
  { value: 'settings', label: 'Settings' },
];

export const typeLabel = (t: string) => TYPES.find((x) => x.value === t)?.label ?? t;

export type Range = 'day' | 'week' | 'month' | 'all';
export const RANGES: { value: Range; label: string; ms: number }[] = [
  { value: 'day', label: 'Last 24 hours', ms: 86_400_000 },
  { value: 'week', label: 'Last 7 days', ms: 7 * 86_400_000 },
  { value: 'month', label: 'Last 30 days', ms: 30 * 86_400_000 },
  { value: 'all', label: 'All time', ms: 0 },
];
export const DEFAULT_RANGE: Range = 'week';

export interface Filters {
  type: string;
  host: string;
  range: Range;
  q: string;
}

/** The query string for a filter, for a page (before) or the CSV. */
export function activityParams(f: Filters, now = Date.now(), before?: string): URLSearchParams {
  const p = new URLSearchParams();
  if (f.type) p.set('type', f.type);
  if (f.host) p.set('host', f.host);
  const ms = RANGES.find((r) => r.value === f.range)?.ms ?? 0;
  if (ms) p.set('since', String(now - ms));
  if (f.q.trim()) p.set('q', f.q.trim());
  if (before) p.set('before', before);
  return p;
}

export const loadActivity = (f: Filters, before?: string, signal?: AbortSignal, now = Date.now()) =>
  get<ActivityPage>('/api/activity?' + activityParams(f, now, before), { signal });

export const csvUrl = (f: Filters, now = Date.now()) => '/api/activity.csv?' + activityParams(f, now);

const p2 = (n: number) => String(n).padStart(2, '0');
const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();

/** "05:31:12" today, "Yesterday 22:14", "30 Nov 16:20", "30 Nov 2025 16:20". */
export function when(t: string, now = new Date()): string {
  const d = new Date(t);
  if (isNaN(d.getTime())) return '—';
  if (sameDay(d, now)) return `${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}`;
  const hm = `${p2(d.getHours())}:${p2(d.getMinutes())}`;
  const y = new Date(now);
  y.setDate(y.getDate() - 1);
  if (sameDay(d, y)) return `Yesterday ${hm}`;
  return `${shortDate(d, now)} ${hm}`;
}

/** A detail as an aside: "Exit code 0." → "exit code 0". */
function aside(s: string) {
  s = s.trim().replace(/\.$/, '');
  // Lower the first letter of a sentence, not of a name like "IP" or "Chrome".
  return /^[A-Z][a-z]/.test(s) ? s[0].toLowerCase() + s.slice(1) : s;
}

/**
 * The Target column, as the board writes it: the target with its detail in
 * brackets ("media (2 containers)", "backup-job (exit code 0)"), a command after
 * its container ("nextcloud: php occ status"), or the detail alone.
 */
export function targetText(e: ActivityEntry): string {
  const target = e.target ?? '';
  const detail = e.detail ?? '';
  if (!target) return detail ? aside(detail) : '—';
  if (!detail) return target;
  if (e.action === 'Ran command') return `${target}: ${detail}`;
  return `${target} (${aside(detail)})`;
}

/** Problems stand out: failures in red, warnings in amber, cancelled muted. */
export function resultTone(result: string): 'red' | 'amber' | 'muted' | undefined {
  if (result === 'failed' || result === 'locked') return 'red';
  if (result === 'warning') return 'amber';
  if (result === 'cancelled') return 'muted';
  return undefined;
}

/** Someone who didn't sign in shows as a dash, as on the board. */
export const whoText = (who: string) => (!who || who === 'unknown' ? '—' : who);

/** The footer's facts: "Stored in /state/activity.jsonl · 4.2 MB of 50 MB · oldest entry 14 Sep 2026". */
export function factsText(f: ActivityPage['file']): string {
  const parts = [`Stored in ${f.path}`, `${fileSize(f.size)} of ${bytes(f.cap)}`];
  if (f.oldest) parts.push(`oldest entry ${date(f.oldest)}`);
  return parts.join(' · ');
}
