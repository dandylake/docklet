// Files (board 08): the Locations panel, then the explorer for one folder: back,
// forward and up, the path, Filter this folder, the action bar (or the selection's
// actions), Hidden files, the table, and the status bar.
import { computed, signal, useSignal } from '@preact/signals';
import { settings } from '../../lib/settings';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import {
  archiveBadge,
  baseName,
  editorHref,
  locationHref,
  crumbs,
  downloadUrl,
  type Entry,
  fileKind,
  isDir,
  isHidden,
  type Listing,
  listFolder,
  type Locations,
  loadLocations,
  openAction,
  parentPath,
  joinPath,
  selectionLabel,
  type Sort,
  type SortKey,
  sortEntries,
  startDownload,
} from '../../lib/files';
import { fileSize, fileTime, fullTime, plural } from '../../lib/format';
import { currentHost, hostLabel } from '../../lib/hosts';
import { onJobDone } from '../../lib/jobs';
import { navigate, query, setQuery } from '../../lib/router';
import { useFolderSearch } from '../../lib/search';
import { type Column, Table } from '../../components/Table';
import { FilterBox } from '../../components/FilterBox';
import { MenuButton, type MenuItem } from '../../components/Menu';
import { Switch } from '../../components/Switch';
import { EmptyState, LoadError, NoMatch } from '../../components/States';
import { notify } from '../../components/Toasts';
import { ChevronLeft, ChevronRight } from '../../components/icons';
import { openDialog } from '../../components/Dialog';
import { FileIcon } from './FileIcon';
import { CompressDialog, DeleteDialog, ExtractDialog, type Here, newFile, newFolder, PermissionsDialog, rename } from './dialogs';
import { MoveDialog } from './MoveDialog';
import { clipboard, transfer } from './transfer';
import { UploadPanel } from './UploadPanel';
import { droppedFiles, enqueue, onUploaded, pickedFiles } from '../../lib/uploads';
import { LocationsPanel } from './LocationsPanel';
import { CantBrowse } from './CantBrowse';
import { FoundList } from './FoundList';
import { MobileFiles } from './MobileFiles';
import { narrow } from '../../lib/viewport';


const LAST_LOCATION = 'docklet.files.location';
const MAC = /Mac|iPhone|iPad/.test(navigator.platform);
/** What a row drag carries, so the folder it's dropped on knows what to move. */
const MIME = 'application/x-docklet-files';
// Hidden files start as Settings · General says; the toolbar's switch overrides
// that until the tab closes.
const HIDDEN = 'docklet.files.hidden';

export const locations = signal<Record<string, { data?: Locations; error?: string }>>({});
const hiddenOverride = signal<boolean | null>(readHidden());
export const showHidden = computed(() => hiddenOverride.value ?? settings.value.showHidden);

function readHidden(): boolean | null {
  try {
    localStorage.removeItem(HIDDEN); // kept per browser before M4
    const v = sessionStorage.getItem(HIDDEN);
    return v === null ? null : v === '1';
  } catch {
    return null;
  }
}
export const sort = signal<Sort>({ key: 'name', desc: false });

/** The toolbar's Hidden files switch, kept until the tab closes. */
export function setShowHidden(on: boolean) {
  hiddenOverride.value = on;
  sessionStorage.setItem(HIDDEN, on ? '1' : '0');
}

export async function refreshLocations(host: string) {
  try {
    const data = await loadLocations(host);
    locations.value = { ...locations.value, [host]: { data } };
  } catch (e) {
    locations.value = { ...locations.value, [host]: { ...locations.value[host], error: (e as ApiError).message } };
  }
}

/** A location's name for paths and messages: the folder's, volume's or container's. */
export function locationName(locs: Locations | undefined, t: string) {
  return (
    locs?.folders.find((f) => f.t === t)?.name ?? locs?.volumes.find((v) => v.t === t)?.name ?? locs?.containers.find((c) => c.t === t)?.name ?? t.split(':')[1] ?? t
  );
}

/** Where the explorer is: a location and a folder in it, kept in the address. */
export const filesHref = (t: string, path: string, host?: string) => locationHref(t, path, host);

// Back and forward move through the browser's history; these say whether there's
// somewhere to go, counting Files' own steps.
const STEP = 'docklet.files.max';
const step = () => (history.state as { files?: number } | null)?.files ?? 0;

/** Opens a folder as a step back and forward can retrace. */
export function go(to: string) {
  const n = step() + 1;
  sessionStorage.setItem(STEP, String(n));
  navigate(to, { state: { files: n } });
}

export function Files() {
  const host = currentHost.value;
  const q = query.value;
  const loc = locations.value[host];
  const t = q.get('t') ?? '';
  const path = q.get('path') || '/';

  useEffect(() => {
    refreshLocations(host);
  }, [host]);

  // No location in the address: the last one used, else the first folder.
  useEffect(() => {
    if (t || !loc?.data) return;
    const all = [...loc.data.folders, ...loc.data.volumes, ...loc.data.containers].map((l) => l.t);
    const last = localStorage.getItem(LAST_LOCATION);
    const pick = last && all.includes(last) ? last : all[0];
    if (pick) navigate(locationHref(pick), { replace: true });
  }, [t, loc?.data]);

  useEffect(() => {
    if (t) localStorage.setItem(LAST_LOCATION, t);
  }, [t]);

  if (narrow.value) return <MobileFiles host={host} t={t} path={path} locs={loc?.data} locError={loc?.error} />;

  return (
    <div class="split files">
      <LocationsPanel host={host} locs={loc?.data} error={loc?.error} current={t} />
      {t ? <Explorer key={host + '|' + t} host={host} t={t} path={path} locs={loc?.data} /> : <section class="page" aria-label="Files" />}
    </div>
  );
}

/** A folder's listing, fresh after file jobs, uploads into it, and the tab coming back. */
export function useListing(host: string, t: string, path: string) {
  const [listing, setListing] = useState<{ path: string; data?: Listing; error?: ApiError }>({ path });
  const [gen, setGen] = useState(0);
  const reload = () => setGen((g) => g + 1);

  useEffect(() => {
    const ac = new AbortController();
    if (listing.path !== path) setListing({ path });
    listFolder(host, t, path, ac.signal).then(
      (data) => setListing({ path, data }),
      (error) => !ac.signal.aborted && setListing({ path, error }),
    );
    return () => ac.abort();
  }, [host, t, path, gen]);

  // Jobs that change files (copy, move, delete…) end with a fresh listing.
  useEffect(() => onJobDone(host, 'files', reload), [host]);
  // Finished uploads into this location reload it, a few at a time.
  const soon = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(
    () =>
      onUploaded((u) => {
        if (u.host !== host || u.t !== t) return;
        clearTimeout(soon.current);
        soon.current = setTimeout(reload, 300);
      }),
    [host, t],
  );
  useEffect(() => {
    const vis = () => document.visibilityState === 'visible' && reload();
    document.addEventListener('visibilitychange', vis);
    return () => document.removeEventListener('visibilitychange', vis);
  }, []);

  return {
    data: listing.path === path ? listing.data : undefined,
    error: listing.path === path ? listing.error : undefined,
    reload,
  };
}

export const canExtract = (e: Entry | undefined) => !!e && e.type === 'file' && !!archiveBadge(e.name);
/** The editor opens any file; it explains binary and large ones itself. */
export const canEdit = (e: Entry) => !isDir(e) && e.type !== 'other' && !(e.type === 'link' && !e.targetType);

/**
 * What can be done in a folder, on both layouts: open, edit and download, and the
 * dialogs, which act in this folder on the items they're given.
 */
export function folderActions(o: {
  host: string;
  t: string;
  path: string;
  data: Listing | undefined;
  locs: Locations | undefined;
  locName: string;
  reload: () => void;
  /** After New folder, New file and Rename: the entry made. */
  created: (e: Entry) => void;
  /** After a delete or move: what was selected is gone. */
  clear: () => void;
}) {
  const { host, t, path, data } = o;
  const here = (): Here | null => (data ? { host, t, dir: path, real: data.real, entries: data.entries } : null);
  const show = (render: (h: Here) => (close: () => void) => preact.VNode) => {
    const h = here();
    if (h) openDialog(render(h));
  };
  const edit = (e: Entry) => canEdit(e) && navigate(editorHref(t, joinPath(path, e.name)));
  const download = (sel: Entry[]) => startDownload(downloadUrl(host, t, path, sel, settings.value.downloadFormat));
  const open = (e: Entry) => {
    const a = openAction(host, t, path, e);
    if (a.kind === 'folder') go(filesHref(t, a.path));
    else if (a.kind === 'preview') window.open(a.url, '_blank', 'noopener');
    else if (a.kind === 'none') notify.err("Can't open " + e.name, a.why);
    else if (!settings.value.openInEditor && e.type !== 'link') download([e]); // Settings: double-click downloads
    else edit(e);
  };
  return {
    here,
    open,
    edit,
    canEdit,
    download,
    canExtract,
    newFolder: () => show((h) => newFolder(h, o.created)),
    newFile: () => show((h) => newFile(h, o.created, (e) => navigate(editorHref(t, joinPath(path, e.name))))),
    rename: (e: Entry) => show((h) => rename(h, e, o.created)),
    remove: (items: Entry[]) => items.length && show((h) => (close) => <DeleteDialog here={h} items={items} onDone={o.clear} onClose={close} />),
    permissions: (items: Entry[]) => items.length && show((h) => (close) => <PermissionsDialog here={h} items={items} onDone={o.reload} onClose={close} />),
    move: (items: Entry[]) =>
      items.length && o.locs && show((h) => (close) => <MoveDialog here={h} items={items} locs={o.locs!} showHidden={showHidden.value} onDone={o.clear} onClose={close} />),
    extract: (e: Entry) => canExtract(e) && show((h) => (close) => <ExtractDialog here={h} item={e} onClose={close} />),
    compress: (items: Entry[]) =>
      items.length && show((h) => (close) => <CompressDialog here={h} items={items} folderName={path === '/' ? o.locName : baseName(path)} onClose={close} />),
  };
}

function Explorer(props: { host: string; t: string; path: string; locs: Locations | undefined }) {
  const { host, t, path } = props;
  const [filter, setFilter] = useState('');
  // Search in subfolders: the filter box then searches below this folder.
  const [deep, setDeep] = useState(false);
  const selection = useSignal(new Set<string>());
  const [cursor, setCursor] = useState<string | null>(null);
  const anchor = useRef<string | null>(null);
  const wrap = useRef<HTMLDivElement>(null);
  const { data, error, reload } = useListing(host, t, path);

  // A new folder starts with nothing selected and no filter. The keyboard stays
  // with the folder when the link that opened it has gone.
  useEffect(() => {
    selection.value = new Set();
    setFilter('');
    setCursor(null);
    anchor.current = null;
    const el = document.activeElement;
    if (!el || el === document.body) wrap.current?.focus({ preventScroll: true });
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
    if (!rows) return;
    const names = new Set(rows.map((e) => e.name));
    const kept = [...selection.value].filter((n) => names.has(n));
    if (kept.length !== selection.value.size) selection.value = new Set(kept);
  }, [rows]);

  // A search result opened here: ?select= names the file to select, once.
  const want = query.value.get('select');
  useEffect(() => {
    if (!want || !data) return;
    const e = data.entries.find((x) => x.name === want);
    if (e) {
      // Nothing may hide it: not the filter, nor a search still showing.
      setFilter('');
      if (isHidden(e) && !hidden) hiddenOverride.value = true;
      selectOnly(want);
      setCursor(want);
    }
    setQuery({ select: null });
  }, [want, data]);

  const found = useFolderSearch({ host, t, dir: path, query: filter, on: deep, hidden });
  const searching = deep && found.value.state !== 'idle';
  // The selection is the listing's: it doesn't carry over into what was found.
  useEffect(() => {
    if (searching) selection.value = new Set();
  }, [searching]);

  const selected = rows?.filter((e) => selection.value.has(e.name)) ?? [];
  const folder = props.locs?.folders.find((f) => f.t === t);
  const locName = locationName(props.locs, t);

  const selectOnly = (name: string) => {
    selection.value = new Set([name]);
    anchor.current = name;
  };

  const created = (e: Entry) => {
    reload();
    selectOnly(e.name);
    setCursor(e.name);
  };
  const clear = () => (selection.value = new Set());
  // ---- clipboard, uploads and dragging ----
  const clip = clipboard.value;
  // The clipboard keeps the host: pasting on another host copies between them.
  const canPaste = !!clip && !!data;
  const folderLabel = path === '/' ? locName : baseName(path);
  const copyOrCut = (op: 'copy' | 'cut', items: Entry[]) => {
    if (items.length) clipboard.value = { op, host, t, dir: path, names: items.map((e) => e.name) };
  };
  const paste = async () => {
    const c = clipboard.value;
    if (!c || !data) return;
    const started = await transfer(c.host, c.op === 'cut' ? 'move' : 'copy', { t: c.t, dir: c.dir }, c.names, { host, t, dir: path, label: folderLabel });
    if (started && c.op === 'cut') clipboard.value = null; // what was cut is moved once
  };
  const isCut = (e: Entry) => clip?.op === 'cut' && clip.host === host && clip.t === t && clip.dir === path && clip.names.includes(e.name);
  const pasteTitle = clip
    ? `Paste ${plural(clip.names.length, 'item')} ${clip.op === 'cut' ? 'cut' : 'copied'} from ${clip.host === host ? '' : hostLabel(clip.host) + ':'}${clip.dir}`
    : 'Copy or cut something first';

  const picker = useRef<HTMLInputElement>(null);
  const upload = (items: { file: File; name: string }[]) => {
    if (data && items.length) enqueue(host, t, path, data.real, items);
  };

  // Files dragged in from the computer: the overlay, then an upload into this folder.
  const [dropping, setDropping] = useState(false);
  useEffect(() => {
    let depth = 0;
    const files = (e: DragEvent) => !!e.dataTransfer?.types.includes('Files') && !e.dataTransfer.types.includes(MIME) && !!data && !document.querySelector('[role=dialog]');
    const enter = (e: DragEvent) => files(e) && (depth++, setDropping(true));
    const over = (e: DragEvent) => {
      if (!files(e)) return;
      e.preventDefault();
      e.dataTransfer!.dropEffect = 'copy';
    };
    const leave = (e: DragEvent) => {
      if (!files(e)) return;
      depth = Math.max(0, depth - 1);
      if (!depth) setDropping(false);
    };
    const drop = (e: DragEvent) => {
      if (!files(e)) return;
      e.preventDefault();
      depth = 0;
      setDropping(false);
      droppedFiles(e.dataTransfer!).then(upload, (err) => notify.err("Couldn't read what was dropped", (err as Error).message));
    };
    const all: [string, (e: DragEvent) => void][] = [['dragenter', enter], ['dragover', over], ['dragleave', leave], ['drop', drop]];
    all.forEach(([k, fn]) => document.addEventListener(k, fn as EventListener));
    return () => all.forEach(([k, fn]) => document.removeEventListener(k, fn as EventListener));
  }, [host, t, path, data]);

  // Rows dragged onto a folder row or a part of the path: moved there (copied with Ctrl, Alt or ⌥).
  const dragged = useRef<string[] | null>(null);
  const dropTarget = (el: HTMLElement): { dir: string; label: string; el: HTMLElement } | null => {
    const tr = el.closest<HTMLElement>('tr[data-key]');
    if (tr) {
      const e = rows?.find((x) => x.name === tr.dataset.key);
      if (!e || !isDir(e) || dragged.current?.includes(e.name)) return null;
      return { dir: joinPath(path, e.name), label: e.name, el: tr };
    }
    const a = el.closest<HTMLElement>('a[data-path]');
    if (a && a.dataset.path !== path) return { dir: a.dataset.path!, label: a.textContent ?? '', el: a };
    return null;
  };
  const unmark = () => document.querySelectorAll('.dropon').forEach((x) => x.classList.remove('dropon'));
  const onDragStart = (ev: DragEvent) => {
    const tr = (ev.target as HTMLElement).closest<HTMLElement>('tr[data-key]');
    if (!tr || !ev.dataTransfer) return;
    const name = tr.dataset.key!;
    const names = selection.value.has(name) ? selected.map((e) => e.name) : (selectOnly(name), [name]);
    dragged.current = names;
    ev.dataTransfer.setData(MIME, JSON.stringify({ host, t, dir: path, names }));
    ev.dataTransfer.setData('text/plain', names.join('\n'));
    ev.dataTransfer.effectAllowed = 'copyMove';
  };
  const onDragOver = (ev: DragEvent) => {
    if (!ev.dataTransfer?.types.includes(MIME)) return;
    const tg = dropTarget(ev.target as HTMLElement);
    unmark();
    if (!tg) return;
    ev.preventDefault();
    ev.dataTransfer.dropEffect = ev.ctrlKey || ev.altKey ? 'copy' : 'move';
    tg.el.classList.add('dropon');
  };
  const onDrop = (ev: DragEvent) => {
    if (!ev.dataTransfer?.types.includes(MIME)) return;
    const tg = dropTarget(ev.target as HTMLElement);
    unmark();
    if (!tg) return;
    ev.preventDefault();
    const from = JSON.parse(ev.dataTransfer.getData(MIME)) as { host: string; t: string; dir: string; names: string[] };
    void transfer(from.host, ev.ctrlKey || ev.altKey ? 'copy' : 'move', from, from.names, { host, t, dir: tg.dir, label: tg.label });
  };
  const onDragEnd = () => {
    dragged.current = null;
    unmark();
  };

  const act = folderActions({ host, t, path, data, locs: props.locs, locName, reload, created, clear });
  const { open, edit, canEdit, download, canExtract } = act;
  // A row's menu acts on the selection when the row is part of it, else on that row alone.
  const forRow = (e: Entry) => {
    if (selection.value.has(e.name)) return selected;
    selectOnly(e.name);
    return [e];
  };

  const rowMenu = (e: Entry): MenuItem[] => [
    { label: 'Open', key: '↵', onSelect: () => open(e) },
    { label: 'Edit', key: 'E', onSelect: () => edit(e), disabled: !canEdit(e), title: canEdit(e) ? undefined : isDir(e) ? 'Folders open in Files' : "This can't be opened as text" },
    { label: 'Download', onSelect: () => download(forRow(e)) },
    'sep',
    { label: 'Rename', key: 'F2', onSelect: () => (selectOnly(e.name), act.rename(e)) },
    { label: 'Copy', key: MAC ? '⌘C' : 'Ctrl+C', onSelect: () => copyOrCut('copy', forRow(e)) },
    { label: 'Cut', key: MAC ? '⌘X' : 'Ctrl+X', onSelect: () => copyOrCut('cut', forRow(e)) },
    { label: 'Move to…', onSelect: () => act.move(forRow(e)), disabled: !props.locs },
    'sep',
    { label: 'Extract…', onSelect: () => (selectOnly(e.name), act.extract(e)), disabled: !canExtract(e), title: canExtract(e) ? undefined : 'Only archives can be extracted' },
    { label: 'Compress…', onSelect: () => act.compress(forRow(e)) },
    { label: 'Permissions…', onSelect: () => act.permissions(forRow(e)) },
    'sep',
    { label: 'Delete…', key: MAC ? '⌘⌫' : 'Del', danger: true, onSelect: () => act.remove(forRow(e)) },
  ];

  const sortBy = (key: SortKey) => (sort.value = { key, desc: sort.value.key === key ? !sort.value.desc : false });
  const head = (key: SortKey, label: string) => (
    <button type="button" class="sorth" onClick={() => sortBy(key)} aria-sort={sort.value.key === key ? (sort.value.desc ? 'descending' : 'ascending') : undefined}>
      {label}
      {sort.value.key === key ? (sort.value.desc ? ' ↓' : ' ↑') : ''}
    </button>
  );

  const columns: Column<Entry>[] = [
    {
      key: 'name',
      header: head('name', 'Name'),
      cell: (e) => {
        const kind = fileKind(e);
        const badge = archiveBadge(e.name);
        const href = isDir(e) ? filesHref(t, joinPath(path, e.name)) : undefined;
        const inner = (
          <>
            <FileIcon kind={kind} />
            <span class={'fn' + (isDir(e) ? ' dir' : '') + (isHidden(e) ? ' muted' : '')}>{e.name}</span>
            {badge ? <span class="fbadge">{badge}</span> : null}
            {e.type === 'link' ? <span class="ftarget">→ {e.target}</span> : null}
          </>
        );
        return href ? (
          <a class="fname" href={href} onClick={(ev) => (ev.preventDefault(), go(href))}>
            {inner}
          </a>
        ) : (
          <button type="button" class="fname" onClick={() => open(e)}>
            {inner}
          </button>
        );
      },
    },
    { key: 'size', header: head('size', 'Size'), class: 'r mono nowrap text-2', cell: (e) => (isDir(e) ? '—' : fileSize(e.size)) },
    { key: 'mtime', header: head('mtime', 'Modified'), class: 'nowrap text-2', cell: (e) => <span title={fullTime(e.mtime)}>{fileTime(e.mtime)}</span> },
    { key: 'perm', header: 'Permissions', class: 'mono nowrap muted', cell: (e) => e.perm },
    { key: 'owner', header: 'Owner', class: 'mono nowrap muted', cell: (e) => <span title={e.group !== e.owner ? `group ${e.group}` : undefined}>{e.owner}</span> },
    { key: 'menu', header: <span class="sr-only">Actions</span>, class: 'actions', style: 'width: 44px', cell: (e) => <MenuButton label={'Actions for ' + e.name} items={rowMenu(e)} class="btn row icon ghosty" /> },
  ];

  // Keyboard: arrows move, Space selects, Enter opens, Backspace goes up, Ctrl+A
  // selects everything shown, Esc clears.
  const onKey = (ev: KeyboardEvent) => {
    const el = ev.target as HTMLElement;
    if (el.closest('.menu') || (el.tagName === 'INPUT' && (el as HTMLInputElement).type !== 'checkbox')) return;
    if (searching) return; // the found list is links: Tab and Enter
    // Paste works in an empty folder too.
    if (ev.key.toLowerCase() === 'v' && (ev.ctrlKey || ev.metaKey)) {
      ev.preventDefault();
      void paste();
      return;
    }
    if (!rows?.length) return;
    const i = cursor ? rows.findIndex((e) => e.name === cursor) : -1;
    const move = (n: number) => {
      ev.preventDefault();
      const next = rows[Math.max(0, Math.min(rows.length - 1, n))].name;
      setCursor(next);
      if (ev.shiftKey && anchor.current) {
        const a = rows.findIndex((e) => e.name === anchor.current);
        const b = rows.findIndex((e) => e.name === next);
        selection.value = new Set(rows.slice(Math.min(a, b), Math.max(a, b) + 1).map((e) => e.name));
      } else if (!ev.shiftKey) {
        anchor.current = next;
      }
      wrap.current?.focus();
    };
    if (ev.key === 'ArrowDown') move(i + 1);
    else if (ev.key === 'ArrowUp' && !ev.altKey) move(i < 0 ? 0 : i - 1);
    else if (ev.key === 'Home') move(0);
    else if (ev.key === 'End') move(rows.length - 1);
    else if (ev.key === ' ' && cursor && el.tagName !== 'INPUT') {
      ev.preventDefault();
      const next = new Set(selection.value);
      if (next.has(cursor)) next.delete(cursor);
      else next.add(cursor);
      selection.value = next;
      anchor.current = cursor;
    } else if (ev.key === 'Enter' && i >= 0 && el.tagName !== 'A' && el.tagName !== 'BUTTON') {
      ev.preventDefault();
      open(rows[i]);
    } else if (ev.key === 'Delete' || (ev.key === 'Backspace' && (ev.metaKey || ev.ctrlKey))) {
      ev.preventDefault();
      act.remove(selected.length ? selected : i >= 0 ? [rows[i]] : []);
    } else if (ev.key.toLowerCase() === 'e' && !ev.ctrlKey && !ev.metaKey && !ev.altKey && i >= 0) {
      ev.preventDefault();
      edit(rows[i]);
    } else if (ev.key === 'F2') {
      ev.preventDefault();
      const e = selected.length === 1 ? selected[0] : !selected.length && i >= 0 ? rows[i] : undefined;
      if (e) act.rename(e);
    } else if ((ev.key === 'Backspace' || (ev.key === 'ArrowUp' && ev.altKey)) && path !== '/') {
      ev.preventDefault();
      go(filesHref(t, parentPath(path)));
    } else if ((ev.key.toLowerCase() === 'c' || ev.key.toLowerCase() === 'x') && (ev.ctrlKey || ev.metaKey) && selected.length) {
      ev.preventDefault();
      copyOrCut(ev.key.toLowerCase() === 'c' ? 'copy' : 'cut', selected);
    } else if (ev.key.toLowerCase() === 'a' && (ev.ctrlKey || ev.metaKey)) {
      ev.preventDefault();
      selection.value = new Set(rows.map((e) => e.name));
    } else if (ev.key === 'Escape' && selection.value.size) {
      selection.value = new Set();
    }
  };

  // Clicking a row selects it alone; Ctrl or ⌘ adds it, Shift selects the range;
  // double-click opens it.
  const onClick = (ev: MouseEvent) => {
    if (searching) return;
    const el = ev.target as HTMLElement;
    const tr = el.closest('tr[data-key]') as HTMLElement | null;
    if (!tr || el.closest('a, button, input')) return;
    const name = tr.dataset.key!;
    setCursor(name);
    if (ev.shiftKey && anchor.current && rows) {
      const a = rows.findIndex((e) => e.name === anchor.current);
      const b = rows.findIndex((e) => e.name === name);
      selection.value = new Set(rows.slice(Math.min(a, b), Math.max(a, b) + 1).map((e) => e.name));
    } else if (ev.ctrlKey || ev.metaKey) {
      const next = new Set(selection.value);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      selection.value = next;
      anchor.current = name;
    } else {
      selectOnly(name);
    }
  };
  const onDblClick = (ev: MouseEvent) => {
    if (searching) return;
    const el = ev.target as HTMLElement;
    const tr = el.closest('tr[data-key]') as HTMLElement | null;
    if (!tr || el.closest('a, button, input')) return;
    const e = rows?.find((x) => x.name === tr.dataset.key);
    if (e) open(e);
  };

  useEffect(() => {
    if (cursor) wrap.current?.querySelector(`tr[data-key="${CSS.escape(cursor)}"]`)?.scrollIntoView({ block: 'nearest' });
  }, [cursor]);

  const n = selected.length;
  const one = n === 1 ? selected[0] : undefined;
  const sel = (label: string, opts: { onClick?: () => void; danger?: boolean } = {}) => (
    <button type="button" class={'btn sm fa' + (opts.danger ? ' danger-text' : '')} onClick={opts.onClick} disabled={!opts.onClick}>
      {label}
    </button>
  );

  const errorState = () => {
    const err = error!;
    if (err.code === 'not_found' || err.code === 'not_dir')
      return (
        <EmptyState title="This folder isn't there" action={<a class="btn" href={filesHref(t, '/')}>Go to the top of {locName}</a>}>
          {path} may have been moved or deleted.
        </EmptyState>
      );
    if ((err.code === 'no_tools' || err.code === 'not_running') && t.startsWith('ctr:')) return <CantBrowse host={host} id={t.slice(4)} reason={err.code} />;
    return <LoadError title={`Can't open ${path}`} message={err.message} onRetry={reload} />;
  };

  const status = [rows ? `${rows.length} ${rows.length === 1 ? 'item' : 'items'}` : '', selectionLabel(selected), data?.real].filter(Boolean).join(' · ');
  const free = folder?.free ? `${fileSize(folder.free).replace(/\.0 /, ' ')} free on ${folder.path}` : '';
  const back = step() > 0;
  const fwd = step() < Number(sessionStorage.getItem(STEP) ?? 0);

  return (
    <section class="page explorer" aria-label="Files" onDragStart={onDragStart} onDragOver={onDragOver} onDrop={onDrop} onDragEnd={onDragEnd}>
      <input
        type="file"
        multiple
        hidden
        ref={picker}
        onChange={(ev) => {
          const el = ev.target as HTMLInputElement;
          if (el.files) upload(pickedFiles(el.files));
          el.value = '';
        }}
      />
      <div class="fbar">
        <div class="fnav">
          <button type="button" class="btn ghost icon sm" aria-label="Back" disabled={!back} onClick={() => history.back()}>
            <ChevronLeft size={15} />
          </button>
          <button type="button" class="btn ghost icon sm" aria-label="Forward" disabled={!fwd} onClick={() => history.forward()}>
            <ChevronRight size={15} />
          </button>
          <button type="button" class="btn ghost icon sm" aria-label="Up one folder" disabled={path === '/'} onClick={() => go(filesHref(t, parentPath(path)))}>
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path d="M12 19V5M6 11l6-6 6 6" />
            </svg>
          </button>
        </div>
        <nav class="crumbs" aria-label="Path">
          {crumbs(locName, path).map((c, i, all) => (
            <>
              <a key={c.path} data-path={c.path} href={filesHref(t, c.path)} aria-current={i === all.length - 1 ? 'page' : undefined} onClick={(ev) => (ev.preventDefault(), go(filesHref(t, c.path)))}>
                {c.name}
              </a>
              {i < all.length - 1 ? <span class="sep">/</span> : null}
            </>
          ))}
        </nav>
        <FilterBox label="Filter this folder" placeholder={deep ? 'Search below this folder' : 'Filter this folder'} value={filter} onValue={setFilter} style="flex: 0 1 220px" />
        <span class="hidden-switch" title="Search the folders below this one too">
          Subfolders
          <Switch label="Search in subfolders" on={deep} onChange={setDeep} />
        </span>
      </div>
      <div class="factions">
        {n === 0 ? (
          <>
            {sel('New file', { onClick: data ? act.newFile : undefined })}
            {sel('New folder', { onClick: data ? act.newFolder : undefined })}
            {sel('Upload', { onClick: data ? () => picker.current?.click() : undefined })}
            <button type="button" class="btn sm fa" onClick={paste} disabled={!canPaste} title={pasteTitle}>
              Paste
            </button>
          </>
        ) : (
          <>
            <span class="n">{n} selected</span>
            {sel('Download', { onClick: () => download(selected) })}
            {canExtract(one) ? sel('Extract…', { onClick: () => act.extract(one!) }) : sel('Compress…', { onClick: () => act.compress(selected) })}
            {sel('Copy', { onClick: () => copyOrCut('copy', selected) })}
            {sel('Cut', { onClick: () => copyOrCut('cut', selected) })}
            {sel('Move to…', { onClick: props.locs ? () => act.move(selected) : undefined })}
            {one ? sel('Rename', { onClick: () => act.rename(one) }) : null}
            {sel('Permissions…', { onClick: () => act.permissions(selected) })}
            {sel('Delete…', { onClick: () => act.remove(selected), danger: true })}
            <button type="button" class="btn ghost sm" onClick={() => (selection.value = new Set())}>
              Clear
            </button>
          </>
        )}
        <span class="hidden-switch">
          Hidden files
          <Switch
            label="Show hidden files"
            on={hidden}
            onChange={setShowHidden}
          />
        </span>
      </div>
      <div class="fbody" ref={wrap} tabIndex={0} onKeyDown={onKey} onClick={onClick} onDblClick={onDblClick} aria-label="Folder contents, use the arrow keys to move">
        {error ? (
          errorState()
        ) : searching ? (
          <FoundList host={host} t={t} dir={path} query={filter} found={found.value} go={go} />
        ) : (
          <Table
            label={'Contents of ' + path}
            columns={columns}
            rows={rows}
            rowKey={(e) => e.name}
            selection={selection}
            selectLabel={(e) => 'Select ' + e.name}
            rowClass={(e) => 'h38' + (e.name === cursor ? ' active' : '') + (isCut(e) ? ' cut' : '')}
            rowAttrs={() => ({ draggable: true })}
            minWidth={760}
            loadingLabel="Loading folder…"
            empty={
              text ? (
                <NoMatch query={filter} onClear={() => setFilter('')} />
              ) : all?.length ? (
                <EmptyState title="Only hidden files here">Turn on Hidden files to see them.</EmptyState>
              ) : (
                <EmptyState title="This folder is empty" />
              )
            }
          />
        )}
      </div>
      {dropping ? (
        <div class="dropzone" aria-hidden="true">
          <div>
            <svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true">
              <path d="M12 16V4M7 9l5-5 5 5M4 16v3a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-3" />
            </svg>
            <b>Drop to upload</b>
            <span class="mono">into {data?.real}</span>
            <span class="muted">Folders keep their structure. Existing names will ask first.</span>
          </div>
        </div>
      ) : null}
      <UploadPanel />
      <div class="pagefoot">
        <span>{status}</span>
        <span>{['Drop files anywhere to upload', free].filter(Boolean).join(' · ')}</span>
      </div>
    </section>
  );
}
