// Files on a phone (boards Mobile · Files, row actions, selecting and Move to): the
// folder's name and figures with Select and +, a path bar whose first crumb opens
// the locations, search and sort, then big rows with a ⋮ sheet. Tapping a folder
// opens it, a file opens in the editor and an archive opens its sheet, Unzip first.
// Long-press or Select starts select mode: Move, Copy, Download, Compress, Delete.
// Uploads show as a card above the tab bar. Listing, dialogs and jobs are the
// desktop page's.
import { useSignal } from '@preact/signals';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import {
  archiveStem,
  baseName,
  crumbs,
  type Entry,
  fileKind,
  freeName,
  isDir,
  isHidden,
  joinPath,
  type Locations,
  locationHref,
  octal,
  type SortKey,
  sortEntries,
  startFileJob,
} from '../../lib/files';
import { fileSize, fileTime, plural } from '../../lib/format';
import { hostLabel, hosts, isAway } from '../../lib/hosts';
import { query, setQuery } from '../../lib/router';
import { type FolderSearch, hitHref, useFolderSearch } from '../../lib/search';
import { settings } from '../../lib/settings';
import { answer, cancelAll, clearFinished, enqueue, isActive, panelsShown, pauseAll, pickedFiles, resumeAll, totals, uploads } from '../../lib/uploads';
import { HeadButton, MobilePage, MobileSearch } from '../../components/MobilePage';
import { openActions, RowMenu, type SheetAction } from '../../components/RowMenu';
import { ActionBar, longPress, SelectHeader, SelectTick } from '../../components/SelectBar';
import { Sheet } from '../../components/Sheet';
import { openDialog } from '../../components/Dialog';
import { switchHost } from '../../components/HostSwitcher';
import { LoadError } from '../../components/States';
import { notify } from '../../components/Toasts';
import {
  ArchiveIcon,
  ArrowRightIcon,
  BoxIcon,
  ChevronDown,
  ChevronRight,
  CloseIcon,
  CopyIcon,
  DiskIcon,
  DownloadIcon,
  EyeIcon,
  EyeOffIcon,
  FileIcon as PlainFileIcon,
  HostsIcon,
  LockIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  SearchIcon,
  SortIcon,
  TrashIcon,
  UploadIcon,
} from '../../components/icons';
import { CantBrowse } from './CantBrowse';
import { FileIcon } from './FileIcon';
import { canExtract, filesHref, folderActions, go, locationName, refreshLocations, setShowHidden, showHidden, sort, useListing } from './Files';
import { FolderGlyph, MoveSheet, type MoveOp, NewFolderIcon } from './MobileMoveSheet';
import { UploadRows } from './UploadPanel';

export function MobileFiles(p: { host: string; t: string; path: string; locs: Locations | undefined; locError?: string }) {
  if (p.t) return <Explorer key={p.host + '|' + p.t} host={p.host} t={p.t} path={p.path} locs={p.locs} />;
  const none = p.locs && !p.locs.folders.length && !p.locs.volumes.length && !p.locs.containers.length;
  return (
    <MobilePage title="Files" class="mfiles">
      {p.locError && !p.locs ? (
        <LoadError title="Couldn't load locations" message={p.locError} onRetry={() => void refreshLocations(p.host)} />
      ) : none ? (
        <div class="mnone">
          <b>No folders, volumes or running containers</b>
          <span>Folders to browse are set in Settings · Folders.</span>
        </div>
      ) : (
        <p class="mempty mpad">Loading locations…</p>
      )}
    </MobilePage>
  );
}

/** A row's coloured tile: folders blue, archives amber, the rest grey. */
export function FileTile(props: { e: Entry }) {
  const kind = fileKind(props.e);
  return (
    <span class={'mftile ' + kind}>
      <FileIcon kind={kind} size={20} />
    </span>
  );
}

/** "Folder · Nov 28, 09:14", "1.2 KB · Nov 28, 09:14", "→ /missing" for a broken link. */
export function entryMeta(e: Entry) {
  if (isDir(e)) return 'Folder · ' + fileTime(e.mtime);
  if (e.type === 'link' && !e.targetType) return '→ ' + (e.target ?? '');
  return fileSize(e.size) + ' · ' + fileTime(e.mtime);
}

const SORTS: { key: SortKey; label: string; up: string; down: string }[] = [
  { key: 'name', label: 'Name', up: 'A to Z', down: 'Z to A' },
  { key: 'size', label: 'Size', up: 'smallest first', down: 'largest first' },
  { key: 'mtime', label: 'Modified', up: 'oldest first', down: 'newest first' },
];

function Explorer(props: { host: string; t: string; path: string; locs: Locations | undefined }) {
  const { host, t, path, locs } = props;
  const { data, error, reload } = useListing(host, t, path);
  const [filter, setFilter] = useState('');
  const [deep, setDeep] = useState(false);
  const [selecting, setSelecting] = useState(false);
  const selection = useSignal(new Set<string>());
  const picker = useRef<HTMLInputElement>(null);
  const folderPicker = useRef<HTMLInputElement>(null);

  const stopSelecting = () => {
    setSelecting(false);
    selection.value = new Set();
  };
  // Another folder starts afresh.
  useEffect(() => {
    stopSelecting();
    setFilter('');
  }, [path]);

  const hidden = showHidden.value;
  const all = data?.entries;
  const text = filter.trim().toLowerCase();
  const rows = useMemo(() => {
    if (!all) return undefined;
    const shown = all.filter((e) => (hidden || !isHidden(e)) && (!text || e.name.toLowerCase().includes(text)));
    return sortEntries(shown, sort.value);
  }, [all, hidden, text, sort.value]);

  // Selected names that are no longer shown drop out of the selection.
  useEffect(() => {
    if (!rows || !selection.value.size) return;
    const names = new Set(rows.map((e) => e.name));
    const kept = [...selection.value].filter((n) => names.has(n));
    if (kept.length !== selection.value.size) selection.value = new Set(kept);
  }, [rows]);

  // A search result opened here: ?select= names the file to show, once.
  const want = query.value.get('select');
  useEffect(() => {
    if (!want || !data) return;
    const e = data.entries.find((x) => x.name === want);
    if (e) {
      setFilter('');
      if (isHidden(e) && !hidden) setShowHidden(true);
      requestAnimationFrame(() => {
        const row = document.querySelector<HTMLElement>(`.mfrow[data-name="${CSS.escape(want)}"]`);
        row?.scrollIntoView({ block: 'center' });
        row?.classList.add('mffound');
      });
    }
    setQuery({ select: null });
  }, [want, data]);

  const found = useFolderSearch({ host, t, dir: path, query: filter, on: deep, hidden });
  const searching = deep && found.value.state !== 'idle';

  const locName = locationName(locs, t);
  const folderLabel = path === '/' ? locName : baseName(path);
  const act = folderActions({ host, t, path, data, locs, locName, reload, created: () => reload(), clear: stopSelecting });
  const selected = rows?.filter((e) => selection.value.has(e.name)) ?? [];
  const n = selected.length;
  const sizeOf = (es: Entry[]) => es.filter((e) => !isDir(e)).reduce((s, e) => s + e.size, 0);

  const toggle = (e: Entry, on: boolean) => {
    const s = new Set(selection.value);
    if (on) s.add(e.name);
    else s.delete(e.name);
    selection.value = s;
  };
  const startWith = (e: Entry) => {
    setSelecting(true);
    selection.value = new Set([e.name]);
  };

  const moveTo = (items: Entry[], op: MoveOp) => {
    const h = act.here();
    if (!h || !locs || !items.length) return;
    openDialog((close) => <MoveSheet here={h} items={items} op={op} locs={locs} showHidden={hidden} onDone={stopSelecting} onClose={close} />);
  };
  const unzipName = (e: Entry) => freeName(archiveStem(e.name), new Set(all?.map((x) => x.name)));
  const unzipHere = async (e: Entry) => {
    try {
      await startFileJob(host, 'extract', { t, dir: path, names: [e.name], name: unzipName(e), conflict: 'fail' });
    } catch (err) {
      notify.err("Couldn't unzip " + e.name, (err as ApiError).message);
    }
  };
  const upload = (list: FileList | null) => {
    if (data && list?.length) enqueue(host, t, path, data.real, pickedFiles(list));
  };

  const rowActions = (e: Entry): SheetAction[] => {
    const own: SheetAction[] = canExtract(e)
      ? [
          { label: 'Unzip here', icon: <ArchiveIcon size={18} />, primary: true, meta: `→ ${folderLabel}/${unzipName(e)}/`, onSelect: () => void unzipHere(e) },
          { label: 'Unzip to…', icon: <ArrowRightIcon size={18} />, disabled: !locs, onSelect: () => moveTo([e], 'extract') },
        ]
      : [{ label: 'Open', icon: isDir(e) ? <FolderGlyph size={18} /> : <PlainFileIcon size={18} />, onSelect: () => act.open(e) }];
    return [
      ...own,
      { label: 'Download', icon: <DownloadIcon size={18} />, meta: isDir(e) ? `as .${settings.value.downloadFormat}` : fileSize(e.size), onSelect: () => act.download([e]) },
      { label: 'Rename', icon: <PencilIcon size={18} />, onSelect: () => act.rename(e) },
      { label: 'Move…', icon: <ArrowRightIcon size={18} />, disabled: !locs, onSelect: () => moveTo([e], 'move') },
      { label: 'Copy…', icon: <CopyIcon size={18} />, disabled: !locs, onSelect: () => moveTo([e], 'copy') },
      { label: 'Permissions', icon: <LockIcon size={18} />, meta: `${octal(e.mode).replace(/^0(?=\d{3})/, '')} · ${e.uid}:${e.gid}`, onSelect: () => act.permissions([e]) },
      { label: 'Delete…', icon: <TrashIcon size={18} />, danger: true, onSelect: () => act.remove([e]) },
    ];
  };
  const openRow = (e: Entry) => openActions({ title: e.name, sub: entryMeta(e), icon: <FileTile e={e} />, actions: rowActions(e) });

  const addSheet = () =>
    openActions({
      title: 'Add to ' + folderLabel,
      sub: data?.real,
      actions: [
        { label: 'Upload files', icon: <UploadIcon size={18} />, meta: 'from this phone', onSelect: () => picker.current?.click() },
        { label: 'Upload a folder', icon: <FolderGlyph size={18} />, onSelect: () => folderPicker.current?.click() },
        { label: 'New file', icon: <PlainFileIcon size={18} />, onSelect: act.newFile },
        { label: 'New folder', icon: <NewFolderIcon />, onSelect: act.newFolder },
      ],
    });
  const sortSheet = () => {
    const s = sort.value;
    openActions({
      title: 'Sort and show',
      actions: [
        ...SORTS.map((o) => ({
          label: o.label,
          primary: s.key === o.key,
          meta: s.key === o.key ? (s.desc ? o.down : o.up) : undefined,
          onSelect: () => (sort.value = { key: o.key, desc: s.key === o.key ? !s.desc : false }),
        })),
        { label: hidden ? 'Hide hidden files' : 'Show hidden files', icon: hidden ? <EyeOffIcon size={18} /> : <EyeIcon size={18} />, onSelect: () => setShowHidden(!hidden) },
        { label: deep ? 'Search this folder only' : 'Search subfolders too', icon: <SearchIcon size={18} />, onSelect: () => setDeep(!deep) },
      ],
    });
  };

  const shownSize = rows ? fileSize(sizeOf(rows)) : '';
  const sub = rows ? `${plural(rows.length, 'item')} · ${shownSize}` : error ? '' : 'Loading…';
  const head = selecting ? (
    <SelectHeader count={n} total={rows?.length ?? 0} sub={fileSize(sizeOf(selected))} onAll={(on) => (selection.value = new Set(on ? rows?.map((e) => e.name) : []))} onDone={stopSelecting} />
  ) : undefined;
  const folder = locs?.folders.find((f) => f.t === t);

  let body;
  if (error) body = <ErrorState host={host} t={t} path={path} locName={locName} error={error} onRetry={reload} />;
  else if (searching) body = <Found host={host} t={t} dir={path} query={filter} state={found.value} />;
  else if (!rows) body = <p class="mempty mpad">Loading folder…</p>;
  else if (!rows.length)
    body = text ? (
      <div class="mnone">
        <b>Nothing here matches “{filter.trim()}”</b>
        <button type="button" class="mtextbtn" onClick={() => setFilter('')}>
          Clear the search
        </button>
      </div>
    ) : all?.length ? (
      <div class="mnone">
        <b>Only hidden files here</b>
        <button type="button" class="mtextbtn" onClick={() => setShowHidden(true)}>
          Show hidden files
        </button>
      </div>
    ) : (
      <div class="mnone">
        <b>This folder is empty</b>
        <span>Tap + to upload files or make a new one.</span>
      </div>
    );
  else
    body = (
      <>
        <div class="mgcard mflist">
          {rows.map((e) => (
            <Row key={e.name} e={e} selecting={selecting} selected={selection.value.has(e.name)} onSelect={(on) => toggle(e, on)} onLongPress={() => startWith(e)} onOpen={() => (canExtract(e) ? openRow(e) : act.open(e))} href={isDir(e) ? filesHref(t, joinPath(path, e.name)) : undefined} actions={() => rowActions(e)} />
          ))}
        </div>
        <p class="mfoot">{['Long-press a file to start selecting', folder?.free ? `${fileSize(folder.free)} free` : ''].filter(Boolean).join(' · ')}</p>
      </>
    );

  return (
    <MobilePage
      title={folderLabel}
      sub={sub}
      head={head}
      class="mfiles"
      actions={
        <>
          <HeadButton onClick={() => setSelecting(true)} disabled={!rows?.length || searching}>
            Select
          </HeadButton>
          <HeadButton icon label="Add files or folders" onClick={addSheet} disabled={!data}>
            <PlusIcon size={20} />
          </HeadButton>
        </>
      }
      below={
        <>
          <PathBar host={host} t={t} path={path} locName={locName} locs={locs} />
          <MobileSearch
            label={deep ? 'Search below this folder' : 'Filter this folder'}
            placeholder={deep ? 'Search below this folder' : 'Search this folder'}
            value={filter}
            onValue={setFilter}
            after={
              <button type="button" class="mfsort" aria-label={`Sort and show: by ${SORTS.find((o) => o.key === sort.value.key)!.label}`} aria-haspopup="dialog" onClick={sortSheet}>
                <SortIcon size={16} />
                {SORTS.find((o) => o.key === sort.value.key)!.label}
              </button>
            }
          />
        </>
      }
    >
      <input type="file" multiple hidden ref={picker} onChange={(ev) => (upload(ev.currentTarget.files), (ev.currentTarget.value = ''))} />
      <input
        type="file"
        multiple
        hidden
        ref={(el) => {
          folderPicker.current = el;
          el?.setAttribute('webkitdirectory', '');
        }}
        onChange={(ev) => (upload(ev.currentTarget.files), (ev.currentTarget.value = ''))}
      />
      {body}
      {!selecting ? <UploadCard /> : null}
      {selecting ? (
        <ActionBar
          label="Selected items"
          actions={[
            { label: 'Move', icon: <ArrowRightIcon size={22} />, disabled: !n || !locs, onClick: () => moveTo(selected, 'move') },
            { label: 'Copy', icon: <CopyIcon size={22} />, disabled: !n || !locs, onClick: () => moveTo(selected, 'copy') },
            { label: 'Download', icon: <DownloadIcon size={22} />, disabled: !n, onClick: () => act.download(selected) },
            { label: 'Compress', icon: <ArchiveIcon size={22} />, disabled: !n, onClick: () => act.compress(selected) },
            { label: 'Delete', icon: <TrashIcon size={22} />, danger: true, disabled: !n, onClick: () => act.remove(selected) },
          ]}
        />
      ) : null}
    </MobilePage>
  );
}

function Row(props: {
  e: Entry;
  selecting: boolean;
  selected: boolean;
  onSelect: (on: boolean) => void;
  onLongPress: () => void;
  onOpen: () => void;
  href?: string;
  actions: () => SheetAction[];
}) {
  const { e, selecting, selected } = props;
  const meta = entryMeta(e);
  const body = (
    <>
      <FileTile e={e} />
      <span class="mftext">
        <b class={isHidden(e) ? 'muted' : undefined}>{e.name}</b>
        <span>{meta}</span>
      </span>
    </>
  );
  if (selecting) {
    return (
      <div class={'mfrow' + (selected ? ' on' : '')} data-name={e.name}>
        <SelectTick on={selected} label={'Select ' + e.name} onChange={props.onSelect} />
        <button type="button" class="mfmain" tabIndex={-1} aria-hidden="true" onClick={() => props.onSelect(!selected)}>
          {body}
        </button>
      </div>
    );
  }
  const press = longPress(props.onLongPress);
  return (
    <div class="mfrow" data-name={e.name}>
      {props.href ? (
        <a class="mfmain" href={props.href} {...press} onClick={(ev) => (ev.preventDefault(), go(props.href!))}>
          {body}
        </a>
      ) : (
        <button type="button" class="mfmain" {...press} onClick={props.onOpen}>
          {body}
        </button>
      )}
      <RowMenu buttonLabel={'Actions for ' + e.name} title={e.name} sub={meta} icon={<FileTile e={e} />} actions={props.actions} />
    </div>
  );
}

/** The path, scrolled to its end. The first crumb is the location: it opens the others. */
function PathBar(props: { host: string; t: string; path: string; locName: string; locs: Locations | undefined }) {
  const ref = useRef<HTMLElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.scrollLeft = ref.current.scrollWidth;
  }, [props.path]);
  const cs = crumbs(props.locName, props.path);
  return (
    <nav class="mpath" aria-label="Path" ref={ref}>
      <button
        type="button"
        class={'mcrumb loc' + (props.path === '/' ? ' on' : '')}
        aria-haspopup="dialog"
        aria-label={`${props.locName}: switch location`}
        onClick={() => openDialog((close) => <LocationsSheet host={props.host} locs={props.locs} current={props.t} onClose={close} />)}
      >
        {props.locName}
        <ChevronDown size={11} />
      </button>
      {cs.slice(1).map((c, i, rest) => (
        <>
          <ChevronRight size={11} class="msep" />
          <a key={c.path} class="mcrumb" href={filesHref(props.t, c.path)} aria-current={i === rest.length - 1 ? 'page' : undefined} onClick={(ev) => (ev.preventDefault(), go(filesHref(props.t, c.path)))}>
            {c.name}
          </a>
        </>
      ))}
    </nav>
  );
}

/** The host's folders, volumes and running containers, then the other hosts. */
export function LocationsSheet(props: { host: string; locs: Locations | undefined; current: string; onClose: () => void }) {
  const { locs, current } = props;
  const others = (hosts.value ?? []).filter((h) => h.id !== props.host);
  const item = (t: string, name: string, icon: preact.ComponentChildren, meta: string, off?: string) => (
    <li key={t}>
      {off ? (
        <span class="maction" aria-disabled="true">
          <span class="maicon">{icon}</span>
          <span class="malabel">
            {name}
            <small>{off}</small>
          </span>
        </span>
      ) : (
        <a class={'maction' + (t === current ? ' primary' : '')} href={locationHref(t)} aria-current={t === current ? 'page' : undefined} onClick={props.onClose}>
          <span class="maicon">{icon}</span>
          <span class="malabel">{name}</span>
          {meta ? <span class={'mameta' + (meta.startsWith('/') ? ' lead-ellipsis' : '')}>{meta.startsWith('/') ? `\u200e${meta}\u200e` : meta}</span> : null}
        </a>
      )}
    </li>
  );
  const group = (title: string, items: preact.ComponentChildren[]) =>
    items.length ? (
      <>
        <span class="mlgroup">{title}</span>
        <ul class="mactions">{items}</ul>
      </>
    ) : null;
  return (
    <Sheet label="Locations" onClose={props.onClose} class="msheet mlocs">
      <div class="mshead">
        <span class="mstitle">
          <b>Locations</b>
          <span>{hostLabel(props.host)}</span>
        </span>
      </div>
      {!locs ? <p class="mempty">Loading…</p> : null}
      {locs?.docker ? <p class="mempty">Can't reach Docker, so volumes and containers aren't listed.</p> : null}
      {group('Folders', locs?.folders.map((f) => item(f.t, f.name, <FolderGlyph size={18} />, f.path, f.error)) ?? [])}
      {group('Volumes', locs?.volumes.map((v) => item(v.t, v.name, <DiskIcon size={18} />, v.inUse ? (v.size >= 0 ? fileSize(v.size) : '') : 'unused')) ?? [])}
      {group(
        'Containers',
        locs?.containers.map((c) => item(c.t, c.name, <BoxIcon size={18} />, c.image, c.browsable === false ? 'No find or stat program, so its files can’t be browsed' : undefined)) ?? [],
      )}
      {group(
        'Other hosts',
        others.map((h) => (
          <li key={h.id}>
            <button type="button" class="maction" disabled={isAway(h)} onClick={() => (props.onClose(), switchHost(h.id))}>
              <span class="maicon">
                <HostsIcon />
              </span>
              <span class="malabel">{h.name}</span>
              <span class="mameta">{isAway(h) ? 'offline' : h.local ? 'Local' : 'Remote'}</span>
            </button>
          </li>
        )),
      )}
      <button type="button" class="mcancelbtn" onClick={props.onClose}>
        Cancel
      </button>
    </Sheet>
  );
}

function ErrorState(props: { host: string; t: string; path: string; locName: string; error: ApiError; onRetry: () => void }) {
  const { error: err, t, path } = props;
  if (err.code === 'not_found' || err.code === 'not_dir')
    return (
      <div class="mnone">
        <b>This folder isn't there</b>
        <span>{path} may have been moved or deleted.</span>
        <a class="mhbtn" href={filesHref(t, '/')}>
          Go to the top of {props.locName}
        </a>
      </div>
    );
  if ((err.code === 'no_tools' || err.code === 'not_running') && t.startsWith('ctr:')) return <CantBrowse host={props.host} id={t.slice(4)} reason={err.code} />;
  return <LoadError title={`Can't open ${path}`} message={err.message} onRetry={props.onRetry} />;
}

/** Search in subfolders: what was found below the folder, as rows. */
function Found(props: { host: string; t: string; dir: string; query: string; state: FolderSearch }) {
  const { host, t, dir, state } = props;
  const below = (p: string) => (dir === '/' ? p.slice(1) : p.slice(dir.length + 1));
  if (state.state === 'error')
    return <p class="mempty mpad">{state.error?.code === 'no_tools' ? "Can't search this container: it has no find program." : (state.error?.message ?? "Couldn't search.")}</p>;
  if (state.state !== 'done') return <p class="mempty mpad">Searching below {dir}…</p>;
  const matches = [...state.matches].sort((a, b) => a.path.localeCompare(b.path));
  return (
    <>
      <p class={'mempty mpad' + (state.stopped ? ' amber' : '')} role="status">
        {plural(matches.length, 'match', 'matches')} below {dir}
        {state.stopped ? ' · Stopped early, refine the search' : ''}
      </p>
      {matches.length ? (
        <div class="mgcard mflist">
          {matches.map((m) => {
            const e = { name: m.path.slice(m.path.lastIndexOf('/') + 1), type: m.type, size: m.size, mtime: m.mtime } as Entry;
            const href = hitHref({ kind: 'file', host, t, path: m.path, type: m.type, label: '', detail: '' });
            return (
              <div class="mfrow" key={m.path}>
                <a class="mfmain" href={href} onClick={(ev) => (ev.preventDefault(), go(href))}>
                  <FileTile e={e} />
                  <span class="mftext">
                    <b>{below(m.path)}</b>
                    <span>{entryMeta(e)}</span>
                  </span>
                </a>
              </div>
            );
          })}
        </div>
      ) : (
        <div class="mnone">
          <b>Nothing below {dir} matches “{props.query.trim()}”</b>
        </div>
      )}
    </>
  );
}

/**
 * The upload card above the tab bar (board Mobile · Files): what's going up, how
 * far, and Pause or Resume. A name already there asks here. Tapping it lists them all.
 */
export function UploadCard() {
  const list = uploads.value;
  useEffect(() => {
    panelsShown.value++;
    return () => void panelsShown.value--;
  }, []);
  if (!list.length) return null;
  const active = list.filter(isActive);
  const sending = list.find((u) => u.state === 'sending');
  const asking = list.find((u) => u.state === 'asking');
  const paused = active.length > 0 && active.every((u) => u.state === 'paused' || u.state === 'asking');
  const tot = totals(list);
  const done = list.filter((u) => u.state === 'done').length;
  const failed = list.filter((u) => u.state === 'failed').length;

  let title: string;
  let detail: string;
  if (asking) {
    title = `${asking.name} is already there`;
    detail = 'Replace it, or skip this file';
  } else if (active.length) {
    const one = active.length === 1 ? (sending ?? active[0]) : null;
    title = (paused ? 'Paused · ' : 'Uploading ') + (one ? one.name : plural(active.length, 'file'));
    detail = `${fileSize(tot.sent)} of ${fileSize(tot.size)} · ${tot.pct}%` + (paused ? ' · Resume goes on from there' : ' · resumes if you lose signal');
  } else {
    title = `Uploaded ${plural(done, 'file')}`;
    detail = failed ? `${failed} not uploaded` : 'into ' + (baseName(list[list.length - 1].real) || '/');
  }

  const showAll = () =>
    openDialog((close) => (
      <Sheet label="Uploads" onClose={close} class="mupsheet">
        <div class="mshead">
          <span class="mstitle">
            <b>Uploads</b>
            <span>
              {fileSize(tot.sent)} of {fileSize(tot.size)} · {tot.pct}%
            </span>
          </span>
        </div>
        <UploadRows list={uploads.value} />
        {active.length ? (
          <button type="button" class="mcancelbtn danger" onClick={() => (cancelAll(), close())}>
            Cancel all uploads
          </button>
        ) : null}
        <button type="button" class="mcancelbtn" onClick={close}>
          Close
        </button>
      </Sheet>
    ));

  return (
    <div class={'mupcard' + (paused ? ' paused' : '')} role="status" aria-label="Uploads">
      <button type="button" class="mupmain" onClick={showAll} aria-label={`${title}. ${detail}. Show all uploads`}>
        <UploadIcon size={18} />
        <span class="muptext">
          <b>{title}</b>
          <span>{detail}</span>
          {active.length ? (
            <span class="mupbar" aria-hidden="true">
              <span style={`width: ${tot.pct}%`} />
            </span>
          ) : null}
        </span>
      </button>
      {asking ? (
        <span class="mupacts">
          <button type="button" class="mhbtn" onClick={() => answer(asking.key, false)}>
            Skip
          </button>
          <button type="button" class="mhbtn danger" onClick={() => answer(asking.key, true)}>
            Replace
          </button>
        </span>
      ) : active.length ? (
        <button type="button" class="mupbtn" aria-label={paused ? 'Resume uploads' : 'Pause uploads'} onClick={paused ? resumeAll : pauseAll}>
          {paused ? <PlayIcon size={16} /> : <PauseIcon size={16} />}
        </button>
      ) : (
        <button type="button" class="mupbtn" aria-label="Close" onClick={clearFinished}>
          <CloseIcon size={16} />
        </button>
      )}
    </div>
  );
}
