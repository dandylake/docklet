// Background jobs (prune, disk usage, pulls) from GET /api/jobs and the "jobs" live topic.
// Jobs people started show as notifications with progress; closing one doesn't stop
// the job, and it comes back when the job ends (States board rules).
import { signal } from '@preact/signals';
import { type ApiError, get, post } from './api';
import { live } from './stream';
import { toast, update, dismiss, notify as say } from '../components/Toasts';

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
  cancellable?: boolean;
  state: 'running' | 'done' | 'failed' | 'cancelled';
  progress: number;
  step?: string;
  message?: string;
  detail?: string;
  error?: string;
  started: number;
  finished?: number;
  result?: { failed?: PruneFailure[] } & Record<string, unknown>;
}

/**
 * Opens a job's output, for kinds that have a view (deploys: the Run dialog). The app
 * fills this in, so the finished notification can offer "View output".
 */
export const jobViewers: Record<string, (j: Job) => void> = {};

/** Every known job by id. */
export const jobs = signal<Record<string, Job>>({});

/** Notification state per job: its toast, or that the person closed it. */
const shown = new Map<string, { toast?: number; closed?: boolean; held?: boolean; last?: number }>();

function put(j: Job) {
  jobs.value = { ...jobs.value, [j.id]: j };
  notify(j);
}

function notify(j: Job) {
  if (j.quiet) return;
  const s = shown.get(j.id) ?? {};
  shown.set(j.id, s);
  if (s.held) {
    // A dialog is showing this job; it says how it ended.
    if (j.state !== 'running') s.closed = false;
    return;
  }
  if (j.state === 'running') {
    if (s.closed) return;
    const body = j.step ?? 'Starting…';
    const progress = Math.max(0, j.progress);
    if (s.toast) update(s.toast, { body, progress });
    else
      s.toast = toast({
        kind: 'info',
        title: j.title,
        body,
        progress,
        glyph: j.kind === 'pull' ? '↓' : '…',
        action: j.cancellable ? { label: 'Cancel', run: () => void cancelJob(j.id) } : undefined,
        onDismiss: () => (s.closed = true, (s.toast = undefined)),
      }).id;
    return;
  }
  // Finished: replace the progress toast, or bring one back if it was closed.
  if (s.toast) dismiss(s.toast);
  s.toast = undefined;
  if (s.closed === false) return; // already announced
  s.closed = false;
  const failed = j.result?.failed ?? [];
  const view = jobViewers[j.kind];
  const action = view ? { label: 'View output', run: () => view(j) } : undefined;
  if (j.state === 'cancelled') s.last = toast({ kind: 'info', title: cancelledTitle(j), body: cancelledBody(j), action }).id;
  else if (j.state === 'failed') s.last = toast({ kind: 'err', title: failedTitle(j), body: j.error, action }).id;
  else s.last = toast({ kind: failed.length ? 'warn' : 'ok', title: j.message || j.title, body: j.detail, action }).id;
}

// "Running web", "Deploying media", "Redeploying media", "Pulling nginx:1.27".
const VERBS: [RegExp, string][] = [
  [/^Running /, 'run '],
  [/^Deploying /, 'deploy '],
  [/^Redeploying /, 'redeploy '],
  [/^Pulling /, 'pull '],
];

/** "Couldn't pull nginx:1.27", "Couldn't deploy media". */
export function failedTitle(j: Job) {
  for (const [re, verb] of VERBS) if (re.test(j.title)) return "Couldn't " + verb + j.title.replace(re, '');
  return `${j.title} failed`;
}

/** "Cancelled pulling nginx:1.27", "Cancelled deploying media". */
export function cancelledTitle(j: Job) {
  if (/^(Pulling|Running|Deploying|Redeploying) /.test(j.title)) return 'Cancelled ' + j.title[0].toLowerCase() + j.title.slice(1);
  return 'Cancelled: ' + j.title;
}

/** For a pull of several images, how many got done first; for a deploy, what may be left. */
export function cancelledBody(j: Job) {
  if (j.kind === 'deploy') return (j.result as { mode?: string } | undefined)?.mode === 'run' ? undefined : 'Some containers may have started.';
  const r = j.result as { refs?: string[]; updated?: string[] | null; current?: string[] | null } | undefined;
  const n = r?.refs?.length ?? 0;
  if (n < 2) return undefined;
  const got = (r?.updated?.length ?? 0) + (r?.current?.length ?? 0);
  return got ? `${got} of ${n} were pulled before it stopped.` : 'None were pulled.';
}

/** Asks a running job to stop. It ends as "cancelled" on the jobs topic. */
export async function cancelJob(id: string) {
  try {
    await post(`/api/jobs/${encodeURIComponent(id)}/cancel`);
  } catch (e) {
    say.err("Couldn't cancel", (e as ApiError).message);
  }
}

/**
 * Keeps a job's notification hidden while a dialog shows its progress. The returned
 * function lets it go: a job still running gets its progress notification then, and
 * one that ended while held isn't announced again.
 */
export function holdNotice(id: string) {
  const s = shown.get(id) ?? {};
  shown.set(id, s);
  s.held = true;
  for (const t of [s.toast, s.last]) if (t) dismiss(t);
  s.toast = s.last = undefined;
  if (jobs.value[id] && jobs.value[id].state !== 'running') s.closed = false;
  return () => {
    s.held = false;
    const j = jobs.value[id];
    if (j?.state === 'running') notify(j);
  };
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
      // A copy between hosts runs on the host the items came from, and writes to toHost.
      const here = j.host === host || (j.result as { toHost?: string } | undefined)?.toHost === host;
      if (here && j.kind === kind && j.state !== 'running' && last[id]?.state !== j.state) fn(j);
    }
    last = now;
  });
}

/** The running job of this kind on this host, if any. */
export function runningJob(host: string, kind: string): Job | undefined {
  return Object.values(jobs.value).find((j) => j.host === host && j.kind === kind && j.state === 'running');
}
