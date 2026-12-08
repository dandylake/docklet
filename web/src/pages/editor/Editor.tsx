// The file editor (board 09) at /files/edit?t=…&path=…: back to Files, the host and
// path, Find, Wrap and the language, Save; the open files' tabs; banners for a
// file changed on disk, a refused save and read-only views; the text; and the
// status bar. Files it won't open show the States board's refusal cards.
import { useSignal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { isComposeFile, LANGS, langLabel, TAIL_LINES } from '../../lib/editor';
import { baseName, crumbs, downloadUrl, editorHref, type Entry, fileKind, octal, parentPath, startDownload } from '../../lib/files';
import { dayMonth, daysAgo, fileSize, int, time } from '../../lib/format';
import { copyText } from '../../lib/hooks';
import { type Job, jobs } from '../../lib/jobs';
import { redeploy } from '../../lib/run';
import { currentHost, hostLabel } from '../../lib/hosts';
import { navigate, path as path$, query } from '../../lib/router';
import { Button } from '../../components/Button';
import { Dialog, openDialog } from '../../components/Dialog';
import { TextInput } from '../../components/form';
import { MenuButton } from '../../components/Menu';
import { LoadError } from '../../components/States';
import { notify } from '../../components/Toasts';
import { ChevronDown, ChevronLeft, CloseIcon } from '../../components/icons';
import { FileIcon } from '../files/FileIcon';
import { filesHref, locationName, locations, refreshLocations } from '../files/Files';
import { engine, loadEngine, plainEngine, value } from './buffers';
import { narrow } from '../../lib/viewport';
import { MobileEditor } from './MobileEditor';
import { CodeView, type Cursor, type ViewControl } from './CodeView';
import {
  checkDisk,
  clearSaveError,
  closeTab,
  loadTab,
  openTab,
  reloadFromDisk,
  saveCopy,
  saveTab,
  setComparing,
  setTabLang,
  type Tab,
  tabKey,
  tabOf,
  tabs,
} from './tabs';

const MAC = /Mac|iPhone|iPad/.test(navigator.platform);
const WRAP = 'docklet.editor.wrap';
/** How often the open file is checked for changes on disk while the page is visible. */
const CHECK_EVERY = 30_000;

/** Monaco on a desktop; on a phone the plain text box, for the whole visit. */
const startEngine = () => (narrow.peek() ? plainEngine() : loadEngine());

/** Shows another open file in place of this one. */
export function pickTab(k: string) {
  const to = tabOf(k);
  if (!to) return;
  if (to.host !== currentHost.value) currentHost.value = to.host;
  navigate(editorHref(to.t, to.path, to.host), { replace: true });
}

/** Closes a file (asking first when it has unsaved changes); closing the one shown shows the next, else its folder. */
export function closeTabAsking(k: string, shown: string) {
  const tb = tabOf(k);
  if (!tb) return;
  const go = () => {
    const list = tabs.value;
    const i = list.findIndex((x) => x.key === k);
    closeTab(k);
    if (k !== shown) return;
    const next = tabs.value[i] ?? tabs.value[i - 1];
    if (next) pickTab(next.key);
    else navigate(filesHref(tb.t, parentPath(tb.path), tb.host), { replace: true });
  };
  if (tb.dirty) openDialog((done) => <UnsavedDialog tab={tb} onDone={done} onDiscard={go} />);
  else go();
}

export function Editor() {
  const host = currentHost.value;
  // Only the editor's own address counts (not the Files address it may have just gone to).
  const q = path$.value === '/files/edit' ? query.value : new URLSearchParams();
  const t = q.get('t') ?? '';
  const path = q.get('path') ?? '';
  const key = t && path ? tabKey({ host, t, path }) : '';
  const tab = key ? tabOf(key) : undefined;
  const [wrap, setWrap] = useState(localStorage.getItem(WRAP) === '1');
  const findOpen = useSignal(false);
  const cursor = useSignal<Cursor | null>(null);
  const control = useRef<ViewControl | null>(null);

  useEffect(() => {
    void startEngine();
    if (!locations.value[host]?.data) void refreshLocations(host);
  }, [host]);

  // The address names the file: open its tab (after the one that was showing).
  const last = useRef('');
  useEffect(() => {
    if (key) {
      openTab({ host, t, path }, last.current || undefined);
      last.current = key;
    } else if (path$.value === '/files/edit') {
      // No file named: the first open one, else back to Files.
      const first = tabs.value[0];
      navigate(first ? editorHref(first.t, first.path, first.host) : '/files', { replace: true });
    }
  }, [key]);

  // Monaco first (its models hold the text), then the file.
  useEffect(() => {
    if (tab?.status !== 'idle') return;
    void startEngine().then(() => loadTab(key));
  }, [key, tab?.status]);

  // Coming back to the tab or the page checks whether the file changed on disk.
  useEffect(() => {
    if (!key) return;
    void checkDisk(key);
    const check = () => document.visibilityState === 'visible' && checkDisk(key);
    window.addEventListener('focus', check);
    document.addEventListener('visibilitychange', check);
    const timer = setInterval(check, CHECK_EVERY);
    return () => {
      window.removeEventListener('focus', check);
      document.removeEventListener('visibilitychange', check);
      clearInterval(timer);
    };
  }, [key]);

  // ⌘S / Ctrl+S anywhere on the page, not only in the text.
  const save = () => key && saveTab(key);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((MAC ? e.metaKey : e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void save();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [key]);

  if (!key || !tab) return <section class={narrow.value ? 'medit' : 'page editor'} aria-label="Editor" />;
  if (narrow.value) return <MobileEditor tab={tab} />;

  const name = baseName(path);
  const loc = locationName(locations.value[host]?.data, t);
  const where = [hostLabel(host), crumbs(loc, path).map((c) => c.name).join(' / ')].join(' · ');
  const ready = tab.status === 'ready';
  const editable = ready && !tab.tail;
  const toggleWrap = () => {
    localStorage.setItem(WRAP, wrap ? '0' : '1');
    setWrap(!wrap);
  };

  const pick = pickTab;
  const close = (k: string) => closeTabAsking(k, key);

  return (
    <section class="page editor" aria-label="Editor">
      <div class="edbar">
        <a class="edback" href={filesHref(t, parentPath(path))}>
          <ChevronLeft size={14} />
          Files
        </a>
        <span class="edpath" title={where}>
          {where}
        </span>
        <div role="group" aria-label="Editor tools" class="seg">
          <button
            type="button"
            aria-pressed={findOpen.value}
            disabled={!ready || engine.value !== 'ready'}
            title={engine.value === 'failed' ? "Use your browser's find (Ctrl+F) in the plain text box" : `Find and replace (${MAC ? '⌘F' : 'Ctrl+F'})`}
            onClick={() => control.current?.toggleFind()}
          >
            Find
          </button>
          <button type="button" aria-pressed={wrap} onClick={toggleWrap} title="Wrap long lines">
            Wrap
          </button>
          <MenuButton
            class="edlang"
            label={'Language: ' + langLabel(tab.lang)}
            items={LANGS.map((l) => ({ label: l.label, key: l.id === tab.lang ? '✓' : undefined, onSelect: () => setTabLang(key, l.id), disabled: !ready }))}
          >
            {langLabel(tab.lang)}
            <ChevronDown size={10} />
          </MenuButton>
        </div>
        {isComposeFile(name) ? <RedeployButton tab={tab} /> : null}
        <SaveButton tab={tab} onSave={save} />
      </div>

      <div role="tablist" aria-label="Open files" class="edtabs">
        {tabs.value.map((x) => (
          <TabButton key={x.key} tab={x} on={x.key === key} dupe={tabs.value.some((y) => y !== x && baseName(y.path) === baseName(x.path))} onPick={() => pick(x.key)} onClose={() => close(x.key)} />
        ))}
      </div>

      <Banners tab={tab} focus={() => control.current?.focus()} />

      <div class="edhost">
        {ready ? (
          <CodeView
            tabKey={key}
            readOnly={!editable}
            readOnlyMessage={tab.tail ? `Showing the last ${int(TAIL_LINES)} lines; files this large can't be edited here.` : undefined}
            wrap={wrap}
            compare={tab.comparing && tab.conflict?.text != null ? tab.conflict.text : null}
            lang={tab.lang}
            onCursor={(c) => (cursor.value = c)}
            onFind={(o) => (findOpen.value = o)}
            onSave={save}
            control={control}
          />
        ) : (
          <Refusal tab={tab} />
        )}
      </div>

      <footer class="edstatus">
        {ready && cursor.value ? (
          <>
            <span>
              Ln {cursor.value.line}, Col {cursor.value.col}
            </span>
            {cursor.value.indent ? <span>{cursor.value.indent}</span> : null}
            <span>{tab.encoding || 'UTF-8'}</span>
            <span>{tab.eol || 'LF'}</span>
            <span>{langLabel(tab.lang)}</span>
          </>
        ) : null}
        {tab.entry ? <span>{fileMeta(tab.entry)}</span> : null}
        {tab.tail ? <span class="edro">Read-only</span> : null}
      </footer>
    </section>
  );
}

/** "at 05:24", or "on 3 Dec at 05:24" before today. */
export function changedAt(ms: number) {
  const hm = time(ms);
  return daysAgo(ms) === 0 ? `at ${hm}` : `on ${dayMonth(ms)} at ${hm}`;
}

const fileMeta = (e: Entry) => `${fileSize(e.size)} · ${octal(e.mode)} · ${e.owner || e.uid}:${e.group || e.gid}`;

function SaveButton({ tab, onSave }: { tab: Tab; onSave: () => void }) {
  if (tab.status !== 'ready' || tab.tail) {
    return (
      <button type="button" class="btn sm edsaved" disabled>
        Save
      </button>
    );
  }
  if (!tab.dirty && !tab.saving) {
    return (
      <button type="button" class="btn sm edsaved" aria-disabled="true" title="No unsaved changes">
        Saved
      </button>
    );
  }
  return (
    <Button variant="primary" small busy={tab.saving} onClick={onSave}>
      Save <kbd class="edkbd">{MAC ? '⌘S' : 'Ctrl+S'}</kbd>
    </Button>
  );
}

/**
 * Save & redeploy, for a stack's Compose file: saves unsaved changes, then runs
 * docker compose up -d for the project as a job. Its notification shows the
 * progress and the outcome, with View output.
 */
function RedeployButton({ tab }: { tab: Tab }) {
  const [started, setStarted] = useState<Job | null>(null);
  const s = tab.stack;
  const name = baseName(tab.path);
  const why =
    tab.status !== 'ready' || tab.tail
      ? ''
      : !s
        ? 'Only for projects in the stacks folder'
        : s.uses !== name
          ? `Compose reads ${s.uses} in this folder, not this file`
          : '';
  if (tab.status !== 'ready' || tab.tail || why) {
    return (
      <button type="button" class="btn sm" disabled={!why} aria-disabled={why ? 'true' : undefined} title={why || undefined}>
        Save &amp; redeploy
      </button>
    );
  }
  const job = started && (jobs.value[started.id] ?? started);
  const go = async () => {
    if (tab.dirty && !(await saveTab(tab.key))) return; // the editor shows why
    try {
      setStarted(await redeploy(tab.host, s!.project));
    } catch (e) {
      notify.err(`Couldn't redeploy ${s!.project}`, (e as ApiError).message);
    }
  };
  return (
    <Button small busy={job?.state === 'running'} onClick={go} title={`Save, then run docker compose up -d for ${s!.project}`}>
      Save &amp; redeploy
    </Button>
  );
}

function TabButton(p: { tab: Tab; on: boolean; dupe: boolean; onPick: () => void; onClose: () => void }) {
  const name = baseName(p.tab.path);
  const kind = fileKind({ name, type: 'file' } as Entry);
  return (
    <div class={'edtab' + (p.on ? ' on' : '')} onAuxClick={(e) => e.button === 1 && (e.preventDefault(), p.onClose())}>
      <button type="button" role="tab" aria-selected={p.on} onClick={p.onPick} title={p.tab.path}>
        <FileIcon kind={kind} />
        {name}
        {p.dupe ? <span class="eddir">{baseName(parentPath(p.tab.path)) || '/'}</span> : null}
      </button>
      <button
        type="button"
        class={'edx' + (p.tab.dirty ? ' dirty' : '')}
        aria-label={p.tab.dirty ? `Close ${name} (unsaved changes)` : `Close ${name}`}
        title={p.tab.dirty ? 'Unsaved changes' : 'Close'}
        onClick={p.onClose}
      >
        <span class="dot" />
        <CloseIcon size={12} />
      </button>
    </div>
  );
}

/** Closing a tab with unsaved changes: save them, drop them, or stay. */
function UnsavedDialog(p: { tab: Tab; onDone: () => void; onDiscard: () => void }) {
  const name = baseName(p.tab.path);
  const [busy, setBusy] = useState(false);
  const saveThen = async () => {
    setBusy(true);
    const ok = await saveTab(p.tab.key);
    setBusy(false);
    // A refused save leaves the tab open with its banner.
    p.onDone();
    if (ok) p.onDiscard();
  };
  return (
    <Dialog
      title={`Save changes to ${name}?`}
      size="sm"
      onClose={p.onDone}
      busy={busy}
      initialFocus="footer .btn.cancel"
      footer={
        <>
          <Button variant="cancel" onClick={p.onDone} disabled={busy}>
            Cancel
          </Button>
          <Button variant="danger" onClick={() => (p.onDone(), p.onDiscard())} disabled={busy}>
            Don't save
          </Button>
          <Button variant="primary" onClick={saveThen} busy={busy} disabled={!!p.tab.conflict}>
            Save
          </Button>
        </>
      }
    >
      <p>
        <b class="mono">{name}</b> has changes that aren't saved. Closing without saving loses them.
      </p>
      {p.tab.conflict ? <p class="muted">It also changed on disk, so use Compare or Overwrite in the editor first.</p> : null}
    </Dialog>
  );
}

export function Banners({ tab, focus, noCompare }: { tab: Tab; focus: () => void; noCompare?: boolean }) {
  const name = baseName(tab.path);
  if (tab.status !== 'ready') return null;
  const out = [];
  if (engine.value === 'failed') {
    out.push(
      <div class="edbanner info" role="status" key="plain">
        <span class="edglyph">i</span>
        <span class="edmsg">The code editor couldn't load, so this is a plain text box. Saving works as usual.</span>
      </div>,
    );
  }
  if (tab.tail && tab.entry) {
    out.push(
      <div class="edbanner info" role="status" key="tail">
        <span class="edglyph">i</span>
        <span class="edmsg">
          Showing the last {int(TAIL_LINES)} lines of {name} ({fileSize(tab.entry.size)}), read-only.
        </span>
        <button type="button" class="btn sm" onClick={() => startDownload(downloadUrl(tab.host, tab.t, parentPath(tab.path), [tab.entry!]))}>
          Download
        </button>
      </div>,
    );
  }
  if (tab.conflict) {
    const c = tab.conflict;
    out.push(
      <div class="edbanner warn" role="alert" key="conflict">
        <span class="edglyph">!</span>
        <span class="edmsg">
          {name} changed on disk {changedAt(c.entry.mtime)} (by another session or a process on the host). Saving now would overwrite that change.
        </span>
        {noCompare ? null : (
        <button
          type="button"
          class="btn sm"
          aria-pressed={!!tab.comparing}
          disabled={c.text == null}
          title={c.text == null ? "The file on disk can't be read as text now" : undefined}
          onClick={() => setComparing(tab.key, !tab.comparing)}
        >
          {tab.comparing ? 'Close compare' : 'Compare'}
        </button>
        )}
        <button type="button" class="btn sm" onClick={() => reloadFromDisk(tab.key).then(focus)} title="Undo brings your changes back">
          Reload from disk
        </button>
        <button type="button" class="btn sm amber-text" onClick={() => saveTab(tab.key, true).then(focus)} disabled={tab.saving}>
          Overwrite
        </button>
      </div>,
    );
  }
  if (tab.saveError) {
    out.push(<SaveRefused key="refused" tab={tab} />);
  }
  return <>{out}</>;
}

/** The States board's "Couldn't save" card, as a banner over the text, which stays editable. */
function SaveRefused({ tab }: { tab: Tab }) {
  const e = tab.saveError!;
  const name = baseName(tab.path);
  const owner = tab.entry ? ` The file is owned by ${tab.entry.owner || tab.entry.uid} with mode ${octal(tab.entry.mode)}.` : '';
  const title = e.code === 'read_only' ? "Couldn't save: read-only" : e.code === 'mounted' ? "Couldn't save: mounted from the host" : "Couldn't save: permission denied";
  const why =
    e.code === 'read_only'
      ? `${name} is on a read-only filesystem; the folder may be mounted read-only into Docklet.`
      : e.code === 'mounted'
        ? e.message
        : `Docklet isn't allowed to write ${name} or its folder.${owner}`;
  return (
    <div class="edbanner err" role="alert">
      <span class="edglyph">!</span>
      <span class="edmsg">
        <b>{title}</b> {why} Your changes are still in the editor.
      </span>
      <button type="button" class="btn sm" onClick={() => openDialog((close) => <SaveCopyDialog tab={tab} onClose={close} />)}>
        Save as a copy…
      </button>
      <button
        type="button"
        class="btn sm"
        onClick={async () => {
          const ok = await copyText(value(tab.key));
          if (ok) notify.ok('Copied the text of ' + name, 'Paste it wherever you can save it.');
          else notify.err("Couldn't copy", 'Your browser refused. Select the text with Ctrl+A and copy it.');
        }}
      >
        Copy changes
      </button>
      <button type="button" class="edclose" aria-label="Dismiss" onClick={() => clearSaveError(tab.key)}>
        <CloseIcon size={14} />
      </button>
    </div>
  );
}

/** "name (copy).ext" next to the original. */
function copyPath(p: string) {
  const dir = parentPath(p);
  const name = baseName(p);
  const dot = name.lastIndexOf('.');
  const stem = dot > 0 ? name.slice(0, dot) : name;
  const ext = dot > 0 ? name.slice(dot) : '';
  return (dir === '/' ? '' : dir) + '/' + stem + ' (copy)' + ext;
}

/** Save as a copy: a path in the same location, which may be another folder there. */
function SaveCopyDialog(p: { tab: Tab; onClose: () => void }) {
  const [to, setTo] = useState(copyPath(p.tab.path));
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const problem = !to.startsWith('/') ? 'Start the path with /, from the top of this location.' : to.endsWith('/') ? 'End the path with a file name.' : '';
  // The name is selected (without its extension), so typing replaces just that.
  useEffect(() => {
    const s = to.lastIndexOf('/') + 1;
    const d = to.lastIndexOf('.');
    input.current?.setSelectionRange(s, d > s ? d : to.length);
  }, []);
  const submit = async () => {
    if (problem) return;
    setBusy(true);
    setErr('');
    try {
      const ref = await saveCopy(p.tab.key, to);
      p.onClose();
      if (ref) {
        navigate(editorHref(ref.t, ref.path), { replace: true });
        notify.ok('Saved a copy as ' + baseName(ref.path));
      }
    } catch (e) {
      const ae = e as ApiError;
      setErr(ae.code === 'exists' ? `Something called ${baseName(to)} is already there.` : ae.message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title="Save as a copy"
      size="sm"
      onClose={p.onClose}
      busy={busy}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={busy} disabled={!!problem}>
            Save copy
          </Button>
        </>
      }
    >
      <div class="field">
        <TextInput
          inputRef={input}
          mono
          value={to}
          onValue={(v) => (setTo(v), setErr(''))}
          aria-label="Save to"
          invalid={!!(problem || err)}
          aria-describedby="copy-err"
          spellcheck={false}
          autocapitalize="off"
          autocomplete="off"
        />
        {problem || err ? (
          <span id="copy-err" role="alert" class="ferr">
            {problem || err}
          </span>
        ) : null}
      </div>
      <p class="muted">The editor then edits the copy. The original stays as it was.</p>
    </Dialog>
  );
}

/** Files the editor won't open (States board): binary, too large, or an error reading it. */
export function Refusal({ tab }: { tab: Tab }) {
  const name = baseName(tab.path);
  const download = () => tab.entry && startDownload(downloadUrl(tab.host, tab.t, parentPath(tab.path), [tab.entry]));
  if (tab.status === 'idle' || tab.status === 'loading') {
    return <Opening />;
  }
  if (tab.status === 'error') {
    return <LoadError title={"Couldn't open " + name} message={tab.error ?? ''} onRetry={() => loadTab(tab.key)} />;
  }
  const binary = tab.status === 'binary';
  return (
    <div class="edrefuse">
      <div class="card">
        <span class="mono muted">{binary || !tab.entry ? name : `${name} · ${fileSize(tab.entry.size)}`}</span>
        <h3>{binary ? 'This looks like a binary file' : 'Too large to edit'}</h3>
        <p>
          {binary
            ? 'It contains data that isn’t text, so editing it here would likely corrupt it.'
            : <>The editor opens files up to {fileSize(tab.limit ?? 0)} (change in <a href="/settings/general">Settings → General</a>). You can still read the end of it.</>}
        </p>
        <span class="acts">
          {binary ? (
            <>
              <button type="button" class="btn sm" onClick={download}>
                Download
              </button>
              <button type="button" class="btn sm muted-text" onClick={() => loadTab(tab.key, { force: true })}>
                Open as text anyway
              </button>
            </>
          ) : (
            <>
              <button type="button" class="btn sm" onClick={() => loadTab(tab.key, { tail: true })}>
                View last {int(TAIL_LINES)} lines
              </button>
              <button type="button" class="btn sm" onClick={download}>
                Download
              </button>
            </>
          )}
        </span>
      </div>
    </div>
  );
}

/** "Opening…" after 300 ms, as loading states do. */
function Opening() {
  const [show, setShow] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setShow(true), 300);
    return () => clearTimeout(t);
  }, []);
  return show ? (
    <div class="edrefuse" aria-busy="true">
      <span class="muted">Opening…</span>
    </div>
  ) : null;
}
