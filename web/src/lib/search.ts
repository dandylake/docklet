// Global search (the header box) and Folder search (Files' "Search in subfolders").
// Containers, images and volumes are matched here, in the browser, against each
// host's lists; file names are matched by the agents (/fs/find and /fs/search).
import { computed, effect, signal, useSignal, type ReadonlySignal } from '@preact/signals';
import { useEffect, useMemo } from 'preact/hooks';
import { get, hostPath, dockerPath, type ApiError } from './api';
import type { Container } from './containers';
import { locationHref } from './files';
import { containerHref, hosts, isAway, withHost } from './hosts';
import { navigate } from './router';
import { imageRows, type ImageSummary } from './images';
import { volumeOrigin, type Volume } from './volumes';

interface HitBase {
  host: string;
  /** The row's main text, and its dimmer second part. */
  label: string;
  detail: string;
}
export type Hit =
  | (HitBase & { kind: 'container'; name: string })
  | (HitBase & { kind: 'image'; key: string })
  | (HitBase & { kind: 'volume'; name: string })
  | (HitBase & { kind: 'file'; t: string; path: string; type: string });

/** One host's Docker lists, as its pages fetch them. */
export interface DockerLists {
  containers: Container[];
  images: ImageSummary[];
  volumes: Volume[];
}

const shortId = (id: string) => id.replace(/^sha256:/, '').slice(0, 12);

/** Hits whose label starts with the query come first, then by label. */
function rank<T extends { label: string }>(hits: T[], q: string): T[] {
  const starts = (h: T) => (h.label.toLowerCase().startsWith(q) ? 0 : 1);
  return hits.sort((a, b) => starts(a) - starts(b) || a.label.localeCompare(b.label));
}

/** Matches one host's containers, images and volumes, case ignored. Each group is ranked. */
export function matchDocker(host: string, lists: DockerLists, query: string) {
  const q = query.trim().toLowerCase();
  const has = (...fields: (string | undefined)[]) => fields.some((f) => f?.toLowerCase().includes(q));
  const containers = lists.containers
    .filter((c) => has(c.name, c.image, c.project, shortId(c.id)))
    .map((c): Hit => ({ kind: 'container', host, name: c.name, label: c.name, detail: c.image }));
  const images = imageRows(lists.images)
    .filter((r) => has(r.dangling ? '' : `${r.repo}:${r.tag}`, shortId(r.id)))
    .map((r): Hit => ({ kind: 'image', host, key: r.key, label: r.dangling ? `<none> ${shortId(r.id)}` : `${r.repo}:${r.tag}`, detail: shortId(r.id) }));
  const volumes = lists.volumes
    .filter((v) => has(v.Name, v.Labels?.['com.docker.compose.project']))
    .map((v): Hit => ({ kind: 'volume', host, name: v.Name, label: v.Name, detail: volumeOrigin(v) }));
  return { containers: rank(containers, q), images: rank(images, q), volumes: rank(volumes, q) };
}

/** Where picking a hit goes: a file opens its folder with the file selected. */
export function hitHref(h: Hit): string {
  switch (h.kind) {
    case 'container':
      return containerHref(h.name, undefined, h.host);
    case 'image':
      return withHost('/images?' + new URLSearchParams({ inspect: h.key }).toString(), h.host);
    case 'volume':
      return withHost('/volumes?' + new URLSearchParams({ inspect: h.name }).toString(), h.host);
    case 'file': {
      if (h.type === 'dir') return locationHref(h.t, h.path, h.host);
      const i = h.path.lastIndexOf('/');
      const dir = h.path.slice(0, i) || '/';
      const q = new URLSearchParams(dir === '/' ? { t: h.t } : { t: h.t, path: dir });
      q.set('select', h.path.slice(i + 1));
      return withHost('/files?' + q.toString(), h.host);
    }
  }
}

/** Opens a hit: its page, on its host. */
export function pick(h: Hit) {
  navigate(hitHref(h));
}

// ---- Global search ----

/** Where one host's file search is. */
export type HostSearchState = 'searching' | 'done' | 'stopped' | 'offline' | 'error' | 'unsupported';

/** A group of the dropdown: the hits shown, and how many more were left out. */
export interface Group {
  hits: Hit[];
  more: number;
}

/** The hits the dropdown shows, in order: what the arrow keys move through. */
export const shownHits = (r: GlobalResults) => [...r.containers.hits, ...r.images.hits, ...r.volumes.hits, ...r.files.hits];

export interface GlobalResults {
  q: string;
  /** Under two characters: nothing is searched. */
  tooShort: boolean;
  containers: Group;
  images: Group;
  volumes: Group;
  files: Group;
  /** Each host's file search. */
  hosts: Record<string, HostSearchState>;
}

const MIN_CHARS = 2;
const PAUSE_MS = 300;
const SHOWN = { docker: 5, files: 8 };

const group = (hits: Hit[], cap: number): Group => ({ hits: hits.slice(0, cap), more: Math.max(0, hits.length - cap) });
const none: Group = { hits: [], more: 0 };

interface FoundFile {
  t: string;
  path: string;
  type: string;
}

function fileHit(host: string, f: FoundFile): Hit {
  const i = f.path.lastIndexOf('/');
  const where = f.t.slice(f.t.indexOf(':') + 1) + (f.path.slice(0, i) || '');
  return { kind: 'file', host, t: f.t, path: f.path, type: f.type, label: f.path.slice(i + 1) || f.path, detail: where };
}

/**
 * The header's search over every online host. Docker lists are fetched on focus and
 * matched as you type; file names are asked of each host's agent once typing pauses,
 * and a new query cancels the requests of the old one.
 */
export function createGlobalSearch() {
  const query = signal('');
  /** The highlighted hit, for the arrow keys: an index into shownHits(). */
  const active = signal(0);
  const lists = signal<Record<string, DockerLists>>({});
  const files = signal<{ q: string; byHost: Record<string, Hit[]>; hosts: Record<string, HostSearchState> }>({ q: '', byHost: {}, hosts: {} });
  let stale = true;
  let ctl: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const online = () => (hosts.peek() ?? []).filter((h) => !isAway(h));

  function loadLists() {
    for (const h of online()) {
      Promise.all([
        get<Container[]>(hostPath(h.id, 'containers')),
        get<ImageSummary[]>(dockerPath(h.id, 'images/json')),
        get<{ Volumes: Volume[] | null }>(dockerPath(h.id, 'volumes')),
      ]).then(
        ([containers, images, vols]) => (lists.value = { ...lists.value, [h.id]: { containers: containers ?? [], images: images ?? [], volumes: vols?.Volumes ?? [] } }),
        () => {}, // Docker unreachable there: nothing to match
      );
    }
  }

  function findFiles(q: string) {
    ctl = new AbortController();
    const { signal: aborted } = ctl;
    const settle = (id: string, state: HostSearchState, hits: Hit[] = []) => {
      if (aborted.aborted) return;
      const f = files.peek();
      files.value = { ...f, byHost: { ...f.byHost, [id]: hits }, hosts: { ...f.hosts, [id]: state } };
    };
    for (const h of hosts.peek() ?? []) {
      if (files.peek().hosts[h.id] !== 'searching') continue;
      // Gone offline while typing paused: say so rather than wait for it.
      if (isAway(h)) {
        settle(h.id, 'offline');
        continue;
      }
      get<{ matches: FoundFile[]; stopped: boolean }>(hostPath(h.id, 'fs/find?' + new URLSearchParams({ q }).toString()), { signal: aborted }).then(
        (res) => settle(h.id, res.stopped ? 'stopped' : 'done', res.matches.map((m) => fileHit(h.id, m))),
        (e: ApiError) => settle(h.id, e.status === 404 && e.code === 'not_found' ? 'unsupported' : 'error'),
      );
    }
  }

  const stop = effect(() => {
    const q = query.value.trim();
    clearTimeout(timer);
    ctl?.abort();
    active.value = 0;
    if (q.length < MIN_CHARS) {
      files.value = { q, byHost: {}, hosts: {} };
      return;
    }
    const all = hosts.peek() ?? [];
    files.value = { q, byHost: {}, hosts: Object.fromEntries(all.map((h) => [h.id, isAway(h) ? 'offline' : 'searching'])) };
    timer = setTimeout(() => findFiles(q), PAUSE_MS);
  });

  const results = computed<GlobalResults>(() => {
    const q = query.value.trim();
    if (q.length < MIN_CHARS) return { q, tooShort: true, containers: none, images: none, volumes: none, files: none, hosts: {} };
    const order = (hosts.value ?? []).filter((h) => !isAway(h)).map((h) => h.id);
    const each = order.filter((id) => lists.value[id]).map((id) => matchDocker(id, lists.value[id], q));
    const f = files.value;
    const lq = q.toLowerCase();
    return {
      q,
      tooShort: false,
      containers: group(rank(each.flatMap((m) => m.containers), lq), SHOWN.docker),
      images: group(rank(each.flatMap((m) => m.images), lq), SHOWN.docker),
      volumes: group(rank(each.flatMap((m) => m.volumes), lq), SHOWN.docker),
      files: group(f.q === q ? order.flatMap((id) => f.byHost[id] ?? []) : [], SHOWN.files),
      hosts: f.hosts,
    };
  });

  return {
    query,
    results,
    active,
    /** The box got focus: fetch the Docker lists if they're not fresh. */
    focus() {
      if (!stale) return;
      stale = false;
      loadLists();
    },
    /** The box lost focus: the next focus fetches the lists again. */
    blur() {
      stale = true;
    },
    dispose() {
      stop();
      clearTimeout(timer);
      ctl?.abort();
    },
  };
}

/** The header's search, for one mounted header. */
export function useGlobalSearch() {
  const s = useMemo(createGlobalSearch, []);
  useEffect(() => s.dispose, [s]);
  return s;
}

// ---- Folder search ----

/** A name found below the folder; path is the location path. */
export interface FolderMatch {
  path: string;
  type: string;
  size: number;
  mtime: number;
}

export interface FolderSearch {
  state: 'idle' | 'searching' | 'done' | 'error';
  matches: FolderMatch[];
  /** A limit was hit: there may be more. */
  stopped: boolean;
  error?: ApiError;
}

const idle: FolderSearch = { state: 'idle', matches: [], stopped: false };

/** Files' "Search in subfolders": names below dir in one location, once typing pauses. */
export function useFolderSearch(o: { host: string; t: string; dir: string; query: string; on: boolean; hidden: boolean }): ReadonlySignal<FolderSearch> {
  const out = useSignal<FolderSearch>(idle);
  const q = o.query.trim();
  useEffect(() => {
    if (!o.on || q.length < MIN_CHARS) {
      out.value = idle;
      return;
    }
    out.value = { ...idle, state: 'searching' };
    const ctl = new AbortController();
    const timer = setTimeout(() => {
      const params = new URLSearchParams({ t: o.t, path: o.dir, q });
      if (o.hidden) params.set('hidden', '1');
      get<{ matches: FolderMatch[]; stopped: boolean }>(hostPath(o.host, 'fs/search?' + params.toString()), { signal: ctl.signal }).then(
        (r) => !ctl.signal.aborted && (out.value = { state: 'done', matches: r.matches, stopped: r.stopped }),
        (e: ApiError) => !ctl.signal.aborted && (out.value = { ...idle, state: 'error', error: e }),
      );
    }, PAUSE_MS);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [o.host, o.t, o.dir, q, o.on, o.hidden]);
  return out;
}
