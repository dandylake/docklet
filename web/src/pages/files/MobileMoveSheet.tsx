// Move to on a phone (board Files › Move to): a tall sheet that browses one folder
// at a time. ‹ goes up, and above a location's top to the list of locations; New
// folder makes one where you are and goes into it. The button names the real path.
// The same sheet copies, and unzips an archive into the folder chosen.
import { useEffect, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { type Entry, isDir, isHidden, joinPath, type Listing, listFolder, type Locations, fsOp, parentPath, sortEntries, startCopyOrMove, startFileJob } from '../../lib/files';
import { fileSize, plural } from '../../lib/format';
import { Sheet } from '../../components/Sheet';
import { openDialog } from '../../components/Dialog';
import { ErrorAlert } from '../../components/form';
import { ChevronLeft, ChevronRight, DiskIcon } from '../../components/icons';
import { ExistsAsk, type Here, NameDialog, useJobStart } from './dialogs';

export type MoveOp = 'move' | 'copy' | 'extract';
const VERB: Record<MoveOp, string> = { move: 'Move', copy: 'Copy', extract: 'Unzip' };
const ING: Record<MoveOp, string> = { move: 'Moving', copy: 'Copying', extract: 'Unzipping' };

interface At {
  t: string;
  path: string;
}
const key = (a: At) => a.t + '\u0000' + a.path;

export const FolderGlyph = (props: { size?: number }) => (
  <svg width={props.size ?? 20} height={props.size ?? 20} viewBox="0 0 24 24" fill="rgba(76,130,251,0.25)" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" aria-hidden="true">
    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
  </svg>
);

export const NewFolderIcon = (props: { size?: number }) => (
  <svg width={props.size ?? 18} height={props.size ?? 18} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM12 10v6M9 13h6" />
  </svg>
);

export function MoveSheet(p: { here: Here; items: Entry[]; op: MoveOp; locs: Locations; showHidden: boolean; onDone: () => void; onClose: () => void }) {
  const { here, items, op } = p;
  // null: the list of locations, above every location's top.
  const [at, setAt] = useState<At | null>({ t: here.t, path: here.dir });
  const [lists, setLists] = useState<Record<string, Listing | { error: string }>>({});

  const load = (a: At) =>
    listFolder(here.host, a.t, a.path).then(
      (data) => setLists((l) => ({ ...l, [key(a)]: data })),
      (e) => setLists((l) => ({ ...l, [key(a)]: { error: (e as ApiError).message } })),
    );
  useEffect(() => {
    if (at && !lists[key(at)]) void load(at);
  }, [at && key(at)]);

  const l = at ? lists[key(at)] : undefined;
  const listing = l && !('error' in l) ? l : undefined;
  // The folders being moved can't be opened: nothing goes into itself.
  const moving = new Set(items.filter(isDir).map((e) => joinPath(here.dir, e.name)));
  const dirs = listing ? sortEntries(listing.entries.filter((e) => isDir(e) && (p.showHidden || !isHidden(e))), { key: 'name', desc: false }) : [];
  const current = !!at && at.t === here.t && at.path === here.dir;
  // Unzipping into the folder the archive is in is fine; moving there does nothing.
  const canPick = !!listing && !(current && op !== 'extract');

  const job = useJobStart(
    (c) =>
      op === 'extract'
        ? startFileJob(here.host, 'extract', { t: here.t, dir: here.dir, names: [items[0].name], to: { t: at!.t, dir: at!.path }, conflict: c })
        : startCopyOrMove(here.host, op, { t: here.t, dir: here.dir, names: items.map((e) => e.name) }, { host: here.host, t: at!.t, dir: at!.path }, c),
    () => (p.onDone(), p.onClose()),
  );
  const go = (a: At | null) => {
    setAt(a);
    job.reset();
  };
  const up = () => (at && at.path !== '/' ? go({ t: at.t, path: parentPath(at.path) }) : go(null));

  const newFolder = () => {
    if (!at || !listing) return;
    const where = at;
    openDialog((close) => (
      <NameDialog
        title="New folder"
        label="Folder name"
        here={{ host: here.host, t: where.t, dir: where.path, real: listing.real, entries: listing.entries }}
        action="Create"
        run={async (name) => {
          await fsOp(here.host, 'mkdir', { t: where.t, path: joinPath(where.path, name) });
          void load(where);
          go({ t: where.t, path: joinPath(where.path, name) });
        }}
        onClose={close}
      />
    ));
  };

  const what = items.length === 1 ? items[0].name : plural(items.length, 'item');
  const sub = items.length === 1 ? `from ${here.real}` : items.map((e) => e.name).join(', ');
  const files = items.filter((e) => !isDir(e));
  const size = files.length ? fileSize(files.reduce((n, e) => n + e.size, 0)) : '';
  const free = at ? p.locs.folders.find((f) => f.t === at.t)?.free : undefined;
  const real = listing?.real ?? '';
  const note = current && op !== 'extract' ? `${what} ${items.length === 1 ? 'is' : 'are'} already here: pick another folder` : [size, free ? `${fileSize(free)} free on this disk` : '', 'a name clash asks before replacing'].filter(Boolean).join(' · ');

  return (
    <Sheet label={`${VERB[op]} to`} onClose={p.onClose} busy={job.busy} class="mmove">
      <div class="mmhead">
        <span class="mstitle">
          <b>
            {VERB[op]} {what}
          </b>
          <span>{sub}</span>
        </span>
        <button type="button" class="mhbtn icon" aria-label="New folder here" disabled={!listing || job.busy} onClick={newFolder}>
          <NewFolderIcon />
        </button>
      </div>
      <div class="mmwhere">
        <button type="button" class="mmup" aria-label={at ? 'Up one folder' : 'Locations'} disabled={!at || job.busy} onClick={up}>
          <ChevronLeft size={16} />
        </button>
        <span class="mono lead-ellipsis" role="status">
          {at ? (real ? `‎${real}‎` : '…') : 'Locations'}
        </span>
      </div>
      <div class="mmlist" role="group" aria-label="Folders">
        {!at ? (
          [...p.locs.folders.map((f) => ({ t: f.t, name: f.name, note: f.path, volume: false })), ...p.locs.volumes.map((v) => ({ t: v.t, name: v.name, note: 'volume', volume: true }))].map((x) => (
            <button key={x.t} type="button" class="mmrow" onClick={() => go({ t: x.t, path: '/' })}>
              {x.volume ? <DiskIcon size={20} /> : <FolderGlyph />}
              <span class="mmname">{x.name}</span>
              <span class="mmnote">{x.note}</span>
              <ChevronRight size={14} />
            </button>
          ))
        ) : l && 'error' in l ? (
          <p class="mempty mpad">{l.error}</p>
        ) : !listing ? (
          <p class="mempty mpad">Loading…</p>
        ) : !dirs.length ? (
          <p class="mempty mpad">No folders in here.</p>
        ) : (
          dirs.map((e) => {
            const path = joinPath(at.path, e.name);
            const off = at.t === here.t && moving.has(path);
            return (
              <button key={e.name} type="button" class="mmrow" disabled={off || job.busy} onClick={() => go({ t: at.t, path })}>
                <FolderGlyph />
                <span class="mmname">{e.name}</span>
                {off ? <span class="mmnote">{op === 'copy' ? 'copying' : 'moving'}</span> : null}
                <ChevronRight size={14} />
              </button>
            );
          })
        )}
      </div>
      {job.ex && at ? <ExistsAsk ex={job.ex} where={real || 'this folder'} busy={job.busy} onPick={(c) => job.go(c)} /> : null}
      <ErrorAlert>{job.err}</ErrorAlert>
      <span class="mmfree">{at ? note : 'Pick a location'}</span>
      <div class="mmfoot">
        <button type="button" class="mcancelbtn" onClick={p.onClose} disabled={job.busy}>
          Cancel
        </button>
        <button type="button" class="mmgo" disabled={!canPick || job.busy || !!job.ex} aria-label={canPick ? `${VERB[op]} to ${real}` : undefined} onClick={() => job.go('fail')}>
          {job.busy && !job.ex ? `${ING[op]}…` : canPick ? (
            <>
              {VERB[op]} to <span class="lead-ellipsis">{`‎${real}‎`}</span>
            </>
          ) : (
            VERB[op]
          )}
        </button>
      </div>
    </Sheet>
  );
}
