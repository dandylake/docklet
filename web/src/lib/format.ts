// Number, size and time formatting used across pages.

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'];

/**
 * Sizes as the boards write them: whole KB and MB, GB with one decimal (Images
 * uses two). Binary multiples, as Docker reports them: 1.2 GB, 412 MB, 9 MB, 12 KB.
 */
export function bytes(n: number | undefined | null, gbDigits = 1): string {
  if (n == null || !isFinite(n) || n < 0) return '—';
  if (n < 1024) return `${Math.round(n)} B`;
  let v = n;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  // 1023.6 MB would round to "1024 MB": show it as GB instead.
  if (i < 3 && Math.round(v) >= 1024) {
    v /= 1024;
    i++;
  }
  return `${i >= 3 ? v.toFixed(gbDigits) : Math.round(v)} ${UNITS[i]}`;
}

/** 1,284 */
export function int(n: number) {
  return n.toLocaleString('en-US');
}

/** 1.5% */
export function pct(n: number | undefined, digits = 1) {
  return n == null || !isFinite(n) ? '—' : `${n.toFixed(digits)}%`;
}

/** Compact duration: 45s, 13m, 3h 12m, 12d. */
export function duration(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

/** "3 minutes ago", "2 days ago", "just now". */
export function ago(t: string | number | Date | undefined, now = Date.now()): string {
  if (!t) return '—';
  const d = new Date(t).getTime();
  if (!d || d < 0) return '—';
  const s = Math.round((now - d) / 1000);
  if (s < 45) return 'just now';
  const units: [number, string][] = [
    [60, 'minute'],
    [3600, 'hour'],
    [86400, 'day'],
    [86400 * 7, 'week'],
    [86400 * 30, 'month'],
    [86400 * 365, 'year'],
  ];
  let unit = units[0];
  for (const u of units) if (s >= u[0]) unit = u;
  const n = Math.max(1, Math.round(s / unit[0]));
  return `${n} ${unit[1]}${n === 1 ? '' : 's'} ago`;
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

function validDate(t: string | number | Date | undefined): Date | null {
  if (!t) return null;
  const d = new Date(t);
  return isNaN(d.getTime()) || d.getFullYear() < 1971 ? null : d;
}

/** 3 Dec 2026 */
export function date(t: string | number | Date | undefined): string {
  const d = validDate(t);
  return d ? `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}` : '—';
}

/** 3 Dec 2026, 14:05 */
export function dateTime(t: string | number | Date | undefined): string {
  const d = validDate(t);
  if (!d) return '—';
  const p2 = (n: number) => String(n).padStart(2, '0');
  return `${date(d)}, ${p2(d.getHours())}:${p2(d.getMinutes())}`;
}

/** "2 Jan", for dates close enough that the year is obvious. */
export function dayMonth(t: string | number | Date | undefined): string {
  const d = validDate(t);
  return d ? `${d.getDate()} ${MONTHS[d.getMonth()]}` : '—';
}

/** 21 Nov this year, 21 Nov 2025 otherwise. */
export function shortDate(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  return `${d.getDate()} ${MONTHS[d.getMonth()]}` + (d.getFullYear() !== now.getFullYear() ? ` ${d.getFullYear()}` : '');
}

/** 14:05:09 */
export function clock(t: string | number | Date): string {
  const d = new Date(t);
  return d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

/** sha256:3f1c9a7e… → 3f1c9a7e2b4d */
export function shortId(id: string | undefined, n = 12) {
  if (!id) return '—';
  return id.replace(/^sha256:/, '').slice(0, n);
}

export function plural(n: number, one: string, many = one + 's') {
  return `${int(n)} ${n === 1 ? one : many}`;
}

/** Transfer rates: 512 B/s, 4.1 KB/s, 1.8 MB/s. */
export function rate(bps: number | undefined): string {
  if (bps == null || !isFinite(bps)) return '—';
  if (bps < 1024) return `${Math.round(bps)} B/s`;
  let v = bps;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v < 100 ? v.toFixed(1) : Math.round(v)} ${UNITS[i]}/s`;
}

/** Memory against a limit, sharing the unit when both are GB: "1.2 / 1.5 GB", "412 MB / 1.5 GB". */
export function memPair(mem: number, limit: number) {
  const a = bytes(mem);
  const b = bytes(limit);
  if (a.endsWith(' GB') && b.endsWith(' GB')) return `${a.slice(0, -3)} / ${b}`;
  return `${a} / ${b}`;
}

const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();

/** "Today 05:02", "Yesterday 21:15", else "1 Dec". */
export function dayOrDate(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const p2 = (n: number) => String(n).padStart(2, '0');
  if (sameDay(d, now)) return `Today ${p2(d.getHours())}:${p2(d.getMinutes())}`;
  const y = new Date(now);
  y.setDate(y.getDate() - 1);
  if (sameDay(d, y)) return `Yesterday ${p2(d.getHours())}:${p2(d.getMinutes())}`;
  return shortDate(d, now);
}

/** "Now" for the last two minutes, "Yesterday" for one day, else ago(). */
export function lastActive(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const s = (now.getTime() - d.getTime()) / 1000;
  if (s < 120) return 'Now';
  const y = new Date(now);
  y.setDate(y.getDate() - 1);
  if (s >= 86400 && sameDay(d, y)) return 'Yesterday';
  return ago(d, now.getTime());
}

/** File times: "Today 05:22", "Yesterday 21:40", "3 days ago", else "12 Nov". */
export function fileTime(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const day = dayOrDate(d, now);
  if (day.startsWith('Today') || day.startsWith('Yesterday')) return day;
  const start = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((start(now) - start(d)) / 86400000);
  if (days >= 2 && days < 7) return `${days} days ago`;
  return shortDate(d, now);
}

/** File sizes as board 08 writes them: one decimal under 100 ("1.2 KB", "14.2 MB"), whole above ("211 MB"). */
export function fileSize(n: number | undefined | null): string {
  if (n == null || !isFinite(n) || n < 0) return '—';
  if (n < 1024) return `${Math.round(n)} B`;
  let v = n;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  if (Number(v.toFixed(1)) >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v < 100 ? v.toFixed(1) : Math.round(v)} ${UNITS[i]}`;
}
