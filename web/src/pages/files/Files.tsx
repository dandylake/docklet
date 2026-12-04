// Files (board 08): the Locations panel, then the explorer for one folder: back,
// forward and up, the path, Filter this folder, the action bar (or the selection's
// actions), Hidden files, the table, and the status bar.
import { signal, useSignal } from '@preact/signals';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import {
  archiveBadge,
  baseName,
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
import { fileSize, fileTime } from '../../lib/format';
import { currentHost } from '../../lib/hosts';
import { onJobDone } from '../../lib/jobs';
import { navigate, query } from '../../lib/router';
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
import { LocationsPanel, locationHref } from './LocationsPanel';

/** Actions whose dialogs and flows come in the next build steps. */
const NOT_YET = 'Not available yet';

const LAST_LOCATION = 'docklet.files.location';
const MAC = /Mac|iPhone|iPad/.test(navigator.platform);
const HIDDEN = 'docklet.files.hidden';

const locations = signal<Record<string, { data?: Locations; error?: string }>>({});
const showHidden = signal(localStorage.getItem(HIDDEN) === '1');
const sort = signal<Sort>({ key: 'name', desc: false });

async function refreshLocations(host: string) {
  try {
    const data = await loadLocations(host);
    locations.value = { ...locations.value, [host]: { data } };
  } catch (e) {
    locations.value = { ...locations.value, [host]: { ...locations.value[host], error: (e as ApiError).message } };
  }
}

/** Where the explorer is: a location and a folder in it, kept in the address. */
export const filesHref = (t: string, path: string) => '/files?' + new URLSearchParams(path === '/' ? { t } : { t, path }).toString();

// Back and forward move through the browser's history; these say whether there's
// somewhere to go, counting Files' own steps.
const STEP = 'docklet.files.max';
const step = () => (history.state as { files?: number } | null)?.files ?? 0;

function go(to: string) {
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

  return (
    <div class="split files">
      <LocationsPanel host={host} locs={loc?.data} error={loc?.error} current={t} />
      {t ? <Explorer key={host + '|' + t} host={host} t={t} path={path} locs={loc?.data} /> : <section class="page" aria-label="Files" />}
    </div>
  );
}

function Explorer(props: { host: string; t: string; path: string; locs: Locations | undefined }) {
  const { host, t, path } = props;
  const [listing, setListing] = useState<{ path: string; data?: Listing; error?: ApiError }>({ path });
  const [filter, setFilter] = useState('');
  const selection = useSignal(new Set<string>());
  const [cursor, setCursor] = useState<string | null>(null);
  const anchor = useRef<string | null>(null);
  const wrap = useRef<HTMLDivElement>(null);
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

  // Jobs that change files (copy, move, delete…) end with a fresh listing.
  useEffect(() => onJobDone(host, 'files', reload), [host]);
  useEffect(() => {
    const vis = () => document.visibilityState === 'visible' && reload();
    document.addEventListener('visibilitychange', vis);
    return () => document.removeEventListener('visibilitychange', vis);
  }, []);

  const data = listing.path === path ? listing.data : undefined;
  const error = listing.path === path ? listing.error : undefined;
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

  const selected = rows?.filter((e) => selection.value.has(e.name)) ?? [];
  const folder = props.locs?.folders.find((f) => f.t === t);
  const locName = folder?.name ?? props.locs?.volumes.find((v) => v.t === t)?.name ?? props.locs?.containers.find((c) => c.t === t)?.name ?? t.split(':')[1];

  const open = (e: Entry) => {
    const a = openAction(host, t, path, e);
    if (a.kind === 'folder') go(filesHref(t, a.path));
    else if (a.kind === 'preview') window.open(a.url, '_blank', 'noopener');
    else if (a.kind === 'none') notify.err("Can't open " + e.name, a.why);
    else notify.err('The editor isn\'t built yet', 'It comes with step 10 of milestone 2.');
  };
  const download = (sel: Entry[]) => startDownload(downloadUrl(host, t, path, sel));
  const selectOnly = (name: string) => {
    selection.value = new Set([name]);
    anchor.current = name;
  };

  // The dialogs act in this folder, on the selection (or the row whose menu was used).
  const here = (): Here | null => (data ? { host, t, dir: path, real: data.real, entries: data.entries } : null);
  const show = (render: (h: Here) => (close: () => void) => preact.VNode) => {
    const h = here();
    if (h) openDialog(render(h));
  };
  const created = (e: Entry) => {
    reload();
    selectOnly(e.name);
    setCursor(e.name);
  };
  const clear = () => (selection.value = new Set());
  const canExtract = (e: Entry | undefined) => !!e && e.type === 'file' && !!archiveBadge(e.name);
  const act = {
    newFolder: () => show((h) => newFolder(h, created)),
    newFile: () => show((h) => newFile(h, created)),
    rename: (e: Entry) => show((h) => rename(h, e, created)),
    remove: (items: Entry[]) => items.length && show((h) => (close) => <DeleteDialog here={h} items={items} onDone={clear} onClose={close} />),
    permissions: (items: Entry[]) => items.length && show((h) => (close) => <PermissionsDialog here={h} items={items} onDone={reload} onClose={close} />),
    move: (items: Entry[]) =>
      items.length && props.locs && show((h) => (close) => <MoveDialog here={h} items={items} locs={props.locs!} showHidden={showHidden.value} onDone={clear} onClose={close} />),
    extract: (e: Entry) => canExtract(e) && show((h) => (close) => <ExtractDialog here={h} item={e} onClose={close} />),
    compress: (items: Entry[]) =>
      items.length && show((h) => (close) => <CompressDialog here={h} items={items} folderName={path === '/' ? locName : baseName(path)} onClose={close} />),
  };
  // A row's menu acts on the selection when the row is part of it, else on that row alone.
  const forRow = (e: Entry) => {
    if (selection.value.has(e.name)) return selected;
    selectOnly(e.name);
    return [e];
  };

  const rowMenu = (e: Entry): MenuItem[] => [
    { label: 'Open', key: '↵', onSelect: () => open(e) },
    { label: 'Edit', key: 'E', onSelect: () => {}, disabled: true, title: NOT_YET },
    { label: 'Download', onSelect: () => download(forRow(e)) },
    'sep',
    { label: 'Rename', key: 'F2', onSelect: () => (selectOnly(e.name), act.rename(e)) },
    { label: 'Copy', key: '⌘C', onSelect: () => {}, disabled: true, title: NOT_YET },
    { label: 'Cut', key: '⌘X', onSelect: () => {}, disabled: true, title: NOT_YET },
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
    { key: 'mtime', header: head('mtime', 'Modified'), class: 'nowrap text-2', cell: (e) => <span title={new Date(e.mtime).toLocaleString()}>{fileTime(e.mtime)}</span> },
    { key: 'perm', header: 'Permissions', class: 'mono nowrap muted', cell: (e) => e.perm },
    { key: 'owner', header: 'Owner', class: 'mono nowrap muted', cell: (e) => <span title={e.group !== e.owner ? `group ${e.group}` : undefined}>{e.owner}</span> },
    { key: 'menu', header: <span class="sr-only">Actions</span>, class: 'actions', style: 'width: 44px', cell: (e) => <MenuButton label={'Actions for ' + e.name} items={rowMenu(e)} class="btn row icon ghosty" /> },
  ];

  // Keyboard: arrows move, Space selects, Enter opens, Backspace goes up, Ctrl+A
  // selects everything shown, Esc clears.
  const onKey = (ev: KeyboardEvent) => {
    const el = ev.target as HTMLElement;
    if (el.closest('.menu') || (el.tagName === 'INPUT' && (el as HTMLInputElement).type !== 'checkbox')) return;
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
    } else if (ev.key === 'F2') {
      ev.preventDefault();
      const e = selected.length === 1 ? selected[0] : !selected.length && i >= 0 ? rows[i] : undefined;
      if (e) act.rename(e);
    } else if ((ev.key === 'Backspace' || (ev.key === 'ArrowUp' && ev.altKey)) && path !== '/') {
      ev.preventDefault();
      go(filesHref(t, parentPath(path)));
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
    <button type="button" class={'btn sm fa' + (opts.danger ? ' danger-text' : '')} onClick={opts.onClick} disabled={!opts.onClick} title={opts.onClick ? undefined : NOT_YET}>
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
    return <LoadError title={`Can't open ${path}`} message={err.message} onRetry={reload} />;
  };

  const status = [rows ? `${rows.length} ${rows.length === 1 ? 'item' : 'items'}` : '', selectionLabel(selected), data?.real].filter(Boolean).join(' · ');
  const free = folder?.free ? `${fileSize(folder.free).replace(/\.0 /, ' ')} free on ${folder.path}` : '';
  const back = step() > 0;
  const fwd = step() < Number(sessionStorage.getItem(STEP) ?? 0);

  return (
    <section class="page explorer" aria-label="Files">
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
              <a key={c.path} href={filesHref(t, c.path)} aria-current={i === all.length - 1 ? 'page' : undefined} onClick={(ev) => (ev.preventDefault(), go(filesHref(t, c.path)))}>
                {c.name}
              </a>
              {i < all.length - 1 ? <span class="sep">/</span> : null}
            </>
          ))}
        </nav>
        <FilterBox label="Filter this folder" placeholder="Filter this folder" value={filter} onValue={setFilter} style="flex: 0 1 220px" />
      </div>
      <div class="factions">
        {n === 0 ? (
          <>
            {sel('New file', { onClick: act.newFile })}
            {sel('New folder', { onClick: act.newFolder })}
            {sel('Upload')}
            {sel('Paste')}
          </>
        ) : (
          <>
            <span class="n">{n} selected</span>
            {sel('Download', { onClick: () => download(selected) })}
            {canExtract(one) ? sel('Extract…', { onClick: () => act.extract(one!) }) : sel('Compress…', { onClick: () => act.compress(selected) })}
            {sel('Copy')}
            {sel('Cut')}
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
            onChange={(on) => {
              showHidden.value = on;
              localStorage.setItem(HIDDEN, on ? '1' : '0');
            }}
          />
        </span>
      </div>
      <div class="fbody" ref={wrap} tabIndex={0} onKeyDown={onKey} onClick={onClick} onDblClick={onDblClick} aria-label="Folder contents, use the arrow keys to move">
        {error ? (
          errorState()
        ) : (
          <Table
            label={'Contents of ' + path}
            columns={columns}
            rows={rows}
            rowKey={(e) => e.name}
            selection={selection}
            selectLabel={(e) => 'Select ' + e.name}
            rowClass={(e) => (e.name === cursor ? 'h38 active' : 'h38')}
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
      <div class="pagefoot">
        <span>{status}</span>
        <span>{free}</span>
      </div>
    </section>
  );
}
