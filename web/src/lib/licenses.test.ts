// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { COMPONENTS } from './licenses';

const web = decodeURIComponent(new URL('../../', import.meta.url).pathname);
const named = (key: 'npm' | 'go') => new Set(COMPONENTS.flatMap((c) => c[key] ?? []));

/** Every package that ships with the UI: package.json's dependencies and theirs. */
function shipped(): string[] {
  const seen = new Set<string>();
  const walk = (name: string) => {
    if (seen.has(name)) return;
    seen.add(name);
    let pkg: { dependencies?: Record<string, string> };
    try {
      pkg = JSON.parse(readFileSync(join(web, 'node_modules', name, 'package.json'), 'utf8'));
    } catch {
      return;
    }
    Object.keys(pkg.dependencies ?? {}).forEach(walk);
  };
  Object.keys(JSON.parse(readFileSync(join(web, 'package.json'), 'utf8')).dependencies).forEach(walk);
  return [...seen];
}

describe('licenses', () => {
  it('names every npm package that ships', () => {
    expect(shipped().filter((p) => !named('npm').has(p))).toEqual([]);
  });

  it('names every Go module', () => {
    const mod = readFileSync(join(web, '..', 'go.mod'), 'utf8');
    const block = mod.match(/require \(([\s\S]*?)\)/)?.[1] ?? '';
    const single = [...mod.matchAll(/^require (\S+) /gm)].map((m) => m[1]);
    const modules = [...block.split('\n').map((l: string) => l.trim().split(/\s+/)[0]).filter(Boolean), ...single];
    expect(modules.length).toBeGreaterThan(0);
    expect(modules.filter((m) => !named('go').has(m))).toEqual([]);
  });
});
