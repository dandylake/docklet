// The editor on a phone (boards Mobile · Editor, Find and replace, Save): full
// screen, sized to the part above the on-screen keyboard. A header with back, the
// name and an unsaved dot, the folder, Find and Save; a line with the language,
// encoding, line endings, indent and lines changed; the text in a plain textarea
// over a coloured copy, with line numbers that stay put when it scrolls sideways
// and green bars by changed lines; a line saying whether a Compose file is valid;
// and the key bar. Monaco never loads on a phone (M7 question 2).
import { Component } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { LANGS, langLabel, lineChanges, lines as splitLines } from '../../lib/editor';
import { baseName, parentPath, realPath } from '../../lib/files';
import { plural } from '../../lib/format';
import { previewRun, redeploy } from '../../lib/run';
import { viewportHeight, viewportTop } from '../../lib/viewport';
import { KeyBar, type Key, indentLines, toggleComment, typeText } from '../../components/KeyBar';
import { openActions } from '../../components/RowMenu';
import { Sheet } from '../../components/Sheet';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { TextInput } from '../../components/form';
import { notify } from '../../components/Toasts';
import { ArrowDownIcon, CheckIcon, ChevronDown, ChevronLeft, CloseIcon, KeyboardDownIcon, MenuLinesIcon, RedoIcon, SearchIcon, UndoIcon } from '../../components/icons';
import { filesHref, locationName, locations } from '../files/Files';
import { plainRev, savedText, setPlain, value } from './buffers';
import { Banners, closeTabAsking, pickTab, Refusal } from './Editor';
import { commentPrefix, detectIndent, findAll, findRegExp, type FindOptions, lineAt, lineStarts, lineTokens, replaceAll, replacement, type Token } from './phoneText';
import { saveTab, setTabLang, type Tab, tabs } from './tabs';

/** Each line's height in the code, in px: the gutter and the textarea must agree. */
const LH = 21;

interface Snap {
  text: string;
  a: number;
  b: number;
}

export function MobileEditor(p: { tab: Tab }) {
  const { tab } = p;
  const key = tab.key;
  const name = baseName(tab.path);
  const ready = tab.status === 'ready';
  const editable = ready && !tab.tail;
  const ta = useRef<HTMLTextAreaElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const [text, setText] = useState(() => value(key));
  const [cursor, setCursor] = useState({ line: 1, col: 1, a: 0 });
  const [finding, setFinding] = useState(false);

  // ---- undo: the key bar's edits aren't the browser's to undo, so the editor keeps its own ----
  const hist = useRef<{ past: Snap[]; future: Snap[]; cur: Snap; at: number }>({ past: [], future: [], cur: { text: '', a: 0, b: 0 }, at: 0 });
  const snap = (el: HTMLTextAreaElement): Snap => ({ text: el.value, a: el.selectionStart, b: el.selectionEnd });

  // The textarea holds the text; it's filled when the file opens or is reloaded from disk.
  useEffect(() => {
    const el = ta.current;
    const v = value(key);
    setText(v);
    if (!el) return;
    el.value = v;
    el.setSelectionRange(0, 0);
    hist.current = { past: [], future: [], cur: snap(el), at: 0 };
    if (scroller.current) scroller.current.scrollTop = 0;
  }, [key, ready, plainRev.value]);

  const report = () => {
    const el = ta.current;
    if (!el) return;
    const before = el.value.slice(0, el.selectionStart);
    const line = before.split('\n').length;
    setCursor({ line, col: before.length - before.lastIndexOf('\n'), a: el.selectionStart });
  };
  useEffect(() => {
    const onSel = () => document.activeElement === ta.current && report();
    document.addEventListener('selectionchange', onSel);
    return () => document.removeEventListener('selectionchange', onSel);
  }, []);

  const onInput = (e: Event) => {
    const el = ta.current!;
    const h = hist.current;
    const typing = typeof InputEvent !== 'undefined' && e instanceof InputEvent && /^(insert|delete)/.test(e.inputType);
    // A burst of typing is one step; a key-bar edit is always its own.
    if (!typing || Date.now() - h.at > 800) {
      h.past.push(h.cur);
      if (h.past.length > 300) h.past.shift();
    }
    h.future = [];
    h.cur = snap(el);
    h.at = typing ? Date.now() : 0;
    setText(el.value);
    setPlain(key, el.value);
    report();
  };
  // Where the cursor was before a typed change, so Undo puts it back there.
  const onBeforeInput = () => {
    const el = ta.current!;
    const h = hist.current;
    if (el.value === h.cur.text) h.cur = snap(el);
  };
  const restore = (s: Snap) => {
    const el = ta.current!;
    el.value = s.text;
    el.setSelectionRange(s.a, s.b);
    setText(s.text);
    setPlain(key, s.text);
    report();
  };
  const undo = () => {
    const h = hist.current;
    const s = h.past.pop();
    if (!s) return;
    h.future.push(h.cur);
    h.cur = s;
    h.at = 0;
    restore(s);
  };
  const redo = () => {
    const h = hist.current;
    const s = h.future.pop();
    if (!s) return;
    h.past.push(h.cur);
    h.cur = s;
    h.at = 0;
    restore(s);
  };
  /** Replaces part of the text as one undoable step. */
  const edit = (from: number, to: number, by: string, select = false) => {
    const el = ta.current;
    if (!el) return;
    el.dispatchEvent(new Event('beforeinput', { bubbles: true }));
    el.setRangeText(by, from, to, select ? 'select' : 'end');
    el.dispatchEvent(new Event('input', { bubbles: true }));
  };

  // ---- what the lines say: changes, indent, the file's figures ----
  const [changes, setChanges] = useState<ReturnType<typeof lineChanges>>([]);
  useEffect(() => {
    const id = setTimeout(() => setChanges(lineChanges(splitLines(savedText(key)), splitLines(text))), 200);
    return () => clearTimeout(id);
  }, [text, key, tab.version]);
  const changed = useMemo(() => {
    const s = new Set<number>();
    for (const c of changes) if (c.kind !== 'deleted') for (let i = c.start; i <= c.end; i++) s.add(i);
    return s;
  }, [changes]);
  const indent = useMemo(() => detectIndent(text), [text]);
  const lines = useMemo(() => text.split('\n'), [text]);
  const starts = useMemo(() => lineStarts(text), [text]);

  // ---- find and replace ----
  const [opts, setOpts] = useState<FindOptions>({ query: '', matchCase: false, word: false, regex: false });
  const [by, setBy] = useState('');
  const [at, setAt] = useState(0);
  const re = useMemo(() => (finding ? findRegExp(opts) : null), [finding, opts]);
  const matches = useMemo(() => (re instanceof RegExp ? findAll(text, re) : []), [re, text]);
  const cur = matches.length ? Math.min(at, matches.length - 1) : -1;
  // The match after the cursor is the first one shown.
  useEffect(() => {
    if (!matches.length) return;
    const i = matches.findIndex((m) => m[0] >= cursor.a);
    setAt(i < 0 ? 0 : i);
  }, [opts]);
  // Marks per line: [from, to, current].
  const marks = useMemo(() => {
    const out = new Map<number, [number, number, boolean][]>();
    matches.forEach(([s, e], i) => {
      let ln = lineAt(starts, s);
      while (ln < starts.length && starts[ln] < e) {
        const ls = starts[ln];
        const le = ln + 1 < starts.length ? starts[ln + 1] - 1 : text.length;
        const list = out.get(ln) ?? [];
        list.push([Math.max(s, ls) - ls, Math.min(e, le) - ls, i === cur]);
        out.set(ln, list);
        ln++;
      }
    });
    return out;
  }, [matches, starts, cur]);
  useEffect(() => {
    if (cur < 0) return;
    scroller.current?.querySelector('mark.on')?.scrollIntoView?.({ block: 'center', inline: 'nearest' });
  }, [cur, finding, matches]);
  const step = (d: number) => matches.length && setAt((cur + d + matches.length) % matches.length);
  const replaceOne = () => {
    if (cur < 0 || !(re instanceof RegExp)) return;
    const m = matches[cur];
    edit(m[0], m[1], replacement(text, m, re, by, opts.regex));
  };
  const replaceEvery = () => {
    if (!(re instanceof RegExp) || !matches.length) return;
    const r = replaceAll(text, re, by, opts.regex);
    edit(0, text.length, r.text);
    ta.current?.setSelectionRange(0, 0);
    notify.ok(`Replaced ${plural(r.count, 'match', 'matches')}`);
  };

  // ---- Compose: is the file one docker compose accepts? ----
  const stack = tab.stack && tab.stack.uses === name ? tab.stack : undefined;
  const valid = useComposeCheck(tab.host, stack?.project, ready ? text : '');

  // ---- keys ----
  const goToLine = (n: number) => {
    const el = ta.current;
    if (!el) return;
    const i = Math.max(1, Math.min(n, starts.length)) - 1;
    el.focus({ preventScroll: true });
    el.setSelectionRange(starts[i], starts[i]);
    if (scroller.current) scroller.current.scrollTop = Math.max(0, i * LH - scroller.current.clientHeight / 3);
    report();
  };
  const keys: Key[] = [
    { label: 'Undo', icon: <UndoIcon size={18} />, onPress: undo, disabled: !editable },
    { label: 'Redo', icon: <RedoIcon size={18} />, onPress: redo, disabled: !editable },
    { label: 'Indent', text: '⇥', onPress: () => indentLines(ta.current, 1, indent.unit), disabled: !editable },
    { label: 'Outdent', text: '⇤', onPress: () => indentLines(ta.current, -1, indent.unit), disabled: !editable },
    { label: 'Dash', text: '-', onPress: () => typeText(ta.current, '- '), disabled: !editable },
    { label: 'Colon', text: ':', onPress: () => typeText(ta.current, ': '), disabled: !editable },
    { label: 'Quote', text: '"', onPress: () => typeText(ta.current, '""', 1), disabled: !editable },
    { label: 'Hash', text: '#', onPress: () => typeText(ta.current, '#'), disabled: !editable },
    { label: 'Toggle comment', text: '//', onPress: () => toggleComment(ta.current, commentPrefix(tab.lang)), disabled: !editable },
    { label: 'Go to line', icon: <MenuLinesIcon size={18} />, onPress: () => openDialog((close) => <GoToLine count={starts.length} onGo={goToLine} onClose={close} />), disabled: !ready },
    { label: 'Hide keyboard', icon: <KeyboardDownIcon size={18} />, onPress: () => ta.current?.blur() },
  ];
  const onKeyDown = (e: KeyboardEvent) => {
    const mod = e.ctrlKey || e.metaKey;
    if (mod && e.key.toLowerCase() === 'z') (e.preventDefault(), e.shiftKey ? redo() : undo());
    else if (mod && e.key.toLowerCase() === 'y') (e.preventDefault(), redo());
    else if (mod && e.key.toLowerCase() === 'f') (e.preventDefault(), setFinding(true));
    else if (e.key === 'Tab' && !mod && !e.altKey) (e.preventDefault(), indentLines(ta.current, e.shiftKey ? -1 : 1, indent.unit));
  };

  // ---- saving ----
  const save = () => {
    if (!tab.dirty || tab.saving || !editable) return;
    if (stack) openDialog((close) => <SaveSheet tab={tab} project={stack.project} onClose={close} />);
    else void saveTab(key);
  };

  // ---- the header's figures ----
  const locs = locations.value[tab.host]?.data;
  const folder = locs?.folders.find((f) => f.t === tab.t);
  const dir = parentPath(tab.path);
  const where = folder ? realPath(folder.path, dir) : `${locationName(locs, tab.t)}:${dir}`;
  const added = [...changed].length;
  const others = tabs.value.filter((x) => x.key !== key);
  const openOthers = () =>
    openActions({
      title: 'Open files',
      sub: plural(tabs.value.length, 'file'),
      actions: [
        ...others.map((x) => ({ label: baseName(x.path) + (x.dirty ? ' ·  unsaved' : ''), meta: parentPath(x.path), onSelect: () => pickTab(x.key) })),
        { label: `Close ${name}`, icon: <CloseIcon size={16} />, onSelect: () => closeTabAsking(key, key) },
      ],
    });
  const pickLang = () =>
    openActions({
      title: 'Language',
      sub: name,
      actions: LANGS.map((l) => ({ label: l.label, primary: l.id === tab.lang, onSelect: () => setTabLang(key, l.id) })),
    });

  const h = viewportHeight.value;
  return (
    <section class="medit" aria-label={'Editing ' + name} style={h ? `top: ${viewportTop.value}px; height: ${h}px` : undefined}>
      <header class="mehead">
        <a class="meback" href={filesHref(tab.t, dir, tab.host)} aria-label="Back to Files">
          <ChevronLeft size={22} />
        </a>
        <span class="metitle">
          <b>
            <span>{name}</span>
            {tab.dirty ? <i class="medot" role="img" aria-label="Unsaved changes" /> : null}
          </b>
          <span class="mono lead-ellipsis">{`‎${where}‎`}</span>
        </span>
        <button type="button" class="mhbtn icon" aria-label="Find and replace" aria-pressed={finding} disabled={!ready} onClick={() => setFinding(!finding)}>
          <SearchIcon size={18} />
        </button>
        <button type="button" class={'mesave' + (tab.dirty ? ' on' : '')} disabled={!editable || !tab.dirty || tab.saving} onClick={save}>
          {tab.saving ? 'Saving…' : tab.dirty || !editable ? 'Save' : 'Saved'}
        </button>
      </header>
      <div class="meinfo">
        <button type="button" class="melang" aria-label={'Language: ' + langLabel(tab.lang)} disabled={!ready} onClick={pickLang}>
          {langLabel(tab.lang)}
        </button>
        {ready ? (
          <>
            <span>{tab.encoding || 'UTF-8'}</span>
            <span>{tab.eol || 'LF'}</span>
            {indent.label ? <span>{indent.label}</span> : null}
            {added ? <span class="amber">+{plural(added, 'line')}</span> : null}
            {tab.tail ? <span class="amber">Read-only</span> : null}
          </>
        ) : null}
        {others.length ? (
          <button type="button" class="memore" aria-haspopup="dialog" onClick={openOthers}>
            {others.length} more open
            <ChevronDown size={11} />
          </button>
        ) : null}
      </div>
      {finding && ready ? (
        <FindPanel
          opts={opts}
          setOpts={setOpts}
          by={by}
          setBy={setBy}
          count={matches.length}
          index={cur}
          error={typeof re === 'string' ? re : ''}
          onStep={step}
          onReplace={replaceOne}
          onAll={replaceEvery}
          readOnly={!editable}
          onClose={() => setFinding(false)}
        />
      ) : null}
      <div class="mebanners">
        <Banners tab={tab} focus={() => ta.current?.focus()} noCompare />
      </div>
      {ready ? (
        <div class="mecode" ref={scroller}>
          <div class="megut" aria-hidden="true">
            {lines.map((_, i) => (
              <span key={i} class={changed.has(i + 1) ? 'chg' : undefined}>
                {i + 1}
              </span>
            ))}
          </div>
          <div class="mebody">
            <pre aria-hidden="true">
              {lines.map((l, i) => (
                <CodeLine key={i} text={l} lang={tab.lang} marks={marks.get(i)} cur={i === cursor.line - 1} />
              ))}
            </pre>
            <textarea
              ref={ta}
              aria-label={'Text of ' + name}
              wrap="off"
              spellcheck={false}
              autocapitalize="off"
              autocomplete="off"
              autocorrect="off"
              readOnly={!editable}
              onBeforeInput={onBeforeInput}
              onInput={onInput}
              onKeyDown={onKeyDown}
              onClick={report}
            />
          </div>
        </div>
      ) : (
        <div class="merefuse">
          <Refusal tab={tab} />
        </div>
      )}
      <div class="mestatus">
        {valid ? (
          <span class={'mevalid ' + valid.tone} role="status">
            {valid.tone === 'green' ? <CheckIcon size={13} /> : valid.tone === 'red' ? <CloseIcon size={13} /> : null}
            <span>{valid.text}</span>
          </span>
        ) : (
          <span />
        )}
        {ready ? (
          <span class="mepos">
            Ln {cursor.line}, Col {cursor.col}
          </span>
        ) : null}
      </div>
      {editable ? <KeyBar keys={keys} label="Extra keys" /> : null}
    </section>
  );
}

/** A line of the coloured copy; redrawn only when its text, marks or the cursor line change. */
class CodeLine extends Component<{ text: string; lang: string; marks?: [number, number, boolean][]; cur: boolean }> {
  shouldComponentUpdate(n: CodeLine['props']) {
    const p = this.props;
    return n.text !== p.text || n.lang !== p.lang || n.cur !== p.cur || JSON.stringify(n.marks) !== JSON.stringify(p.marks);
  }
  render() {
    const { text, lang, marks, cur } = this.props;
    return <div class={cur ? 'cur' : undefined}>{text ? paint(lineTokens(text, lang), marks) : ' '}</div>;
  }
}

/** Tokens as spans, with the find marks cut into them. */
function paint(tokens: Token[], marks?: [number, number, boolean][]) {
  const out: preact.ComponentChildren[] = [];
  let pos = 0;
  tokens.forEach((t, ti) => {
    const end = pos + t.text.length;
    const cuts = new Set([pos, end]);
    for (const [s, e] of marks ?? []) {
      if (s > pos && s < end) cuts.add(s);
      if (e > pos && e < end) cuts.add(e);
    }
    const at = [...cuts].sort((a, b) => a - b);
    for (let i = 0; i < at.length - 1; i++) {
      const piece = t.text.slice(at[i] - pos, at[i + 1] - pos);
      const m = marks?.find(([s, e]) => at[i] >= s && at[i + 1] <= e);
      const span = t.cls ? (
        <span key={`${ti}.${i}`} class={t.cls}>
          {piece}
        </span>
      ) : (
        piece
      );
      out.push(
        m ? (
          <mark key={`m${ti}.${i}`} class={m[2] ? 'on' : undefined}>
            {span}
          </mark>
        ) : (
          span
        ),
      );
    }
    pos = end;
  });
  return out;
}

/** "✓ Valid Compose file", from docker compose config on the host, a moment after typing stops. */
function useComposeCheck(host: string, project: string | undefined, text: string) {
  const [state, setState] = useState<{ tone: 'green' | 'red' | 'muted'; text: string } | null>(null);
  useEffect(() => {
    if (!project || !text) return setState(null);
    const ac = new AbortController();
    const id = setTimeout(() => {
      setState((s) => (s ? { ...s, tone: s.tone === 'red' ? 'red' : 'muted', text: s.tone === 'red' ? s.text : 'Checking…' } : { tone: 'muted', text: 'Checking…' }));
      previewRun(host, { mode: 'compose', project, yaml: text, replace: true }, ac.signal).then(
        (pv) => {
          // compose config's complaint comes back as the only check, before any rows.
          const problem = pv.error || (!pv.rows?.length ? pv.checks?.find((c) => c.level === 'error')?.text : '');
          setState(problem ? { tone: 'red', text: problem } : { tone: 'green', text: 'Valid Compose file' });
        },
        (e) => !ac.signal.aborted && setState({ tone: 'muted', text: "Couldn't check: " + (e as ApiError).message }),
      );
    }, 700);
    return () => {
      clearTimeout(id);
      ac.abort();
    };
  }, [host, project, text]);
  return state;
}

function FindPanel(p: {
  opts: FindOptions;
  setOpts: (o: FindOptions) => void;
  by: string;
  setBy: (v: string) => void;
  count: number;
  index: number;
  error: string;
  onStep: (d: number) => void;
  onReplace: () => void;
  onAll: () => void;
  readOnly: boolean;
  onClose: () => void;
}) {
  const { opts } = p;
  const toggle = (k: 'matchCase' | 'word' | 'regex', label: string, text: string) => (
    <button type="button" class="metog" aria-pressed={opts[k]} aria-label={label} onClick={() => p.setOpts({ ...opts, [k]: !opts[k] })}>
      {text}
    </button>
  );
  const counted = p.error ? 'Bad pattern' : !opts.query ? '' : p.count ? `${p.index + 1} of ${p.count}` : 'No results';
  return (
    <div class="mefind" role="search" aria-label="Find and replace">
      <div class="mefrow">
        <label class="mefield">
          <input
            type="search"
            aria-label="Find"
            placeholder="Find"
            value={opts.query}
            autoFocus
            autocapitalize="off"
            autocomplete="off"
            spellcheck={false}
            onInput={(e) => p.setOpts({ ...opts, query: e.currentTarget.value })}
            onKeyDown={(e) => {
              if (e.key === 'Enter') (e.preventDefault(), p.onStep(e.shiftKey ? -1 : 1));
              else if (e.key === 'Escape') p.onClose();
            }}
          />
          <span class={'mecount' + (p.error ? ' red' : '')} role="status" title={p.error || undefined}>
            {counted}
          </span>
        </label>
        <button type="button" class="mesq" aria-label="Previous match" disabled={!p.count} onClick={() => p.onStep(-1)}>
          <ArrowDownIcon size={16} style="transform: rotate(180deg)" />
        </button>
        <button type="button" class="mesq" aria-label="Next match" disabled={!p.count} onClick={() => p.onStep(1)}>
          <ArrowDownIcon size={16} />
        </button>
      </div>
      {p.readOnly ? null : (
        <div class="mefrow">
          <label class="mefield">
            <input type="text" aria-label="Replace with" placeholder="Replace with" value={p.by} autocapitalize="off" autocomplete="off" spellcheck={false} onInput={(e) => p.setBy(e.currentTarget.value)} />
          </label>
          <button type="button" class="mebtn" disabled={!p.count} onClick={p.onReplace}>
            Replace
          </button>
          <button type="button" class="mebtn" disabled={!p.count} onClick={p.onAll}>
            All
          </button>
        </div>
      )}
      <div class="mefrow tight">
        {toggle('matchCase', 'Match case', 'Aa')}
        {toggle('word', 'Whole word', 'Whole word')}
        {toggle('regex', 'Regular expression', '.*')}
      </div>
    </div>
  );
}

/**
 * Save for a project's Compose file (board Mobile · Editor › Save): saving alone
 * changes nothing until the project is redeployed, so redeploying comes first.
 */
function SaveSheet(p: { tab: Tab; project: string; onClose: () => void }) {
  const [busy, setBusy] = useState<'' | 'save' | 'deploy'>('');
  const name = baseName(p.tab.path);
  const saveOnly = async () => {
    setBusy('save');
    const ok = await saveTab(p.tab.key);
    setBusy('');
    if (ok) p.onClose();
  };
  const deploy = async () => {
    setBusy('deploy');
    // A refused save shows its banner in the editor.
    if (!(await saveTab(p.tab.key))) return (setBusy(''), p.onClose());
    try {
      await redeploy(p.tab.host, p.project);
    } catch (e) {
      notify.err(`Couldn't redeploy ${p.project}`, (e as ApiError).message);
    }
    p.onClose();
  };
  return (
    <Sheet label={'Save ' + name} onClose={p.onClose} busy={!!busy} class="msavesheet">
      <div class="mstitle">
        <b>Save {name}</b>
      </div>
      <p class="mssub">
        This file runs the <b>{p.project}</b> project. Saving alone changes nothing until it's redeployed.
      </p>
      <button type="button" class="msdeploy" disabled={!!busy} onClick={deploy}>
        <b>{busy === 'deploy' ? 'Saving and redeploying…' : `Save and redeploy ${p.project}`}</b>
        <span class="mono">docker compose up -d</span>
      </button>
      <div class="msrow2">
        <button type="button" class="mcancelbtn" disabled={!!busy} onClick={saveOnly}>
          {busy === 'save' ? 'Saving…' : 'Save only'}
        </button>
        <button type="button" class="mcancelbtn" disabled={!!busy} onClick={p.onClose}>
          Keep editing
        </button>
      </div>
    </Sheet>
  );
}

function GoToLine(p: { count: number; onGo: (n: number) => void; onClose: () => void }) {
  const [v, setV] = useState('');
  const n = Number(v);
  const ok = Number.isInteger(n) && n >= 1 && n <= p.count;
  return (
    <Dialog
      title="Go to line"
      size="sm"
      onClose={p.onClose}
      onSubmit={() => ok && (p.onClose(), p.onGo(n))}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={!ok}>
            Go
          </Button>
        </>
      }
    >
      <TextInput value={v} onValue={setV} aria-label={`Line, 1 to ${p.count}`} placeholder={`1 to ${p.count}`} inputMode="numeric" />
    </Dialog>
  );
}
