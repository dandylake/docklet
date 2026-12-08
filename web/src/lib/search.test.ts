import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { signal } from '@preact/signals';
import type { Container } from './containers';
import type { ImageSummary } from './images';
import type { Network } from './networks';
import type { Template } from './templates';
import type { ContainerSummary, Volume } from './volumes';
import { hosts } from './hosts';
import { type HostLists, type SearchParams, bestMatch, createSearch, fileHref, fileRow, matchHost, matchTemplates, readParams, recentSearches, remember, searchHref } from './search';

const ctr = (name: string, image: string, id: string, extra: Partial<Container> = {}) => ({ name, image, id, imageId: 'sha256:' + image, kind: 'running', exitCode: 0, ports: null, ...extra }) as Container;
const img = (Id: string, ...RepoTags: string[]): ImageSummary => ({ Id, RepoTags, RepoDigests: null, Created: 0, Size: 438 * 1024 * 1024, Containers: 0 });
const vol = (Name: string, project?: string): Volume => ({ Name, Driver: 'local', Mountpoint: '', Scope: 'local', Options: null, Labels: project ? { 'com.docker.compose.project': project } : null });
const raw = (name: string, mounts: ContainerSummary['Mounts'], nets: string[] = []): ContainerSummary => ({
  Id: name + '-id',
  Names: ['/' + name],
  State: 'running',
  Mounts: mounts,
  NetworkSettings: { Networks: Object.fromEntries(nets.map((n) => [n, { NetworkID: n + '-id' }])) },
});
const net = (Name: string, subnet?: string): Network => ({ Id: Name + '-id', Name, Scope: 'local', Driver: 'bridge', IPAM: subnet ? { Config: [{ Subnet: subnet }] } : null });

const lists: HostLists = {
  containers: [
    ctr('postgres', 'postgres:16', 'c0ffee000000aaaa', { project: 'cloud', ports: [{ PrivatePort: 5432, PublicPort: 5432, Type: 'tcp' }] }),
    ctr('immich-postgres', 'tensorchord/pgvecto-rs:pg16', 'ee55ff66'),
    ctr('web', 'nginx', 'abcd1234', { project: 'site', kind: 'exited', exitCode: 0, ports: [{ PrivatePort: 80, PublicPort: 8080, Type: 'tcp' }] }),
  ],
  raw: [
    raw('postgres', [{ Type: 'volume', Name: 'cloud_db', Destination: '/var/lib/postgresql/data', RW: true }], ['cloud_default']),
    raw('backup-job', [{ Type: 'bind', Source: '/srv/backups/postgres', Destination: '/backup', RW: true }], ['cloud_default']),
    raw('web', [{ Type: 'bind', Source: '/srv/site', Destination: '/usr/share/nginx/html', RW: false }]),
  ],
  images: [img('sha256:postgres:16', 'postgres:16'), img('sha256:5551ab09e3c4d2', 'postgres:15-alpine'), img('sha256:deadbeef0000')],
  volumes: [vol('cloud_db', 'cloud'), vol('cache')],
  networks: [net('cloud_default', '172.20.0.0/16'), net('bridge')],
};
const titles = (rows: { title: string }[]) => rows.map((r) => r.title);

describe('matchHost', () => {
  const m = matchHost('nas', lists, 'POSTGRES');

  it('matches containers by name, image, project, short ID and published port, and says which', () => {
    expect(titles(m.containers)).toEqual(['postgres', 'immich-postgres']);
    expect(m.containers[0]).toMatchObject({ host: 'nas', matched: 'name, image', sub: 'postgres:16 · cloud', meta: ':5432', status: { word: 'Running', tone: 'green' }, href: '/containers/postgres' });
    expect(matchHost('nas', lists, 'cloud').containers[0].matched).toBe('project');
    expect(matchHost('nas', lists, 'c0ffee').containers[0].matched).toBe('ID');
    expect(titles(matchHost('nas', lists, ':8080').containers)).toEqual(['web']);
    expect(matchHost('nas', lists, ':8080').containers[0].matched).toBe('port');
  });

  it('matches image tags, marks the unused ones, and names who uses the rest', () => {
    expect(titles(m.images)).toEqual(['postgres:15-alpine', 'postgres:16']);
    expect(m.images.find((r) => r.title === 'postgres:16')).toMatchObject({ sub: 'postgres:16 · used by postgres', tag: undefined, meta: '438 MB' });
    expect(m.images.find((r) => r.title === 'postgres:15-alpine')).toMatchObject({ tag: 'Unused', sub: '5551ab09e3c4 · not used' });
    expect(titles(matchHost('nas', lists, 'deadbe').images)).toEqual(['<none> deadbeef0000']);
  });

  it('matches volumes by where they are mounted, and bind mounts by either end', () => {
    expect(m.volumes.map((r) => `${r.icon} ${r.title} (${r.matched}) ${r.sub}`)).toEqual([
      'bind /srv/backups/postgres (source path) bind mount → backup-job:/backup',
      'volume cloud_db (mount path) volume → postgres:/var/lib/postgresql/data',
    ]);
    expect(matchHost('nas', lists, 'nginx').volumes[0]).toMatchObject({ title: '/srv/site', matched: 'mount path', href: '/containers/web/details' });
    expect(titles(matchHost('nas', lists, 'cache').volumes)).toEqual(['cache']);
  });

  it('matches networks by name, attached container and subnet', () => {
    expect(m.networks.map((r) => `${r.title} (${r.matched}) ${r.sub} · ${r.meta}`)).toEqual(['cloud_default (attached container) bridge · 172.20.0.0/16 · backup-job, postgres · 2 containers']);
    expect(titles(matchHost('nas', lists, '172.20').networks)).toEqual(['cloud_default']);
  });
});

describe('matchTemplates', () => {
  const t = (name: string, services: string[], extra: Partial<Template> = {}) => ({ id: name.toLowerCase(), name, services, vars: [], used: 0, created: '', updated: '', ...extra }) as Template;
  it("matches name, services and description, with the template's facts", () => {
    const list = [t('Postgres', ['db'], { vars: [{ name: 'A', label: 'A' }], used: 3 }), t('Nextcloud', ['app', 'postgres', 'redis'], { used: 1 }), t('Blog', ['web'], { description: 'uses Postgres' })];
    const rows = matchTemplates(list, 'postgres');
    expect(rows.map((r) => `${r.title} (${r.matched}) ${r.sub}`)).toEqual([
      'Postgres (name) 1 service · 1 fill-in · used 3 times',
      'Blog (description) 1 service · 0 fill-ins · never used',
      'Nextcloud (service) 3 services · 0 fill-ins · used once',
    ]);
    expect(rows[0].href).toBe('/run?template=postgres');
    expect(rows[0].host).toBeUndefined();
  });
});

describe('files', () => {
  it('opens a folder, or a file in its folder with it selected, on its host', () => {
    hosts.value = [{ id: 'local' }, { id: 'nas' }] as never;
    expect(fileHref('nas', { t: 'host:files', path: '/stacks/web', type: 'dir' })).toBe('/files?t=host%3Afiles&path=%2Fstacks%2Fweb&host=nas');
    expect(fileHref('nas', { t: 'vol:pg', path: '/conf/pg.conf', type: 'file' })).toBe('/files?t=vol%3Apg&path=%2Fconf&select=pg.conf&host=nas');
    expect(fileHref('nas', { t: 'vol:pg', path: '/top.txt', type: 'file' })).toBe('/files?t=vol%3Apg&select=top.txt&host=nas');
    hosts.value = [{ id: 'local' }] as never;
    expect(fileHref('local', { t: 'vol:pg', path: '/top.txt', type: 'file' })).toBe('/files?t=vol%3Apg&select=top.txt');
  });

  it('turns a contents match into a row with its lines', () => {
    const r = fileRow('local', { t: 'host:files', path: '/stacks/compose.yaml', type: 'file', size: 1434, mtime: 0, by: 'contents', lines: [{ n: 13, text: 'image: postgres:16' }] });
    expect(r).toMatchObject({ icon: 'file', title: '/stacks/compose.yaml', matched: 'contents', meta: '1.4 KB', lines: [{ n: 13, text: 'image: postgres:16' }] });
    expect(r.sub).toContain('Host folder files');
    expect(fileRow('local', { t: 'vol:pg', path: '/conf', type: 'dir' })).toMatchObject({ icon: 'folder', matched: 'name', sub: 'folder · Volume pg', meta: '' });
  });
});

describe('bestMatch', () => {
  it('is the container called the query, else the first starting with it', () => {
    const rows = matchHost('nas', lists, 'post').containers;
    expect(bestMatch(rows, 'post')?.title).toBe('postgres');
    expect(bestMatch(matchHost('nas', lists, 'immich').containers, 'immich')?.title).toBe('immich-postgres');
    expect(bestMatch(matchHost('nas', lists, 'gres').containers, 'gres')).toBeUndefined();
  });
});

describe('the address', () => {
  it('reads and writes /search params, leaving defaults out', () => {
    expect(readParams(new URLSearchParams('q=pg&show=data&contents=1'))).toEqual({ q: 'pg', show: 'data', contents: true, hidden: false });
    expect(readParams(new URLSearchParams('show=bogus')).show).toBe('all');
    expect(searchHref({ q: 'pg', show: 'all', contents: false, hidden: true })).toBe('/search?q=pg&hidden=1');
  });
});

describe('recent searches', () => {
  it('keeps the last five, newest first, without repeats', () => {
    recentSearches.value = [];
    for (const q of ['a1', 'b2', 'c3', 'b2', 'd4', 'e5', 'f6', 'x']) remember(q);
    expect(recentSearches.value).toEqual(['f6', 'e5', 'd4', 'b2', 'c3']);
    expect(JSON.parse(localStorage.getItem('docklet.search.recent')!)).toEqual(recentSearches.value);
  });
});

describe('createSearch', () => {
  let finds: { host: string; q: string; contents: boolean; signal?: AbortSignal }[];
  let slow: Record<string, number>; // query → ms before /fs/find answers
  const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
  let params = signal<SearchParams>({ q: '', show: 'all', contents: false, hidden: false });
  const set = (p: Partial<SearchParams>) => (params.value = { ...params.value, ...p });

  beforeEach(() => {
    vi.useFakeTimers();
    params = signal<SearchParams>({ q: '', show: 'all', contents: false, hidden: false });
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
      if (url.pathname === '/api/templates') return json({ templates: [{ id: 'pg', name: 'Postgres', services: ['db'], vars: [], used: 0 }], dir: '' });
      const [, , , host, ...rest] = url.pathname.split('/');
      const route = rest.join('/');
      if (route === 'containers') return json(host === 'nas' ? [ctr('postgres', 'postgres:16', 'abc')] : lists.containers);
      if (route === 'docker/containers/json') return json(lists.raw);
      if (route === 'docker/images/json') return json(lists.images);
      if (route === 'docker/volumes') return json({ Volumes: lists.volumes });
      if (route === 'docker/networks') return json(lists.networks);
      if (route === 'fs/find') {
        const q = url.searchParams.get('q')!;
        const contents = url.searchParams.get('contents') === '1';
        finds.push({ host, q, contents, signal: init?.signal ?? undefined });
        if (host === 'old') return contents ? json({ matches: [], stopped: false }) : json({ error: 'No such agent endpoint.', code: 'not_found' }, 404);
        await new Promise((r) => setTimeout(r, slow[q] ?? 0));
        if (init?.signal?.aborted) throw new DOMException('aborted', 'AbortError');
        const matches = host === 'nas' ? Array.from({ length: 6 }, (_, i) => ({ t: 'host:media', path: `/${q}${i}.sql`, type: 'file' })) : [{ t: 'vol:cloud_db', path: '/conf', type: 'dir' }];
        if (contents && host === 'local') matches.push({ t: 'host:files', path: '/compose.yaml', type: 'file', by: 'contents', lines: [{ n: 13, text: q }] } as never);
        return json({ matches, stopped: host === 'nas', stoppedBy: host === 'nas' ? 'matches' : undefined, contents: contents || undefined });
      }
      return json({ error: 'nope' }, 404);
    });
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('waits for two characters', async () => {
    const s = createSearch(params);
    s.load();
    set({ q: 'p' });
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.view.value.tooShort).toBe(true);
    expect(finds).toEqual([]);
    s.dispose();
  });

  it('matches every online host at once, files when typing pauses, and says what it could not search', async () => {
    const s = createSearch(params);
    s.load();
    await vi.advanceTimersByTimeAsync(0);
    set({ q: 'postgres' });
    await vi.advanceTimersByTimeAsync(0);
    const v0 = s.view.value;
    expect(v0.groups.find((g) => g.key === 'containers')!.rows.map((r) => `${r.host} ${r.title}`)).toEqual(['local postgres', 'nas postgres', 'old postgres']);
    expect(v0.best).toMatchObject({ host: 'local', title: 'postgres' });
    expect(v0.searching).toBe(true);
    expect(finds).toEqual([]);

    await vi.advanceTimersByTimeAsync(310);
    expect(finds.map((f) => f.host)).toEqual(['local', 'nas', 'old']);
    const v = s.view.value;
    const data = v.groups.find((g) => g.key === 'data')!;
    expect(data.count).toBe(7);
    expect(data.rows).toHaveLength(4); // a few in All
    expect(data.more).toBe(true);
    expect(data.notes).toEqual(['nas stopped at 50 matches. Add more of the name to see the rest.', 'old-pi can\'t search files: update its agent.', 'pi is offline, not searched.']);
    expect(v.facets.find((f) => f.key === 'templates')!.count).toBe(1);
    expect(v.searching).toBe(false);
    expect(v.tookMs).toBeGreaterThanOrEqual(0);
    expect(v.flat[0].title).toBe('postgres');
    s.dispose();
  });

  it('shows every row of one group, and only that group', async () => {
    const s = createSearch(params);
    s.load();
    set({ q: 'postgres' });
    await vi.advanceTimersByTimeAsync(310);
    set({ show: 'data' });
    expect(finds).toHaveLength(3); // Show alone asks the agents nothing new
    const v = s.view.value;
    expect(v.groups.map((g) => g.key)).toEqual(['data']);
    expect(v.groups[0].rows).toHaveLength(7);
    expect(v.best).toBeUndefined();
    s.dispose();
  });

  it('asks for contents, and notices an agent that ignores the ask', async () => {
    const s = createSearch(params);
    set({ q: 'postgres', contents: true, show: 'data' });
    await vi.advanceTimersByTimeAsync(310);
    expect(finds.every((f) => f.contents)).toBe(true);
    const data = s.view.value.groups.find((g) => g.key === 'data')!;
    expect(data.rows.map((r) => r.matched)).toContain('contents');
    expect(data.notes).toContain("old-pi can't search inside files: update its agent.");
    expect(data.notes[0]).toBe('nas stopped at 50 matches. Make the search longer to see the rest.');
    s.dispose();
  });

  it('leaves out the hosts unticked, from rows, counts and notes', async () => {
    const s = createSearch(params);
    s.load();
    set({ q: 'postgres' });
    await vi.advanceTimersByTimeAsync(310);
    const before = s.view.value.total;
    s.toggleHost('nas');
    const v = s.view.value;
    const nas = v.hosts.find((h) => h.id === 'nas')!;
    expect(v.flat.some((r) => r.host === 'nas')).toBe(false);
    expect(nas).toMatchObject({ on: false });
    expect(nas.count).toBeGreaterThan(6); // its six files and more
    expect(v.total).toBe(before - nas.count);
    expect(v.hosts.find((h) => h.id === 'pi')).toMatchObject({ on: false, away: true });
    expect(v.groups.find((g) => g.key === 'data')!.notes.join()).not.toContain('nas');
    s.dispose();
  });

  it('searches once the host list arrives, when the page opens before it (a reload of /search)', async () => {
    const list = hosts.value;
    hosts.value = undefined;
    const s = createSearch(params);
    set({ q: 'postgres' });
    await vi.advanceTimersByTimeAsync(310);
    expect(finds).toEqual([]);
    hosts.value = list;
    await vi.advanceTimersByTimeAsync(310);
    expect(finds.map((f) => f.host)).toEqual(['local', 'nas', 'old']);
    expect(s.view.value.facets.find((f) => f.key === 'data')!.count).toBe(7);
    s.dispose();
  });

  it('settles a host that goes offline before its files are asked for', async () => {
    const s = createSearch(params);
    set({ q: 'postgres' });
    hosts.value = hosts.value!.map((h) => (h.id === 'nas' ? { ...h, state: 'offline' } : h));
    await vi.advanceTimersByTimeAsync(310);
    expect(s.view.value.groups.find((g) => g.key === 'data')!.notes).toContain('nas is offline, not searched.');
    expect(finds.map((f) => f.host)).not.toContain('nas');
    s.dispose();
  });

  it('cancels a search when the query changes', async () => {
    slow.pos = 5000;
    const s = createSearch(params);
    set({ q: 'pos' });
    await vi.advanceTimersByTimeAsync(300);
    const first = finds.filter((f) => f.q === 'pos');
    expect(first).toHaveLength(3);
    set({ q: 'postgres' });
    await vi.advanceTimersByTimeAsync(300);
    expect(first.every((f) => f.signal?.aborted)).toBe(true);
    await vi.advanceTimersByTimeAsync(6000);
    expect(s.view.value.flat.every((r) => !r.title.startsWith('/pos0'))).toBe(true);
    s.dispose();
  });

  it('moves the highlight within the rows shown', async () => {
    const s = createSearch(params);
    s.load();
    set({ q: 'postgres' });
    await vi.advanceTimersByTimeAsync(310);
    s.move(-1);
    expect(s.active.value).toBe(0);
    s.move(2);
    expect(s.active.value).toBe(2);
    s.move(999);
    expect(s.active.value).toBe(s.view.value.flat.length - 1);
    set({ show: 'images' });
    expect(s.active.value).toBe(0);
    s.dispose();
  });
});
