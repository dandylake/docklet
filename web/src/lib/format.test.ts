import { afterEach, describe, expect, it } from 'vitest';
import { ago, bytes, clock, date, dateTime, dayOrDate, daysAgo, fileTime, fullTime, stamp, time } from './format';
import { DEFAULTS, settings } from './settings';

describe('ago', () => {
  const now = Date.UTC(2026, 11, 3);
  const before = (s: number) => now - s * 1000;
  it('reads like the boards', () => {
    expect(ago(before(10), now)).toBe('just now');
    expect(ago(before(3600), now)).toBe('1 hour ago');
    expect(ago(before(5 * 86400), now)).toBe('5 days ago');
    expect(ago(before(21 * 86400), now)).toBe('3 weeks ago');
    expect(ago(before(40 * 86400), now)).toBe('1 month ago');
    expect(ago(undefined, now)).toBe('—');
  });
});

describe('bytes', () => {
  it('uses whole MB and decimal GB', () => {
    expect(bytes(488 * 1024 * 1024)).toBe('488 MB');
    expect(bytes(1.9 * 1024 ** 3, 2)).toBe('1.90 GB');
    expect(bytes(1023.9 * 1024 * 1024)).toBe('1.0 GB');
  });
});

describe('dates', () => {
  it('writes short month names', async () => {
    const { date, shortDate } = await import('./format');
    const now = new Date(2026, 11, 3);
    expect(shortDate(new Date(2026, 8, 14), now)).toBe('14 Sep');
    expect(shortDate(new Date(2025, 10, 21), now)).toBe('21 Nov 2025');
    expect(date(new Date(2026, 10, 21))).toBe('21 Nov 2026');
    expect(date('0001-01-01T00:00:00Z')).toBe('—');
  });
});

describe('dateTime', () => {
  it('pads the time', async () => {
    const { dateTime } = await import('./format');
    expect(dateTime(new Date(2026, 8, 3, 9, 5))).toBe('3 Sep 2026, 09:05');
  });
});

describe('session times', () => {
  it('reads like the Security board', async () => {
    const { dayOrDate, lastActive } = await import('./format');
    const now = new Date(2026, 11, 3, 9, 0);
    expect(dayOrDate(new Date(2026, 11, 3, 5, 2), now)).toBe('Today 05:02');
    expect(dayOrDate(new Date(2026, 11, 2, 21, 15), now)).toBe('Yesterday 21:15');
    expect(dayOrDate(new Date(2026, 11, 1, 8, 0), now)).toBe('1 Dec');
    expect(lastActive(new Date(2026, 11, 3, 8, 59), now)).toBe('Now');
    expect(lastActive(new Date(2026, 11, 3, 7, 0), now)).toBe('2 hours ago');
    expect(lastActive(new Date(2026, 11, 2, 8, 0), now)).toBe('Yesterday');
    expect(lastActive(new Date(2026, 10, 28, 8, 0), now)).toBe('5 days ago');
  });
});

describe("Docklet's time zone and format", () => {
  // 23:30 in Toronto on 2 Dec is 13:30 on 3 Dec in Tokyo.
  const t = '2026-12-03T04:30:15.250Z';
  const now = new Date('2026-12-03T05:00:00Z'); // 00:00 in Toronto, 14:00 in Tokyo
  const use = (timeZone: string, timeFormat: '24h' | '12h') => (settings.value = { ...DEFAULTS, timeZone, timeFormat });
  afterEach(() => (settings.value = DEFAULTS));

  it('formats in the chosen zone, 24-hour', () => {
    use('America/Toronto', '24h');
    expect(time(t)).toBe('23:30');
    expect(clock(t)).toBe('23:30:15');
    expect(date(t)).toBe('2 Dec 2026');
    expect(dateTime(t)).toBe('2 Dec 2026, 23:30');
    expect(stamp(t)).toBe('2026-12-02 23:30:15.250');
    expect(dayOrDate(t, now)).toBe('Yesterday 23:30');
    expect(fileTime(t, now)).toBe('Yesterday 23:30');
    expect(fullTime(t)).toBe('2 Dec 2026, 23:30:15 (America/Toronto)');

    use('Asia/Tokyo', '24h');
    expect(time(t)).toBe('13:30');
    expect(date(t)).toBe('3 Dec 2026');
    expect(dayOrDate(t, now)).toBe('Today 13:30');
    expect(stamp(t, 'min')).toBe('2026-12-03 13:30');
  });

  it('formats in the chosen zone, 12-hour', () => {
    use('America/Toronto', '12h');
    expect(time(t)).toBe('11:30 PM');
    expect(clock(t)).toBe('11:30:15 PM');
    expect(stamp(t)).toBe('2026-12-02 11:30:15.250 PM');
    expect(dayOrDate(t, now)).toBe('Yesterday 11:30 PM');

    use('Asia/Tokyo', '12h');
    expect(time(t)).toBe('1:30 PM');
    expect(time('2026-12-02T15:05:00Z')).toBe('12:05 AM'); // just past midnight
    expect(time('2026-12-03T03:05:00Z')).toBe('12:05 PM');
    expect(dayOrDate(t, now)).toBe('Today 1:30 PM');
  });

  it('counts days across midnight in the chosen zone', () => {
    use('Asia/Tokyo', '24h');
    const late = '2026-12-02T14:59:00Z'; // 23:59 on 2 Dec in Tokyo
    const early = '2026-12-02T15:01:00Z'; // 00:01 on 3 Dec
    expect(daysAgo(late, early)).toBe(1);
    expect(dayOrDate(late, new Date(early))).toBe('Yesterday 23:59');
    use('America/Toronto', '24h');
    expect(daysAgo(late, early)).toBe(0);
    expect(fileTime('2026-11-30T12:00:00Z', now)).toBe('3 days ago');
  });

  it("falls back to the browser's zone for an unknown zone", () => {
    use('Mars/Olympus', '24h');
    expect(time(t)).toMatch(/^\d\d:\d\d$/);
  });
});
