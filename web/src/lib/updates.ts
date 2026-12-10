// Image updates: the host's last check, skipped versions and the latest update
// Roll back can undo. GET /api/hosts/{host}/updates; the "updates" topic says when
// a host's changed. GET …/updates/status.
import { useEffect, useRef, useState } from 'preact/hooks';
import { type ApiError, get, hostPath, post } from './api';
import { live } from './stream';
import { ago, dayOrDate, time } from './format';

export type Kind = 'build' | 'version' | 'major';

export interface Diff {
  file: string;
  line: number;
  old: string;
  new: string;
}

export interface ImageUpdate {
  container: string;
  id: string;
  image: string;
  project?: string;
  service?: string;
  file?: string;
  kind: Kind;
  to: string;
  toTag: string;
  current: string;
  available: string;
  currentDigest?: string;
  availableDigest?: string;
  released?: number;
  source?: string;
  db?: string;
  health: boolean;
  diff?: Diff;
  blocked?: string;
}

export interface NotChecked {
  container: string;
  id: string;
  image: string;
  project?: string;
  /** docklet: Docklet's own container or another in its Compose project, which it never updates. */
  reason: 'skipped' | 'pinned' | 'local' | 'login' | 'failed' | 'docklet';
  detail?: string;
  skippedTo?: string;
  skippedAt?: number;
}

export interface Applied {
  id: string;
  host: string;
  container: string;
  project?: string;
  kind: Kind;
  from: string;
  to: string;
  fromLabel: string;
  toLabel: string;
  at: number;
  state: 'updated' | 'rolledBack' | 'reverted';
}

export interface UpdatesView {
  host: string;
  at: number;
  error?: string;
  updates: ImageUpdate[];
  notChecked: NotChecked[];
  upToDate: number;
  backups?: string;
  recent?: Applied;
  next: number;
  checking: boolean;
}

export const KINDS: Record<Kind, { label: string; sub: string }> = {
  build: { label: 'New build', sub: 'Same tag. Pull and recreate.' },
  version: { label: 'New version', sub: 'New tag. Changes compose.yaml.' },
  major: { label: 'Major', sub: 'New tag with breaking changes.' },
};

/** The sub line under a side panel's versions. A standalone container has no compose.yaml to change. */
export function kindSub(u: ImageUpdate): string {
  let s = KINDS[u.kind].sub;
  if (u.kind === 'version' && !u.file) s = 'New tag. Recreated from its current settings.';
  return s + (u.released ? ` Released ${ago(u.released)}.` : '');
}

/** "a1f3c29e": a digest's first 8 hex digits. */
export const shortDigest = (d?: string) => (d ? d.replace(/^sha256:/, '').slice(0, 8) : '');

/** "29.0.8 · a1f3c29e" for a new build, where the digest is what changed; "11.2.0" otherwise. */
export function fromLabel(u: ImageUpdate) {
  return u.kind === 'build' && u.currentDigest ? `${u.current} · ${shortDigest(u.currentDigest)}` : u.current;
}
export function toLabel(u: ImageUpdate) {
  return u.kind === 'build' && u.availableDigest ? `${u.available} · ${shortDigest(u.availableDigest)}` : u.available;
}

/**
 * The phone's short pair: the versions, as the board writes them ("16.4 → 16.6").
 * A new build of an image without a version label reads the same on both sides
 * ("java17 → java17"), so there the digests say what changed: "java17 · a1f3c29e → 7d2e91b0".
 */
export function versionPair(u: ImageUpdate): [string, string] {
  if (u.kind === 'build' && u.current === u.available && u.currentDigest && u.availableDigest) {
    return [fromLabel(u), shortDigest(u.availableDigest)];
  }
  return [u.current, u.available];
}

/** "today at 04:00", "tomorrow at 04:00", "yesterday at 04:00", or "2 Dec at 04:00". */
export function when(t: number, now = new Date()): string {
  const d = dayOrDate(t, now);
  if (d.startsWith('Today ')) return `today at ${time(t)}`;
  if (d.startsWith('Yesterday ')) return `yesterday at ${time(t)}`;
  const tomorrow = new Date(now.getTime() + 86400000);
  if (dayOrDate(t, tomorrow).startsWith('Today ')) return `tomorrow at ${time(t)}`;
  return `${d} at ${time(t)}`;
}

/** What the Not checked panel says about a container. */
export function whyNotChecked(n: NotChecked): string {
  switch (n.reason) {
    case 'skipped':
    {
      const d = dayOrDate(n.skippedAt);
      const on = d.startsWith('Today') ? 'today' : d.startsWith('Yesterday') ? 'yesterday' : `on ${d}`;
      return `Skipped ${n.skippedTo} ${on}`;
    }
    case 'pinned':
      return 'Pinned by digest, never checked';
    case 'docklet':
      return n.detail === 'self' ? 'Docklet itself: use Update Docklet in Settings › General' : 'Part of Docklet: update it on the host with docker compose pull';
    case 'local':
      return n.detail ? `${n.detail}, no registry to check` : 'Built locally, no registry to check';
    case 'login':
      return 'Needs a registry login';
    default:
      return n.detail ? `Check failed: ${n.detail}` : 'Check failed';
  }
}

/** Updates by project, in the board's order: the most updates first, Standalone last. */
export function groupByProject(list: ImageUpdate[]): { project: string; rows: ImageUpdate[] }[] {
  const m = new Map<string, ImageUpdate[]>();
  for (const u of list) m.set(u.project ?? '', [...(m.get(u.project ?? '') ?? []), u]);
  return [...m.entries()]
    .sort(([a, ra], [b, rb]) => (a === '' ? 1 : b === '' ? -1 : rb.length - ra.length || a.localeCompare(b)))
    .map(([project, rows]) => ({ project, rows }));
}

/** Loads a host's updates and reloads them when the panel says they changed. */
export function useUpdates(host: string) {
  const [data, setData] = useState<UpdatesView | undefined>(undefined);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const seq = useRef(0);
  const reload = async () => {
    const mine = ++seq.current;
    try {
      const d = await get<UpdatesView>(hostPath(host, 'updates/status'));
      if (mine === seq.current) {
        setData(d);
        setError(undefined);
      }
    } catch (e) {
      if (mine === seq.current) setError(e as ApiError);
    }
  };
  useEffect(() => {
    setData(undefined);
    reload();
    return live.subscribe('updates', (m) => {
      if (m.type === 'resync' || (m.type === 'changed' && m.data?.host === host)) reload();
    });
  }, [host]);
  return { data, error, reload };
}

export const checkNow = (host: string) => post(hostPath(host, 'updates/check'));
export const skipUpdate = (host: string, container: string) => post(hostPath(host, 'updates/skip'), { container });
export const unskip = (host: string, image: string) => post(hostPath(host, 'updates/unskip'), { image });

export interface ReleaseNotes {
  text: string;
  url: string;
}

const notesCache = new Map<string, Promise<ReleaseNotes | null>>();

/** GitHub release notes for a container's update, or null when there are none. */
export function releaseNotes(host: string, u: ImageUpdate): Promise<ReleaseNotes | null> {
  const key = `${host}/${u.container}/${u.to}/${u.availableDigest ?? ''}`;
  let p = notesCache.get(key);
  if (!p) {
    p = get<ReleaseNotes | undefined>(hostPath(host, `updates/notes?container=${encodeURIComponent(u.container)}`))
      .then((n) => n ?? null)
      .catch(() => null);
    notesCache.set(key, p);
  }
  return p;
}

/** The containers ticked by default: new builds, which keep the tag. */
export const defaultTicked = (list: ImageUpdate[]) => new Set(list.filter((u) => u.kind === 'build' && !u.blocked).map((u) => u.container));

export interface ApplyItem {
  container: string;
  rollback: boolean;
}

/** Updates containers one after another as one job. */
export const applyUpdates = (host: string, items: ApplyItem[]) => post(hostPath(host, 'updates/apply'), { items });
export const rollBack = (host: string, container: string) => post(hostPath(host, 'updates/rollback'), { container });
export const unpin = (host: string, container: string) => post(hostPath(host, 'updates/unpin'), { container });

/** An update job's result: a line per container, also while it runs. */
export interface UpdateStep {
  container: string;
  /** waiting, running, done (healthy), rolledBack or failed */
  state: 'waiting' | 'running' | 'done' | 'rolledBack' | 'failed';
  step?: string;
  message?: string;
}
export interface UpdateJobResult {
  steps: UpdateStep[];
}

/** The steps an update takes, as the side panel lists them. */
export function updateSteps(u: ImageUpdate): { text: string; diff?: Diff }[] {
  const name = u.image.replace(/:[^:/]+$/, '');
  const steps: { text: string; diff?: Diff }[] = [];
  if (u.kind === 'build') {
    steps.push({ text: `Pull ${u.image} (the newer build of the same tag)` });
    steps.push({ text: `Recreate ${u.container} with the same settings` });
  } else {
    steps.push({ text: `Pull ${name}:${u.toTag}` });
    if (u.file) steps.push({ text: 'Change the image line in compose.yaml', diff: u.diff });
    steps.push({ text: `Recreate ${u.container}` + (u.project ? ` (project ${u.project})` : ' from its current settings') });
  }
  // With a health check, Docker decides: healthy, or unhealthy after the check's own
  // start period and retries. Without one, it only has to keep running.
  steps.push({ text: u.health ? 'Wait until Docker reports it healthy' : 'Check it\u2019s still running after 10 s' });
  steps.push({ text: u.kind === 'build' ? 'Keep the old image 7 days for Roll back' : `Keep ${u.image} 7 days for Roll back` });
  return steps;
}

/** The amber note under the steps: the database dump, or a major's breaking changes. */
export function updateWarning(u: ImageUpdate, backups?: string): string | undefined {
  if (u.db) {
    return backups
      ? `Database: Docklet saves a dump to ${backups.replace(/\/$/, '')}/${u.container} first.`
      : 'Database: no backups folder is mounted (DOCKLET_BACKUPS), so Docklet can\u2019t save a dump first.';
  }
  if (u.kind === 'major') return 'Breaking changes may be listed in the release notes.';
  return undefined;
}
