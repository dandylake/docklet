// "Move N items to…" (board 17): a folder tree over the host's folders and volumes,
// New folder, Copy here and Move here. The current folder can be opened but not
// picked; the folders being moved can't be picked or opened. The destination line
// shows the real path, from the agent (known issue 2: never "/data/files/…").
import { useEffect, useRef, useState } from 'preact/hooks';
import {
  type Entry,
  isHidden,
  joinPath,
  type Listing,
  listFolder,
  type Locations,
  fsOp,
  sortEntries,
  startFileJob,
} from '../../lib/files';
import { plural } from '../../lib/format';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert } from '../../components/form';
import { ChevronDown, ChevronRight, DiskIcon } from '../../components/icons';
import { ExistsAsk, type Here, NameDialog, useJobStart } from './dialogs';

interface Node {
  t: string;
  path: string;
  name: string;
  depth: number;
  volume?: boolean;
  note?: string;
}

const key = (t: string, path: string) => t + '\u0000' + path;

const FolderGlyph = () => (
  <svg width="15" height="15" viewBox="0 0 24 24" fill="rgba(76,130,251,0.18)" stroke="#4C82FB" stroke-width="1.6" stroke-linejoin="round" aria-hidden="true">
    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
  </svg>
);

export function MoveDialog(p: { here: Here; items: Entry[]; locs: Locations; showHidden: boolean; onDone: () => void; onClose: () => void }) {
  const { here, items } = p;
  const [lists, setLists] = useState<Record<string, Listing | { error: string } | 'loading'>>({});
  const [open, setOpen] = useState<Set<string>>(() => {
    // The way down to the current folder starts open.
    const s = new Set<string>([key(here.t, '/')]);
    let cur = '';
    for (const part of here.dir.split('/').filter(Boolean).slice(0, -1)) {
      cur += '/' + part;
      s.add(key(here.t, cur));
    }
    return s;
  });
  const [pick, setPick] = useState<Node | null>(null);
  const [op, setOp] = useState<'copy' | 'move'>('move');
  const opRef = useRef(op);

  const load = (t: string, path: string) => {
    setLists((l) => ({ ...l, [key(t, path)]: 'loading' }));
    listFolder(here.host, t, path).then(
      (data) => setLists((l) => ({ ...l, [key(t, path)]: data })),
      (e) => setLists((l) => ({ ...l, [key(t, path)]: { error: (e as Error).message } })),
    );
  };
  useEffect(() => {
    for (const k of open) {
      const [t, path] = k.split('\u0000');
      if (!lists[k]) load(t, path);
    }
  }, [open]);

  const moving = new Set(items.filter((e) => e.type === 'dir').map((e) => joinPath(here.dir, e.name)));
  const isCurrent = (n: Node) => n.t === here.t && n.path === here.dir;
  const isMoving = (n: Node) => n.t === here.t && moving.has(n.path);

  // The visible rows, depth first.
  const rows: Node[] = [];
  const walk = (n: Node) => {
    rows.push(n);
    if (!open.has(key(n.t, n.path)) || isMoving(n)) return;
    const l = lists[key(n.t, n.path)];
    if (!l || l === 'loading' || 'error' in l) return;
    const dirs = sortEntries(
      l.entries.filter((e) => e.type === 'dir' && (p.showHidden || !isHidden(e))),
      { key: 'name', desc: false },
    );
    for (const e of dirs) walk({ t: n.t, path: joinPath(n.path, e.name), name: e.name, depth: n.depth + 1 });
  };
  for (const f of p.locs.folders) walk({ t: f.t, path: '/', name: f.name, depth: 0, note: f.path });
  for (const v of p.locs.volumes) walk({ t: v.t, path: '/', name: v.name, depth: 0, volume: true, note: 'volume' });

  const toggle = (n: Node, to?: boolean) => {
    const k = key(n.t, n.path);
    const s = new Set(open);
    if (to ?? !s.has(k)) s.add(k);
    else s.delete(k);
    setOpen(s);
  };
  const choose = (n: Node) => {
    if (isCurrent(n) || isMoving(n)) return;
    setPick(n);
    job.reset();
  };

  // The real path of a node: its listing says, else its parent's does.
  const realOf = (n: Node) => {
    const own = lists[key(n.t, n.path)];
    if (own && own !== 'loading' && !('error' in own)) return own.real;
    const parent = n.path === '/' ? null : lists[key(n.t, n.path.slice(0, n.path.lastIndexOf('/')) || '/')];
    if (parent && parent !== 'loading' && !('error' in parent)) return joinPath(parent.real, n.name);
    const root = p.locs.folders.find((f) => f.t === n.t);
    if (root) return (root.path === '/' ? '' : root.path) + (n.path === '/' ? '' : n.path) || '/';
    return `${n.t.slice(4)}:${n.path}`;
  };

  const job = useJobStart(
    (c) => startFileJob(here.host, opRef.current, { t: here.t, dir: here.dir, names: items.map((e) => e.name), to: { t: pick!.t, dir: pick!.path }, conflict: c }),
    () => (p.onDone(), p.onClose()),
  );
  const run = (o: 'copy' | 'move') => {
    if (!pick) return;
    setOp(o);
    opRef.current = o; // the retry after "already there" uses the same one
    job.go('fail');
  };

  const newFolder = () => {
    if (!pick) return;
    const at = pick;
    const l = lists[key(at.t, at.path)];
    const entries = l && l !== 'loading' && !('error' in l) ? l.entries : [];
    openDialog((close) => (
      <NameDialog
        title="New folder"
        label="Folder name"
        here={{ host: here.host, t: at.t, dir: at.path, real: realOf(at), entries }}
        action="Create"
        run={async (name) => {
          await fsOp(here.host, 'mkdir', { t: at.t, path: joinPath(at.path, name) });
          load(at.t, at.path);
          toggle(at, true);
          setPick({ t: at.t, path: joinPath(at.path, name), name, depth: at.depth + 1 });
        }}
        onClose={close}
      />
    ));
  };

  const onKey = (e: KeyboardEvent) => {
    const btn = (e.target as HTMLElement).closest<HTMLElement>('[data-row]');
    if (!btn) return;
    const i = Number(btn.dataset.row);
    const focus = (j: number) => (e.currentTarget as HTMLElement).querySelector<HTMLElement>(`[data-row="${j}"]`)?.focus();
    if (e.key === 'ArrowDown') (e.preventDefault(), focus(Math.min(rows.length - 1, i + 1)));
    else if (e.key === 'ArrowUp') (e.preventDefault(), focus(Math.max(0, i - 1)));
    else if (e.key === 'ArrowRight' && !isMoving(rows[i])) (e.preventDefault(), toggle(rows[i], true));
    else if (e.key === 'ArrowLeft') (e.preventDefault(), toggle(rows[i], false));
  };

  const what = items.length === 1 ? items[0].name : plural(items.length, 'item');
  const dest = pick ? realOf(pick).replace(/\/?$/, '/') : '';
  return (
    <Dialog
      title={`Move ${what} to…`}
      label="Move to"
      size="lg"
      onClose={p.onClose}
      busy={job.busy}
      meta={
        <Button small onClick={newFolder} disabled={!pick || job.busy} title={pick ? undefined : 'Pick a folder first'}>
          New folder
        </Button>
      }
      initialFocus=".mtree [data-row]"
      footer={
        <>
          <span class="note mono lead-ellipsis" title={dest || undefined}>
            {pick ? `\u200e→ ${dest}\u200e` : 'Pick a folder'}
          </span>
          <Button variant="cancel" onClick={p.onClose} disabled={job.busy}>
            Cancel
          </Button>
          <Button onClick={() => run('copy')} disabled={!pick || job.busy || !!job.ex} busy={job.busy && op === 'copy' && !job.ex}>
            Copy here
          </Button>
          <Button variant="primary" onClick={() => run('move')} disabled={!pick || job.busy || !!job.ex} busy={job.busy && op === 'move' && !job.ex}>
            Move here
          </Button>
        </>
      }
    >
      <div class="mtree" role="tree" aria-label="Folders" onKeyDown={onKey}>
        {rows.map((n, i) => {
          const k = key(n.t, n.path);
          const l = lists[k];
          const isOpen = open.has(k);
          const current = isCurrent(n);
          const mv = isMoving(n);
          const empty = isOpen && l && l !== 'loading' && !('error' in l) && !l.entries.some((e) => e.type === 'dir' && (p.showHidden || !isHidden(e)));
          const note = mv ? 'selected' : current ? 'current' : l && l !== 'loading' && 'error' in l ? "can't open" : n.note;
          return (
            <div
              key={k}
              data-row={i}
              role="treeitem"
              tabIndex={-1}
              aria-level={n.depth + 1}
              aria-expanded={mv || empty ? undefined : isOpen}
              aria-selected={pick ? key(pick.t, pick.path) === k : false}
              aria-disabled={current || mv || undefined}
              class={'mrow' + (pick && key(pick.t, pick.path) === k ? ' on' : '') + (current || mv ? ' off' : '')}
              style={`padding-left: ${8 + n.depth * 18}px`}
              onClick={() => choose(n)}
              onDblClick={() => !mv && toggle(n)}
              onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), choose(n))}
            >
              <button
                type="button"
                class="mchev"
                tabIndex={-1}
                aria-label={(isOpen ? 'Close ' : 'Open ') + n.name}
                disabled={mv || !!empty}
                onClick={(e) => (e.stopPropagation(), toggle(n))}
              >
                {mv || empty ? null : isOpen ? <ChevronDown size={11} /> : <ChevronRight size={11} />}
              </button>
              {n.volume ? <DiskIcon size={15} /> : <FolderGlyph />}
              <span class="mname">{n.name}</span>
              {l === 'loading' && isOpen ? <span class="mnote">…</span> : note ? <span class="mnote">{note}</span> : null}
            </div>
          );
        })}
      </div>
      {job.ex && pick ? <ExistsAsk ex={job.ex} where={pick.name} busy={job.busy} onPick={(c) => job.go(c)} /> : null}
      <ErrorAlert>{job.err}</ErrorAlert>
    </Dialog>
  );
}
