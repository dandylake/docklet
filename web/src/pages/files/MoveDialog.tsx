// "Move N items to…" (board 17): a folder tree over the host's folders and volumes,
// then the other hosts', New folder, Copy here and Move here. The current folder can be opened but not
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
  startCopyOrMove,
} from '../../lib/files';
import { hostLabel, hosts, isAway } from '../../lib/hosts';
import { locations, refreshLocations } from './Files';
import { plural } from '../../lib/format';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert } from '../../components/form';
import { ChevronDown, ChevronRight, DiskIcon, HostsIcon } from '../../components/icons';
import { ExistsAsk, type Here, NameDialog, useJobStart } from './dialogs';

interface Node {
  host: string;
  /** Another host's row: it opens to that host's folders and volumes. */
  hostRow?: boolean;
  t: string;
  path: string;
  name: string;
  depth: number;
  volume?: boolean;
  note?: string;
}

const key = (host: string, t: string, path: string) => host + '\u0000' + t + '\u0000' + path;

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
    const s = new Set<string>([key(here.host, here.t, '/')]);
    let cur = '';
    for (const part of here.dir.split('/').filter(Boolean).slice(0, -1)) {
      cur += '/' + part;
      s.add(key(here.host, here.t, cur));
    }
    return s;
  });
  const [pick, setPick] = useState<Node | null>(null);
  const [op, setOp] = useState<'copy' | 'move'>('move');
  const opRef = useRef(op);

  const load = (host: string, t: string, path: string) => {
    const k = key(host, t, path);
    setLists((l) => ({ ...l, [k]: 'loading' }));
    listFolder(host, t, path).then(
      (data) => setLists((l) => ({ ...l, [k]: data })),
      (e) => setLists((l) => ({ ...l, [k]: { error: (e as Error).message } })),
    );
  };
  useEffect(() => {
    for (const k of open) {
      const [host, t, path] = k.split('\u0000');
      if (t === '') continue; // a host's row: its locations come from refreshLocations
      if (!lists[k]) load(host, t, path);
    }
  }, [open]);

  // Other hosts' folders and volumes, once their rows are opened.
  const locsOf = (host: string) => (host === here.host ? p.locs : locations.value[host]?.data);
  const others = (hosts.value ?? []).filter((h) => h.id !== here.host);

  const moving = new Set(items.filter((e) => e.type === 'dir').map((e) => joinPath(here.dir, e.name)));
  const isCurrent = (n: Node) => n.host === here.host && n.t === here.t && n.path === here.dir;
  const isMoving = (n: Node) => n.host === here.host && n.t === here.t && moving.has(n.path);

  // The visible rows, depth first.
  const rows: Node[] = [];
  const walk = (n: Node) => {
    rows.push(n);
    if (!open.has(key(n.host, n.t, n.path)) || isMoving(n)) return;
    if (n.hostRow) {
      const locs = locsOf(n.host);
      for (const f of locs?.folders ?? []) walk({ host: n.host, t: f.t, path: '/', name: f.name, depth: 1, note: f.path });
      for (const v of locs?.volumes ?? []) walk({ host: n.host, t: v.t, path: '/', name: v.name, depth: 1, volume: true, note: 'volume' });
      return;
    }
    const l = lists[key(n.host, n.t, n.path)];
    if (!l || l === 'loading' || 'error' in l) return;
    const dirs = sortEntries(
      l.entries.filter((e) => e.type === 'dir' && (p.showHidden || !isHidden(e))),
      { key: 'name', desc: false },
    );
    for (const e of dirs) walk({ host: n.host, t: n.t, path: joinPath(n.path, e.name), name: e.name, depth: n.depth + 1 });
  };
  for (const f of p.locs.folders) walk({ host: here.host, t: f.t, path: '/', name: f.name, depth: 0, note: f.path });
  for (const v of p.locs.volumes) walk({ host: here.host, t: v.t, path: '/', name: v.name, depth: 0, volume: true, note: 'volume' });
  for (const h of others) walk({ host: h.id, hostRow: true, t: '', path: '', name: h.name, depth: 0 });

  const toggle = (n: Node, to?: boolean) => {
    const k = key(n.host, n.t, n.path);
    const s = new Set(open);
    if (to ?? !s.has(k)) {
      s.add(k);
      if (n.hostRow && !locations.value[n.host]?.data) void refreshLocations(n.host);
    } else s.delete(k);
    setOpen(s);
  };
  const choose = (n: Node) => {
    if (n.hostRow) return toggle(n);
    if (isCurrent(n) || isMoving(n)) return;
    setPick(n);
    job.reset();
  };

  // The real path of a node: its listing says, else its parent's does.
  const realOf = (n: Node) => {
    const own = lists[key(n.host, n.t, n.path)];
    if (own && own !== 'loading' && !('error' in own)) return own.real;
    const parent = n.path === '/' ? null : lists[key(n.host, n.t, n.path.slice(0, n.path.lastIndexOf('/')) || '/')];
    if (parent && parent !== 'loading' && !('error' in parent)) return joinPath(parent.real, n.name);
    const root = locsOf(n.host)?.folders.find((f) => f.t === n.t);
    if (root) return (root.path === '/' ? '' : root.path) + (n.path === '/' ? '' : n.path) || '/';
    return `${n.t.slice(4)}:${n.path}`;
  };

  const job = useJobStart(
    (c) => startCopyOrMove(here.host, opRef.current, { t: here.t, dir: here.dir, names: items.map((e) => e.name) }, { host: pick!.host, t: pick!.t, dir: pick!.path }, c),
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
    const l = lists[key(at.host, at.t, at.path)];
    const entries = l && l !== 'loading' && !('error' in l) ? l.entries : [];
    openDialog((close) => (
      <NameDialog
        title="New folder"
        label="Folder name"
        here={{ host: at.host, t: at.t, dir: at.path, real: realOf(at), entries }}
        action="Create"
        run={async (name) => {
          await fsOp(at.host, 'mkdir', { t: at.t, path: joinPath(at.path, name) });
          load(at.host, at.t, at.path);
          toggle(at, true);
          setPick({ host: at.host, t: at.t, path: joinPath(at.path, name), name, depth: at.depth + 1 });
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
  const dest = pick ? (pick.host === here.host ? '' : hostLabel(pick.host) + ': ') + realOf(pick).replace(/\/?$/, '/') : '';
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
          const k = key(n.host, n.t, n.path);
          const l = lists[k];
          if (n.hostRow) return <HostRow key={k} n={n} i={i} open={open.has(k)} onToggle={() => toggle(n)} />;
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
              aria-selected={pick ? key(pick.host, pick.t, pick.path) === k : false}
              aria-disabled={current || mv || undefined}
              class={'mrow' + (pick && key(pick.host, pick.t, pick.path) === k ? ' on' : '') + (current || mv ? ' off' : '')}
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

/** Another host in the tree: "nas-01 · Remote · 6 locations", opening to them. */
function HostRow(p: { n: Node; i: number; open: boolean; onToggle: () => void }) {
  const h = hosts.value?.find((x) => x.id === p.n.host);
  const loc = locations.value[p.n.host];
  const count = loc?.data ? loc.data.folders.length + loc.data.volumes.length : undefined;
  const note = isAway(h) ? 'offline' : loc?.error && !loc.data ? "can't open" : p.open && !loc?.data ? '…' : count !== undefined ? `Remote · ${count} ${count === 1 ? 'location' : 'locations'}` : 'Remote';
  return (
    <div
      data-row={p.i}
      role="treeitem"
      tabIndex={-1}
      aria-level={1}
      aria-expanded={p.open}
      class="mrow mhost"
      style="padding-left: 8px"
      onClick={p.onToggle}
      onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), p.onToggle())}
    >
      <button type="button" class="mchev" tabIndex={-1} aria-label={(p.open ? 'Close ' : 'Open ') + p.n.name} onClick={(e) => (e.stopPropagation(), p.onToggle())}>
        {p.open ? <ChevronDown size={11} /> : <ChevronRight size={11} />}
      </button>
      <HostsIcon />
      <span class="mname">{p.n.name}</span>
      <span class="mnote">{note}</span>
    </div>
  );
}
