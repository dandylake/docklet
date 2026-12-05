// The editor's open files. The list survives a reload of the browser tab (session
// storage); the text lives in buffers.ts. Saving sends the version the file was
// read at, so a change made meanwhile on disk is caught (409) and shown in the
// conflict banner rather than overwritten. Coming back to the page or the browser
// tab also checks the file, so the banner can show before saving.
import { batch, effect, signal } from '@preact/signals';
import type { ApiError } from '../../lib/api';
import { detectLang, readText, type StackFile, TAIL_LINES, type TextFile, writeText } from '../../lib/editor';
import { type Entry, baseName, fsOp, statItem } from '../../lib/files';
import { notify } from '../../components/Toasts';
import { drop, hasBuffer, markSaved, openBuffer, renameBuffer, replaceText, setLanguage, value } from './buffers';

export interface TabRef {
  host: string;
  t: string;
  path: string;
}

export type TabStatus = 'idle' | 'loading' | 'ready' | 'binary' | 'too_large' | 'error';

export interface SaveProblem {
  code: string;
  message: string;
}

export interface Tab extends TabRef {
  key: string;
  status: TabStatus;
  error?: string;
  entry?: Entry;
  version?: string;
  encoding: string;
  eol: string;
  lang: string;
  /** Showing the last lines of a file too large to edit, read-only. */
  tail?: boolean;
  /** The editor's size limit, from a 413. */
  limit?: number;
  dirty: boolean;
  saving: boolean;
  /** The file changed on disk since it was read. */
  conflict?: { entry: Entry; version: string; text: string | null };
  /** Showing the conflict as a diff: disk on the left, the editor on the right. */
  comparing?: boolean;
  /** The last save was refused (permission, read-only, mounted). */
  saveError?: SaveProblem;
  /** The file is a stack's Compose file, which Save & redeploy can deploy. */
  stack?: StackFile;
}

export const tabKey = (r: TabRef) => `${r.host}\u0000${r.t}\u0000${r.path}`;

const KEY = 'docklet.editor.tabs';
function restored(): Tab[] {
  try {
    const refs = JSON.parse(sessionStorage.getItem(KEY) ?? '[]') as TabRef[];
    return refs.filter((r) => r && r.host && r.t && r.path).map(fresh);
  } catch {
    return [];
  }
}

function fresh(r: TabRef): Tab {
  return { host: r.host, t: r.t, path: r.path, key: tabKey(r), status: 'idle', encoding: '', eol: '', lang: detectLang(baseName(r.path)), dirty: false, saving: false };
}

export const tabs = signal<Tab[]>(restored());
effect(() => {
  const refs = tabs.value.map(({ host, t, path }) => ({ host, t, path }));
  sessionStorage.setItem(KEY, JSON.stringify(refs));
});

// Unsaved text lives in this page's memory: reloading or closing the browser tab asks first.
window.addEventListener('beforeunload', (e) => {
  if (tabs.value.some((t) => t.dirty)) {
    e.preventDefault();
    e.returnValue = '';
  }
});

export const tabOf = (key: string) => tabs.value.find((t) => t.key === key);

function patch(key: string, p: Partial<Tab>) {
  tabs.value = tabs.value.map((t) => (t.key === key ? { ...t, ...p } : t));
}

/** Adds a file's tab (after the active one) unless it's open; returns its key. */
export function openTab(r: TabRef, after?: string): string {
  const key = tabKey(r);
  if (tabOf(key)) return key;
  const list = [...tabs.value];
  const at = after ? list.findIndex((t) => t.key === after) : -1;
  list.splice(at >= 0 ? at + 1 : list.length, 0, fresh(r));
  tabs.value = list;
  return key;
}

/** Removes a tab and its text. Asking about unsaved changes is the page's job. */
export function closeTab(key: string) {
  drop(key);
  tabs.value = tabs.value.filter((t) => t.key !== key);
}

const dirtyFor = (key: string) => (d: boolean) => {
  const t = tabOf(key);
  if (t && t.dirty !== d) patch(key, { dirty: d });
};

/** Reads the file: text into its buffer, or one of the states that refuse to open it. */
export async function loadTab(key: string, opts: { force?: boolean; tail?: boolean } = {}) {
  const tab = tabOf(key);
  if (!tab) return;
  patch(key, { status: 'loading', error: undefined });
  try {
    const f = await readText(tab.host, tab.t, tab.path, { force: opts.force, tail: opts.tail ? TAIL_LINES : undefined });
    const lang = tab.status === 'idle' || tab.status === 'loading' ? detectLang(baseName(tab.path), f.text) : tab.lang;
    if (hasBuffer(key)) {
      replaceText(key, f.text);
      markSaved(key, f.text);
    } else {
      openBuffer(key, f.text, lang, dirtyFor(key));
    }
    patch(key, { status: 'ready', entry: f.entry, version: f.version, encoding: f.encoding, eol: f.eol, lang, tail: !!f.tail, stack: f.stack, dirty: false });
  } catch (e) {
    const err = e as ApiError;
    const entry = err.body?.entry as Entry | undefined;
    if (err.code === 'too_large') patch(key, { status: 'too_large', entry, limit: err.body?.limit as number });
    else if (err.code === 'binary' && !opts.tail) patch(key, { status: 'binary', entry });
    else patch(key, { status: 'error', error: err.message });
  }
}

export function setTabLang(key: string, lang: string) {
  setLanguage(key, lang);
  patch(key, { lang });
}

/** Problems saving that show as the "Couldn't save" state, edits kept. */
const REFUSED = new Set(['permission', 'read_only', 'mounted']);

/** Saves the editor's text. `force` overwrites a file that changed on disk. */
export async function saveTab(key: string, force = false): Promise<boolean> {
  const tab = tabOf(key);
  if (!tab || tab.status !== 'ready' || tab.tail || tab.saving || !tab.version) return false;
  const version = force && tab.conflict ? tab.conflict.version : tab.version;
  const text = value(key);
  patch(key, { saving: true });
  try {
    const s = await writeText(tab.host, tab.t, tab.path, version, { text, encoding: tab.encoding, eol: tab.eol });
    batch(() => {
      patch(key, { saving: false, version: s.version, entry: s.entry, conflict: undefined, comparing: false, saveError: undefined });
      markSaved(key, text);
    });
    return true;
  } catch (e) {
    const err = e as ApiError;
    if (err.code === 'conflict') {
      patch(key, { saving: false });
      await noticeChange(key, err.body?.version as string, err.body?.entry as Entry);
    } else if (err.code && REFUSED.has(err.code)) {
      patch(key, { saving: false, saveError: { code: err.code, message: err.message } });
    } else {
      patch(key, { saving: false });
      notify.err("Couldn't save " + baseName(tab.path), err.message + ' Your changes are still in the editor.');
    }
    return false;
  }
}

/**
 * The file on disk isn't what was read. With no unsaved changes the editor just
 * takes the new text (undoable); with some, the conflict banner asks.
 */
async function noticeChange(key: string, version?: string, entry?: Entry) {
  const tab = tabOf(key);
  if (!tab) return;
  let disk: TextFile | null = null;
  try {
    disk = await readText(tab.host, tab.t, tab.path, { force: true });
  } catch {
    // Too large now, or gone: the banner still says so; Compare has nothing to show.
  }
  const now = tabOf(key);
  if (!now || now.status !== 'ready') return;
  const v = disk?.version ?? version;
  if (!v || v === now.version) return;
  if (!now.dirty && disk) {
    batch(() => {
      replaceText(key, disk.text);
      markSaved(key, disk.text);
      patch(key, { version: disk.version, entry: disk.entry, conflict: undefined, encoding: disk.encoding, eol: disk.eol });
    });
    notify.info('Reloaded ' + baseName(now.path), 'It changed on disk, and you had no unsaved changes.');
    return;
  }
  patch(key, { conflict: { entry: disk?.entry ?? entry ?? now.entry!, version: v, text: disk?.text ?? null } });
}

/** Checks whether the file changed on disk: size or time first, then the content's version. */
export async function checkDisk(key: string) {
  const tab = tabOf(key);
  if (!tab || tab.status !== 'ready' || tab.tail || tab.saving || tab.conflict || !tab.entry) return;
  try {
    const s = await statItem(tab.host, tab.t, tab.path);
    const cur = tabOf(key);
    if (!cur?.entry || cur.saving) return;
    if (s.size !== cur.entry.size || s.mtime !== cur.entry.mtime) await noticeChange(key);
  } catch {
    // Gone or unreachable: saving will say so.
  }
}

/** The banner's Reload from disk: the editor takes the disk's text (Undo brings yours back). */
export async function reloadFromDisk(key: string) {
  const tab = tabOf(key);
  if (!tab) return;
  let disk: TextFile;
  try {
    disk = await readText(tab.host, tab.t, tab.path, { force: true });
  } catch (e) {
    notify.err("Couldn't reload " + baseName(tab.path), (e as ApiError).message);
    return;
  }
  batch(() => {
    replaceText(key, disk.text);
    markSaved(key, disk.text);
    patch(key, { version: disk.version, entry: disk.entry, encoding: disk.encoding, eol: disk.eol, conflict: undefined, comparing: false, saveError: undefined });
  });
}

export const setComparing = (key: string, on: boolean) => patch(key, { comparing: on });
export const clearSaveError = (key: string) => patch(key, { saveError: undefined });

/**
 * Save as a copy: creates the file, then saves the editor's text into it. The tab
 * then edits the copy, as Save As does in desktop editors.
 */
export async function saveCopy(key: string, path: string) {
  const tab = tabOf(key);
  if (!tab) return;
  const text = value(key);
  await fsOp(tab.host, 'newfile', { t: tab.t, path });
  const created = await readText(tab.host, tab.t, path, { force: true });
  const s = await writeText(tab.host, tab.t, path, created.version, { text, encoding: tab.encoding, eol: tab.eol });
  const ref = { host: tab.host, t: tab.t, path };
  const nk = tabKey(ref);
  // The copy takes the tab's place, keeping the text and its undo history.
  batch(() => {
    renameBuffer(key, nk, dirtyFor(nk));
    markSaved(nk, text);
    tabs.value = tabs.value.filter((t) => t.key !== nk).map((t) =>
      t.key === key ? { ...t, ...ref, key: nk, status: 'ready', version: s.version, entry: s.entry, dirty: false, saveError: undefined, conflict: undefined, comparing: false } : t,
    );
  });
  return ref;
}

/** Whether a tab's buffer exists (it was loaded in this page session). */
export const isLoaded = (key: string) => hasBuffer(key);
