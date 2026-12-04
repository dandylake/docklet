// The Files dialogs (board 17, and Extract on board 08): New folder, New file and
// Rename; Delete; Permissions; Extract and Compress. Move to is in MoveDialog.
// Each takes "here": the folder the explorer shows, with its entries for name checks.
import { useEffect, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import {
  type ArchiveFormat,
  archiveStem,
  BITS,
  type Conflict,
  type Entry,
  existing,
  flipBit,
  freeName,
  fsOp,
  hasBit,
  idLabel,
  isDir,
  joinPath,
  nameProblem,
  octal,
  parseId,
  parseOctal,
  startFileJob,
  statItem,
  type StatResult,
  stemEnd,
  symbolic,
  WHO,
  withFormat,
} from '../../lib/files';
import { fileSize, int, plural } from '../../lib/format';
import { Dialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { Checkbox, ErrorAlert, TextInput } from '../../components/form';
import { RadioCards } from '../../components/RadioCards';
import { Segmented } from '../../components/Segmented';

/** The folder a dialog acts in. */
export interface Here {
  host: string;
  t: string;
  dir: string;
  /** Its real path, from the agent: "/data/www/site-v2". */
  real: string;
  entries: Entry[];
}

/** The real path of an item in here, for what dialogs say. */
export const realOf = (here: Here, name: string) => (here.real === '/' ? '' : here.real.replace(/\/$/, '')) + '/' + name;

const message = (e: unknown) => (e as ApiError).message || 'Something went wrong.';

// ---- New folder, New file, Rename ----

export function NameDialog(p: {
  title: string;
  label: string;
  here: Here;
  initial?: string;
  /** The item being renamed: its own name isn't "taken", and the stem starts selected. */
  self?: Entry;
  action: string;
  run: (name: string) => Promise<unknown>;
  children?: preact.ComponentChildren;
  onClose: () => void;
}) {
  const [name, setName] = useState(p.initial ?? '');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const problem = nameProblem(name, p.here.entries, p.self?.name);
  const unchanged = p.self && name === p.self.name;

  // Renaming selects the name up to its extension, so typing replaces just that.
  useEffect(() => {
    if (p.self) input.current?.setSelectionRange(0, stemEnd(p.self.name, isDir(p.self)));
  }, []);

  const submit = async () => {
    if (problem || unchanged) return;
    setBusy(true);
    setErr('');
    try {
      await p.run(name);
      p.onClose();
    } catch (e) {
      setErr(message(e));
      setBusy(false);
    }
  };
  // "Enter a name." isn't news while the field is still empty.
  const shown = name ? problem : '';
  return (
    <Dialog
      title={p.title}
      size="sm"
      onClose={p.onClose}
      busy={busy}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={busy} disabled={!!problem || unchanged}>
            {p.action}
          </Button>
        </>
      }
    >
      <div class="field">
        <TextInput
          inputRef={input}
          mono
          value={name}
          onValue={(v) => (setName(v), setErr(''))}
          aria-label={p.label}
          invalid={!!(shown || err)}
          aria-describedby="name-err"
          spellcheck={false}
          autocapitalize="off"
          autocomplete="off"
        />
        {shown || err ? (
          <span id="name-err" role="alert" class="ferr">
            {shown || err}
          </span>
        ) : null}
      </div>
      {p.children}
    </Dialog>
  );
}

export function newFolder(here: Here, onDone: (e: Entry) => void) {
  return (close: () => void) => (
    <NameDialog
      title="New folder"
      label="Folder name"
      here={here}
      action="Create"
      run={async (name) => onDone(await fsOp(here.host, 'mkdir', { t: here.t, path: joinPath(here.dir, name) }))}
      onClose={close}
    />
  );
}

/** New file; "Open in the editor after creating" (on by default, remembered) calls onEdit. */
export function newFile(here: Here, onDone: (e: Entry) => void, onEdit?: (e: Entry) => void) {
  return (close: () => void) => <NewFileDialog here={here} onDone={onDone} onEdit={onEdit} onClose={close} />;
}

const OPEN_AFTER = 'docklet.files.editNew';

function NewFileDialog(p: { here: Here; onDone: (e: Entry) => void; onEdit?: (e: Entry) => void; onClose: () => void }) {
  const [edit, setEdit] = useState(localStorage.getItem(OPEN_AFTER) !== '0');
  return (
    <NameDialog
      title="New file"
      label="File name"
      here={p.here}
      action="Create"
      run={async (name) => {
        const e = await fsOp(p.here.host, 'newfile', { t: p.here.t, path: joinPath(p.here.dir, name) });
        p.onDone(e);
        if (edit && p.onEdit) p.onEdit(e);
      }}
      onClose={p.onClose}
    >
      {p.onEdit ? (
        <Checkbox
          checked={edit}
          onChange={(v) => {
            setEdit(v);
            localStorage.setItem(OPEN_AFTER, v ? '1' : '0');
          }}
        >
          Open in the editor after creating
        </Checkbox>
      ) : null}
    </NameDialog>
  );
}

export function rename(here: Here, item: Entry, onDone: (e: Entry) => void) {
  return (close: () => void) => (
    <NameDialog
      title={'Rename ' + item.name}
      label="New name"
      here={here}
      initial={item.name}
      self={item}
      action="Rename"
      run={async (name) => onDone(await fsOp(here.host, 'rename', { t: here.t, path: joinPath(here.dir, item.name), name }))}
      onClose={close}
    />
  );
}

// ---- Delete ----

/** Over this many files, the name of the biggest folder must be typed to delete. */
export const TYPE_TO_DELETE = 1000;

type Counted = { state: 'counting' } | { state: 'done'; deep: NonNullable<StatResult['deep']> } | { state: 'failed' };

export function DeleteDialog(p: { here: Here; items: Entry[]; onDone: () => void; onClose: () => void }) {
  const { here, items } = p;
  const dirs = items.filter((e) => e.type === 'dir');
  const [counts, setCounts] = useState<Record<string, Counted>>(() => Object.fromEntries(dirs.map((d) => [d.name, { state: 'counting' }])));
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const typeRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const ac = new AbortController();
    for (const d of dirs)
      statItem(here.host, here.t, joinPath(here.dir, d.name), { deep: true }, ac.signal).then(
        (s) => setCounts((c) => ({ ...c, [d.name]: s.deep ? { state: 'done', deep: s.deep } : { state: 'failed' } })),
        () => !ac.signal.aborted && setCounts((c) => ({ ...c, [d.name]: { state: 'failed' } })),
      );
    return () => ac.abort();
  }, []);

  const counting = Object.values(counts).some((c) => c.state === 'counting');
  let files = items.length - dirs.length;
  let partial = false;
  let biggest: { name: string; files: number } | null = null;
  for (const d of dirs) {
    const c = counts[d.name];
    if (c.state !== 'done') continue;
    files += c.deep.files;
    partial ||= !!c.deep.partial;
    if (!biggest || c.deep.files > biggest.files) biggest = { name: d.name, files: c.deep.files };
  }
  // A folder that couldn't be counted might hold any number of files: ask for its name.
  const uncounted = dirs.find((d) => counts[d.name].state === 'failed');
  const mustType = !counting && (files > TYPE_TO_DELETE || partial || !!uncounted);
  const typeName = uncounted?.name ?? biggest?.name ?? '';
  const locked = counting || busy || (mustType && typed !== typeName);

  useEffect(() => {
    if (mustType) typeRef.current?.focus();
  }, [mustType]);

  const what = items.length === 1 ? items[0].name : plural(items.length, 'item');
  const run = async () => {
    if (locked) return;
    setBusy(true);
    setErr('');
    try {
      await startFileJob(here.host, 'delete', { t: here.t, dir: here.dir, names: items.map((e) => e.name) });
      p.onDone();
      p.onClose();
    } catch (e) {
      setErr(message(e));
      setBusy(false);
    }
  };

  const detail = (e: Entry) => {
    if (e.type === 'dir') {
      const c = counts[e.name];
      if (c.state === 'counting') return 'folder · counting…';
      if (c.state === 'failed') return "folder · couldn't count";
      const n = c.deep.partial ? `${int(c.deep.files)}+ files` : plural(c.deep.files, 'file');
      return `folder · ${n} · ${fileSize(c.deep.bytes)}`;
    }
    if (e.type === 'link') return 'link';
    return fileSize(e.size);
  };

  return (
    <Dialog
      title={`Delete ${what}?`}
      label="Delete files"
      meta={
        <span class="meta mono path" title={here.real}>
          {'\u200e' + here.real + '\u200e'}
        </span>
      }
      onClose={p.onClose}
      busy={busy}
      onSubmit={run}
      initialFocus="footer .btn.cancel"
      footer={
        <>
          {counting ? <span class="note">Counting files…</span> : null}
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="danger" type="submit" busy={busy} disabled={locked}>
            Delete {what}
          </Button>
        </>
      }
    >
      <div class="doomed">
        {items.map((e) => (
          <span key={e.name}>
            <span class="mono">
              {e.name}
              {e.type === 'dir' ? '/' : ''}
            </span>
            <span>{detail(e)}</span>
          </span>
        ))}
      </div>
      <p class="red">Deleted permanently. Docklet has no trash, so this can't be undone.</p>
      {mustType ? (
        <label class="field">
          <span class="typeprompt">
            {uncounted ? `${uncounted.name} couldn't be counted. ` : `This includes ${partial ? `more than ${int(files)}` : int(files)} files. `}
            Type <b class="mono">{typeName}</b> to confirm.
          </span>
          <TextInput
            inputRef={typeRef}
            mono
            value={typed}
            onValue={setTyped}
            placeholder={typeName}
            aria-label={`Type ${typeName} to confirm`}
            spellcheck={false}
            autocapitalize="off"
            autocomplete="off"
          />
        </label>
      ) : null}
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

// ---- Permissions ----

export function PermissionsDialog(p: { here: Here; items: Entry[]; onDone: () => void; onClose: () => void }) {
  const { here, items } = p;
  const first = items[0];
  const mixedMode = items.some((e) => (e.mode & 0o7777) !== (first.mode & 0o7777));
  const same = <T,>(f: (e: Entry) => T) => items.every((e) => f(e) === f(first));
  const ownerStart = same((e) => e.uid) ? idLabel(first.uid, first.owner) : '';
  const groupStart = same((e) => e.gid) ? idLabel(first.gid, first.group) : '';
  const [mode, setMode] = useState(first.mode & 0o7777);
  const [modeText, setModeText] = useState(octal(first.mode));
  const [owner, setOwner] = useState(ownerStart);
  const [group, setGroup] = useState(groupStart);
  const [deep, setDeep] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const anyDir = items.some((e) => e.type === 'dir');

  const setBoth = (m: number) => {
    setMode(m);
    setModeText(octal(m));
  };
  const typedMode = parseOctal(modeText);
  const ownerChanged = owner.trim() !== ownerStart;
  const groupChanged = group.trim() !== groupStart;
  const uid = ownerChanged ? parseId(owner) : null;
  const gid = groupChanged ? parseId(group) : null;
  const ownerBad = ownerChanged && owner.trim() !== '' && uid === null;
  const groupBad = groupChanged && group.trim() !== '' && gid === null;
  const modeChanged = mode !== (first.mode & 0o7777);
  const invalid = typedMode === null || ownerBad || groupBad;

  const apply = async () => {
    if (invalid) return;
    setBusy(true);
    setErr('');
    try {
      for (const e of items) {
        await fsOp(here.host, 'chmod', {
          t: here.t,
          path: joinPath(here.dir, e.name),
          // With mixed permissions, the mode is only sent once it's been changed.
          mode: !mixedMode || modeChanged ? octal(mode) : undefined,
          uid: uid !== null ? String(uid) : undefined,
          gid: gid !== null ? String(gid) : undefined,
          recursive: deep && e.type === 'dir' ? '1' : undefined,
        });
      }
      p.onDone();
      p.onClose();
    } catch (e) {
      setErr(message(e));
      setBusy(false);
      p.onDone(); // some may have changed before the error
    }
  };

  const WHO_LABEL = { owner: 'Owner', group: 'Group', others: 'Others' };
  const BIT_LABEL = { read: 'read', write: 'write', run: 'run' };
  return (
    <Dialog
      title="Permissions"
      meta={<span class="meta mono">{items.length === 1 ? first.name : plural(items.length, 'item')}</span>}
      onClose={p.onClose}
      busy={busy}
      onSubmit={apply}
      initialFocus=".permgrid input"
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={busy} disabled={invalid}>
            Apply
          </Button>
        </>
      }
    >
      {mixedMode ? <p class="pnote">These items have different permissions. Changing them below gives them all the same.</p> : null}
      <div class="permgrid" role="group" aria-label="Permissions">
        <span />
        <span class="ph">Read</span>
        <span class="ph">Write</span>
        <span class="ph">Run</span>
        {WHO.map((who) => (
          <>
            <span class="pw" key={who}>
              {WHO_LABEL[who]}
            </span>
            {BITS.map((bit) => (
              <span class="pc" key={who + bit}>
                <Checkbox checked={hasBit(mode, who, bit)} onChange={() => setBoth(flipBit(mode, who, bit))} aria-label={`${WHO_LABEL[who]} can ${BIT_LABEL[bit]}`} />
              </span>
            ))}
          </>
        ))}
      </div>
      <div class="permnum">
        <span>Numeric</span>
        <TextInput
          mono
          value={modeText}
          onValue={(v) => {
            setModeText(v);
            const m = parseOctal(v);
            if (m !== null) setMode(m);
          }}
          aria-label="Numeric mode"
          invalid={typedMode === null}
          maxLength={4}
          inputMode="numeric"
          class="permoct"
        />
        <span class="mono muted">{typedMode === null ? 'three or four digits, 0–7' : symbolic(mode)}</span>
      </div>
      <div class="permids">
        <label class="field">
          <span class="label">Owner</span>
          <TextInput mono value={owner} onValue={setOwner} aria-label="Owner" invalid={ownerBad} placeholder={ownerStart ? undefined : 'Different owners · leave empty to keep'} />
        </label>
        <label class="field">
          <span class="label">Group</span>
          <TextInput mono value={group} onValue={setGroup} aria-label="Group" invalid={groupBad} placeholder={groupStart ? undefined : 'Different groups · leave empty to keep'} />
        </label>
      </div>
      {ownerBad || groupBad ? (
        <span class="ferr" role="alert">
          Owner and group are numeric ids, like 1000.
        </span>
      ) : null}
      {anyDir ? (
        <div class="field">
          <Checkbox checked={deep} onChange={setDeep}>
            Apply to everything inside
          </Checkbox>
          <span class="hint indent">Folders inside get these permissions. Files keep Run only where they already had it.</span>
        </div>
      ) : null}
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

// ---- Extract and Compress ----

/** Asks what to do about names that are already there: the "Ask" answer. */
export function ExistsAsk(p: { ex: { names: string[]; count: number }; where: string; busy: boolean; onPick: (c: Conflict) => void }) {
  const { names, count } = p.ex;
  const more = count - names.length;
  return (
    <div class="existsask" role="alert">
      <b>{count === 1 ? `${names[0]} is already in ${p.where}.` : `${int(count)} items are already in ${p.where}.`}</b>
      {count > 1 ? (
        <span class="mono">
          {names.join(', ')}
          {more > 0 ? ` and ${int(more)} more` : ''}
        </span>
      ) : null}
      <div class="row">
        <Button small onClick={() => p.onPick('skip')} disabled={p.busy}>
          Skip {count === 1 ? 'it' : 'them'}
        </Button>
        <Button small class="danger-text" onClick={() => p.onPick('overwrite')} disabled={p.busy}>
          Replace {count === 1 ? 'it' : 'them'}
        </Button>
      </div>
    </div>
  );
}

/** Runs a job request, asking about existing names when the answer was "Ask". */
export function useJobStart(start: (c: Conflict) => Promise<unknown>, done: () => void) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [ex, setEx] = useState<{ names: string[]; count: number } | null>(null);
  const go = async (c: Conflict) => {
    setBusy(true);
    setErr('');
    try {
      await start(c);
      done();
    } catch (e) {
      const x = existing(e);
      if (x && c === 'fail') setEx(x);
      else setErr(message(e));
      setBusy(false);
    }
  };
  return { busy, err, ex, go, reset: () => (setEx(null), setErr('')) };
}

type Where = 'new' | 'here';
type Ask = 'Ask' | 'Skip' | 'Overwrite';
const ASK: Record<Ask, Conflict> = { Ask: 'fail', Skip: 'skip', Overwrite: 'overwrite' };

export function ExtractDialog(p: { here: Here; item: Entry; onClose: () => void }) {
  const { here, item } = p;
  const [info, setInfo] = useState<StatResult['archive'] | null>(null);
  const [where, setWhere] = useState<Where>('new');
  const [ask, setAsk] = useState<Ask>('Ask');
  const folder = freeName(archiveStem(item.name), new Set(here.entries.map((e) => e.name)));
  const job = useJobStart(
    (c) =>
      startFileJob(here.host, 'extract', {
        t: here.t,
        dir: here.dir,
        names: [item.name],
        name: where === 'new' ? folder : undefined,
        conflict: where === 'new' ? 'fail' : c,
      }),
    p.onClose,
  );

  useEffect(() => {
    const ac = new AbortController();
    statItem(here.host, here.t, joinPath(here.dir, item.name), { archive: true }, ac.signal).then(
      (s) => setInfo(s.archive ?? null),
      () => {},
    );
    return () => ac.abort();
  }, []);

  const damaged = !!info?.error && !/quickly/.test(info.error);
  const meta = !info ? 'Looking inside…' : info.error ? info.format : `${plural(info.files, 'file')} · ${fileSize(info.size)} unpacked · ${info.format}`;
  return (
    <Dialog
      title={'Extract ' + item.name}
      label="Extract archive"
      meta={<span class="meta">{meta}</span>}
      onClose={p.onClose}
      busy={job.busy}
      onSubmit={() => !job.ex && job.go(ASK[ask])}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={job.busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={job.busy && !job.ex} disabled={damaged || !!job.ex}>
            Extract
          </Button>
        </>
      }
    >
      <RadioCards
        label="Where"
        value={where}
        onChange={(v) => (setWhere(v), job.reset())}
        options={[
          { value: 'new', label: 'Into a new folder', detail: <span class="mono">{realOf(here, folder)}/</span> },
          { value: 'here', label: 'Into this folder', detail: <span class="mono">{here.real.replace(/\/?$/, '/')}</span> },
        ]}
      />
      {where === 'here' ? (
        <div class="askrow">
          <span>If a file already exists</span>
          <Segmented label="Existing files" value={ask} onChange={(v) => (setAsk(v), job.reset())} options={(['Ask', 'Skip', 'Overwrite'] as Ask[]).map((v) => ({ value: v, label: v }))} small />
        </div>
      ) : null}
      {job.ex ? <ExistsAsk ex={job.ex} where="this folder" busy={job.busy} onPick={job.go} /> : null}
      <span class="hint">Entries with absolute paths or ../ are skipped for safety.</span>
      <ErrorAlert>{damaged ? info!.error : job.err}</ErrorAlert>
    </Dialog>
  );
}

export function CompressDialog(p: { here: Here; items: Entry[]; folderName: string; onClose: () => void }) {
  const { here, items } = p;
  const taken = new Set(here.entries.map((e) => e.name));
  const base = items.length === 1 ? items[0].name : p.folderName || 'archive';
  const [format, setFormat] = useState<ArchiveFormat>('zip');
  const suggest = (f: ArchiveFormat) => freeName(withFormat(base, f), taken, false);
  const [name, setName] = useState(() => suggest('zip'));
  const [edited, setEdited] = useState(false);
  const problem = nameProblem(name, here.entries);
  const job = useJobStart(() => startFileJob(here.host, 'compress', { t: here.t, dir: here.dir, names: items.map((e) => e.name), name, format }), p.onClose);
  // "1 folder · 2 files (14.3 MB)": folders' sizes aren't known without counting.
  const fileItems = items.filter((e) => e.type !== 'dir');
  const folders = items.length - fileItems.length;
  const size = fileItems.reduce((n, e) => n + e.size, 0);
  const meta = [folders ? plural(folders, 'folder') : '', fileItems.length ? `${plural(fileItems.length, 'file')} (${fileSize(size)})` : ''].filter(Boolean).join(' · ');

  return (
    <Dialog
      title={items.length === 1 ? 'Compress ' + items[0].name : `Compress ${plural(items.length, 'item')}`}
      label="Compress"
      meta={<span class="meta">{meta}</span>}
      onClose={p.onClose}
      busy={job.busy}
      onSubmit={() => !problem && job.go('fail')}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={job.busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={job.busy} disabled={!!problem}>
            Compress
          </Button>
        </>
      }
    >
      <div class="field">
        <span class="label">Name</span>
        <TextInput mono value={name} onValue={(v) => (setName(v), setEdited(true))} aria-label="Archive name" invalid={!!(name && problem)} spellcheck={false} autocapitalize="off" autocomplete="off" />
        {name && problem ? (
          <span role="alert" class="ferr">
            {problem}
          </span>
        ) : null}
      </div>
      <div class="askrow">
        <span>Format</span>
        <Segmented
          label="Format"
          value={format}
          onChange={(f) => {
            setFormat(f);
            // A suggested name is suggested again; a typed one just gets the new extension.
            setName((n) => (edited ? withFormat(n, f) : suggest(f)));
          }}
          options={(['zip', 'tar.gz', 'tar'] as ArchiveFormat[]).map((v) => ({ value: v, label: v }))}
          small
        />
      </div>
      <span class="hint">
        Into this folder: <span class="mono">{here.real.replace(/\/?$/, '/')}</span>
      </span>
      <ErrorAlert>{job.err}</ErrorAlert>
    </Dialog>
  );
}
