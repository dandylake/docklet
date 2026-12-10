// Problems agents notice on their own (a container became unhealthy, ran out of
// memory, keeps crashing, exited or was killed) from the "notices" live topic. Each
// shows as a warning or an error that stays until dismissed, with View logs.
// A tab that reconnects catches up from GET /api/notices.
//
// The phone's bell lists them with the alerts notices don't cover (a disk almost
// full, image updates, a failed job, a new sign-in), so whatever Docklet may push is
// in the bell too.
import { computed, signal } from '@preact/signals';
import { get } from './api';
import type { Alert } from './alerts';
import { containerHref, currentHost, hosts } from './hosts';
import { navigate } from './router';
import { live } from './stream';
import { toast } from '../components/Toasts';
import { troubleshoot } from '../components/OfflineBanner';

export interface Notice {
  /** The panel's number for it; GET /api/notices lists the kept ones in order. */
  n: number;
  host: string;
  hostName: string;
  at: number;
  /** offline and online are about a remote host's agent, not a container. */
  kind: 'unhealthy' | 'healthy' | 'oom' | 'crashloop' | 'exited' | 'killed' | 'offline' | 'online';
  level: 'error' | 'warn' | 'info';
  /** The container. */
  id: string;
  name: string;
  title: string;
  body?: string;
}

/** The warnings and errors the panel keeps, newest first. */
export const noticeLog = signal<Notice[]>([]);

/**
 * The alerts rules the bell lists. The others (crash loop, out of memory, unhealthy,
 * stopped, host offline) are about what notices already say.
 */
export const BELL_RULES = ['disk', 'updates', 'jobfailed', 'signin'];

/** Those alerts, newest first, as the panel keeps them (its last 100). */
export const alertLog = signal<Alert[]>([]);

/** One line of the bell's list. */
export interface BellItem {
  key: string;
  at: number;
  host?: string;
  hostName?: string;
  tone: 'red' | 'amber' | 'blue' | 'green';
  title: string;
  body?: string;
  /** What tapping it opens; none for a host going and coming back. */
  href?: string;
}

const KEEP_BELL = 50;
const TONE: Record<Notice['level'], BellItem['tone']> = { error: 'red', warn: 'amber', info: 'blue' };

/** The bell's list: notices and alerts together, newest first, the last 50. */
export const bellItems = computed<BellItem[]>(() => {
  const fromNotices = noticeLog.value.map(
    (n): BellItem => ({
      key: `n${n.n}@${n.at}`,
      at: n.at,
      host: n.host,
      hostName: n.hostName,
      tone: n.kind === 'online' || n.kind === 'healthy' ? 'green' : TONE[n.level],
      title: n.title,
      body: n.body,
      href: n.kind === 'offline' || n.kind === 'online' ? undefined : containerHref(n.id, undefined, n.host),
    }),
  );
  const fromAlerts = alertLog.value.map((a): BellItem => ({ key: 'a' + a.id, at: a.at, host: a.host, hostName: a.hostName, tone: a.tone, title: a.title, body: a.body, href: a.url }));
  return [...fromNotices, ...fromAlerts].sort((a, b) => b.at - a.at).slice(0, KEEP_BELL);
});

const SEEN_KEY = 'docklet.noticesSeen';
function readSeen() {
  try {
    return Number(localStorage.getItem(SEEN_KEY)) || 0;
  } catch {
    return 0;
  }
}
/** When the bell's list was last opened, in this browser. By time, not number: the panel numbers notices afresh when it restarts. */
const seenAt = signal(readSeen());

/** What came since the bell's list was last opened. */
export const unseenNotices = computed(() => bellItems.value.filter((n) => n.at > seenAt.value).length);

export function markNoticesSeen() {
  const newest = bellItems.peek()[0]?.at ?? 0;
  if (newest <= seenAt.peek()) return;
  seenAt.value = newest;
  try {
    localStorage.setItem(SEEN_KEY, String(newest));
  } catch {
    // private mode: unseen again next visit
  }
}

const KEEP = 50;
function remember(list: Notice[]) {
  const key = (n: Notice) => `${n.n}@${n.at}`;
  const have = new Set(noticeLog.peek().map(key));
  const add = list.filter((n) => !have.has(key(n)));
  if (add.length) noticeLog.value = [...add, ...noticeLog.peek()].sort((a, b) => b.at - a.at).slice(0, KEEP);
}

/** Shows one notice. With several hosts, the body says which. */
export function showNotice(n: Notice) {
  // A host's agent going and coming back: the title names the host, and there's no
  // container to open. Offline links to what to check, as the banner does.
  if (n.kind === 'online') {
    toast({ kind: 'ok', title: n.title, body: n.body });
    return;
  }
  if (n.kind === 'offline') {
    toast({ kind: 'warn', title: n.title, body: n.body, action: { label: 'Troubleshoot', run: () => troubleshoot(n.title) } });
    return;
  }
  const where = (hosts.value?.length ?? 0) > 1 ? `On ${n.hostName}.` : '';
  toast({
    kind: n.level === 'error' ? 'err' : 'warn',
    title: n.title,
    body: [n.body, where].filter(Boolean).join(' ') || undefined,
    action: {
      label: 'View logs',
      run: () => {
        currentHost.value = n.host;
        navigate(containerHref(n.id, undefined, n.host));
      },
    },
  });
}

/** Adds or updates alerts the bell lists: an alert held for the digest changes once it's sent. */
function rememberAlerts(list: Alert[]) {
  const mine = list.filter((a) => BELL_RULES.includes(a.rule));
  if (!mine.length) return;
  const by = new Map(alertLog.peek().map((a) => [a.id, a]));
  for (const a of mine) by.set(a.id, a);
  alertLog.value = [...by.values()].sort((a, b) => b.at - a.at).slice(0, KEEP_BELL);
}

/** Keeps the bell's alerts: the panel's recent ones, then each as it comes. */
function watchAlerts() {
  const load = () =>
    get<Alert[]>('/api/alerts/recent')
      .then((list) => rememberAlerts(Array.isArray(list) ? list : []))
      .catch(() => {});
  const off = live.subscribe('alerts', (m) => {
    if (m.type === 'resync') return void load();
    if (m.type === 'alert') rememberAlerts([m.data as Alert]);
  });
  load();
  return off;
}

/** Starts showing notices as they come, and keeps the bell's alerts; returns a stop function. */
export function watchNotices() {
  const stopAlerts = watchAlerts();
  // Until the first list arrives, nothing is known: what's kept from before this tab
  // opened isn't news here.
  let last: number | null = null;
  const seen = (n: Notice) => {
    if (last !== null && n.n <= last) return;
    last = n.n;
    remember([n]);
    showNotice(n);
  };
  const load = (catchUp: boolean) =>
    get<Notice[]>('/api/notices')
      .then((list) => {
        remember(list);
        if (catchUp && last !== null) list.forEach(seen);
        else last = Math.max(last ?? 0, ...list.map((n) => n.n));
      })
      .catch(() => {});
  const off = live.subscribe('notices', (m) => {
    if (m.type === 'resync') return void load(true);
    if (m.type === 'notice') seen(m.data as Notice);
  });
  load(false);
  return () => {
    off();
    stopAlerts();
  };
}
