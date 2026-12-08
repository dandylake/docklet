import { describe, expect, it } from 'vitest';
import { commentPrefix, detectIndent, findAll, findRegExp, lineAt, lineStarts, lineTokens, replaceAll, replacement } from './phoneText';

const show = (line: string, lang = 'yaml') => lineTokens(line, lang).map((t) => (t.cls ? `${t.cls}[${t.text}]` : t.text)).join('');

describe('the phone editor colouring', () => {
  it('colours YAML keys, quoted strings, numbers and comments, keeping every character', () => {
    expect(show('    mem_limit: 256m')).toBe('    k[mem_limit:] n[256m]');
    expect(show('      CONCURRENCY: "4"')).toBe('      k[CONCURRENCY:] s["4"]');
    expect(show('      - "8081:8080"   # the public side')).toBe('      p[- ]s["8081:8080"]   c[# the public side]');
    expect(show('    image: acme/worker:2.3')).toBe('    k[image:] acme/worker:2.3');
    expect(show('    external: true')).toBe('    k[external:] n[true]');
    expect(show('  # off for now')).toBe('c[  # off for now]');
    expect(show('      - "a # not a comment"')).toBe('      p[- ]s["a # not a comment"]');
    for (const l of ['services:', '      - /srv/media/uploads:/data', '  x: "unclosed # q', '']) expect(lineTokens(l, 'yaml').map((t) => t.text).join('')).toBe(l);
  });

  it('marks whole-line comments in other languages and picks their comment prefix', () => {
    expect(show('# set -e', 'shell')).toBe('c[# set -e]');
    expect(show('// todo', 'go')).toBe('c[// todo]');
    expect(show('x = 1', 'python')).toBe('x = 1');
    expect([commentPrefix('yaml'), commentPrefix('typescript'), commentPrefix('sql'), commentPrefix('ini')]).toEqual(['# ', '// ', '-- ', '; ']);
  });
});

describe('find and replace', () => {
  const text = 'REDIS_URL: redis://redis:6379/0\nQUEUE: jobs';
  it('finds plain text, ignoring case unless asked, and whole words', () => {
    const all = findRegExp({ query: 'redis', matchCase: false, word: false, regex: false }) as RegExp;
    expect(findAll(text, all)).toEqual([[0, 5], [11, 16], [19, 24]]);
    const cased = findRegExp({ query: 'redis', matchCase: true, word: false, regex: false }) as RegExp;
    expect(findAll(text, cased)).toHaveLength(2);
    const word = findRegExp({ query: 'redis', matchCase: false, word: true, regex: false }) as RegExp;
    expect(findAll(text, word)).toEqual([[11, 16], [19, 24]]);
    expect(findAll('a.b axb', findRegExp({ query: 'a.b', matchCase: false, word: false, regex: false }) as RegExp)).toEqual([[0, 3]]);
  });

  it('takes regular expressions with groups, and says when one is broken', () => {
    const re = findRegExp({ query: '(\\d+)/0', matchCase: false, word: false, regex: true }) as RegExp;
    const m = findAll(text, re);
    expect(m).toEqual([[25, 31]]);
    expect(replacement(text, m[0], re, '$1/1', true)).toBe('6379/1');
    expect(typeof findRegExp({ query: '(', matchCase: false, word: false, regex: true })).toBe('string');
  });

  it('replaces every match, with $ taken literally outside regular expressions', () => {
    const re = findRegExp({ query: 'redis', matchCase: true, word: false, regex: false }) as RegExp;
    expect(replaceAll(text, re, '$x', false)).toEqual({ text: 'REDIS_URL: $x://$x:6379/0\nQUEUE: jobs', count: 2 });
  });
});

describe('lines and indentation', () => {
  it('finds the line an offset is on', () => {
    const s = lineStarts('ab\ncd\n\nef');
    expect(s).toEqual([0, 3, 6, 7]);
    expect([0, 2, 3, 6, 8].map((o) => lineAt(s, o))).toEqual([0, 0, 1, 2, 3]);
  });

  it('reads the indent from the file', () => {
    expect(detectIndent('a:\n  b:\n    c: 1').label).toBe('Spaces: 2');
    expect(detectIndent('def f():\n    pass').label).toBe('Spaces: 4');
    expect(detectIndent('x:\n\ty').label).toBe('Tabs');
    expect(detectIndent('# Media\nHello')).toEqual({ label: '', unit: '  ' });
  });
});
