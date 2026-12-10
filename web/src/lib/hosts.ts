// The hosts this panel manages: the built-in local agent and remote agents that
// joined. The list comes from GET /api/hosts and is kept current from the `hosts`
// topic (joins, revokes, renames, links opening and dropping) and each host's
// host/{id} topic (its agent's status).
import { computed, effect, signal } from '@preact/signals';
import { get } from './api';
import { live } from './stream';
import { path } from './router';

export interface HostStatus {
  reachable: boolean;
  error?: string;
  dockerHost: string;
  name?: string;
  engineId?: string;
  dockerVersion?: string;
  agentVersion: string;
  ncpu?: number;
  memTotal?: number;
  containers?: number;
  running?: number;
  /** Percent of the whole machine. */
  cpu?: number;
  memUsed?: number;
  /** Docklet's own container on this machine (the panel, or this host's agent), and its Compose project. */
  self?: string;
  selfProject?: string;
}

/** local for the built-in agent; a remote agent's link otherwise. */
export type LinkState = 'local' | 'online' | 'reconnecting' | 'offline';

export interface Host {
  id: string;
  name: string;
  local: boolean;
  status: HostStatus;
  state: LinkState;
  connectedAt?: string;
  lastSeen?: string;
  latencyMs?: number;
  joinedAt?: string;
  updateAvailable?: boolean;
}

const CURRENT = 'docklet.host';

/** The host the host-scoped pages show: global, and remembered per browser. */
export const currentHost = signal(localStorage.getItem(CURRENT) || 'local');
export const hosts = signal<Host[] | undefined>(undefined);

const ALL = 'docklet.allHosts';

/** The dashboard and Containers show every host at once (with more than one). */
export const allHostsChosen = signal(localStorage.getItem(ALL) === '1');

effect(() => {
  localStorage.setItem(CURRENT, currentHost.value);
  localStorage.setItem(ALL, allHostsChosen.value ? '1' : '0');
});

/** Pages that have an All hosts view. */
export const ALL_PAGES = ['/', '/containers'];

/** Whether the page at p shows every host now. */
export function showingAll(p = path.value) {
  return allHostsChosen.value && manyHosts() && ALL_PAGES.includes(p);
}

/** More than one host: pages say which one they show and links carry ?host=. */
export function manyHosts() {
  return (hosts.value?.length ?? 0) > 1;
}

/**
 * Keeps the current host one that exists: a revoked host, or "local" when the panel
 * runs without its built-in agent, falls back to the built-in agent, else the first.
 */
export function checkCurrentHost() {
  const list = hosts.value;
  if (!list?.length || list.some((h) => h.id === currentHost.peek())) return;
  currentHost.value = (list.find((h) => h.local) ?? list[0]).id;
}

/** A link into a host-scoped page, carrying ?host= when there's more than one host. */
export function withHost(href: string, host = currentHost.peek()) {
  if (!manyHosts()) return href;
  const u = new URL(href, 'http://x');
  u.searchParams.set('host', host);
  return u.pathname + u.search + u.hash;
}

/** A container's page, on its host. */
export function containerHref(name: string, tab?: string, host?: string) {
  return withHost(`/containers/${encodeURIComponent(name)}${tab ? '/' + tab : ''}`, host);
}

/** Pages whose ?host= picks the host (Activity's names a filter). */
export const HOST_SCOPED = /^\/(containers|images|volumes|networks|files|run)?(\/|$)/;

/** Follows a link's ?host=: the host it names becomes the current one. */
export function hostFromQuery(path: string, q: URLSearchParams) {
  const id = q.get('host');
  if (!id || !HOST_SCOPED.test(path)) return;
  if (!hosts.peek()?.some((h) => h.id === id)) return;
  if (currentHost.peek() !== id) currentHost.value = id;
  // A link to one host's dashboard or containers means that host, not all of them.
  if (ALL_PAGES.includes(path) && allHostsChosen.peek()) allHostsChosen.value = false;
}

export async function loadHosts() {
  hosts.value = await get<Host[]>('/api/hosts');
  checkCurrentHost();
}

/** Keeps the hosts list current. Returns a stop function. */
export function watchHosts() {
  const subs = new Map<string, () => void>();
  const follow = (id: string) =>
    live.subscribe(`host/${id}`, (m) => {
      if (m.type === 'resync') {
        loadHosts().catch(() => {});
        return;
      }
      if (m.type !== 'status') return;
      hosts.value = (hosts.value ?? []).map((h) => (h.id === id ? { ...h, status: { ...h.status, ...(m.data as HostStatus) } } : h));
    });
  // Follow each host's status topic while it's listed.
  const stopSync = effect(() => {
    const ids = new Set((hosts.value ?? []).map((h) => h.id));
    ids.forEach((id) => {
      if (!subs.has(id)) subs.set(id, follow(id));
    });
    subs.forEach((stop, id) => {
      if (!ids.has(id)) {
        stop();
        subs.delete(id);
      }
    });
  });
  let pending: ReturnType<typeof setTimeout> | undefined;
  const offHosts = live.subscribe('hosts', () => {
    // Changes come in bursts (a join is an add and a status change); fetch once.
    clearTimeout(pending);
    pending = setTimeout(() => loadHosts().catch(() => {}), 150);
  });
  return () => {
    clearTimeout(pending);
    offHosts();
    stopSync();
    subs.forEach((stop) => stop());
    subs.clear();
  };
}

export function hostById(id: string) {
  return hosts.value?.find((h) => h.id === id);
}

/**
 * Whether a container is part of Docklet on that host: its own container (the panel,
 * or the host's agent) or another in its Compose project, such as Caddy in front of
 * it. Docklet never stops, removes or updates those; its agent refuses, and pages
 * don't offer it.
 */
export function isDocklet(host: string, c: { id: string; project?: string }): boolean {
  const st = hostById(host)?.status;
  return !!st?.self && (st.self === c.id || (!!st.selfProject && st.selfProject === c.project));
}

/** Why Stop, Remove and the like are unavailable on one of Docklet's containers. */
export const DOCKLET_SELF = 'Part of Docklet. Stop, remove or update it on the host, with docker compose.';

/** The name pages show for a host: the one it was given, else its id. */
export function hostLabel(id: string) {
  return hostById(id)?.name || id;
}

/** A remote host without its link: its pages show the last known state. */
export function isAway(h: Host | undefined) {
  return !!h && (h.state === 'offline' || h.state === 'reconnecting');
}

/** A host's status dot and word. */
export function hostStatus(h: Host): { tone: 'green' | 'amber' | 'red' | 'gray'; word: string } {
  switch (h.state) {
    case 'online':
      return h.status.reachable || !h.status.error ? { tone: 'green', word: 'Online' } : { tone: 'red', word: 'Docker unreachable' };
    case 'reconnecting':
      return { tone: 'amber', word: 'Reconnecting' };
    case 'offline':
      return { tone: 'gray', word: 'Offline' };
    default:
      return h.status.reachable ? { tone: 'green', word: 'Online' } : { tone: 'red', word: 'Docker unreachable' };
  }
}

/** The CSS colour name for a host's status dot. */
export function dotTone(h: Host) {
  const t = hostStatus(h).tone;
  return t === 'gray' ? 'muted' : t;
}

/** The current host when it's a remote host without its link, on a host-scoped page. */
export const awayHost = computed(() => {
  const h = hosts.value?.find((x) => x.id === currentHost.value);
  return isAway(h) && HOST_SCOPED.test(path.value) && !showingAll() ? h : undefined;
});

/** What the Add host panel's mounts give the agent. */
export const MOUNTS = [
  { key: 'docker.sock', path: '/var/run/docker.sock', why: 'required', args: ['/var/run/docker.sock:/var/run/docker.sock'] },
  { key: 'volumes', path: '/var/lib/docker/volumes', why: 'browse volumes', args: ['/var/lib/docker/volumes:/var/lib/docker/volumes'] },
  { key: 'srv', path: '/srv', why: 'host folders and stacks', args: ['/srv:/srv'] },
  {
    key: 'machine',
    path: '/proc, /var/lib/docker',
    why: 'read-only: machine CPU, network and disk figures',
    args: ['/proc:/host/proc:ro', '/var/lib/docker:/host/docker-root:ro'],
  },
] as const;

export type MountKey = (typeof MOUNTS)[number]['key'];

/** The docker run line that starts an agent on a new machine. */
export function joinCommand(o: { image: string; panel: string; name: string; token: string; mounts: ReadonlySet<string> }) {
  const lines = ['docker run -d --name docklet-agent --restart unless-stopped'];
  for (const m of MOUNTS) {
    if (m.key === 'docker.sock' || o.mounts.has(m.key)) m.args.forEach((a) => lines.push(`  -v ${a}`));
  }
  // The credential the agent gets back lives here, so a recreated agent needs no token.
  lines.push('  -v docklet-agent:/state');
  lines.push(`  ${o.image} agent --panel ${o.panel}`);
  const name = o.name.trim();
  lines.push(`  ${name ? `--name ${shellWord(name)} ` : ''}--token ${o.token}`);
  return lines.join(' \\\n');
}

/** Quotes a word for a POSIX shell when it needs it. */
function shellWord(s: string) {
  return /^[A-Za-z0-9._\-/:=@]+$/.test(s) ? s : `'${s.replace(/'/g, `'\\''`)}'`;
}

/** Host names: letters, digits, dots, dashes and underscores, starting with a letter or digit. */
export function nameProblem(name: string, others: string[]): string | null {
  const n = name.trim();
  if (!n) return 'Give the host a name.';
  if (n.length > 63) return 'Host names are at most 63 characters.';
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(n)) return 'Use letters, digits, dots, dashes and underscores, starting with a letter or digit.';
  if (others.some((o) => o.toLowerCase() === n.toLowerCase())) return `There's already a host called ${n}.`;
  return null;
}

/** An address another machine can't use to reach the panel. */
export function isLoopback(panel: string) {
  try {
    const h = new URL(panel).hostname.replace(/^\[|\]$/g, '');
    return h === 'localhost' || h.endsWith('.localhost') || h === '::1' || /^127\./.test(h) || h === '0.0.0.0';
  } catch {
    return false;
  }
}
