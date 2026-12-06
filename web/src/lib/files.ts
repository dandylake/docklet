// Files: the agent's /fs API, and the pure helpers the explorer is built from.
import { ApiError, get, hostPath, post } from './api';
import type { Job } from './jobs';
import { fileSize } from './format';
import { withHost } from './hosts';

export interface Entry {
  name: string;
  type: 'file' | 'dir' | 'link' | 'other';
  size: number;
  mtime: number; // unix ms
  mode: number;
  perm: string; // "drwxr-xr-x"
  uid: number;
  gid: number;
  owner: string;
  group: string;
  target?: string; // links
  targetType?: string; // what a link leads to: "file", "dir", or "" when broken or outside
}

export interface FolderLocation {
  t: string;
  name: string;
  path: string;
  free?: number;
  total?: number;
  error?: string;
}
export interface VolumeLocation {
  t: string;
  name: string;
  driver: string;
  size: number; // -1 while unknown: only unused volumes' sizes are known
  inUse: boolean;
  project?: string;
}
export interface ContainerLocation {
  t: string;
  id: string;
  name: string;
  image: string;
  project?: string;
  browsable: boolean | null;
}
export interface Locations {
  folders: FolderLocation[];
  volumes: VolumeLocation[];
  containers: ContainerLocation[];
  /** Docker can't be reached: only host folders are listed. */
  docker?: string;
}
export interface Listing {
  path: string;
  real: string;
  entries: Entry[];
}

export const fsPath = (host: string, rest: string, params: Record<string, string | string[] | undefined>) => {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined) continue;
    for (const x of Array.isArray(v) ? v : [v]) q.append(k, x);
  }
  return hostPath(host, 'fs/' + rest) + '?' + q.toString();
};

export interface StatResult extends Entry {
  real: string;
  /** What a folder holds (deep=1). Partial when counting stopped early. */
  deep?: { files: number; dirs: number; bytes: number; partial?: boolean };
  /** What an archive holds once unpacked (archive=1). */
  archive?: { format: string; files: number; dirs: number; size: number; error?: string };
}

export const loadLocations = (host: string) => get<Locations>(hostPath(host, 'fs/locations'));
export const statItem = (host: string, t: string, path: string, opts: { deep?: boolean; archive?: boolean } = {}, signal?: AbortSignal) =>
  get<StatResult>(fsPath(host, 'stat', { t, path, deep: opts.deep ? '1' : undefined, archive: opts.archive ? '1' : undefined }), { signal });

/** The single operations: new folder, new file, rename, permissions. */
export const fsOp = (host: string, op: 'mkdir' | 'newfile' | 'rename' | 'chmod', params: Record<string, string | undefined>) =>
  post<Entry>(fsPath(host, op, params));

export type Conflict = 'fail' | 'skip' | 'overwrite';
export interface FileJobRequest {
  t: string;
  dir: string;
  names: string[];
  to?: { t: string; dir: string };
  conflict?: Conflict;
  /** Extract: a new folder to unpack into. Compress: the archive's name. */
  name?: string;
  format?: ArchiveFormat;
}
/** Copy, move, delete, extract and compress run as jobs; problems found first come back as errors. */
export const startFileJob = (host: string, op: 'copy' | 'move' | 'delete' | 'extract' | 'compress', req: FileJobRequest) =>
  post<Job>(hostPath(host, 'fs/' + op), req);

/** Copy or move between hosts: host is where the items are, to.host where they go. */
export interface TransferRequest {
  t: string;
  dir: string;
  names: string[];
  to: { host: string; t: string; dir: string };
  conflict?: Conflict;
  move?: boolean;
}
export const startTransfer = (host: string, req: TransferRequest) => post<Job>(hostPath(host, 'fs/transfer'), req);

/** Starts copying or moving to a folder on this host or another. */
export function startCopyOrMove(host: string, op: 'copy' | 'move', from: { t: string; dir: string; names: string[] }, to: { host: string; t: string; dir: string }, conflict: Conflict) {
  if (to.host === host) return startFileJob(host, op, { ...from, to: { t: to.t, dir: to.dir }, conflict });
  return startTransfer(host, { ...from, to, conflict, move: op === 'move' });
}

/** The names a 409 "exists" lists (at most 20) and how many there are, or null for other errors. */
export function existing(e: unknown): { names: string[]; count: number } | null {
  if (!(e instanceof ApiError) || e.code !== 'exists') return null;
  const names = Array.isArray(e.body?.names) ? (e.body!.names as string[]) : [];
  return { names, count: typeof e.body?.count === 'number' ? (e.body.count as number) : names.length };
}
export const listFolder = (host: string, t: string, path: string, signal?: AbortSignal) => get<Listing>(fsPath(host, 'list', { t, path }), { signal });

// ---- paths ----

export function joinPath(dir: string, name: string) {
  return (dir === '/' ? '' : dir) + '/' + name;
}

export function parentPath(p: string) {
  if (p === '/' || !p) return '/';
  const i = p.lastIndexOf('/');
  return i <= 0 ? '/' : p.slice(0, i);
}

export function baseName(p: string) {
  return p.slice(p.lastIndexOf('/') + 1);
}

/** Breadcrumbs: the location's name, then each folder. */
export function crumbs(locName: string, p: string): { name: string; path: string }[] {
  const out = [{ name: locName, path: '/' }];
  let cur = '';
  for (const part of p.split('/').filter(Boolean)) {
    cur += '/' + part;
    out.push({ name: part, path: cur });
  }
  return out;
}

/** The real path of p, for the status bar and Move to: never the location's name. */
export function realPath(locRoot: string, p: string) {
  if (!locRoot) return p;
  return p === '/' ? locRoot : locRoot.replace(/\/$/, '') + p;
}

// ---- entries ----

export const isDir = (e: Entry) => e.type === 'dir' || (e.type === 'link' && e.targetType === 'dir');
export const isHidden = (e: Entry) => e.name.startsWith('.');
export const isPartialUpload = (e: Entry) => e.name.startsWith('.docklet-upload-');

const ARCHIVES: [string, string][] = [
  ['.tar.gz', 'tar.gz'],
  ['.tgz', 'tgz'],
  ['.tar.bz2', 'tar.bz2'],
  ['.tbz2', 'tbz2'],
  ['.zip', 'zip'],
  ['.jar', 'jar'],
  ['.tar', 'tar'],
  ['.gz', 'gz'],
  ['.bz2', 'bz2'],
];

/** The archive format shown as a badge, or "" when it isn't an archive Docklet opens. */
export function archiveBadge(name: string) {
  const l = name.toLowerCase();
  for (const [ext, badge] of ARCHIVES) if (l.endsWith(ext) && l.length > ext.length) return badge;
  return '';
}

const IMAGE = /\.(png|jpe?g|gif|webp|avif|bmp|ico|svg)$/i;
const MEDIA = /\.(mp4|m4v|webm|ogv|mov|mp3|m4a|aac|ogg|oga|opus|wav|flac)$/i;
const CODE =
  /\.(html?|css|scss|js|mjs|cjs|jsx|ts|tsx|json|ya?ml|toml|ini|conf|cfg|xml|sh|bash|zsh|py|rb|go|rs|java|kt|php|c|h|cpp|hpp|cs|sql|lua|pl|properties|service|nginx|tf|hcl)$/i;
const CODE_NAMES = /^(Dockerfile|Makefile|Caddyfile|Containerfile|Vagrantfile|\.gitignore|\.dockerignore|\.editorconfig)$/;
const SECRET = /^(\.env(\..+)?|.*\.(pem|key|crt|p12|pfx)|id_(rsa|ed25519|ecdsa)(\.pub)?|htpasswd|\.htpasswd)$/i;

export type FileKind = 'folder' | 'archive' | 'image' | 'media' | 'code' | 'secret' | 'file' | 'link';

export function fileKind(e: Entry): FileKind {
  if (isDir(e)) return 'folder';
  if (e.type === 'link' && !e.targetType) return 'link';
  if (archiveBadge(e.name)) return 'archive';
  if (SECRET.test(e.name)) return 'secret';
  if (IMAGE.test(e.name)) return 'image';
  if (MEDIA.test(e.name)) return 'media';
  if (CODE.test(e.name) || CODE_NAMES.test(e.name)) return 'code';
  return 'file';
}

/** Files Open shows in a browser tab rather than the editor. */
export const isPreviewable = (name: string) => IMAGE.test(name) || MEDIA.test(name) || /\.pdf$/i.test(name);

export type SortKey = 'name' | 'size' | 'mtime';
export interface Sort {
  key: SortKey;
  desc: boolean;
}

/** Folders first, then by the chosen column; names compare naturally ("file2" before "file10"). */
export function sortEntries(es: Entry[], s: Sort): Entry[] {
  const coll = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
  const dir = s.desc ? -1 : 1;
  return [...es].sort((a, b) => {
    const fa = isDir(a) ? 0 : 1;
    const fb = isDir(b) ? 0 : 1;
    if (fa !== fb) return fa - fb;
    let c = 0;
    if (s.key === 'size') c = (isDir(a) ? 0 : a.size) - (isDir(b) ? 0 : b.size);
    else if (s.key === 'mtime') c = a.mtime - b.mtime;
    return c * dir || coll.compare(a.name, b.name) * (s.key === 'name' ? dir : 1);
  });
}

/** "1 selected (14.2 MB)", "3 selected (2.1 MB)": folders' contents aren't counted. */
export function selectionLabel(sel: Entry[]) {
  if (!sel.length) return '';
  const files = sel.filter((e) => !isDir(e));
  const size = files.reduce((n, e) => n + e.size, 0);
  return `${sel.length} selected` + (files.length ? ` (${fileSize(size)})` : '');
}

// ---- opening and downloading ----

export type OpenAction = { kind: 'folder'; path: string } | { kind: 'preview'; url: string } | { kind: 'edit' } | { kind: 'none'; why: string };

/** What Open does with an entry: a folder opens, images, media and PDFs preview in a
 * new tab, everything else goes to the editor (which explains binary files). */
export function openAction(host: string, t: string, dir: string, e: Entry): OpenAction {
  const p = joinPath(dir, e.name);
  if (isDir(e)) return { kind: 'folder', path: p };
  if (e.type === 'link' && !e.targetType) return { kind: 'none', why: `${e.name} is a link to ${e.target || 'nothing'}, which isn't there or is outside this location.` };
  if (e.type === 'other') return { kind: 'none', why: `${e.name} is a special file (a socket, pipe or device), so it can't be opened.` };
  if (isPreviewable(e.name)) return { kind: 'preview', url: fsPath(host, 'download', { t, path: p, inline: '1' }) };
  return { kind: 'edit' };
}

export type ArchiveFormat = 'zip' | 'tar.gz' | 'tar';

/** One file downloads as itself; folders and selections as one archive. */
export function downloadUrl(host: string, t: string, dir: string, sel: Entry[], format: ArchiveFormat = 'zip') {
  if (sel.length === 1 && !isDir(sel[0])) return fsPath(host, 'download', { t, path: joinPath(dir, sel[0].name) });
  if (sel.length === 1) return fsPath(host, 'download', { t, path: joinPath(dir, sel[0].name), format });
  return fsPath(host, 'download', { t, dir, name: sel.map((e) => e.name), format });
}

/** Starts a download without leaving the page; `name` for responses that don't name themselves. */
export function startDownload(url: string, name = '') {
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.rel = 'external';
  document.body.appendChild(a);
  a.click();
  a.remove();
}

/** Volume sizes in the Locations panel: "2.4G", "210M". */
export function shortSize(n: number) {
  if (n < 0) return '';
  const u = ['B', 'K', 'M', 'G', 'T'];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return (v < 10 && i > 0 ? v.toFixed(1) : Math.round(v).toString()) + u[i];
}

/** The editor's address for a file. */
export const editorHref = (t: string, p: string, host?: string) => withHost('/files/edit?' + new URLSearchParams({ t, path: p }).toString(), host);

// ---- names ----

const KIND: Record<Entry['type'], string> = { dir: 'folder', file: 'file', link: 'link', other: 'file' };

/** Why name can't be used in a folder holding entries, or "" when it can. `self` is the item being renamed. */
export function nameProblem(name: string, entries: Entry[], self?: string): string {
  if (!name.trim()) return 'Enter a name.';
  if (name.includes('/')) return "Names can't contain /.";
  if (name.includes('\0')) return "Names can't contain a NUL character.";
  if (name === '.' || name === '..') return `${name} can't be used as a name.`;
  if (new TextEncoder().encode(name).length > 255) return 'Names can be at most 255 bytes long.';
  const taken = entries.find((e) => e.name === name && e.name !== self);
  if (taken) return `A ${KIND[taken.type]} named ${name} already exists here.`;
  return '';
}

/** Where a rename's selection ends: before the extension, so typing replaces the name. */
export function stemEnd(name: string, dir: boolean): number {
  if (dir) return name.length;
  const badge = archiveBadge(name);
  if (badge) {
    const ext = ARCHIVES.find(([, b]) => b === badge)![0];
    return name.length - ext.length;
  }
  const i = name.lastIndexOf('.');
  return i > 0 ? i : name.length;
}

/** name, or "name (2)", "name (3)"… before the extension, whichever isn't taken. */
export function freeName(name: string, taken: Set<string>, dir = true): string {
  if (!taken.has(name)) return name;
  const end = stemEnd(name, dir);
  const stem = name.slice(0, end);
  const ext = name.slice(end);
  for (let i = 2; ; i++) {
    const n = `${stem} (${i})${ext}`;
    if (!taken.has(n)) return n;
  }
}

/** The folder an archive unpacks into: its name without the extension. */
export function archiveStem(name: string): string {
  const end = stemEnd(name, false);
  return end > 0 ? name.slice(0, end) : name;
}

export const ARCHIVE_EXT: Record<ArchiveFormat, string> = { zip: '.zip', 'tar.gz': '.tar.gz', tar: '.tar' };

/** The archive name with the format's extension in place of any archive extension it has. */
export function withFormat(name: string, f: ArchiveFormat): string {
  const badge = archiveBadge(name);
  const stem = badge ? name.slice(0, stemEnd(name, false)) : name;
  return stem + ARCHIVE_EXT[f];
}

// ---- permissions ----

export type Who = 'owner' | 'group' | 'others';
export type Bit = 'read' | 'write' | 'run';
export const WHO: Who[] = ['owner', 'group', 'others'];
export const BITS: Bit[] = ['read', 'write', 'run'];

export function hasBit(mode: number, who: Who, bit: Bit) {
  return (mode & (({ read: 4, write: 2, run: 1 })[bit] << ({ owner: 6, group: 3, others: 0 })[who])) !== 0;
}
export function flipBit(mode: number, who: Who, bit: Bit) {
  return mode ^ (({ read: 4, write: 2, run: 1 })[bit] << ({ owner: 6, group: 3, others: 0 })[who]);
}

/** 0755 → "0755"; setuid, setgid and sticky show in the first digit. */
export const octal = (mode: number) => (mode & 0o7777).toString(8).padStart(4, '0');

/** "0755" or "755" → the mode, or null when it isn't three or four octal digits. */
export function parseOctal(s: string): number | null {
  return /^[0-7]{3,4}$/.test(s.trim()) ? parseInt(s.trim(), 8) : null;
}

/** 0755 → "rwxr-xr-x", with s, S, t and T as ls shows the special bits. */
export function symbolic(mode: number): string {
  const out: string[] = [];
  const special = [0o4000, 0o2000, 0o1000];
  for (let i = 0; i < 3; i++) {
    const b = (mode >> (6 - 3 * i)) & 7;
    const x = (b & 1) !== 0;
    const sp = (mode & special[i]) !== 0;
    const xc = sp ? (i === 2 ? (x ? 't' : 'T') : x ? 's' : 'S') : x ? 'x' : '-';
    out.push((b & 4 ? 'r' : '-') + (b & 2 ? 'w' : '-') + xc);
  }
  return out.join('');
}

/** "1000 (deploy)" for an owner or group; just the number when the name is the number. */
export const idLabel = (id: number, name: string) => (name && name !== String(id) ? `${id} (${name})` : String(id));

/** The numeric id at the start of an Owner or Group field ("1000 (deploy)" → 1000), or null. */
export function parseId(s: string): number | null {
  const m = /^\s*(\d+)(\s*\(.*\))?\s*$/.exec(s);
  return m ? Number(m[1]) : null;
}

// ---- ways into Files from other pages ----

/** The explorer at a location (and a folder in it). */
export const locationHref = (t: string, path = '/', host?: string) => withHost('/files?' + new URLSearchParams(path === '/' ? { t } : { t, path }).toString(), host);

/** A container's whole filesystem as a .tar (Docker's export; works stopped). */
export const exportUrl = (host: string, id: string) => hostPath(host, `docker/containers/${encodeURIComponent(id)}/export`);

/** One volume as .tar.gz, or several in one .tar.gz with a folder each. */
export function backupUrl(host: string, names: string[]) {
  if (names.length === 1) return hostPath(host, `volumes/${encodeURIComponent(names[0])}/backup`);
  return hostPath(host, 'volumes/backup?' + new URLSearchParams(names.map((n) => ['name', n])).toString());
}

export interface MountLike {
  Type: string;
  Name?: string;
  Source: string;
  Destination: string;
}

/**
 * Where a container mount's Browse goes: a volume opens as itself; a bind mount opens
 * in the host folder that holds it when Docklet has one, else inside the running
 * container. Null when there's nowhere to go (a bind mount of a stopped container).
 */
export function mountHref(m: MountLike, ctx: { id: string; running: boolean; folders: FolderLocation[] }): string | null {
  if (m.Type === 'volume' && m.Name) return locationHref('vol:' + m.Name);
  if (m.Type !== 'bind') return null;
  for (const f of ctx.folders) {
    const root = f.path.replace(/\/$/, '');
    if (m.Source === root || m.Source.startsWith(root + '/')) return locationHref(f.t, m.Source.slice(root.length) || '/');
  }
  return ctx.running ? locationHref('ctr:' + ctx.id, m.Destination) : null;
}
