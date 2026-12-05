// Number, size and time formatting used across pages.
import { browserZone, settings, zone } from './settings';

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

// Every time is shown in Docklet's time zone and time format (Settings · General),
// so "Today" and "Yesterday" fall on the same day boundaries in every browser.

interface Parts {
  y: number;
  mo: number; // 0-11
  d: number;
  h: number; // 0-23
  mi: number;
  s: number;
  ms: number;
}

const formatters = new Map<string, Intl.DateTimeFormat>();

function partsIn(d: Date, tz: string): Parts {
  let f = formatters.get(tz);
  if (!f) {
    try {
      f = new Intl.DateTimeFormat('en-US', { timeZone: tz, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' });
    } catch {
      return partsIn(d, browserZone()); // a zone this browser doesn't know
    }
    formatters.set(tz, f);
  }
  const o: Record<string, string> = {};
  for (const p of f.formatToParts(d)) o[p.type] = p.value;
  return { y: +o.year, mo: +o.month - 1, d: +o.day, h: +o.hour % 24, mi: +o.minute, s: +o.second, ms: d.getMilliseconds() };
}

/** A time's calendar parts in Docklet's zone. */
export function parts(t: string | number | Date): Parts {
  return partsIn(new Date(t), zone());
}

/** Days since 1970 of a calendar date, for comparing days. */
const dayNo = (p: Parts) => Math.round(Date.UTC(p.y, p.mo, p.d) / 86400000);

const p2 = (n: number) => String(n).padStart(2, '0');

/** "14:05" or "2:05 PM"; with seconds "14:05:09" or "2:05:09 PM". */
function hm(p: Parts, seconds = false) {
  const sec = seconds ? ':' + p2(p.s) : '';
  if (settings.value.timeFormat === '12h') return `${p.h % 12 || 12}:${p2(p.mi)}${sec} ${p.h < 12 ? 'AM' : 'PM'}`;
  return `${p2(p.h)}:${p2(p.mi)}${sec}`;
}

function validDate(t: string | number | Date | undefined): Date | null {
  if (!t) return null;
  const d = new Date(t);
  return isNaN(d.getTime()) || d.getUTCFullYear() < 1971 ? null : d;
}

/** 14:05, or 2:05 PM. */
export function time(t: string | number | Date | undefined, seconds = false): string {
  const d = validDate(t);
  return d ? hm(parts(d), seconds) : '—';
}

/** 3 Dec 2026 */
export function date(t: string | number | Date | undefined): string {
  const d = validDate(t);
  if (!d) return '—';
  const p = parts(d);
  return `${p.d} ${MONTHS[p.mo]} ${p.y}`;
}

/** 3 Dec 2026, 14:05 */
export function dateTime(t: string | number | Date | undefined): string {
  const d = validDate(t);
  return d ? `${date(d)}, ${hm(parts(d))}` : '—';
}

/** "3 Dec 2026, 14:05:09 (Europe/Warsaw)", for tooltips. */
export function fullTime(t: string | number | Date | undefined): string {
  const d = validDate(t);
  return d ? `${date(d)}, ${hm(parts(d), true)} (${zone()})` : '';
}

/** "2 Jan", for dates close enough that the year is obvious. */
export function dayMonth(t: string | number | Date | undefined): string {
  const d = validDate(t);
  if (!d) return '—';
  const p = parts(d);
  return `${p.d} ${MONTHS[p.mo]}`;
}

/** 21 Nov this year, 21 Nov 2025 otherwise. */
export function shortDate(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const p = parts(d);
  return `${p.d} ${MONTHS[p.mo]}` + (p.y !== parts(now).y ? ` ${p.y}` : '');
}

/** 14:05:09 */
export function clock(t: string | number | Date): string {
  return time(t, true);
}

/** 2026-12-03 10:01 ('min'), 10:01:12 ('sec') or 10:01:12.044 ('ms'), as log lines and Details show it. */
export function stamp(t: string | number | Date, to: 'min' | 'sec' | 'ms' = 'ms'): string {
  const d = validDate(t);
  if (!d) return '';
  const p = parts(d);
  const [clockPart, ampm] = hm(p, to !== 'min').split(' ');
  const ms = to === 'ms' ? '.' + String(p.ms).padStart(3, '0') : '';
  return `${p.y}-${p2(p.mo + 1)}-${p2(p.d)} ${clockPart}${ms}${ampm ? ' ' + ampm : ''}`;
}

/** 0 today, 1 yesterday, and so on, in Docklet's zone. */
export function daysAgo(t: string | number | Date, now: string | number | Date = new Date()): number {
  return dayNo(parts(now)) - dayNo(parts(t));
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

/** "Today 05:02", "Yesterday 21:15", else "1 Dec". */
export function dayOrDate(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const days = daysAgo(d, now);
  if (days === 0) return `Today ${time(d)}`;
  if (days === 1) return `Yesterday ${time(d)}`;
  return shortDate(d, now);
}

/** "Now" for the last two minutes, "Yesterday" for one day, else ago(). */
export function lastActive(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const s = (now.getTime() - d.getTime()) / 1000;
  if (s < 120) return 'Now';
  if (s >= 86400 && daysAgo(d, now) === 1) return 'Yesterday';
  return ago(d, now.getTime());
}

/** File times: "Today 05:22", "Yesterday 21:40", "3 days ago", else "12 Nov". */
export function fileTime(t: string | number | Date | undefined, now = new Date()): string {
  const d = validDate(t);
  if (!d) return '—';
  const days = daysAgo(d, now);
  if (days === 0 || days === 1) return dayOrDate(d, now);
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
