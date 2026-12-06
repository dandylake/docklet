// The hosts this panel manages: the built-in local agent and remote agents that
// joined. The list comes from GET /api/hosts and is kept current from the `hosts`
// topic (joins, revokes, renames, links opening and dropping) and each host's
// host/{id} topic (its agent's status).
import { effect, signal } from '@preact/signals';
import { get } from './api';
import { live } from './stream';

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

export const currentHost = signal('local');
export const hosts = signal<Host[] | undefined>(undefined);

export async function loadHosts() {
  hosts.value = await get<Host[]>('/api/hosts');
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

/** The name pages show for a host: the one it was given, else its id. */
export function hostLabel(id: string) {
  return hostById(id)?.name || id;
}

/** A remote host without its link: its pages show the last known state. */
export function isAway(h: Host | undefined) {
  return !!h && (h.state === 'offline' || h.state === 'reconnecting');
}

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
