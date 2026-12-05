import { describe, expect, it } from 'vitest';
import { type Line, lineView, mergeLines, runCommandFor, took, yamlParts } from './run';

const l = (n: number, t = `line ${n}`, s: Line['s'] = 'out'): Line => ({ n, s, t });

describe('mergeLines', () => {
  it('keeps lines in order without duplicates', () => {
    const have = [l(0), l(1), l(3)];
    expect(mergeLines(have, [l(2), l(3), l(4)]).map((x) => x.n)).toEqual([0, 1, 2, 3, 4]);
  });
  it('returns the same array when nothing is added', () => {
    const have = [l(0)];
    expect(mergeLines(have, [])).toBe(have);
  });
  it('takes the fetched lines when events arrived first', () => {
    expect(mergeLines([l(5), l(6)], [l(0), l(1), l(5)]).map((x) => x.n)).toEqual([0, 1, 5, 6]);
  });
});

describe('runCommandFor', () => {
  it.each([
    ['jellyfin/jellyfin:10.10', 'docker run -d --name jellyfin jellyfin/jellyfin:10.10'],
    ['nginx:alpine', 'docker run -d --name nginx nginx:alpine'],
    ['ghcr.io/home-assistant/home-assistant:stable', 'docker run -d --name home-assistant ghcr.io/home-assistant/home-assistant:stable'],
    ['registry:5000/team/app:1', 'docker run -d --name app registry:5000/team/app:1'],
    ['app@sha256:abc', 'docker run -d --name app app@sha256:abc'],
    ['_x:1', 'docker run -d --name x _x:1'],
    ['sha256:0123456789abcdef0123', 'docker run -d 0123456789ab'],
  ])('%s', (image, want) => expect(runCommandFor(image)).toBe(want));
});

describe('yamlParts', () => {
  it.each([
    ['services:', { indent: '', key: 'services:', rest: '' }],
    ['    image: jellyfin/jellyfin:10.10', { indent: '    ', key: 'image:', rest: ' jellyfin/jellyfin:10.10' }],
    ['      - "8096:8096"', { indent: '      - ', key: '', rest: '"8096:8096"' }],
    ['      - jellyfin_config:/config', { indent: '      - ', key: '', rest: 'jellyfin_config:/config' }],
    ['      - name: x', { indent: '      - ', key: 'name:', rest: ' x' }],
    ['  # a comment: here', { indent: '', key: '', rest: '  # a comment: here' }],
    ['', { indent: '', key: '', rest: '' }],
  ])('%j', (line, want) => expect(yamlParts(line)).toEqual(want));
});

describe('lineView', () => {
  it('colours the command, the new container and finished steps', () => {
    expect(lineView(l(0, '$ docker run -d nginx', 'cmd'), 'run')).toEqual({ text: '$ docker run -d nginx', tone: 'blue' });
    expect(lineView(l(1, 'c41d8e0f2a77b9e3'.padEnd(64, '0')), 'run')).toEqual({ text: 'c41d8e0f2a77b9e3… started', tone: 'green' });
    expect(lineView(l(2, ' Container media-jellyfin-1 Started'), 'compose').tone).toBe('green');
    expect(lineView(l(3, ' Container media-jellyfin-1 Starting'), 'compose').tone).toBeUndefined();
    expect(lineView(l(4, 'Pull complete', 'err'), 'run').tone).toBeUndefined();
  });
});

describe('took', () => {
  it.each([
    [400, '0 s'],
    [41_000, '41 s'],
    [125_000, '2 min 5 s'],
    [120_000, '2 min'],
  ])('%d ms', (ms, want) => expect(took(ms)).toBe(want));
});
