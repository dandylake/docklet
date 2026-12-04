// Background jobs (prune, disk usage) from GET /api/jobs and the "jobs" live topic.
// Jobs people started show as notifications with progress; closing one doesn't stop
// the job, and it comes back when the job ends (States board rules).
import { signal } from '@preact/signals';
import { get } from './api';
import { live } from './stream';
import { toast, update, dismiss } from '../components/Toasts';

export interface PruneFailure {
  name: string;
  message: string;
}

export interface Job {
  id: string;
  host: string;
  kind: string;
  title: string;
  quiet: boolean;
  state: 'running' | 'done' | 'failed';
  progress: number;
  step?: string;
  message?: string;
  detail?: string;
  error?: string;
  started: number;
  finished?: number;
  result?: { failed?: PruneFailure[] } & Record<string, unknown>;
}

/** Every known job by id. */
export const jobs = signal<Record<string, Job>>({});

/** Notification state per job: its toast, or that the person closed it. */
const shown = new Map<string, { toast?: number; closed?: boolean }>();

function put(j: Job) {
  jobs.value = { ...jobs.value, [j.id]: j };
  notify(j);
}

function notify(j: Job) {
  if (j.quiet) return;
  const s = shown.get(j.id) ?? {};
  shown.set(j.id, s);
  if (j.state === 'running') {
    if (s.closed) return;
    const body = j.step ?? 'Starting…';
    const progress = Math.max(0, j.progress);
    if (s.toast) update(s.toast, { body, progress });
    else
      s.toast = toast({ kind: 'info', title: j.title, body, progress, glyph: '…', onDismiss: () => (s.closed = true, (s.toast = undefined)) }).id;
    return;
  }
  // Finished: replace the progress toast, or bring one back if it was closed.
  if (s.toast) dismiss(s.toast);
  s.toast = undefined;
  if (s.closed === false) return; // already announced
  s.closed = false;
  const failed = j.result?.failed ?? [];
  if (j.state === 'failed') toast({ kind: 'err', title: `${j.title} failed`, body: j.error });
  else toast({ kind: failed.length ? 'warn' : 'ok', title: j.message || j.title, body: j.detail });
}

/** Starts following jobs; returns a stop function. */
export function watchJobs() {
  let seeded = false;
  const load = () =>
    get<Job[]>('/api/jobs')
      .then((list) => {
        const next: Record<string, Job> = {};
        for (const j of list) next[j.id] = j;
        jobs.value = next;
        for (const j of list) {
          // Jobs that finished before this page opened aren't announced again.
          if (!seeded && j.state !== 'running') shown.set(j.id, { closed: false });
          else notify(j);
        }
        seeded = true;
      })
      .catch(() => {});
  const off = live.subscribe('jobs', (m) => {
    if (m.type === 'resync') return void load();
    if (m.type === 'job') put(m.data as Job);
  });
  load();
  return off;
}

/** Calls fn when a job of this kind on this host finishes. */
export function onJobDone(host: string, kind: string, fn: (j: Job) => void) {
  let last = jobs.value;
  return jobs.subscribe((now) => {
    for (const id in now) {
      const j = now[id];
      if (j.host === host && j.kind === kind && j.state !== 'running' && last[id]?.state !== j.state) fn(j);
    }
    last = now;
  });
}

/** The running job of this kind on this host, if any. */
export function runningJob(host: string, kind: string): Job | undefined {
  return Object.values(jobs.value).find((j) => j.host === host && j.kind === kind && j.state === 'running');
}
