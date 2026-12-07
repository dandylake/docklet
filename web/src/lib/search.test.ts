import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Container } from './containers';
import type { ImageSummary } from './images';
import type { Volume } from './volumes';
import { hosts } from './hosts';
import { createGlobalSearch, hitHref, matchDocker } from './search';

const ctr = (name: string, image: string, id: string, project?: string) => ({ name, image, id, project, kind: 'running' }) as Container;
const img = (Id: string, ...RepoTags: string[]): ImageSummary => ({ Id, RepoTags, RepoDigests: null, Created: 0, Size: 0, Containers: 0 });
const vol = (Name: string, project?: string): Volume => ({ Name, Driver: 'local', Mountpoint: '', Scope: 'local', Options: null, Labels: project ? { 'com.docker.compose.project': project } : null });

const lists = {
  containers: [ctr('media-web', 'jellyfin/jellyfin:10.9', 'aa11bb22cc33dd44'), ctr('jellyfin', 'lscr.io/jellyfin', 'ee55ff66'), ctr('db', 'postgres:16', 'c0ffee000000', 'cloud')],
  images: [img('sha256:9f8e7d6c5b4a3210', 'jellyfin/jellyfin:10.9', 'jellyfin/jellyfin:latest'), img('sha256:deadbeef0000'), img('sha256:1234', 'postgres:16')],
  volumes: [vol('jellyfin_config'), vol('pg_data', 'cloud'), vol('cache')],
};
const names = (hits: { label: string }[]) => hits.map((h) => h.label);

describe('matchDocker', () => {
  it('matches containers by name, image, Compose project and short ID, names starting with the query first', () => {
    const m = matchDocker('nas', lists, 'JELLY');
    expect(names(m.containers)).toEqual(['jellyfin', 'media-web']);
    expect(m.containers[0]).toMatchObject({ kind: 'container', host: 'nas', label: 'jellyfin' });
    expect(names(matchDocker('nas', lists, 'cloud').containers)).toEqual(['db']);
    expect(names(matchDocker('nas', lists, 'c0ffee').containers)).toEqual(['db']);
  });

  it('matches each image tag, and images by short ID', () => {
    expect(names(matchDocker('nas', lists, 'jellyfin').images)).toEqual(['jellyfin/jellyfin:10.9', 'jellyfin/jellyfin:latest']);
    expect(names(matchDocker('nas', lists, 'deadbe').images)).toEqual(['<none> deadbeef0000']);
    expect(matchDocker('nas', lists, 'sha256').images).toEqual([]);
  });

  it('matches volumes by name and Compose project', () => {
    expect(names(matchDocker('nas', lists, 'jelly').volumes)).toEqual(['jellyfin_config']);
    expect(names(matchDocker('nas', lists, 'cloud').volumes)).toEqual(['pg_data']);
  });
});

describe('hitHref', () => {
  const base = { host: 'nas', label: '', detail: '' };
  it('opens each kind where it lives, on its host', () => {
    hosts.value = [{ id: 'local' }, { id: 'nas' }] as never;
    expect(hitHref({ ...base, kind: 'container', name: 'jellyfin' })).toBe('/containers/jellyfin?host=nas');
    expect(hitHref({ ...base, kind: 'image', key: 'jellyfin/jellyfin:10.9' })).toBe('/images?inspect=jellyfin%2Fjellyfin%3A10.9&host=nas');
    expect(hitHref({ ...base, kind: 'volume', name: 'pg_data' })).toBe('/volumes?inspect=pg_data&host=nas');
    expect(hitHref({ ...base, kind: 'file', t: 'host:files', path: '/stacks/web', type: 'dir' })).toBe('/files?t=host%3Afiles&path=%2Fstacks%2Fweb&host=nas');
    expect(hitHref({ ...base, kind: 'file', t: 'vol:pg', path: '/conf/pg.conf', type: 'file' })).toBe('/files?t=vol%3Apg&path=%2Fconf&select=pg.conf&host=nas');
    expect(hitHref({ ...base, kind: 'file', t: 'vol:pg', path: '/top.txt', type: 'file' })).toBe('/files?t=vol%3Apg&select=top.txt&host=nas');
  });

  it('leaves the host out with only one', () => {
    hosts.value = [{ id: 'local' }] as never;
    expect(hitHref({ ...base, host: 'local', kind: 'volume', name: 'pg_data' })).toBe('/volumes?inspect=pg_data');
  });
});

describe('createGlobalSearch', () => {
  let finds: { host: string; q: string; signal?: AbortSignal }[];
  let slow: Record<string, number>; // query → ms before /fs/find answers
  const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

  beforeEach(() => {
    vi.useFakeTimers();
    finds = [];
    slow = {};
    hosts.value = [
      { id: 'local', name: 'homelab-01', state: 'local' },
      { id: 'nas', name: 'nas', state: 'online' },
      { id: 'old', name: 'old-pi', state: 'online' },
      { id: 'pi', name: 'pi', state: 'offline' },
    ] as never;
    vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://x');
      const [, , , host, ...rest] = url.pathname.split('/');
      const route = rest.join('/');
      if (route === 'containers') return json(host === 'nas' ? [ctr('jellyfin', 'jellyfin/jellyfin', 'abc')] : lists.containers);
      if (route === 'docker/images/json') return json(lists.images);
      if (route === 'docker/volumes') return json({ Volumes: lists.volumes });
      if (route === 'fs/find') {
        const q = url.searchParams.get('q')!;
        finds.push({ host, q, signal: init?.signal ?? undefined });
        if (host === 'old') return json({ error: 'No such agent endpoint.', code: 'not_found' }, 404);
        await new Promise((r) => setTimeout(r, slow[q] ?? 0));
        if (init?.signal?.aborted) throw new DOMException('aborted', 'AbortError');
        const matches = host === 'nas' ? Array.from({ length: 9 }, (_, i) => ({ t: 'host:media', path: `/${q}${i}.mkv`, type: 'file' })) : [{ t: 'vol:jellyfin_config', path: '/config', type: 'dir' }];
        return json({ matches, stopped: host === 'nas' });
      }
      return json({ error: 'nope' }, 404);
    });
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('waits for two characters', async () => {
    const s = createGlobalSearch();
    s.focus();
    s.query.value = 'j';
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.results.value.tooShort).toBe(true);
    expect(finds).toEqual([]);
    s.dispose();
  });

  it('matches every online host: Docker lists at once, files when typing pauses', async () => {
    const s = createGlobalSearch();
    s.focus();
    await vi.advanceTimersByTimeAsync(0);
    s.query.value = 'jelly';
    await vi.advanceTimersByTimeAsync(0);
    const r0 = s.results.value;
    expect(r0.containers.hits.map((h) => `${h.host} ${h.label}`)).toEqual(['local jellyfin', 'nas jellyfin', 'old jellyfin', 'local media-web', 'old media-web']);
    expect(r0.containers.more).toBe(0);
    expect(r0.hosts).toEqual({ local: 'searching', nas: 'searching', old: 'searching', pi: 'offline' });
    expect(finds).toEqual([]);

    await vi.advanceTimersByTimeAsync(310);
    expect(finds.map((f) => f.host)).toEqual(['local', 'nas', 'old']);
    const r = s.results.value;
    expect(r.hosts).toEqual({ local: 'done', nas: 'stopped', old: 'unsupported', pi: 'offline' });
    expect(r.files.hits).toHaveLength(8);
    expect(r.files.more).toBe(2);
    expect(r.files.hits[0]).toMatchObject({ kind: 'file', host: 'local', t: 'vol:jellyfin_config', path: '/config', type: 'dir', label: 'config' });
    s.dispose();
  });

  it('caps each Docker group at five', async () => {
    const s = createGlobalSearch();
    s.focus();
    s.query.value = 'je';
    await vi.advanceTimersByTimeAsync(0);
    s.query.value = 'a'; // too short again: nothing shown
    expect(s.results.value.containers.hits).toEqual([]);
    s.query.value = 'jellyfin';
    await vi.advanceTimersByTimeAsync(0);
    const imgs = s.results.value.images;
    expect(imgs.hits).toHaveLength(5);
    expect(imgs.more).toBe(1); // 2 tags × 3 hosts
    s.dispose();
  });

  it('settles a host that goes offline before its files are asked for', async () => {
    const s = createGlobalSearch();
    s.query.value = 'jelly';
    hosts.value = hosts.value!.map((h) => (h.id === 'nas' ? { ...h, state: 'offline' } : h));
    await vi.advanceTimersByTimeAsync(310);
    expect(s.results.value.hosts.nas).toBe('offline');
    expect(finds.map((f) => f.host)).not.toContain('nas');
    s.dispose();
  });

  it('drops the Docker hits of a host that went offline', async () => {
    const s = createGlobalSearch();
    s.focus();
    await vi.advanceTimersByTimeAsync(0);
    hosts.value = hosts.value!.map((h) => (h.id === 'nas' ? { ...h, state: 'offline' } : h));
    s.query.value = 'jelly';
    expect(s.results.value.containers.hits.map((h) => h.host)).not.toContain('nas');
    s.dispose();
  });

  it('cancels a search when the query changes', async () => {
    slow.jel = 5000;
    const s = createGlobalSearch();
    s.focus();
    s.query.value = 'jel';
    await vi.advanceTimersByTimeAsync(300);
    const first = finds.filter((f) => f.q === 'jel');
    expect(first).toHaveLength(3);
    s.query.value = 'jelly';
    await vi.advanceTimersByTimeAsync(300);
    expect(first.every((f) => f.signal?.aborted)).toBe(true);
    await vi.advanceTimersByTimeAsync(6000);
    expect(s.results.value.files.hits.every((h) => h.kind === 'file' && !h.path.startsWith('/jel0'))).toBe(true);
    expect(s.results.value.q).toBe('jelly');
    s.dispose();
  });
});
