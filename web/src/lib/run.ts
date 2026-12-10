// The Run page's side of the API: the preview as it's typed, starting a run or a
// deploy as a background job, redeploying a stack, and a job's output (fetched, then
// followed on the job/{id} topic). Plus the small pure helpers the page draws with.
import { useEffect, useState } from 'preact/hooks';
import { type ApiError, get, hostPath, post } from './api';
import { type Job, jobs } from './jobs';
import { startPull } from './images';
import { live } from './stream';
import { notify } from '../components/Toasts';

export type Mode = 'run' | 'compose';

export interface PreviewRequest {
  mode: Mode;
  command?: string;
  project?: string;
  yaml?: string;
  pull?: boolean;
  /** Compose: replacing what a failed deploy from this page left. */
  replace?: boolean;
  /** Compose: values for the file's ${NAME} fill-ins, written in by the panel. */
  values?: Record<string, string>;
  /** Compose: the template the file came from, to count its use. */
  template?: string;
}

export interface Row {
  label: string;
  value: string;
}

export interface Check {
  level: 'info' | 'ok' | 'warn' | 'error';
  text: string;
  open?: { t: string; path: string };
  /** A published port that's taken, and the next free one up. */
  port?: number;
  suggest?: number;
}

export interface Preview {
  error?: string;
  rows: Row[];
  checks: Check[];
  ready: boolean;
  args?: string[];
  display?: string;
  name?: string;
  file?: string;
  openPort?: number;
}

/** A deploy job's result. */
export interface Deploy {
  mode: 'run' | 'compose' | 'redeploy';
  name?: string;
  image?: string;
  file?: string;
  openPort?: number;
  code: number;
  containerId?: string;
  containers?: number;
}

export interface Line {
  n: number;
  s: 'cmd' | 'out' | 'err';
  t: string;
}

export const previewRun = (host: string, req: PreviewRequest, signal?: AbortSignal) => post<Preview>(hostPath(host, 'run/preview'), req, { signal });

export const startRun = (host: string, req: PreviewRequest & { after?: string }) => post<Job>(hostPath(host, 'run'), req);

export const redeploy = (host: string, project: string) => post<Job>(hostPath(host, `stacks/${encodeURIComponent(project)}/redeploy`));

/**
 * A Compose container's Pull image and recreate: pulls its image, then redeploys its
 * project so the containers use it. Both run as background jobs with their own toasts.
 */
export async function pullAndRecreate(host: string, image: string, project: string) {
  let job: Job;
  try {
    job = await startPull(host, [image]);
  } catch (e) {
    notify.err("Couldn't start the pull", (e as ApiError).message);
    return;
  }
  const off = jobs.subscribe((all) => {
    const j = all[job.id];
    if (!j || j.state === 'running') return;
    // After the subscription returns: unsubscribing inside the first call is too early,
    // and `off` isn't assigned yet when the pull has already finished by then.
    setTimeout(() => off());
    if (j.state !== 'done') return;
    redeploy(host, project).catch((e) => notify.err(`Couldn't redeploy ${project}`, (e as ApiError).message));
  });
}

export const jobOutput = (id: string) => get<{ job: Job; lines: Line[] }>(`/api/jobs/${encodeURIComponent(id)}`);

/** Adds lines to what's known, in order, without duplicates (a line can come both ways). */
export function mergeLines(have: Line[], more: Line[]): Line[] {
  if (!more.length) return have;
  const byN = new Map(have.map((l) => [l.n, l]));
  for (const l of more) byN.set(l.n, l);
  return [...byN.values()].sort((a, b) => a.n - b.n);
}

/** A job's output: what it has so far, then each new line as it's published. */
export function useJobOutput(id: string | undefined): Line[] {
  const [lines, setLines] = useState<Line[]>([]);
  useEffect(() => {
    setLines([]);
    if (!id) return;
    let alive = true;
    const load = () =>
      jobOutput(id)
        .then((r) => alive && setLines((have) => mergeLines(have, r.lines)))
        .catch(() => {});
    // Subscribe first, so nothing falls between the fetch and the first event.
    const off = live.subscribe(`job/${id}`, (m) => {
      if (m.type === 'resync') return void load();
      if (m.type === 'line') setLines((have) => mergeLines(have, [m.data as Line]));
    });
    load();
    return () => {
      alive = false;
      off();
    };
  }, [id]);
  return lines;
}

/** Run… on an image row starts from `docker run -d --name <last part of the name> <image>`. */
export function runCommandFor(image: string): string {
  // An untagged image has only its ID to go by.
  const id = image.match(/^sha256:([0-9a-f]{12})[0-9a-f]*$/);
  if (id) return `docker run -d ${id[1]}`;
  const repo = image.split('@')[0];
  const last = repo.slice(repo.lastIndexOf('/') + 1);
  const name = last.split(':')[0].replace(/[^a-zA-Z0-9_.-]/g, '-').replace(/^[^a-zA-Z0-9]+/, '');
  return name ? `docker run -d --name ${name} ${image}` : `docker run -d ${image}`;
}

/** A YAML line split for colouring, as the board does: indent and list dash, key, rest. */
export function yamlParts(line: string): { indent: string; key: string; rest: string } {
  if (/^\s*#/.test(line)) return { indent: '', key: '', rest: line };
  const m = line.match(/^(\s*(?:- )?)([A-Za-z0-9_.-]+:)?(.*)$/)!;
  // "image: x" has a key; "- 8096:8096" and "x:y" without a space after the colon don't.
  if (m[2] && m[3] && !m[3].startsWith(' ')) return { indent: m[1], key: '', rest: m[2] + m[3] };
  return { indent: m[1], key: m[2] ?? '', rest: m[3] };
}

const HEX_ID = /^[0-9a-f]{64}$/;

/** How an output line shows: the command in blue, a finished step in green. */
export function lineView(l: Line, mode: Deploy['mode']): { text: string; tone?: 'blue' | 'green' } {
  if (l.s === 'cmd') return { text: l.t, tone: 'blue' };
  if (mode === 'run' && HEX_ID.test(l.t.trim())) return { text: `${l.t.trim().slice(0, 16)}… started`, tone: 'green' };
  if (/\b(Started|Running|Healthy)\s*$/.test(l.t)) return { text: l.t, tone: 'green' };
  return { text: l.t };
}

/** "41 s", "2 min 5 s": how long a deploy took. */
export function took(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  return s % 60 ? `${m} min ${s % 60} s` : `${m} min`;
}
