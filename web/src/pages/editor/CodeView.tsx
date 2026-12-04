// The text area of the editor page: one Monaco editor that switches between the open
// files' models (keeping each one's scroll and cursor), the diff view for Compare,
// and the plain textarea used when Monaco can't load.
import { useEffect, useRef } from 'preact/hooks';
import type * as Monaco from 'monaco-editor/editor/editor.api';
import { engine, model, monacoApi, plainRev, saveView, savedView, setPlain, value } from './buffers';

export interface Cursor {
  line: number;
  col: number;
  /** "Spaces: 2" or "Tab size: 4". */
  indent: string;
}

/** What the page can ask of the view. */
export interface ViewControl {
  toggleFind(): void;
  focus(): void;
}

export interface CodeViewProps {
  tabKey: string;
  readOnly: boolean;
  readOnlyMessage?: string;
  wrap: boolean;
  /** The text on disk, when comparing: shown left of the editor's. */
  compare: string | null;
  lang: string;
  onCursor: (c: Cursor) => void;
  onFind: (open: boolean) => void;
  onSave: () => void;
  control: { current: ViewControl | null };
}

export function CodeView(p: CodeViewProps) {
  return engine.value === 'ready' ? <MonacoView {...p} /> : <PlainView {...p} />;
}

const FONT = "'JetBrains Mono', ui-monospace, monospace";

function MonacoView(p: CodeViewProps) {
  const mon = monacoApi()!;
  const host = useRef<HTMLDivElement>(null);
  const diffHost = useRef<HTMLDivElement>(null);
  const ed = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null);
  const shown = useRef<string | null>(null);
  const props = useRef(p);
  props.current = p;

  const report = () => {
    const e = ed.current;
    const m = e?.getModel();
    const pos = e?.getPosition();
    if (!m || !pos) return;
    const o = m.getOptions();
    props.current.onCursor({ line: pos.lineNumber, col: pos.column, indent: o.insertSpaces ? `Spaces: ${o.tabSize}` : `Tab size: ${o.tabSize}` });
  };

  // One editor for the page's life.
  useEffect(() => {
    const e = mon.editor.create(host.current!, {
      model: null,
      theme: 'docklet',
      automaticLayout: true,
      fontFamily: FONT,
      fontSize: 13,
      lineHeight: 21,
      padding: { top: 8 },
      minimap: { enabled: true, renderCharacters: false, showSlider: 'mouseover' },
      scrollBeyondLastLine: false,
      renderLineHighlight: 'all',
      lineNumbersMinChars: 4,
      lineDecorationsWidth: 10,
      glyphMargin: false,
      overviewRulerBorder: false,
      hideCursorInOverviewRuler: true,
      fixedOverflowWidgets: true,
      scrollbar: { verticalScrollbarSize: 10, horizontalScrollbarSize: 10 },
      find: { addExtraSpaceOnTop: false, seedSearchStringFromSelection: 'selection' },
      wordWrap: p.wrap ? 'on' : 'off',
    });
    ed.current = e;
    e.addCommand(mon.KeyMod.CtrlCmd | mon.KeyCode.KeyS, () => props.current.onSave());
    e.onDidChangeCursorPosition(report);
    e.onDidChangeModelOptions(report);

    // The find widget's state drives the Find button.
    const find = e.getContribution('editor.contrib.findController') as unknown as {
      getState(): { isRevealed: boolean; onFindReplaceStateChange(fn: () => void): Monaco.IDisposable };
    } | null;
    find?.getState().onFindReplaceStateChange(() => props.current.onFind(find.getState().isRevealed));

    p.control.current = {
      toggleFind() {
        if (find?.getState().isRevealed) e.trigger('docklet', 'closeFindWidget', null);
        else void e.getAction('actions.find')?.run();
      },
      focus: () => e.focus(),
    };
    // JetBrains Mono may arrive after the editor measured its fallback.
    document.fonts?.ready.then(() => mon.editor.remeasureFonts());
    return () => {
      if (shown.current) saveView(shown.current, e.saveViewState());
      p.control.current = null;
      e.setModel(null);
      e.dispose();
      ed.current = null;
    };
  }, []);

  // Switching files keeps each one's cursor and scroll.
  useEffect(() => {
    const e = ed.current!;
    if (shown.current && shown.current !== p.tabKey) saveView(shown.current, e.saveViewState());
    const m = model(p.tabKey) ?? null;
    if (e.getModel() !== m) e.setModel(m);
    if (shown.current !== p.tabKey) {
      const v = savedView(p.tabKey);
      if (v) e.restoreViewState(v);
      shown.current = p.tabKey;
    }
    report();
    e.focus();
  }, [p.tabKey]);

  useEffect(() => {
    ed.current?.updateOptions({ wordWrap: p.wrap ? 'on' : 'off' });
  }, [p.wrap]);

  useEffect(() => {
    ed.current?.updateOptions({ readOnly: p.readOnly, readOnlyMessage: p.readOnlyMessage ? { value: p.readOnlyMessage } : undefined });
  }, [p.readOnly, p.readOnlyMessage]);

  // Compare: disk on the left (read-only), the editor's own model on the right, still editable.
  useEffect(() => {
    if (p.compare === null) return;
    const m = model(p.tabKey);
    if (!m) return;
    const original = mon.editor.createModel(p.compare, p.lang);
    const d = mon.editor.createDiffEditor(diffHost.current!, {
      theme: 'docklet',
      automaticLayout: true,
      fontFamily: FONT,
      fontSize: 13,
      lineHeight: 21,
      originalEditable: false,
      renderSideBySide: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      wordWrap: p.wrap ? 'on' : 'off',
      scrollbar: { verticalScrollbarSize: 10, horizontalScrollbarSize: 10 },
    });
    d.setModel({ original, modified: m });
    d.getModifiedEditor().addCommand(mon.KeyMod.CtrlCmd | mon.KeyCode.KeyS, () => props.current.onSave());
    d.getModifiedEditor().focus();
    return () => {
      d.setModel(null);
      d.dispose();
      original.dispose();
      ed.current?.focus();
    };
  }, [p.compare, p.tabKey]);

  const comparing = p.compare !== null;
  return (
    <>
      <div ref={host} class="edcode" hidden={comparing} />
      {comparing ? (
        <div class="edcmp" aria-hidden="true">
          <span>On disk</span>
          <span>Yours</span>
        </div>
      ) : null}
      <div ref={diffHost} class="edcode diff" hidden={!comparing} aria-label="Changes: on disk, left; yours, right" />
    </>
  );
}

/** The fallback: a textarea with the same text and saving; no highlighting or gutter marks. */
function PlainView(p: CodeViewProps) {
  const ta = useRef<HTMLTextAreaElement>(null);
  const props = useRef(p);
  props.current = p;

  const report = () => {
    const el = ta.current;
    if (!el) return;
    const before = el.value.slice(0, el.selectionStart);
    const line = before.split('\n').length;
    const col = before.length - before.lastIndexOf('\n');
    props.current.onCursor({ line, col, indent: '' });
  };

  useEffect(() => {
    const el = ta.current!;
    el.value = value(p.tabKey);
    el.setSelectionRange(0, 0);
    el.scrollTop = 0;
    report();
    el.focus();
  }, [p.tabKey, plainRev.value]);

  useEffect(() => {
    p.control.current = { toggleFind() {}, focus: () => ta.current?.focus() };
    return () => void (p.control.current = null);
  }, []);

  return (
    <textarea
      ref={ta}
      class="edplain"
      aria-label="File text"
      spellcheck={false}
      autocapitalize="off"
      autocomplete="off"
      wrap={p.wrap ? 'soft' : 'off'}
      readOnly={p.readOnly}
      onInput={(e) => setPlain(p.tabKey, (e.target as HTMLTextAreaElement).value)}
      onKeyUp={report}
      onClick={report}
    />
  );
}
