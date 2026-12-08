// The upload queue (board 08's upload panel). Files go one at a time, in chunks of
// the agent's chunkSize, each sent with PATCH at its Upload-Offset. A chunk that
// fails is retried three times, picking up at the offset the agent has; after that
// the upload pauses with Resume. A name that's already there waits in the panel for
// Replace or Skip while the others go on. After a page reload the browser has lost
// the file, but choosing it again (same name, size and modified time) resumes from
// the agent's saved offset.
import { signal } from '@preact/signals';
import { ApiError, del, hostPath, post } from './api';
import type { Entry } from './files';
import { settings } from './settings';
import { notify } from '../components/Toasts';

export type UploadState = 'waiting' | 'sending' | 'asking' | 'paused' | 'done' | 'skipped' | 'cancelled' | 'failed';

export interface Upload {
  key: number;
  host: string;
  t: string;
  /** The folder it goes into, and its real path for what the panel says. */
  dir: string;
  real: string;
  /** Its name there; may hold folders ("photos/2026/a.jpg") from a dropped folder. */
  name: string;
  file: File;
  state: UploadState;
  sent: number;
  chunkSize: number;
  overwrite: boolean;
  /** Replaced a file without asking ("Confirm before overwriting" is off). */
  replaced?: boolean;
  id?: string;
  error?: string;
}

/** Every upload of this browser tab, newest last. */
export const uploads = signal<Upload[]>([]);

const RETRIES = 3;
const BACKOFF = [1000, 2000, 4000];

// ---- transport (swapped in tests) ----

export interface ChunkResult {
  status: number;
  body: Record<string, unknown>;
}
/** Sends one chunk; resolves with any HTTP answer and rejects only when the connection fails. */
export type ChunkSender = (url: string, offset: number, chunk: Blob, onProgress: (n: number) => void, signal: AbortSignal) => Promise<ChunkResult>;

const xhrSend: ChunkSender = (url, offset, chunk, onProgress, signal) =>
  new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('PATCH', url);
    x.setRequestHeader('X-Docklet', '1');
    x.setRequestHeader('Upload-Offset', String(offset));
    x.setRequestHeader('Content-Type', 'application/offset+octet-stream');
    x.upload.onprogress = (e) => onProgress(e.loaded);
    x.onload = () => {
      let body: Record<string, unknown> = {};
      try {
        body = JSON.parse(x.responseText);
      } catch {
        /* not JSON */
      }
      resolve({ status: x.status, body });
    };
    x.onerror = () => reject(new Error('Connection lost'));
    x.onabort = () => reject(new DOMException('Aborted', 'AbortError'));
    signal.addEventListener('abort', () => x.abort());
    x.send(chunk);
  });

let send: ChunkSender = xhrSend;
let sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
/** For tests: replace the network and the waits. */
export function setTransport(s: ChunkSender | null, wait?: (ms: number) => Promise<void>) {
  send = s ?? xhrSend;
  if (wait) sleep = wait;
}

// ---- events ----

type Listener = (u: Upload, entry?: Entry) => void;
const finished = new Set<Listener>();
/** Called as each upload ends in the folder (or a folder below it), for a fresh listing. */
export function onUploaded(fn: Listener) {
  finished.add(fn);
  return () => void finished.delete(fn);
}
const paused = new Set<Listener>();
/** Called when an upload pauses after its retries, for a notification when the panel isn't showing. */
export function onPaused(fn: Listener) {
  paused.add(fn);
  return () => void paused.delete(fn);
}

// ---- notifications while the panel isn't showing ----

/** How many upload panels are on screen; while one is, it says everything itself. */
export const panelsShown = signal(0);
let doneUnseen = 0;

paused.add((u) => {
  if (panelsShown.value) return;
  notify.err('Upload failed: ' + u.name, u.error, { label: 'Resume', run: () => resume(u.key) });
});
finished.add((u) => {
  if (panelsShown.value) return;
  doneUnseen++;
  if (uploads.value.some((x) => x.state === 'waiting' || x.state === 'sending')) return;
  const replaced = uploads.value.filter((x) => x.state === 'done' && x.replaced).length;
  notify.ok(doneUnseen === 1 ? `Uploaded ${u.name}` : `Uploaded ${doneUnseen} files`, 'into ' + u.real + (replaced ? `, replacing ${replaced === 1 ? '1 file' : replaced + ' files'} that ${replaced === 1 ? 'was' : 'were'} there` : ''));
  doneUnseen = 0;
});

// Closing the tab stops uploads: ask first. They resume when the same files are chosen again.
if (typeof window !== 'undefined')
  window.addEventListener('beforeunload', (e) => {
    if (uploads.value.some((u) => u.state === 'sending' || u.state === 'waiting')) e.preventDefault();
  });

// ---- the queue ----

let seq = 0;
let running = false;
const aborts = new Map<number, AbortController>();

function set(key: number, patch: Partial<Upload>) {
  uploads.value = uploads.value.map((u) => (u.key === key ? { ...u, ...patch } : u));
}
const get = (key: number) => uploads.value.find((u) => u.key === key);

/** Adds files to the queue: each with its name in the folder (which may hold subfolders). */
export function enqueue(host: string, t: string, dir: string, real: string, items: { file: File; name: string }[]) {
  const added: Upload[] = items.map(({ file, name }) => ({
    key: ++seq,
    host,
    t,
    dir,
    real,
    name,
    file,
    state: 'waiting',
    sent: 0,
    chunkSize: 0,
    overwrite: false,
  }));
  uploads.value = [...uploads.value, ...added];
  void pump();
}

/** Replace a name that's already there, or skip it. */
export function answer(key: number, replace: boolean) {
  if (replace) set(key, { state: 'waiting', overwrite: true, error: undefined });
  else set(key, { state: 'skipped' });
  void pump();
}

/** Go on with a paused or failed upload. */
export function resume(key: number) {
  set(key, { state: 'waiting', error: undefined });
  void pump();
}

/**
 * Hold an upload where it is: what arrived stays with the agent, and Resume goes
 * on from there. Waiting ones hold too, so the queue stops.
 */
export function pause(key: number) {
  const u = get(key);
  if (!u || (u.state !== 'sending' && u.state !== 'waiting')) return;
  aborts.get(key)?.abort();
  set(key, { state: 'paused', error: 'Paused. Resume goes on from where it stopped.' });
}

export function pauseAll() {
  for (const u of uploads.value) pause(u.key);
}

export function resumeAll() {
  for (const u of uploads.value) if (u.state === 'paused') set(u.key, { state: 'waiting', error: undefined });
  void pump();
}

/** Stop one upload and remove what arrived. */
export function cancel(key: number) {
  const u = get(key);
  if (!u || isFinished(u)) return;
  aborts.get(key)?.abort();
  set(key, { state: 'cancelled' });
  if (u.id) del(hostPath(u.host, 'fs/upload/' + u.id)).catch(() => {});
}

export function cancelAll() {
  for (const u of uploads.value) cancel(u.key);
}

/** Forget finished uploads: the panel's close button. */
export function clearFinished() {
  uploads.value = uploads.value.filter((u) => !isFinished(u));
}

export const isFinished = (u: Upload) => u.state === 'done' || u.state === 'skipped' || u.state === 'cancelled' || u.state === 'failed';
/** Still to do: sending, waiting, or waiting for an answer or for Resume. */
export const isActive = (u: Upload) => !isFinished(u);

async function pump() {
  if (running) return;
  running = true;
  try {
    for (;;) {
      const next = uploads.value.find((u) => u.state === 'waiting');
      if (!next) break;
      await run(next.key);
    }
  } finally {
    running = false;
  }
}

async function run(key: number) {
  const ac = new AbortController();
  aborts.set(key, ac);
  set(key, { state: 'sending', error: undefined });
  try {
    await upload(key, ac.signal);
  } catch (e) {
    if (ac.signal.aborted || get(key)?.state === 'cancelled') return;
    set(key, { state: 'failed', error: (e as Error).message || 'Something went wrong.' });
  } finally {
    aborts.delete(key);
  }
}

async function upload(key: number, signal: AbortSignal, restarts = 0): Promise<void> {
  let u = get(key)!;
  let created: { id: string; offset: number; chunkSize: number; done?: boolean; entry?: Entry };
  try {
    created = await post(hostPath(u.host, 'fs/upload'), {
      t: u.t,
      dir: u.dir,
      name: u.name,
      size: u.file.size,
      mtime: u.file.lastModified,
      overwrite: u.overwrite,
    });
  } catch (e) {
    if (e instanceof ApiError && e.code === 'exists') {
      if (!settings.value.confirmOverwrite) {
        set(key, { overwrite: true, replaced: true, error: undefined });
        return upload(key, signal, restarts);
      }
      set(key, { state: 'asking', error: undefined });
      return;
    }
    throw e;
  }
  if (signal.aborted) {
    // Cancelled while it was being made: remove it too. Paused, it stays for Resume.
    if (get(key)?.state === 'cancelled') del(hostPath(u.host, 'fs/upload/' + created.id)).catch(() => {});
    return;
  }
  set(key, { id: created.id, sent: created.offset, chunkSize: created.chunkSize });
  if (created.done) return finish(key, created.entry);

  let offset = created.offset;
  let failures = 0;
  const url = hostPath(u.host, 'fs/upload/' + created.id);
  while (offset < u.file.size) {
    u = get(key)!;
    if (u.state !== 'sending') return;
    const end = Math.min(u.file.size, offset + created.chunkSize);
    let res: ChunkResult;
    try {
      res = await send(url, offset, u.file.slice(offset, end), (n) => set(key, { sent: offset + n }), signal);
    } catch (e) {
      if (signal.aborted) return;
      res = { status: 0, body: { error: (e as Error).message } };
    }
    if (res.status === 200 || res.status === 201) {
      offset = Number(res.body.offset ?? end);
      failures = 0;
      set(key, { sent: offset });
      if (res.status === 201 || res.body.done) return finish(key, res.body.entry as Entry | undefined);
      continue;
    }
    if (res.status === 409 && res.body.code === 'offset') {
      // The agent has more (or less) than we thought: go on from there.
      offset = Number(res.body.offset);
      set(key, { sent: offset });
      continue;
    }
    if (res.status === 404 || res.status === 410 || (res.status === 409 && res.body.code !== 'busy')) {
      // The session is gone or can't go on (expired, removed, the volume moved): start again.
      if (restarts >= 2) throw new Error(String(res.body.error ?? 'The upload was lost.'));
      return upload(key, signal, restarts + 1);
    }
    // Retried: the connection, the server, a cut-off chunk, or an earlier try of it still arriving.
    if (res.status === 0 || res.status >= 500 || res.status === 408 || res.status === 429 || res.body.code === 'chunk_cut' || res.body.code === 'busy') {
      if (failures >= RETRIES) {
        const chunk = Math.floor(offset / created.chunkSize) + 1;
        const of = Math.ceil(u.file.size / created.chunkSize);
        const why = res.status === 0 ? 'Connection lost' : String(res.body.error ?? `The server answered ${res.status}`);
        set(key, { state: 'paused', sent: offset, error: `${why} at chunk ${chunk} of ${of}. Resuming continues from there.` });
        paused.forEach((fn) => fn(get(key)!));
        return;
      }
      await sleep(BACKOFF[failures++]);
      continue; // a 409 "offset" answer sets us right if part of the chunk arrived
    }
    throw new Error(String(res.body.error ?? `The server answered ${res.status}.`));
  }
}

function finish(key: number, entry?: Entry) {
  set(key, { state: 'done', sent: get(key)!.file.size });
  const u = get(key)!;
  finished.forEach((fn) => fn(u, entry));
}

// ---- what the panel shows ----

export function chunkInfo(u: Upload) {
  if (!u.chunkSize || u.file.size <= u.chunkSize) return null;
  const of = Math.ceil(u.file.size / u.chunkSize);
  return { n: Math.min(of, Math.floor(u.sent / u.chunkSize) + 1), of };
}

/** Bytes sent and to send, over everything not skipped or cancelled. */
export function totals(list: Upload[]) {
  let sent = 0;
  let size = 0;
  for (const u of list) {
    if (u.state === 'skipped' || u.state === 'cancelled') continue;
    sent += u.state === 'done' ? u.file.size : u.sent;
    size += u.file.size;
  }
  return { sent, size, pct: size ? Math.floor((sent / size) * 100) : 100 };
}

// ---- reading what was dropped ----

/** The files in a drop, with the paths of dropped folders kept ("photos/2026/a.jpg"). */
export async function droppedFiles(dt: DataTransfer): Promise<{ file: File; name: string }[]> {
  const entries = [...dt.items].map((i) => (i.kind === 'file' ? i.webkitGetAsEntry?.() : null));
  if (!entries.some(Boolean)) return [...dt.files].map((file) => ({ file, name: file.name }));
  const out: { file: File; name: string }[] = [];
  const walk = async (entry: FileSystemEntry, prefix: string): Promise<void> => {
    if (entry.isFile) {
      const file = await new Promise<File>((res, rej) => (entry as FileSystemFileEntry).file(res, rej));
      out.push({ file, name: prefix + entry.name });
      return;
    }
    const reader = (entry as FileSystemDirectoryEntry).createReader();
    // readEntries gives at most 100 at a time: read until it gives none.
    for (;;) {
      const batch = await new Promise<FileSystemEntry[]>((res, rej) => reader.readEntries(res, rej));
      if (!batch.length) break;
      for (const e of batch) await walk(e, prefix + entry.name + '/');
    }
  };
  for (const e of entries) if (e) await walk(e, '');
  return out;
}

/** The files picked in a file input. */
export const pickedFiles = (list: FileList) => [...list].map((file) => ({ file, name: file.webkitRelativePath || file.name }));
