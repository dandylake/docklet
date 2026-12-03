// Containers as the agent reports them, and how the UI reads their state.
import { dockerPath, request } from './api';
import type { Tone } from '../components/Status';

export interface Port {
  IP?: string;
  PrivatePort: number;
  PublicPort?: number;
  Type: string;
}

export interface Container {
  id: string;
  name: string;
  image: string;
  imageId: string;
  project?: string;
  service?: string;
  state: string;
  status: string;
  kind: Kind;
  attention: boolean;
  health?: string;
  exitCode: number;
  oomKilled: boolean;
  restartCount: number;
  restartPolicy: string;
  memLimit: number;
  created: number;
  startedAt: string;
  finishedAt: string;
  ports: Port[] | null;
  networks: string[] | null;
}

export type Kind = 'running' | 'unhealthy' | 'starting' | 'paused' | 'crashloop' | 'oom' | 'crashed' | 'exited' | 'created' | 'dead';

/** Label, dot colour, and whether the word is coloured too. */
export function kindLabel(c: Pick<Container, 'kind' | 'exitCode'>): { word: string; tone: Tone; strong: boolean } {
  switch (c.kind) {
    case 'running':
      return { word: 'Running', tone: 'green', strong: false };
    case 'starting':
      return { word: 'Starting', tone: 'green', strong: false };
    case 'unhealthy':
      return { word: 'Unhealthy', tone: 'amber', strong: true };
    case 'paused':
      return { word: 'Paused', tone: 'amber', strong: true };
    case 'crashloop':
      return { word: 'Crash loop', tone: 'red', strong: true };
    case 'oom':
      return { word: 'OOM killed', tone: 'red', strong: true };
    case 'crashed':
      return { word: `Exited (${c.exitCode})`, tone: 'red', strong: true };
    case 'dead':
      return { word: 'Dead', tone: 'red', strong: true };
    case 'created':
      return { word: 'Created', tone: 'gray', strong: true };
    default:
      return { word: `Exited (${c.exitCode})`, tone: 'gray', strong: true };
  }
}

/** Has processes: CPU, memory and uptime apply. */
export const isUp = (k: Kind) => k === 'running' || k === 'unhealthy' || k === 'starting' || k === 'paused';

export type StateFilter = 'all' | 'running' | 'attention' | 'stopped';

export function passes(c: Container, f: StateFilter) {
  switch (f) {
    case 'running':
      return isUp(c.kind);
    case 'attention':
      return c.attention;
    case 'stopped':
      return c.kind === 'exited' || c.kind === 'created';
    default:
      return true;
  }
}

const RANK: Record<Kind, number> = { crashloop: 0, oom: 0, crashed: 0, dead: 0, unhealthy: 0, starting: 1, paused: 1, running: 1, created: 2, exited: 2 };

/** Needs attention first, then running, then stopped; by name within each. */
export function byStateThenName(a: Container, b: Container) {
  return RANK[a.kind] - RANK[b.kind] || a.name.localeCompare(b.name);
}

/** Published ports, one per host port (Docker lists IPv4 and IPv6 bindings separately). */
export function publishedPorts(c: Pick<Container, 'ports'>) {
  const seen = new Map<string, { port: number; proto: string; local: boolean; inner: number }>();
  for (const p of c.ports ?? []) {
    if (!p.PublicPort) continue;
    const key = `${p.PublicPort}/${p.Type}`;
    const local = p.IP === '127.0.0.1' || p.IP === '::1';
    const prev = seen.get(key);
    if (!prev) seen.set(key, { port: p.PublicPort, proto: p.Type, local, inner: p.PrivatePort });
    else if (!local) prev.local = false;
  }
  return [...seen.values()].sort((a, b) => a.port - b.port);
}

/** A link for a published TCP port on the address the browser used to reach Docklet. */
export function portURL(port: number) {
  const scheme = port === 443 || port === 8443 ? 'https' : 'http';
  return `${scheme}://${location.hostname}:${port}`;
}

export function matchesText(c: Container, q: string) {
  if (!q) return true;
  const s = q.toLowerCase();
  return (
    c.name.toLowerCase().includes(s) ||
    c.image.toLowerCase().includes(s) ||
    (c.project ?? '').toLowerCase().includes(s) ||
    publishedPorts(c).some((p) => String(p.port).includes(s) || String(p.inner).includes(s))
  );
}

export type Action = 'start' | 'stop' | 'restart' | 'pause' | 'unpause';

export async function containerAction(host: string, id: string, action: Action) {
  // A stop waits for the container's stop timeout (10 s by default), so allow for it.
  await request('POST', dockerPath(host, `containers/${encodeURIComponent(id)}/${action}`));
}

export async function removeContainer(host: string, id: string, opts: { force: boolean; anonVolumes: boolean }) {
  const q = new URLSearchParams({ force: opts.force ? '1' : '0', v: opts.anonVolumes ? '1' : '0' });
  await request('DELETE', dockerPath(host, `containers/${encodeURIComponent(id)}?${q}`));
}

export const PAST: Record<Action, string> = { start: 'Started', stop: 'Stopped', restart: 'Restarted', pause: 'Paused', unpause: 'Resumed' };
export const ING: Record<Action, string> = { start: 'Starting', stop: 'Stopping', restart: 'Restarting', pause: 'Pausing', unpause: 'Resuming' };
