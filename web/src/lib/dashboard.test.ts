import { describe, expect, it } from 'vitest';
import { axisBytes, breakdown, chartView, counts, diskTone, niceTop, reclaimTotal, sinceShort, someNames, topConsumers, volumeSummary, type DiskUsage, type Series } from './dashboard';
import type { Container } from './containers';

const GB = 1024 ** 3;
const MB = 1024 ** 2;

describe('axes', () => {
  it('picks four round steps', () => {
    expect(niceTop(15.6 * GB, GB)).toBe(16 * GB); // the board's 16G 12G 8G 4G
    expect(niceTop(25.5 * 1024, 4096)).toBe(40 * 1024);
    expect(niceTop(31 * MB, 4096)).toBe(40 * MB);
    expect(niceTop(0, 4096)).toBe(4096);
    expect(niceTop(3 * GB, GB)).toBe(4 * GB);
  });
  it('labels short', () => {
    expect([16, 12, 8, 4, 0].map((g) => axisBytes(g * GB))).toEqual(['16G', '12G', '8G', '4G', '0']);
    expect(axisBytes(2.5 * 1024)).toBe('2.5K');
    expect(axisBytes(30 * MB)).toBe('30M');
  });
});

const series = (points: [number, number, number, number, number][], net = true): Series => ({
  range: '1h',
  step: 5,
  since: 0,
  now: { t: 1, cpu: 23.4, ncpu: 8, mem: 6.1 * GB, memTotal: 15.5 * GB, netIn: 10 * MB, netOut: 2.8 * MB, net, disk: { free: 84 * GB, total: 250 * GB } },
  points,
  netHint: 'Mount the host /proc',
});

describe('chartView', () => {
  const s = series([
    [1, 10, 5 * GB, MB, MB],
    [2, 30, 7 * GB, 3 * MB, MB],
  ]);
  it('describes CPU as the board does', () => {
    const v = chartView(s, 'cpu');
    expect([v.now, v.caption, v.stats]).toEqual(['23.4%', 'of 8 cores', 'avg 20.0% · peak 30.0%']);
    expect(v.axis).toEqual(['100%', '75%', '50%', '25%', '0%']);
  });
  it('describes memory against the total', () => {
    const v = chartView(s, 'memory');
    expect([v.now, v.caption, v.stats]).toEqual(['6.1 GB', 'of 15.5 GB', 'avg 6.0 GB · peak 7.0 GB']);
    expect(v.axis).toEqual(['16G', '12G', '8G', '4G', '0']);
  });
  it('adds network in and out', () => {
    const v = chartView(s, 'network');
    expect([v.now, v.caption]).toEqual(['12.8 MB/s', 'in + out']);
    expect(v.values.map((x) => x.v)).toEqual([2 * MB, 4 * MB]);
  });
  it('says why network is missing', () => {
    const v = chartView(series([[1, 1, 1, 0, 0]], false), 'network');
    expect(v.now).toBe('—');
    expect(v.values).toEqual([]);
    expect(v.missing).toBe('Mount the host /proc');
  });
});

const ctr = (name: string, kind: Container['kind'], attention = false, memLimit = 0) => ({ id: name, name, kind, attention, memLimit }) as Container;

describe('host strip', () => {
  it('counts unhealthy as running and clean exits as stopped', () => {
    const list = [ctr('a', 'running'), ctr('b', 'unhealthy', true), ctr('c', 'crashloop', true), ctr('d', 'oom', true), ctr('e', 'exited'), ctr('f', 'created'), ctr('g', 'paused')];
    expect(counts(list)).toEqual({ running: 3, total: 7, attention: 3, stopped: 2 });
    // The mobile Home's bar: every container once.
    expect(breakdown(list)).toEqual({ healthy: 2, unhealthy: 1, down: 2, stopped: 2 });
  });
  it('colours disk free', () => {
    expect(diskTone(84, 250)).toBeUndefined();
    expect(diskTone(30, 250)).toBe('amber');
    expect(diskTone(10, 250)).toBe('red');
  });
});

describe('topConsumers', () => {
  const list = [ctr('nextcloud', 'running', false, 1.5 * GB), ctr('postgres', 'running'), ctr('redis', 'running', false, 64 * MB), ctr('stopped', 'exited')];
  const stats = { nextcloud: { cpu: 1.5, mem: 1.23 * GB, memLimit: 1.5 * GB }, postgres: { cpu: 0.3, mem: 412 * MB, memLimit: 16 * GB }, redis: { cpu: 0.1, mem: 9 * MB, memLimit: 64 * MB } };
  it('sorts by memory with limits and the 80% warning', () => {
    const rows = topConsumers(list, stats, 'memory');
    expect(rows.map((r) => [r.name, r.memText, r.near])).toEqual([
      ['nextcloud', '1.2 / 1.5 GB', true],
      ['postgres', '412 MB', false],
      ['redis', '9 MB / 64 MB', false],
    ]);
    expect(rows[0].share).toBe(1);
  });
  it('sorts by CPU and keeps eight', () => {
    expect(topConsumers(list, stats, 'cpu').map((r) => r.name)).toEqual(['nextcloud', 'postgres', 'redis']);
    expect(topConsumers(list, stats, 'cpu', 2)).toHaveLength(2);
  });
});

describe('words', () => {
  it('says how long', () => {
    const now = 10_000_000_000;
    expect(sinceShort(now - 30_000, now)).toBe('< 1 min');
    expect(sinceShort(now - 10 * 60_000, now)).toBe('10 min');
    expect(sinceShort(now - 3 * 3600_000, now)).toBe('3 h');
    expect(sinceShort(now - 72 * 3600_000, now)).toBe('3 d');
    expect(sinceShort(undefined, now)).toBe('—');
  });
  it('lists a few names', () => {
    expect(someNames(['a'])).toBe('a');
    expect(someNames(['a', 'b', 'c'])).toBe('a, b and c');
    expect(someNames(['a', 'b', 'c', 'd', 'e'])).toBe('a, b and 3 more');
  });
  it('summarises unused volumes like the board', () => {
    expect(volumeSummary([{ id: 'old_cache', name: 'old_cache', size: 640 * MB }, { id: 'x', name: 'x'.repeat(64), size: 12 * MB, anonymous: true }])).toBe(
      'old_cache (640 MB) and 1 anonymous volume (12 MB)',
    );
  });
  it('totals reclaimable space without volumes', () => {
    const g = (size: number) => ({ count: 1, size, items: [] });
    const u = { at: 1, images: g(GB), dangling: g(0), tagged: g(0), buildCache: g(2 * GB), stopped: g(12 * MB), networks: g(0), volumes: g(640 * MB) } as DiskUsage;
    expect(reclaimTotal(u)).toBe(3 * GB + 12 * MB);
  });
});
