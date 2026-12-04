import { describe, expect, it } from 'vitest';
import { detectLang, isComposeFile, lineChanges, lines } from './editor';

describe('detectLang', () => {
  it('goes by name, then a #! line, then a look at .conf files', () => {
    expect(detectLang('compose.yaml')).toBe('yaml');
    expect(detectLang('Dockerfile')).toBe('dockerfile');
    expect(detectLang('Dockerfile.dev')).toBe('dockerfile');
    expect(detectLang('.env')).toBe('shell');
    expect(detectLang('.env.local')).toBe('shell');
    expect(detectLang('settings.JSON')).toBe('json');
    expect(detectLang('nginx.conf')).toBe('nginx');
    expect(detectLang('site.conf', '# cache\nserver {\n  listen 80;\n}')).toBe('nginx');
    expect(detectLang('redis.conf', 'maxmemory 2gb\n')).toBe('ini');
    expect(detectLang('backup', '#!/usr/bin/env bash\necho hi')).toBe('shell');
    expect(detectLang('run', '#!/usr/bin/python3\n')).toBe('python');
    expect(detectLang('README')).toBe('plaintext');
    expect(detectLang('archive.tar.gz')).toBe('plaintext');
  });

  it('knows compose files', () => {
    expect(isComposeFile('compose.yaml')).toBe(true);
    expect(isComposeFile('docker-compose.yml')).toBe(true);
    expect(isComposeFile('compose.override.yaml')).toBe(true);
    expect(isComposeFile('config.yaml')).toBe(false);
  });
});

describe('lineChanges', () => {
  const ch = (a: string, b: string) => lineChanges(lines(a), lines(b)).map((c) => `${c.kind} ${c.start}-${c.end}`);

  it('finds nothing in the same text', () => {
    expect(ch('a\nb\nc', 'a\nb\nc')).toEqual([]);
  });

  it('marks modified, added and deleted lines', () => {
    expect(ch('a\nb\nc\nd', 'a\nB\nc\nd')).toEqual(['modified 2-2']);
    expect(ch('a\nb\nc', 'a\nb\nx\ny\nc')).toEqual(['added 3-4']);
    expect(ch('a\nb\nc\nd', 'a\nd')).toEqual(['deleted 2-2']);
    // Several places at once, both ends included.
    expect(ch('one\ntwo\nthree\nfour\nfive\nsix', 'ONE\ntwo\nthree\nnew\nfour\nfive')).toEqual(['modified 1-1', 'added 4-4', 'deleted 6-6']);
  });

  it('matches the board: two lines changed in a compose file', () => {
    const saved = ['services:', '  jellyfin:', '    restart: unless-stopped', '    ports:'].join('\n');
    const now = ['services:', '  jellyfin:', '    restart: unless-stopped', '    mem_limit: 2g', '    cpus: "2.0"', '    ports:'].join('\n');
    expect(ch(saved, now)).toEqual(['added 4-5']);
  });

  it('marks deleting everything at the top', () => {
    expect(ch('a\nb\nc', 'c')).toEqual(['deleted 1-1']);
    expect(ch('a', '')).toEqual(['modified 1-1']);
  });

  it('gives up line by line on very different texts', () => {
    const a = Array.from({ length: 1000 }, (_, i) => 'a' + i).join('\n');
    const b = Array.from({ length: 1000 }, (_, i) => 'b' + i).join('\n');
    expect(ch(a, b)).toEqual(['modified 1-1000']);
  });
});
