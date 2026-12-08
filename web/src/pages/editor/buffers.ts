// The open files' text, kept outside the page so going back to Files and returning
// loses nothing. With Monaco each file is a model (its own undo history); when
// Monaco can't load, plain strings for the textarea fallback.
import { signal } from '@preact/signals';
import type * as Monaco from 'monaco-editor/editor/editor.api';
import { lineChanges, lines } from '../../lib/editor';

export type MonacoApi = typeof Monaco;

/**
 * Monaco's state: loading on first use, then ready, or failed (the textarea is used).
 * plain: a phone, where the textarea is used by choice and Monaco never loads.
 */
export const engine = signal<'idle' | 'loading' | 'ready' | 'failed' | 'plain'>('idle');
let mon: MonacoApi | null = null;
let loading: Promise<void> | null = null;

/** Loads Monaco once. Tests and the fallback pass a loader that fails. */
export function loadEngine(load: () => Promise<{ monaco: MonacoApi }> = () => import('./monaco')): Promise<void> {
  if (loading) return loading;
  engine.value = 'loading';
  loading = load().then(
    (m) => {
      mon = m.monaco;
      engine.value = 'ready';
    },
    () => {
      engine.value = 'failed';
    },
  );
  return loading;
}

/** Phones edit in a textarea with its own colouring: Monaco's touch editing fights iOS. */
export function plainEngine(): Promise<void> {
  if (loading) return loading;
  engine.value = 'plain';
  loading = Promise.resolve();
  return loading;
}

export const monacoApi = () => mon;

/** Bumped when the textarea's text is replaced from outside (Reload from disk). */
export const plainRev = signal(0);

/** For tests: forget the loaded engine and every buffer. */
export function resetBuffers() {
  for (const k of [...bufs.keys()]) drop(k);
  mon = null;
  loading = null;
  engine.value = 'idle';
}

interface Buf {
  saved: string;
  /** Monaco's version id at the last save; matching it means nothing changed. */
  savedAlt: number;
  model?: Monaco.editor.ITextModel;
  text?: string;
  view?: Monaco.editor.ICodeEditorViewState | null;
  marks?: string[];
  onDirty: (dirty: boolean) => void;
  timer?: ReturnType<typeof setTimeout>;
}
const bufs = new Map<string, Buf>();
let seq = 0;

export const hasBuffer = (key: string) => bufs.has(key);

/** Creates a file's buffer, or refreshes what it was saved as when it's already open. */
export function openBuffer(key: string, text: string, lang: string, onDirty: (dirty: boolean) => void) {
  const old = bufs.get(key);
  if (old) {
    old.onDirty = onDirty;
    return;
  }
  const b: Buf = { saved: text, savedAlt: 0, onDirty };
  if (mon) {
    // A path-like URI keeps models apart; the language comes from the picker, not the URI.
    b.model = mon.editor.createModel(text, lang, mon.Uri.parse(`docklet://file/${++seq}`));
    b.savedAlt = b.model.getAlternativeVersionId();
    b.model.onDidChangeContent(() => changed(b));
  } else {
    b.text = text;
  }
  bufs.set(key, b);
}

export const model = (key: string) => bufs.get(key)?.model;

/** The text as last saved (or read): the changed-line marks are measured against it. */
export const savedText = (key: string) => bufs.get(key)?.saved ?? '';

export function value(key: string): string {
  const b = bufs.get(key);
  if (!b) return '';
  return b.model ? b.model.getValue() : (b.text ?? '');
}

/** The textarea's edits. */
export function setPlain(key: string, text: string) {
  const b = bufs.get(key);
  if (!b || b.model) return;
  b.text = text;
  b.onDirty(text !== b.saved);
}

/** Replaces the whole text (reloading from disk). In Monaco it's one edit, so Undo brings back what was there. */
export function replaceText(key: string, text: string) {
  const b = bufs.get(key);
  if (!b) return;
  if (b.model) {
    if (b.model.getValue() === text) return;
    b.model.pushStackElement();
    b.model.pushEditOperations([], [{ range: b.model.getFullModelRange(), text }], () => null);
    b.model.pushStackElement();
  } else {
    b.text = text;
    plainRev.value++;
  }
}

/** Records what's on disk now; the unsaved state and gutter marks are measured against it. */
export function markSaved(key: string, text: string) {
  const b = bufs.get(key);
  if (!b) return;
  b.saved = text;
  if (b.model) {
    b.savedAlt = b.model.getValue() === text ? b.model.getAlternativeVersionId() : -1;
    measure(b);
  } else {
    b.onDirty((b.text ?? '') !== text);
  }
}

export function setLanguage(key: string, lang: string) {
  const m = bufs.get(key)?.model;
  if (m && mon) mon.editor.setModelLanguage(m, lang);
}

export const saveView = (key: string, view: Monaco.editor.ICodeEditorViewState | null) => {
  const b = bufs.get(key);
  if (b) b.view = view;
};
export const savedView = (key: string) => bufs.get(key)?.view ?? null;

/** Moves a buffer to another key (Save as a copy: the tab now edits the copy, undo history and all). */
export function renameBuffer(from: string, to: string, onDirty: (dirty: boolean) => void) {
  const b = bufs.get(from);
  if (!b || from === to) return;
  drop(to);
  bufs.delete(from);
  b.onDirty = onDirty;
  bufs.set(to, b);
}

export function drop(key: string) {
  const b = bufs.get(key);
  if (!b) return;
  clearTimeout(b.timer);
  b.model?.dispose();
  bufs.delete(key);
}

// Typing marks the file unsaved at once (unless it's back to the saved version), then
// a moment later compares the text and redraws the gutter's changed-line marks.
function changed(b: Buf) {
  const alt = b.model!.getAlternativeVersionId();
  b.onDirty(alt !== b.savedAlt);
  clearTimeout(b.timer);
  b.timer = setTimeout(() => measure(b), 200);
}

function measure(b: Buf) {
  const m = b.model;
  if (!m || m.isDisposed() || !mon) return;
  const now = m.getValue();
  b.onDirty(now !== b.saved);
  const decos: Monaco.editor.IModelDeltaDecoration[] = [];
  const green = '#2EBD85';
  for (const c of lineChanges(lines(b.saved), lines(now))) {
    const deleted = c.kind === 'deleted';
    decos.push({
      range: new mon.Range(c.start, 1, c.end, 1),
      options: {
        isWholeLine: true,
        marginClassName: 'gut-' + c.kind,
        overviewRuler: { color: deleted ? '#F0616D' : green, position: mon.editor.OverviewRulerLane.Left },
        minimap: deleted ? undefined : { color: green, position: mon.editor.MinimapPosition.Inline },
      },
    });
  }
  b.marks = m.deltaDecorations(b.marks ?? [], decos);
}
