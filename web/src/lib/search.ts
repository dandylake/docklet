// Global search (the search page, /search) and Folder search (Files' "Search in
// subfolders"). Containers, images, volumes, mounts, networks and templates are
// matched here, in the browser, against the lists the pages use; file names, and
// with contents the text inside files, are matched by the agents (/fs/find and /fs/search).
import { computed, effect, signal, useSignal, type ReadonlySignal } from '@preact/signals';
import { useEffect } from 'preact/hooks';
import { get, hostPath, dockerPath, type ApiError } from './api';
import { type Container, kindLabel, publishedPorts } from './containers';
import { locationHref } from './files';
import { bytes, fileSize, fileTime, plural } from './format';
import { containerHref, hosts, isAway, withHost } from './hosts';
import { navigate, path, query } from './router';
import { imageRows, type ImageSummary } from './images';
import { type Network, networkMembers } from './networks';
import { listTemplates, type Template } from './templates';
import { narrow } from './viewport';
import { type ContainerSummary, displayName, summaryName, volumeMounts, volumeOrigin, type Volume } from './volumes';
import type { Tone } from '../components/Status';

// ---- matching ----

export type GroupKey = 'containers' | 'images' | 'volumes' | 'networks' | 'data' | 'templates';
export type Show = 'all' | GroupKey;

/** The groups in the order the page shows them; short is the phone's chip. */
export const GROUPS: { key: GroupKey; label: string; short: string; page: string; pageLabel: string }[] = [
  { key: 'containers', label: 'Containers', short: 'Containers', page: '/containers', pageLabel: 'Open Containers page' },
  { key: 'images', label: 'Images', short: 'Images', page: '/images', pageLabel: 'Open Images page' },
  { key: 'volumes', label: 'Volumes and mounts', short: 'Volumes', page: '/volumes', pageLabel: 'Open Volumes page' },
  { key: 'networks', label: 'Networks', short: 'Networks', page: '/networks', pageLabel: 'Open Networks page' },
  { key: 'data', label: 'Data', short: 'Data', page: '/files', pageLabel: 'Open in Files' },
  { key: 'templates', label: 'Templates', short: 'Templates', page: '/run/templates', pageLabel: 'Open Templates' },
];

export type RowIcon = 'container' | 'image' | 'volume' | 'bind' | 'network' | 'file' | 'folder' | 'template';

/** One result: what the page draws, and where it goes. */
export interface Row {
  /** Unique on the page. */
  id: string;
  group: GroupKey;
  icon: RowIcon;
  /** Templates belong to the panel: no host. */
  host?: string;
  title: string;
  sub: string;
  meta: string;
  /** What matched: "name, image", "mount path", "contents". */
  matched: string;
  status?: { word: string; tone: Tone };
  /** An amber tag after the title: "Unused". */
  tag?: string;
  /** A contents match's lines. */
  lines?: { n: number; text: string }[];
  href: string;
  /** A container's row, for Best match's actions. */
  ctr?: Container;
}

/** One host's lists, as its pages fetch them. raw is Docker's own container list, with mounts and networks. */
export interface HostLists {
  containers: Container[];
  raw: ContainerSummary[];
  images: ImageSummary[];
  volumes: Volume[];
  networks: Network[];
}

const shortId = (id: string) => id.replace(/^sha256:/, '').slice(0, 12);
const more = (names: string[], shown: number) => names.slice(0, shown).join(', ') + (names.length > shown ? ` +${names.length - shown}` : '');

/** Rows whose title starts with the query come first, then by title. */
function rank(rows: Row[], q: string): Row[] {
  const starts = (r: Row) => (r.title.toLowerCase().startsWith(q) ? 0 : 1);
  return rows.sort((a, b) => starts(a) - starts(b) || a.title.localeCompare(b.title));
}

/** The reasons, from [reason, fields], whose fields hold q (lower case). */
function reasons(q: string, fields: [string, (string | undefined)[]][]) {
  return fields.filter(([, vs]) => vs.some((v) => v?.toLowerCase().includes(q))).map(([why]) => why);
}

/** Matches one host's containers, images, volumes and mounts, and networks, case ignored. Each group is ranked. */
export function matchHost(host: string, lists: HostLists, query: string) {
  const q = query.trim().toLowerCase();
  const containers: Row[] = [];
  for (const c of lists.containers) {
    const ports = publishedPorts(c).map((p) => ':' + p.port);
    const why = reasons(q, [
      ['name', [c.name]],
      ['image', [c.image]],
      ['project', [c.project]],
      ['ID', [shortId(c.id)]],
      ['port', ports],
    ]);
    if (!why.length) continue;
    const k = kindLabel(c);
    containers.push({
      id: `ctr:${host}:${c.name}`,
      group: 'containers',
      icon: 'container',
      host,
      title: c.name,
      sub: [c.image, c.project].filter(Boolean).join(' · '),
      meta: ports.slice(0, 2).join(' · '),
      matched: why.join(', '),
      status: { word: k.word, tone: k.tone },
      href: containerHref(c.name, undefined, host),
      ctr: c,
    });
  }

  const users = new Map<string, string[]>();
  for (const c of lists.containers) users.set(c.imageId, [...(users.get(c.imageId) ?? []), c.name]);
  const images: Row[] = [];
  for (const r of imageRows(lists.images)) {
    const why = reasons(q, [
      ['name', [r.dangling ? '' : `${r.repo}:${r.tag}`]],
      ['ID', [shortId(r.id)]],
    ]);
    if (!why.length) continue;
    const by = users.get(r.id) ?? [];
    images.push({
      id: `img:${host}:${r.key}`,
      group: 'images',
      icon: 'image',
      host,
      title: r.dangling ? `<none> ${shortId(r.id)}` : `${r.repo}:${r.tag}`,
      sub: `${shortId(r.id)} · ${by.length ? 'used by ' + more(by, 2) : 'not used'}`,
      meta: bytes(r.size),
      matched: why.join(', '),
      tag: by.length ? undefined : 'Unused',
      href: withHost('/images?' + new URLSearchParams({ inspect: r.key }).toString(), host),
    });
  }

  const volumes: Row[] = [];
  const mounts = volumeMounts(lists.raw);
  for (const v of lists.volumes) {
    const ms = mounts.get(v.Name) ?? [];
    const why = reasons(q, [
      ['name', [v.Name]],
      ['project', [v.Labels?.['com.docker.compose.project']]],
      ['mount path', ms.map((m) => m.path)],
    ]);
    if (!why.length) continue;
    volumes.push({
      id: `vol:${host}:${v.Name}`,
      group: 'volumes',
      icon: 'volume',
      host,
      title: displayName(v),
      sub: ms.length ? `volume → ${ms[0].container}:${ms[0].path}${ms.length > 1 ? ` +${ms.length - 1}` : ''}` : volumeOrigin(v),
      meta: '',
      matched: why.join(', '),
      href: withHost('/volumes?' + new URLSearchParams({ inspect: v.Name }).toString(), host),
    });
  }
  // Bind mounts, one row per folder or file on the host, however many containers mount it.
  const binds = new Map<string, { container: string; dest: string }[]>();
  for (const c of lists.raw) {
    for (const m of c.Mounts ?? []) {
      if (m.Type !== 'bind' || !m.Source) continue;
      binds.set(m.Source, [...(binds.get(m.Source) ?? []), { container: summaryName(c), dest: m.Destination }]);
    }
  }
  for (const [source, list] of binds) {
    const why = reasons(q, [
      ['source path', [source]],
      ['mount path', list.map((m) => m.dest)],
    ]);
    if (!why.length) continue;
    list.sort((a, b) => a.container.localeCompare(b.container));
    volumes.push({
      id: `bind:${host}:${source}`,
      group: 'volumes',
      icon: 'bind',
      host,
      title: source,
      sub: `bind mount → ${list[0].container}:${list[0].dest}${list.length > 1 ? ` +${list.length - 1}` : ''}`,
      meta: '',
      matched: why.join(', '),
      href: containerHref(list[0].container, 'details', host),
    });
  }

  const networks: Row[] = [];
  const members = networkMembers(lists.raw, lists.networks);
  for (const n of lists.networks) {
    const mem = (members.get(n.Id) ?? []).map((m) => m.name);
    const subnets = (n.IPAM?.Config ?? []).map((c) => c.Subnet ?? '').filter(Boolean);
    const why = reasons(q, [
      ['name', [n.Name]],
      ['attached container', mem],
      ['subnet', subnets],
    ]);
    if (!why.length) continue;
    networks.push({
      id: `net:${host}:${n.Name}`,
      group: 'networks',
      icon: 'network',
      host,
      title: n.Name,
      sub: [n.Driver, subnets[0], more(mem, 3)].filter(Boolean).join(' · '),
      meta: plural(mem.length, 'container'),
      matched: why.join(', '),
      href: withHost('/networks?' + new URLSearchParams({ inspect: n.Name }).toString(), host),
    });
  }
  return { containers: rank(containers, q), images: rank(images, q), volumes: rank(volumes, q), networks: rank(networks, q) };
}

const usedTimes = (n: number) => (n === 0 ? 'never used' : n === 1 ? 'used once' : `used ${n} times`);

/** Matches the panel's templates by name, service and description. */
export function matchTemplates(list: Template[], query: string): Row[] {
  const q = query.trim().toLowerCase();
  const rows: Row[] = [];
  for (const t of list) {
    const why = reasons(q, [
      ['name', [t.name]],
      ['service', t.services],
      ['description', [t.description]],
    ]);
    if (!why.length) continue;
    rows.push({
      id: `tpl:${t.id}`,
      group: 'templates',
      icon: 'template',
      title: t.name,
      sub: `${plural(t.services.length, 'service')} · ${plural(t.vars.length, 'fill-in')} · ${usedTimes(t.used)}`,
      meta: '',
      matched: why.join(', '),
      href: '/run?' + new URLSearchParams({ template: t.id }).toString(),
    });
  }
  return rank(rows, q);
}

/** A file or folder an agent found. */
export interface FoundFile {
  t: string;
  path: string;
  type: string;
  size?: number;
  mtime?: number;
  by?: 'name' | 'contents';
  lines?: { n: number; text: string }[];
}

/** "Host folder files", "Volume pg_data". */
export function locationName(t: string) {
  const i = t.indexOf(':');
  const kind = t.slice(0, i);
  const name = t.slice(i + 1);
  return kind === 'vol' ? `Volume ${name}` : kind === 'host' ? `Host folder ${name}` : name;
}

/** Where a found file goes: a folder opens; a file opens its folder with it selected. */
export function fileHref(host: string, f: Pick<FoundFile, 't' | 'path' | 'type'>) {
  if (f.type === 'dir') return locationHref(f.t, f.path, host);
  const i = f.path.lastIndexOf('/');
  const dir = f.path.slice(0, i) || '/';
  const q = new URLSearchParams(dir === '/' ? { t: f.t } : { t: f.t, path: dir });
  q.set('select', f.path.slice(i + 1));
  return withHost('/files?' + q.toString(), host);
}

export function fileRow(host: string, f: FoundFile): Row {
  const dir = f.type === 'dir';
  return {
    id: `file:${host}:${f.t}:${f.path}`,
    group: 'data',
    icon: dir ? 'folder' : 'file',
    host,
    title: f.path,
    sub: [dir ? 'folder' : fileTime(f.mtime), locationName(f.t)].join(' · '),
    meta: dir ? '' : fileSize(f.size),
    matched: f.by ?? 'name',
    lines: f.lines,
    href: fileHref(host, f),
  };
}

/** Name matches first, then by path. */
const rankFiles = (rows: Row[]) => rows.sort((a, b) => Number(a.matched === 'contents') - Number(b.matched === 'contents') || a.title.localeCompare(b.title));

/** The container a query names: the one called that, else the first whose name starts with it. */
export function bestMatch(containers: Row[], query: string): Row | undefined {
  const q = query.trim().toLowerCase();
  return containers.find((r) => r.title.toLowerCase() === q) ?? containers.find((r) => r.title.toLowerCase().startsWith(q));
}

// ---- recent searches ----

const RECENT = 'docklet.search.recent';
const RECENT_KEPT = 5;

function readRecent(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(RECENT) ?? '[]');
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string').slice(0, RECENT_KEPT) : [];
  } catch {
    return [];
  }
}

/** The last few searches a result was opened from, in this browser, newest first. */
export const recentSearches = signal<string[]>(readRecent());

export function remember(q: string) {
  q = q.trim();
  if (q.length < MIN_CHARS) return;
  recentSearches.value = [q, ...recentSearches.value.filter((x) => x !== q)].slice(0, RECENT_KEPT);
  localStorage.setItem(RECENT, JSON.stringify(recentSearches.value));
}

// ---- the search ----

/** What the page asks for: it lives in /search's address. */
export interface SearchParams {
  q: string;
  show: Show;
  /** Data: look inside text files too. */
  contents: boolean;
  /** Data: hidden files and folders too. */
  hidden: boolean;
}

const SHOWS: Show[] = ['all', ...GROUPS.map((g) => g.key)];

export function readParams(q: URLSearchParams): SearchParams {
  const show = q.get('show') as Show;
  return { q: q.get('q') ?? '', show: SHOWS.includes(show) ? show : 'all', contents: q.get('contents') === '1', hidden: q.get('hidden') === '1' };
}

/** The address of the search page for these params. */
export function searchHref(p: Partial<SearchParams>) {
  const q = new URLSearchParams();
  if (p.q) q.set('q', p.q);
  if (p.show && p.show !== 'all') q.set('show', p.show);
  if (p.contents) q.set('contents', '1');
  if (p.hidden) q.set('hidden', '1');
  const s = q.toString();
  return '/search' + (s ? '?' + s : '');
}

/** Where one host's file search is. */
export type HostSearchState = 'searching' | 'done' | 'stopped' | 'offline' | 'error' | 'unsupported';

export interface HostFiles {
  state: HostSearchState;
  /** Which limit stopped it: matches, entries, bytes or time. */
  stoppedBy?: string;
  /** Contents were asked for, and the agent didn't look: it predates contents search. */
  noContents?: boolean;
}

export interface GroupView {
  key: GroupKey;
  label: string;
  /** Every row, on the hosts ticked. */
  count: number;
  /** The rows shown: a few in All, else every one. */
  rows: Row[];
  more: boolean;
  /** Data only: what each host's file search couldn't do. */
  notes: string[];
}

export interface SearchView {
  params: SearchParams;
  /** Under two characters: nothing is searched. */
  tooShort: boolean;
  best?: Row;
  groups: GroupView[];
  /** All and each group, with counts. */
  facets: { key: Show; label: string; short: string; count: number }[];
  /** Every host: ticked, how many results, offline. */
  hosts: { id: string; name: string; on: boolean; count: number; away: boolean }[];
  total: number;
  /** Some host's files aren't in yet. */
  searching: boolean;
  /** How long the file search took, once every host answered. */
  tookMs?: number;
  /** The rows in the order shown: what the arrow keys move through. */
  flat: Row[];
}

const MIN_CHARS = 2;
const PAUSE_MS = 300;
/** Rows per group in All. */
const LIMIT = { wide: { data: 4, other: 3 }, phone: { data: 3, other: 2 } };
/** The agents' budgets, for the notes (internal/agent/search.go). */
const STOPPED_BY: Record<string, (contents: boolean) => string> = {
  matches: () => 'at 50 matches',
  time: (c) => `after ${c ? 5 : 3} s`,
  bytes: () => 'after reading 32 MB',
  entries: () => 'after 200,000 files',
};

function fileNote(name: string, f: HostFiles, contents: boolean): string | undefined {
  switch (f.state) {
    case 'stopped':
      return `${name} stopped ${STOPPED_BY[f.stoppedBy ?? '']?.(contents) ?? 'early'}. ${contents ? 'Make the search longer' : 'Add more of the name'} to see the rest.`;
    case 'offline':
      return `${name} is offline, not searched.`;
    case 'unsupported':
      return `${name} can't search files: update its agent.`;
    case 'error':
      return `Couldn't search files on ${name}.`;
    case 'done':
      return f.noContents ? `${name} can't search inside files: update its agent.` : undefined;
  }
}

const EMPTY: SearchParams = { q: '', show: 'all', contents: false, hidden: false };

/**
 * Global search over every online host. Docker lists and templates are fetched by
 * load() and matched as you type; files are asked of each host's agent once typing
 * pauses, and new params cancel the requests of the old ones.
 */
export function createSearch(params: ReadonlySignal<SearchParams>, phone: ReadonlySignal<boolean> = signal(false)) {
  const lists = signal<Record<string, HostLists>>({});
  const tpls = signal<Template[]>([]);
  const files = signal<{ key: string; byHost: Record<string, Row[]>; hosts: Record<string, HostFiles>; began: number; tookMs?: number }>({ key: '', byHost: {}, hosts: {}, began: 0 });
  /** Hosts unticked on the page. */
  const off = signal<string[]>([]);
  /** The highlighted row: an index into the view's flat rows. */
  const active = signal(0);
  let loadedAt = 0;
  let ctl: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const online = () => (hosts.peek() ?? []).filter((h) => !isAway(h));
  // Which hosts there are, and which are reachable: a search opened before the list
  // arrives (a reload of /search), or a host going or coming back, searches again.
  const reach = computed(() => (hosts.value ?? []).map((h) => h.id + (isAway(h) ? ' away' : '')).join(','));
  const filesKey = (p: SearchParams) => [p.q.trim(), p.contents, p.hidden, reach.value].join('\n');

  function load() {
    // Opening the page and focusing the box both ask: once is enough for a few seconds.
    if (Date.now() - loadedAt < 5000) return;
    loadedAt = Date.now();
    for (const h of online()) {
      Promise.all([
        get<Container[]>(hostPath(h.id, 'containers')),
        get<ContainerSummary[]>(dockerPath(h.id, 'containers/json?all=1')),
        get<ImageSummary[]>(dockerPath(h.id, 'images/json')),
        get<{ Volumes: Volume[] | null }>(dockerPath(h.id, 'volumes')),
        get<Network[]>(dockerPath(h.id, 'networks')),
      ]).then(
        ([containers, raw, images, vols, networks]) =>
          (lists.value = { ...lists.value, [h.id]: { containers: containers ?? [], raw: raw ?? [], images: images ?? [], volumes: vols?.Volumes ?? [], networks: networks ?? [] } }),
        () => {}, // Docker unreachable there: nothing to match
      );
    }
    listTemplates().then(
      (r) => (tpls.value = r.templates),
      () => {},
    );
  }

  function findFiles(p: SearchParams, key: string) {
    ctl = new AbortController();
    const { signal: aborted } = ctl;
    const settle = (id: string, st: HostFiles, rows: Row[] = []) => {
      if (aborted.aborted) return;
      const f = files.peek();
      const hs = { ...f.hosts, [id]: st };
      const done = !Object.values(hs).some((x) => x.state === 'searching');
      files.value = { ...f, byHost: { ...f.byHost, [id]: rows }, hosts: hs, tookMs: done ? Date.now() - f.began : undefined };
    };
    files.value = { ...files.peek(), began: Date.now() };
    const ask = new URLSearchParams({ q: p.q.trim() });
    if (p.contents) ask.set('contents', '1');
    if (p.hidden) ask.set('hidden', '1');
    for (const h of hosts.peek() ?? []) {
      if (files.peek().hosts[h.id]?.state !== 'searching') continue;
      // Gone offline while typing paused: say so rather than wait for it.
      if (isAway(h)) {
        settle(h.id, { state: 'offline' });
        continue;
      }
      get<{ matches: FoundFile[]; stopped: boolean; stoppedBy?: string; contents?: boolean }>(hostPath(h.id, 'fs/find?' + ask.toString()), { signal: aborted }).then(
        (res) =>
          files.peek().key === key &&
          settle(
            h.id,
            { state: res.stopped ? 'stopped' : 'done', stoppedBy: res.stoppedBy, noContents: p.contents && !res.contents },
            res.matches.map((m) => fileRow(h.id, m)),
          ),
        (e: ApiError) => settle(h.id, { state: e.status === 404 && e.code === 'not_found' ? 'unsupported' : 'error' }),
      );
    }
  }

  const stop = effect(() => {
    const p = params.value;
    const key = filesKey(p);
    active.value = 0;
    if (key === files.peek().key) return; // only Show changed
    clearTimeout(timer);
    ctl?.abort();
    const q = p.q.trim();
    if (q.length < MIN_CHARS) {
      files.value = { key, byHost: {}, hosts: {}, began: 0 };
      return;
    }
    const all = hosts.peek() ?? [];
    files.value = { key, byHost: {}, hosts: Object.fromEntries(all.map((h) => [h.id, { state: isAway(h) ? 'offline' : 'searching' } as HostFiles])), began: 0 };
    timer = setTimeout(() => findFiles(p, key), PAUSE_MS);
  });

  const view = computed<SearchView>(() => {
    const p = params.value;
    const q = p.q.trim();
    const all = hosts.value ?? [];
    const offList = off.value;
    const isOn = (id?: string) => !id || !offList.includes(id);
    const base = { params: p, groups: [], total: 0, searching: false, flat: [] };
    const hostsOut = all.map((h) => ({ id: h.id, name: h.name, on: !isAway(h) && !offList.includes(h.id), count: 0, away: isAway(h) }));
    if (q.length < MIN_CHARS) {
      return { ...base, tooShort: true, facets: [{ key: 'all', label: 'All', short: 'All', count: 0 }, ...GROUPS.map((g) => ({ key: g.key, label: g.label, short: g.short, count: 0 }))], hosts: hostsOut };
    }
    const order = all.filter((h) => !isAway(h)).map((h) => h.id);
    const each = order.filter((id) => lists.value[id]).map((id) => matchHost(id, lists.value[id], q));
    const lq = q.toLowerCase();
    const f = files.value;
    const fresh = f.key === filesKey(p);
    const byGroup: Record<GroupKey, Row[]> = {
      containers: rank(each.flatMap((m) => m.containers), lq),
      images: rank(each.flatMap((m) => m.images), lq),
      volumes: rank(each.flatMap((m) => m.volumes), lq),
      networks: rank(each.flatMap((m) => m.networks), lq),
      data: fresh ? rankFiles(order.flatMap((id) => f.byHost[id] ?? [])) : [],
      templates: matchTemplates(tpls.value, q),
    };
    for (const h of hostsOut) h.count = Object.values(byGroup).reduce((n, rows) => n + rows.filter((r) => r.host === h.id).length, 0);
    for (const k of Object.keys(byGroup) as GroupKey[]) byGroup[k] = byGroup[k].filter((r) => isOn(r.host));

    const notes = fresh
      ? all.filter((h) => isOn(h.id) && f.hosts[h.id]).flatMap((h) => {
          const n = fileNote(h.name, f.hosts[h.id], p.contents);
          return n ? [n] : [];
        })
      : [];
    const limit = phone.value ? LIMIT.phone : LIMIT.wide;
    const groups: GroupView[] = GROUPS.filter((g) => p.show === 'all' || p.show === g.key)
      .map((g) => {
        const rows = byGroup[g.key];
        const cut = p.show === 'all' ? (g.key === 'data' ? limit.data : limit.other) : rows.length;
        return { key: g.key, label: g.label, count: rows.length, rows: rows.slice(0, cut), more: rows.length > cut, notes: g.key === 'data' ? notes : [] };
      })
      // A group with nothing found leaves the page, but Data stays to say why, and when it's the one asked for.
      .filter((g) => g.count || g.notes.length || p.show === g.key);
    const total = Object.values(byGroup).reduce((n, rows) => n + rows.length, 0);
    const searching = !fresh || Object.values(f.hosts).some((x) => x.state === 'searching');
    return {
      params: p,
      tooShort: false,
      best: p.show === 'all' ? bestMatch(byGroup.containers, q) : undefined,
      groups,
      facets: [{ key: 'all', label: 'All', short: 'All', count: total }, ...GROUPS.map((g) => ({ key: g.key, label: g.label, short: g.short, count: byGroup[g.key].length }))],
      hosts: hostsOut,
      total,
      searching,
      tookMs: searching ? undefined : f.tookMs,
      flat: groups.flatMap((g) => g.rows),
    };
  });

  return {
    params,
    view,
    active,
    /** Fetch the Docker lists and templates, unless they were just fetched. */
    load,
    /** Tick or untick a host. */
    toggleHost(id: string) {
      off.value = off.value.includes(id) ? off.value.filter((x) => x !== id) : [...off.value, id];
    },
    /** Move the highlight by delta rows, staying on the page. */
    move(delta: number) {
      const n = view.peek().flat.length;
      active.value = Math.max(0, Math.min(n - 1, active.peek() + delta));
    },
    dispose() {
      stop();
      clearTimeout(timer);
      ctl?.abort();
    },
  };
}

export type Search = ReturnType<typeof createSearch>;

let app: Search | undefined;

/** The app's one search: the header box writes its query, the page shows its results. Its params are /search's address. */
export function appSearch(): Search {
  app ??= createSearch(
    computed(() => (path.value === '/search' ? readParams(query.value) : EMPTY)),
    narrow,
  );
  return app;
}

/** Opens a result: its page, on its host, and the query goes in Recent. */
export function openRow(r: Row, q: string) {
  remember(q);
  navigate(r.href);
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
