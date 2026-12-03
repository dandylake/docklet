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
