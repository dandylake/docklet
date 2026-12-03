import { describe, it, expect } from 'vitest';
import { LogBuffer, logTime } from './LogsTab';

const lines = (n: number, from = 0) => Array.from({ length: n }, (_, i) => ({ s: 'out' as const, t: '', x: String(from + i) }));

describe('LogBuffer', () => {
  it('fills blocks of 200 and gives only the last block a new identity', () => {
    const b = new LogBuffer();
    b.push(lines(450));
    expect(b.blocks.map((x) => x.length)).toEqual([200, 200, 50]);
    const [first, , last] = b.blocks;
    b.push(lines(10, 450));
    expect(b.blocks[0]).toBe(first);
    expect(b.blocks[2]).not.toBe(last);
    expect(b.blocks[2].length).toBe(60);
    expect(b.count).toBe(460);
  });

  it('keeps at most 10,000 lines, dropping the oldest blocks', () => {
    const b = new LogBuffer();
    for (let i = 0; i < 60; i++) b.push(lines(200, i * 200));
    expect(b.count).toBeLessThanOrEqual(10000);
    expect(b.blocks[b.blocks.length - 1].at(-1)!.x).toBe(String(60 * 200 - 1));
    expect(b.blocks[0][0].x).toBe(String(60 * 200 - b.count));
  });
});

describe('logTime', () => {
  it('formats to milliseconds in local time', () => {
    const t = new Date(2026, 11, 3, 10, 1, 12, 44).toISOString();
    expect(logTime(t)).toBe('2026-12-03 10:01:12.044');
  });
});
