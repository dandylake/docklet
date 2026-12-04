// Files: the agent's /fs API, and the pure helpers the explorer is built from.
import { get, hostPath } from './api';
import { fileSize } from './format';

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

export const loadLocations = (host: string) => get<Locations>(hostPath(host, 'fs/locations'));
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

/** Starts a download without leaving the page. */
export function startDownload(url: string) {
  const a = document.createElement('a');
  a.href = url;
  a.download = '';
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
export const editorHref = (t: string, p: string) => '/files/edit?' + new URLSearchParams({ t, path: p }).toString();
