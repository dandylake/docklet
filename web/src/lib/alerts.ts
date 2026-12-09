// Alerts: the rules, quiet hours, channels and push devices (GET /api/alerts), and
// recent alerts. The "alerts" topic says when either changed.
import { useEffect, useRef, useState } from 'preact/hooks';
import { type ApiError, api, del, get, post } from './api';
import { live } from './stream';
import { dayOrDate, time } from './format';

export type Priority = 'critical' | 'normal' | 'digest';
export type Dest = 'push' | 'ntfy' | 'discord' | 'email' | 'webhook';

export interface AlertRule {
  key: string;
  title: string;
  hint: string;
  when: string;
  priority: Priority;
  on: boolean;
  to: Dest[];
}

export interface Quiet {
  on: boolean;
  from: string;
  to: string;
}

export interface ChannelView {
  kind: Dest;
  summary: string;
  settings: Record<string, string>;
  hasSecret: boolean;
}

export interface Device {
  id: string;
  name: string;
  detail: string;
  endpoint: string;
  added: number;
  lastSent?: number;
}

export interface AlertsView {
  rules: AlertRule[];
  quiet: Quiet;
  bundle: boolean;
  remind: boolean;
  zone: string;
  channels: Record<string, ChannelView>;
  devices: Device[];
  push: { key?: string };
}

export interface Alert {
  id: string;
  at: number;
  rule: string;
  priority: Priority;
  tone: 'red' | 'amber' | 'blue' | 'green';
  title: string;
  body?: string;
  url?: string;
  host?: string;
  hostName?: string;
  sent: string[];
  held?: string;
  failed?: string[];
}

export const CHANNELS: { kind: Exclude<Dest, 'push'>; name: string; off: string }[] = [
  { kind: 'ntfy', name: 'ntfy', off: 'Push to your phone with ntfy' },
  { kind: 'discord', name: 'Discord', off: 'Webhook to a channel' },
  { kind: 'email', name: 'Email', off: 'SMTP server' },
  { kind: 'webhook', name: 'Webhook', off: 'POST JSON to a URL' },
];

export const DEST_NAMES: Record<Dest, string> = { push: 'Push', ntfy: 'ntfy', discord: 'Discord', email: 'Email', webhook: 'Webhook' };
export const PRIORITY_NAMES: Record<Priority, string> = { critical: 'Critical', normal: 'Normal', digest: 'Digest' };

/** Where a rule can send: push and the channels that are set up. */
export const destinations = (v: AlertsView): Dest[] => ['push', ...CHANNELS.filter((c) => v.channels[c.kind]).map((c) => c.kind)];

/** Recent alerts' time column: 07:42 today, Yesterday, Mon this week, else 2 Dec. */
export function alertTime(t: number, now = new Date()): string {
  const d = dayOrDate(t, now);
  if (d.startsWith('Today')) return time(t);
  if (d.startsWith('Yesterday')) return 'Yesterday';
  if (now.getTime() - t < 6 * 86400000) return new Date(t).toLocaleDateString('en-US', { weekday: 'short' });
  return d;
}

/** The container rules name their host in Recent alerts: "worker is crash-looping on homelab-01". */
export function alertText(a: Alert): string {
  if (a.hostName && ['crashloop', 'oom', 'unhealthy', 'stopped'].includes(a.rule) && !a.title.includes(a.hostName)) return `${a.title} on ${a.hostName}`;
  return a.title;
}

/** Where it went: "Push · ntfy", "held for 09:00 digest". */
export function alertVia(a: Alert): string {
  if (a.held) return a.held === 'bundled' ? 'waiting to bundle' : a.held;
  if (a.failed?.length) return 'not sent: ' + a.failed.join(', ');
  return a.sent.length ? a.sent.join(' · ') : 'nowhere to send';
}

export function useAlerts() {
  const [data, setData] = useState<AlertsView | undefined>(undefined);
  const [recent, setRecent] = useState<Alert[] | undefined>(undefined);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const seq = useRef(0);
  const reload = async () => {
    const mine = ++seq.current;
    try {
      const [d, r] = await Promise.all([get<AlertsView>('/api/alerts'), get<Alert[]>('/api/alerts/recent')]);
      if (mine === seq.current) {
        setData(d);
        setRecent(r);
        setError(undefined);
      }
    } catch (e) {
      if (mine === seq.current) setError(e as ApiError);
    }
  };
  useEffect(() => {
    reload();
    return live.subscribe('alerts', (m) => {
      if (m.type === 'resync' || m.type === 'changed') return void reload();
      if (m.type === 'alert') {
        const a = m.data as Alert;
        setRecent((list) => [a, ...(list ?? []).filter((x) => x.id !== a.id)].slice(0, 100));
      }
    });
  }, []);
  return { data, recent, error, reload, set: setData };
}

export const saveAlerts = (v: Partial<Pick<AlertsView, 'quiet' | 'bundle' | 'remind'>> & { rules?: Record<string, { on: boolean; to: Dest[] }> }) =>
  api<AlertsView>('PUT', '/api/alerts', v);

/** The rules as PUT /api/alerts takes them. */
export function rulesMap(rules: AlertRule[]): Record<string, { on: boolean; to: Dest[] }> {
  return Object.fromEntries(rules.map((r) => [r.key, { on: r.on, to: r.to }]));
}

export const saveChannel = (kind: string, settings: Record<string, string>, secret: string) => api<AlertsView>('PUT', `/api/alerts/channels/${kind}`, { settings, secret });
export const testChannel = (kind: string, settings: Record<string, string>, secret: string) => post(`/api/alerts/channels/${kind}/test`, { settings, secret });
export const removeChannel = (kind: string) => del<AlertsView>(`/api/alerts/channels/${kind}`);
export const testDevice = (id: string) => post(`/api/push/devices/${id}/test`);
export const removeDevice = (id: string) => del<AlertsView>(`/api/push/devices/${id}`);
