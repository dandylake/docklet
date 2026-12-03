import { describe, expect, it } from 'vitest';
import { ago, bytes } from './format';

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
