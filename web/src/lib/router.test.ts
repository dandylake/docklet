import { describe, it, expect } from 'vitest';
import { match } from './router';
import { safeNext } from '../app';

describe('match', () => {
  it('matches params and optional params', () => {
    expect(match('/containers', '/containers')).toEqual({});
    expect(match('/containers', '/containers/abc')).toBeNull();
    expect(match('/containers/:id/:tab?', '/containers/abc')).toEqual({ id: 'abc' });
    expect(match('/containers/:id/:tab?', '/containers/a%20b/logs')).toEqual({ id: 'a b', tab: 'logs' });
    expect(match('/containers/:id/:tab?', '/containers/abc/logs/x')).toBeNull();
    expect(match('/images', '/volumes')).toBeNull();
  });
});

describe('safeNext', () => {
  it('follows only same-site paths', () => {
    expect(safeNext('/images?x=1')).toBe('/images?x=1');
    expect(safeNext(null)).toBe('/containers');
    expect(safeNext('https://evil.example')).toBe('/containers');
    expect(safeNext('//evil.example')).toBe('/containers');
    expect(safeNext('/\\evil.example')).toBe('/containers');
    expect(safeNext('/api/logout')).toBe('/containers');
  });
});
