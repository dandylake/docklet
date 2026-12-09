// Review and prune (Prune board): disk usage as categories of items, each with a
// checkbox, a one-line reason and a size; what gets ticked by default; the request the
// ticks make; and how a finished prune job reads.
import type { DiskUsage, DUGroup, DUItem } from './dashboard';
import { bytes, daysAgo, plural, shortDate, shortId, time } from './format';

export type Cat = 'images' | 'cache' | 'stopped' | 'networks' | 'volumes';
export const CATS: Cat[] = ['images', 'cache', 'stopped', 'networks', 'volumes'];

export interface Item {
  /** Unique across categories: "img:sha256:…", "cache:old", "vol:old_cache". */
  key: string;
  /** What the request names: an image or container ID, a volume name. */
  ref: string;
  name: string;
  mono: boolean;
  detail: string;
  /** Amber line under the item: why it's left unticked. */
  warn?: string;
  size: number;
  ticked: boolean;
  /** Volumes: Browse and Download backup. */
  volume?: string;
}

export interface Category {
  key: Cat;
  title: string;
  why: string;
  items: Item[];
  /** What the category takes in all, as the dashboard counts it. */
  size: number;
  /** Networks take no space: sizes show as "—". */
  sizeless?: boolean;
  danger?: boolean;
  /** "4", "2 groups" */
  count: string;
}

/** The bar's colours, one per category, from blue to red for volumes. */
export const SEG_COLOURS: Record<Cat, string> = { images: 'var(--blue)', cache: '#7FA6FF', stopped: '#A9C3FF', networks: 'var(--text-2)', volumes: 'var(--red)' };

const age = (t: number | undefined, now: Date) => {
  if (!t) return '';
  const d = daysAgo(t, now);
  return d <= 0 ? 'made today' : `${plural(d, 'day')} old`;
};

/** "today at 01:00", "yesterday at 01:00", "on 2 Dec at 01:00" */
const when = (t: number, now: Date) => {
  const d = daysAgo(t, now);
  return `${d <= 0 ? 'today' : d === 1 ? 'yesterday' : 'on ' + shortDate(t, now)} at ${time(t)}`;
};

const join = (...parts: (string | false | undefined)[]) => parts.filter(Boolean).join(' · ');

function imageItems(u: DiskUsage, now: Date): Item[] {
  const dangling = u.dangling.items.map((i) => ({
    key: 'img:' + i.id,
    ref: i.id,
    name: '<none>  sha256:' + shortId(i.id),
    mono: true,
    detail: join('Untagged, left over from a build', age(i.created, now)),
    size: i.size,
    ticked: true,
  }));
  const tagged = u.tagged.items.map((i) => ({
    key: 'img:' + i.id,
    ref: i.id,
    name: i.name || 'sha256:' + shortId(i.id),
    mono: true,
    detail: join(i.created ? `Tagged, made ${shortDate(i.created, now)}` : 'Tagged', 'left unticked because it has a name'),
    size: i.size,
    ticked: false,
  }));
  return [...dangling, ...tagged];
}

function cacheItems(u: DiskUsage, now: Date): Item[] {
  return u.buildCache.items.map((i) => {
    const old = i.id === 'old';
    const layers = i.count ? plural(i.count, 'layer') : '';
    return {
      key: 'cache:' + i.id,
      ref: i.id,
      name: old ? 'Not used in the last 7 days' : 'Used in the last 7 days',
      mono: false,
      detail: old ? join(layers, i.lastUsed ? `last used ${shortDate(i.lastUsed, now)}` : '') : join(layers, 'speeds up the next build'),
      size: i.size,
      ticked: old,
    };
  });
}

function stoppedItems(u: DiskUsage, now: Date): Item[] {
  return u.stopped.items.map((c) => ({
    key: 'ctr:' + c.id,
    ref: c.id,
    name: c.name,
    mono: false,
    detail: join(c.at ? `Exited 0 ${when(c.at, now)}` : 'Never started', c.image),
    warn: c.scheduled && c.started ? `Started again ${when(c.started, now)}, long after it was made, so it looks scheduled. Left unticked.` : undefined,
    size: c.size,
    ticked: !c.scheduled,
  }));
}

function networkItems(u: DiskUsage, now: Date): Item[] {
  return u.networks.items.map((n) => ({
    key: 'net:' + n.id,
    ref: n.id,
    name: n.name,
    mono: true,
    detail: join(n.driver, n.subnet, n.created ? `made ${shortDate(n.created, now)}` : '') || 'No containers',
    size: 0,
    ticked: false,
  }));
}

function volumeItems(u: DiskUsage, now: Date): Item[] {
  return u.volumes.items.map((v: DUItem) => ({
    key: 'vol:' + v.name,
    ref: v.name,
    name: v.anonymous ? `${v.name.slice(0, 12)} (anonymous)` : v.name,
    mono: true,
    detail: v.anonymous
      ? 'Made by a container that no longer exists'
      : join(v.project ? `From the ${v.project} project` : '', v.created ? `made ${shortDate(v.created, now)}` : '') || 'Not used by any container',
    size: v.size,
    ticked: false,
    volume: v.name,
  }));
}

const count = (g: DUGroup) => g.items.length;

/** The review's categories for a disk usage calculation, with the default ticks. */
export function categories(u: DiskUsage, now = new Date()): Category[] {
  const cache = cacheItems(u, now);
  return [
    {
      key: 'images',
      title: 'Unused images',
      why: 'Not used by any container, running or stopped. You can pull tagged ones again, unless they were built on this machine.',
      items: imageItems(u, now),
      size: u.dangling.size + u.tagged.size,
      count: String(count(u.dangling) + count(u.tagged)),
    },
    {
      key: 'cache',
      title: 'Build cache',
      why: 'Layers kept to make rebuilds faster. Removing them only slows the next build.',
      items: cache,
      size: u.buildCache.size,
      count: plural(cache.length, 'group'),
    },
    { key: 'stopped', title: 'Stopped containers', why: 'Removes the container, not its image or named volumes.', items: stoppedItems(u, now), size: u.stopped.size, count: String(count(u.stopped)) },
    {
      key: 'networks',
      title: 'Unused networks',
      why: 'Custom networks with no containers. Built-in networks are never removed.',
      items: networkItems(u, now),
      size: 0,
      sizeless: true,
      count: String(count(u.networks)),
    },
    {
      key: 'volumes',
      title: 'Unused volumes',
      why: 'Removing a volume deletes the data in it for good. Browse or back it up first.',
      items: volumeItems(u, now),
      size: u.volumes.size,
      danger: true,
      count: String(count(u.volumes)),
    },
  ];
}

export type Ticks = Record<string, boolean>;

/** The default ticks, or every item of the categories in all. */
export function defaultTicks(cats: Category[], all: Cat[] = []): Ticks {
  const t: Ticks = {};
  for (const c of cats) for (const i of c.items) t[i.key] = all.includes(c.key) || i.ticked;
  return t;
}

/**
 * Ticks one item. Recent build cache can only go with the old (Docker removes cache
 * by age), so ticking it ticks the old group and unticking the old unticks it.
 */
export function tick(t: Ticks, key: string, on: boolean): Ticks {
  const next = { ...t, [key]: on };
  if (key === 'cache:recent' && on && 'cache:old' in t) next['cache:old'] = true;
  if (key === 'cache:old' && !on && 'cache:recent' in t) next['cache:recent'] = false;
  return next;
}

/** Ticks or unticks a whole category. */
export function tickAll(t: Ticks, c: Category, on: boolean): Ticks {
  const next = { ...t };
  for (const i of c.items) next[i.key] = on;
  return next;
}

export type TickState = 'on' | 'some' | 'off';

export function catState(c: Category, t: Ticks): TickState {
  const n = c.items.filter((i) => t[i.key]).length;
  return n === 0 ? 'off' : n === c.items.length ? 'on' : 'some';
}

/**
 * What the ticked items of a category take. All of them is the category's own figure
 * (the dashboard's); fewer is their sizes added up, never more than that.
 */
export function catSelected(c: Category, t: Ticks): number {
  const s = catState(c, t);
  if (s === 'off' || c.sizeless) return 0;
  if (s === 'on') return c.size;
  return Math.min(
    c.size,
    c.items.reduce((a, i) => a + (t[i.key] ? i.size : 0), 0),
  );
}

export interface Summary {
  selected: number;
  total: number;
  items: number;
  /** Every item listed, ticked or not. */
  all: number;
  /** Volumes are ticked: the red button and the confirm check. */
  volumes: boolean;
}

export function summary(cats: Category[], t: Ticks): Summary {
  let selected = 0;
  let total = 0;
  let items = 0;
  let all = 0;
  let volumes = false;
  for (const c of cats) {
    total += c.size;
    all += c.items.length;
    selected += catSelected(c, t);
    const n = c.items.filter((i) => t[i.key]).length;
    items += n;
    if (c.danger && n) volumes = true;
  }
  return { selected, total, items, all, volumes };
}

export interface PruneBody {
  dangling: boolean;
  tagged: string[];
  images: string[];
  buildCache: boolean;
  buildCacheOld: boolean;
  containers: string[];
  networks: string[];
  volumes: string[];
}

/** The POST /prune body for the ticked items. */
export function request(cats: Category[], t: Ticks): PruneBody {
  const picked = (k: Cat) => (cats.find((c) => c.key === k)?.items ?? []).filter((i) => t[i.key]).map((i) => i.ref);
  const cache = picked('cache');
  return {
    dangling: false,
    tagged: [],
    images: picked('images'),
    buildCache: cache.includes('recent'),
    buildCacheOld: cache.includes('old') && !cache.includes('recent'),
    containers: picked('stopped'),
    networks: picked('networks'),
    volumes: picked('volumes'),
  };
}

/** "Prune 2.2 GB", "Delete and prune 2.9 GB", "Nothing selected" */
/** "Prune 1.6 GB", or with a noun, for categories with no sizes: "Prune 2 networks". */
export function pruneLabel(s: Summary, noun?: string) {
  if (!s.items) return 'Nothing selected';
  if (noun) return 'Prune ' + plural(s.items, noun);
  const size = s.selected ? ' ' + bytes(s.selected) : '';
  return (s.volumes ? 'Delete and prune' : 'Prune') + size;
}

// ---- the job: while it runs and when it's done ----

export interface PruneFailure {
  name: string;
  message: string;
  size?: number;
}

export interface PruneStep {
  t?: string;
  key: string;
  label?: string;
  freed: number;
  removed: number;
  failed?: PruneFailure[];
}

/** A prune job's result: steps done so far, then the totals. */
export interface PruneResult {
  steps?: PruneStep[];
  running?: string;
  freed?: number;
  removed?: number;
  failed?: PruneFailure[];
}

/** The category an agent step belongs to. */
export function stepCat(key: string): Cat | undefined {
  switch (key) {
    case 'images':
    case 'dangling':
    case 'tagged':
      return 'images';
    case 'buildCache':
      return 'cache';
    case 'stopped':
    case 'networks':
    case 'volumes':
      return key;
  }
  return undefined;
}

const NOUN: Record<Cat, string> = { images: 'image', cache: 'build cache record', stopped: 'container', networks: 'network', volumes: 'volume' };

/** "2 removed · 1 skipped" */
export function stepNote(s: PruneStep) {
  const skipped = s.failed?.length ?? 0;
  return join(s.removed || !skipped ? `${s.removed} removed` : '', skipped ? `${skipped} skipped` : '');
}

/** A done line: "2 unused images", "Build cache, older than 7 days", "1 network". */
export function doneLine(s: PruneStep) {
  switch (s.key) {
    case 'images':
      return plural(s.removed, 'unused image');
    case 'dangling':
      return plural(s.removed, 'dangling image');
    case 'tagged':
      return plural(s.removed, 'unused tagged image');
    case 'stopped':
      return plural(s.removed, 'stopped container');
    case 'networks':
      return plural(s.removed, 'network');
    case 'volumes':
      return plural(s.removed, 'volume');
  }
  return s.label || s.key;
}

/** "1 image skipped" */
export function skippedLine(s: PruneStep) {
  const n = s.failed?.length ?? 0;
  const c = stepCat(s.key);
  return `${plural(n, c ? NOUN[c] : 'item')} skipped`;
}
