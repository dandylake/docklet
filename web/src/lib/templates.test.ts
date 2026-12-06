import { describe, expect, it } from 'vitest';
import { fillIns, generateSecret, labelFor, varParts } from './templates';

describe('templates', () => {
  it('reads fill-ins as the panel does', () => {
    const yaml = 'a: ${A:-1}\nb: "${B}:${A:-2}"\n# ${C}\nd: $${D} ${E-} ${F:?say}\n';
    expect(fillIns(yaml).map((v) => [v.name, v.default, v.hasDefault])).toEqual([
      ['A', '1', true],
      ['B', undefined, false],
      ['E', '', true],
      ['F', undefined, false],
    ]);
  });

  it('splits a line for colouring', () => {
    expect(varParts('- "${PORT:-80}:80" # ${X}')).toEqual([{ t: '- "' }, { t: '${PORT:-80}', v: { name: 'PORT', label: 'Port', default: '80', hasDefault: true } }, { t: ':80" # ${X}' }]);
  });

  it('labels names', () => {
    expect(labelFor('MEDIA_DIR')).toBe('Media dir');
    expect(labelFor('SEERR_API_KEY')).toBe('Seerr API key');
    expect(labelFor('TZ')).toBe('Time zone');
  });

  it('generates values safe anywhere in YAML', () => {
    const a = generateSecret();
    expect(a).toMatch(/^[A-Za-z0-9]{24}$/);
    expect(generateSecret()).not.toBe(a);
  });
});
