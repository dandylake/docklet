// The dashboard's data shapes and the arithmetic behind its panels.
import { bytes, int, memPair, pct, plural, rate } from './format';
import type { Container } from './containers';
import { isUp } from './containers';

// ---- host metrics (GET /metrics?range=, the metrics/{host} topic) ----

export type Metric = 'cpu' | 'memory' | 'network';
export type Range = '15m' | '1h' | '24h';
export const RANGE_MS: Record<Range, number> = { '15m': 15 * 60_000, '1h': 60 * 60_000, '24h': 24 * 60 * 60_000 };

export interface MetricsNow {
  t: number;
  cpu: number;
  ncpu: number;
  mem: number;
  memTotal: number;
  netIn: number;
  netOut: number;
  net: boolean;
  disk: { free: number; total: number } | null;
}

/** [t, cpu %, mem bytes, net in B/s, net out B/s] */
export type MetricsPoint = [number, number, number, number, number];

export interface Series {
  range: Range | '';
  step: number;
  since: number;
  now: MetricsNow | null;
  netHint?: string;
  diskHint?: string;
  points: MetricsPoint[];
}

export interface ChartView {
  now: string;
  caption: string;
  stats: string;
  max: number;
  axis: string[]; // top to bottom, five labels
  values: { t: number; v: number }[];
  missing?: string; // why there's nothing to show
}

const GB = 1024 ** 3;

/** A top for an axis in four round steps, in binary units: 16G (4G steps), 40K, 1M. */
export function niceTop(v: number, floor: number) {
  const raw = Math.max(floor, v) / 4;
  const unit = 1024 ** Math.max(0, Math.floor(Math.log(raw) / Math.log(1024)));
  const r = raw / unit;
  const p = 10 ** Math.floor(Math.log10(r));
  for (const s of [1, 2, 2.5, 4, 5, 10]) {
    const step = s * p;
    if (step >= r - 1e-9) return 4 * (step >= 1000 ? 1024 : step) * unit; // 1000M is 1G
  }
  return 4 * 1024 * unit;
}

/** Short axis labels: 16G, 4G, 40M, 512K, 0. */
export function axisBytes(n: number) {
  if (n === 0) return '0';
  for (const [u, d] of [['T', 1024 ** 4], ['G', GB], ['M', 1024 ** 2], ['K', 1024]] as const) {
    if (n >= d) return `${+(n / d).toFixed(n / d < 10 && n % d ? 1 : 0)}${u}`;
  }
  return `${Math.round(n)}`;
}

export function chartView(s: Series | undefined, metric: Metric): ChartView {
  const pts = s?.points ?? [];
  const now = s?.now ?? null;
  const pick = (p: MetricsPoint) => (metric === 'cpu' ? p[1] : metric === 'memory' ? p[2] : p[3] + p[4]);
  const values = pts.map((p) => ({ t: p[0], v: pick(p) }));
  const avg = values.length ? values.reduce((a, x) => a + x.v, 0) / values.length : NaN;
  const peak = values.length ? Math.max(...values.map((x) => x.v)) : NaN;
  if (metric === 'cpu') {
    return {
      now: now ? pct(now.cpu) : '—',
      caption: now ? `of ${plural(now.ncpu, 'core')}` : '',
      stats: values.length ? `avg ${pct(avg)} · peak ${pct(peak)}` : '',
      max: 100,
      axis: ['100%', '75%', '50%', '25%', '0%'],
      values,
    };
  }
  if (metric === 'memory') {
    const total = now?.memTotal ?? 0;
    const top = niceTop(total || peak || GB, GB);
    return {
      now: now ? bytes(now.mem) : '—',
      caption: total ? `of ${bytes(total)}` : '',
      stats: values.length ? `avg ${bytes(avg)} · peak ${bytes(peak)}` : '',
      max: top,
      axis: [4, 3, 2, 1, 0].map((i) => axisBytes((top / 4) * i)),
      values,
    };
  }
  const top = niceTop((peak || 0) * 1.15, 4 * 1024);
  return {
    now: now?.net ? rate(now.netIn + now.netOut) : '—',
    caption: now?.net ? 'in + out' : '',
    stats: values.length && now?.net ? `avg ${rate(avg)} · peak ${rate(peak)}` : '',
    max: top,
    axis: [4, 3, 2, 1, 0].map((i) => axisBytes((top / 4) * i)),
    values: now?.net ? values : [],
    missing: now && !now.net ? s?.netHint || "Docklet can't see the machine's network." : undefined,
  };
}

/** Disk free: amber below 15% free, red below 5%. */
export function diskTone(free: number, total: number): 'red' | 'amber' | undefined {
  const f = total ? free / total : 1;
  return f < 0.05 ? 'red' : f < 0.15 ? 'amber' : undefined;
}

// ---- host strip ----

export interface Counts {
  running: number;
  total: number;
  attention: number;
  stopped: number;
}

/** Running counts paused and unhealthy containers; Stopped is clean exits only. */
export function counts(list: Container[]): Counts {
  return {
    running: list.filter((x) => isUp(x.kind)).length,
    total: list.length,
    attention: list.filter((x) => x.attention).length,
    stopped: list.filter((x) => x.kind === 'exited' || x.kind === 'created').length,
  };
}

/**
 * The mobile Home's bar: every container in one of four. Healthy runs with nothing
 * wrong; unhealthy runs but needs attention; down needs attention and isn't running
 * (crash loop, out of memory, crashed); stopped is the rest.
 */
export interface Breakdown {
  healthy: number;
  unhealthy: number;
  down: number;
  stopped: number;
}

export function breakdown(list: Container[]): Breakdown {
  const b: Breakdown = { healthy: 0, unhealthy: 0, down: 0, stopped: 0 };
  for (const c of list) {
    const up = isUp(c.kind);
    if (up && !c.attention) b.healthy++;
    else if (up) b.unhealthy++;
    else if (c.attention) b.down++;
    else b.stopped++;
  }
  return b;
}

// ---- top consumers ----

export interface Brief {
  cpu: number;
  mem: number;
  memLimit: number;
}
export interface Consumer {
  id: string;
  name: string;
  cpu: number;
  mem: number;
  limit: number; // 0 without a memory limit
  near: boolean; // at 80% of its limit or more
  share: number; // 0–1 of the biggest, for the bar
  memText: string;
}

export function topConsumers(list: Container[], stats: Record<string, Brief>, by: 'cpu' | 'memory', n = 8): Consumer[] {
  const rows: Consumer[] = [];
  for (const c of list) {
    const s = stats[c.id];
    if (!s) continue;
    const limit = c.memLimit > 0 ? c.memLimit : 0;
    rows.push({ id: c.id, name: c.name, cpu: s.cpu, mem: s.mem, limit, near: limit > 0 && s.mem / limit >= 0.8, share: 0, memText: limit ? memPair(s.mem, limit) : bytes(s.mem) });
  }
  const key = (r: Consumer) => (by === 'cpu' ? r.cpu : r.mem);
  rows.sort((a, b) => key(b) - key(a) || a.name.localeCompare(b.name));
  const top = rows.slice(0, n);
  const most = Math.max(0, ...top.map(key));
  for (const r of top) r.share = most > 0 ? key(r) / most : 0;
  return top;
}

// ---- events and needs attention ----

export interface EventRow {
  seq: number;
  t: number;
  type: 'container' | 'image' | 'volume';
  id: string;
  object: string;
  what: string;
  tone: 'good' | 'warn' | 'bad' | 'info' | 'muted';
  count?: number;
}

export interface Issue {
  id: string;
  name: string;
  image: string;
  kind: string;
  problem: string;
  tone: 'red' | 'amber';
  detail: string;
  restarts: number;
  since?: number;
  action: 'stop' | 'restart' | 'remove';
}

/** "3 min", "2 h", "4 d" — how long a problem has lasted. */
export function sinceShort(t: number | undefined, now = Date.now()): string {
  if (!t) return '—';
  const m = Math.floor(Math.max(0, now - t) / 60_000);
  if (m < 1) return '< 1 min';
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h} h`;
  return `${Math.floor(h / 24)} d`;
}

// ---- reclaimable space (GET /diskusage) ----

export interface DUItem {
  id: string;
  name: string;
  size: number;
  at?: number;
  anonymous?: boolean;
  /** Images, volumes, networks (unix ms). */
  created?: number;
  /** Stopped containers: the last start, their image, and whether they look scheduled. */
  started?: number;
  image?: string;
  scheduled?: boolean;
  /** Volumes: the Compose project that made it. */
  project?: string;
  driver?: string;
  subnet?: string;
  /** Build cache groups ("old", "recent"): records and latest use. */
  count?: number;
  lastUsed?: number;
}
export interface DUGroup {
  count: number;
  size: number;
  items: DUItem[];
}
export interface DiskUsage {
  at: number;
  stale?: boolean;
  images: DUGroup;
  dangling: DUGroup;
  tagged: DUGroup;
  buildCache: DUGroup;
  stopped: DUGroup;
  networks: DUGroup;
  volumes: DUGroup;
}

/** The headline: images, build cache and stopped containers. Volumes are separate. */
export function reclaimTotal(u: DiskUsage) {
  return u.images.size + u.buildCache.size + u.stopped.size;
}

/** "a, b and 3 more" */
export function someNames(names: string[], show = 2) {
  if (names.length <= show + 1) return names.length > 1 ? names.slice(0, -1).join(', ') + ' and ' + names[names.length - 1] : (names[0] ?? '');
  return `${names.slice(0, show).join(', ')} and ${int(names.length - show)} more`;
}

/** Unused volumes: "old_cache (640 MB) and 1 anonymous volume (12 MB)". */
export function volumeSummary(items: DUItem[]) {
  const named = items.filter((v) => !v.anonymous);
  const anon = items.filter((v) => v.anonymous);
  const parts = named.slice(0, 3).map((v) => `${v.name} (${bytes(v.size)})`);
  if (named.length > 3) parts.push(`${int(named.length - 3)} more`);
  if (anon.length) parts.push(`${plural(anon.length, 'anonymous volume')} (${bytes(anon.reduce((a, v) => a + v.size, 0))})`);
  return parts.length > 1 ? parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1] : parts[0] ?? '';
}
