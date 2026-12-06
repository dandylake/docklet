// Problems agents notice on their own (a container became unhealthy, ran out of
// memory, keeps crashing, exited or was killed) from the "notices" live topic. Each
// shows as a warning or an error that stays until dismissed, with View logs.
// A tab that reconnects catches up from GET /api/notices.
import { get } from './api';
import { containerHref, currentHost, hosts } from './hosts';
import { navigate } from './router';
import { live } from './stream';
import { toast } from '../components/Toasts';

export interface Notice {
  /** The panel's number for it; GET /api/notices lists the kept ones in order. */
  n: number;
  host: string;
  hostName: string;
  at: number;
  kind: 'unhealthy' | 'oom' | 'crashloop' | 'exited' | 'killed';
  level: 'error' | 'warn';
  /** The container. */
  id: string;
  name: string;
  title: string;
  body?: string;
}

/** Shows one notice. With several hosts, the body says which. */
export function showNotice(n: Notice) {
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

/** Starts showing notices as they come; returns a stop function. */
export function watchNotices() {
  // Until the first list arrives, nothing is known: what's kept from before this tab
  // opened isn't news here.
  let last: number | null = null;
  const seen = (n: Notice) => {
    if (last !== null && n.n <= last) return;
    last = n.n;
    showNotice(n);
  };
  const load = (catchUp: boolean) =>
    get<Notice[]>('/api/notices')
      .then((list) => {
        if (catchUp && last !== null) list.forEach(seen);
        else last = Math.max(last ?? 0, ...list.map((n) => n.n));
      })
      .catch(() => {});
  const off = live.subscribe('notices', (m) => {
    if (m.type === 'resync') return void load(true);
    if (m.type === 'notice') seen(m.data as Notice);
  });
  load(false);
  return off;
}
