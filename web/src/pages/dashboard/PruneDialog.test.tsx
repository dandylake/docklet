import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { DiskUsage, DUItem } from '../../lib/dashboard';
import { type Job, jobs } from '../../lib/jobs';
import { PagePrune, PruneDialog } from './PruneDialog';

const MB = 2 ** 20;
const g = (items: DUItem[]) => ({ count: items.length, size: items.reduce((s, i) => s + i.size, 0), items });
const day = 86_400_000;
const now = Date.now();
const USAGE: DiskUsage = {
  at: now - 60_000,
  images: g([]),
  dangling: g([
    { id: 'sha256:3f9a21c0e8b4aaaa', name: '', size: 402 * MB, created: now - 9 * day },
    { id: 'sha256:b21c7d93a015bbbb', name: '', size: 288 * MB, created: now - 23 * day },
  ]),
  tagged: g([{ id: 'sha256:t1', name: 'postgres:15-alpine', size: 152 * MB, created: now - 40 * day }]),
  buildCache: g([
    { id: 'old', name: 'Not used in the last 7 days', size: 1420 * MB, count: 38, lastUsed: now - 37 * day },
    { id: 'recent', name: 'Used in the last 7 days', size: 526 * MB, count: 11, lastUsed: now - day },
  ]),
  stopped: g([
    { id: 'c1', name: 'backup-job', size: 12 * MB, at: now - 3600_000, started: now - 7200_000, image: 'restic/restic:0.17', scheduled: true },
    { id: 'c2', name: 'one-off', size: 2 * MB, at: now - 2 * day, image: 'alpine' },
  ]),
  networks: g([{ id: 'n1', name: 'old_test', size: 0, driver: 'bridge', subnet: '172.30.0.0/16' }]),
  volumes: g([
    { id: 'old_cache', name: 'old_cache', size: 640 * MB },
    { id: '4c1e9b0a7d22ffff', name: '4c1e9b0a7d22ffff', size: 12 * MB, anonymous: true },
  ]),
};
USAGE.images = { ...g([...USAGE.dangling.items, ...USAGE.tagged.items]) };

let usage: DiskUsage;
let posts: { path: string; body: unknown }[];
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const JOB: Job = { id: 'job1', host: 'local', kind: 'prune', title: 'Pruning unused data', quiet: false, state: 'running', progress: 0, started: now };

beforeEach(() => {
  usage = USAGE;
  posts = [];
  jobs.value = {};
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const path = new URL(input, 'http://x').pathname;
    if (init?.method === 'POST') {
      posts.push({ path, body: init.body ? JSON.parse(init.body as string) : null });
      return json(path.endsWith('/prune') ? JOB : { id: 'du' }, 202);
    }
    if (path === '/api/hosts/local/diskusage') return json(usage);
    if (path === '/api/hosts/local/metrics') return json({ now: { disk: { free: 84 * 2 ** 30, total: 250 * 2 ** 30 } }, points: [] });
    return json({}, 404);
  });
});

let root: HTMLElement;
afterEach(() => {
  act(() => render(null, root));
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

const flush = async () => {
  for (let i = 0; i < 5; i++) await act(() => new Promise((r) => setTimeout(r, 0)));
};

async function mount(node: preact.VNode) {
  root = document.createElement('div');
  document.body.append(root);
  act(() => render(node, root));
  await flush();
}

const titles = () => [...document.querySelectorAll('.pctitle b')].map((e) => e.textContent);
const box = (label: string) => document.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`)!;
const submit = () => document.querySelector<HTMLButtonElement>('footer button[type=submit]')!;
const click = async (el: Element) => {
  await act(async () => (el as HTMLElement).click());
  await flush();
};
const openCat = (title: string) => click([...document.querySelectorAll('.pcopen')].find((b) => b.textContent!.includes(title))!);
const sel = (title: string) => [...document.querySelectorAll('.pcat')].find((c) => c.textContent!.includes(title))!.querySelector('.pcsel')!.textContent;

describe('Review and prune', () => {
  it('ticks untagged images, old build cache and stopped containers that don’t look scheduled', async () => {
    await mount(<PruneDialog host="local" hostName="homelab-01" usage={USAGE} onClose={() => {}} />);
    expect(titles()).toEqual(['Unused images', 'Build cache', 'Stopped containers', 'Unused networks', 'Unused volumes']);
    expect(box('Select all unused images').indeterminate).toBe(true);
    expect(box('Select all build cache').indeterminate).toBe(true);
    expect(box('Select all unused volumes').checked).toBe(false);
    expect(sel('Unused images')).toBe('690 MB selected');
    expect(sel('Build cache')).toBe('1.4 GB selected');
    expect(sel('Stopped containers')).toBe('2 MB selected');
    expect(sel('Unused networks')).toBe('none selected');
    // 402 + 288 + 1420 + 2 MB
    expect(document.querySelector('.pbig')!.textContent).toBe('2.1 GB');
    expect(document.querySelector('.pof')!.textContent).toContain('4 items');
    expect(document.querySelector('.pdisk')!.textContent).toMatch(/^Disk 166 GB of 250 GB used → 163\.\d GB after$/);
    expect(submit().textContent).toBe('Prune 2.1 GB');
    expect(document.querySelector('.pnote')!.textContent).toBe('Unused volumes stay unless you tick them.');

    // Images is open first: each with its reason; the tagged one stays unticked.
    expect(box('Select <none>  sha256:3f9a21c0e8b4').checked).toBe(true);
    expect(box('Select postgres:15-alpine').checked).toBe(false);
    expect(document.querySelector('.pitems')!.textContent).toContain('left unticked because it has a name');

    await openCat('Stopped containers');
    expect(box('Select backup-job').checked).toBe(false);
    expect(document.querySelector('.piwarn')!.textContent).toContain('looks scheduled. Left unticked.');

    await click(submit());
    expect(posts).toEqual([
      {
        path: '/api/hosts/local/prune',
        body: {
          dangling: false,
          tagged: [],
          images: ['sha256:3f9a21c0e8b4aaaa', 'sha256:b21c7d93a015bbbb'],
          buildCache: false,
          buildCacheOld: true,
          containers: ['c2'],
          networks: [],
          volumes: [],
        },
      },
    ]);
  });

  it('a ticked volume turns it red and waits for the check', async () => {
    await mount(<PruneDialog host="local" hostName="homelab-01" usage={USAGE} onClose={() => {}} />);
    await openCat('Unused volumes');
    expect(document.querySelector('.pilinks a')!.getAttribute('href')).toContain('t=vol%3Aold_cache');
    await click(box('Select old_cache'));
    expect(box('Select old_cache').checked).toBe(true);
    expect(box('Select all unused volumes').indeterminate).toBe(true);
    expect(document.querySelector('.pcat.hot')).not.toBeNull();
    expect(submit().textContent).toBe('Delete and prune 2.7 GB');
    expect(submit().className).toContain('danger');
    expect(submit().disabled).toBe(true);
    expect(document.querySelector('.pnote')!.textContent).toBe('Volume data is deleted for good. This can’t be undone.');
    await click(document.querySelector('.pconfirm input')!);
    expect(submit().disabled).toBe(false);
    await click(submit());
    expect(posts[0].body).toMatchObject({ volumes: ['old_cache'] });
  });

  it('recent build cache only goes with the old', async () => {
    await mount(<PruneDialog host="local" hostName="homelab-01" usage={USAGE} onClose={() => {}} />);
    await openCat('Build cache');
    await click(box('Select Not used in the last 7 days'));
    expect(sel('Build cache')).toBe('none selected');
    await click(box('Select Used in the last 7 days'));
    expect(box('Select Not used in the last 7 days').checked).toBe(true);
    expect(box('Select all build cache').checked).toBe(true);
    await click(submit());
    expect(posts[0].body).toMatchObject({ buildCache: true, buildCacheOld: false });
  });

  it('follows the job: a line per category, then what was freed and skipped', async () => {
    await mount(<PruneDialog host="local" hostName="homelab-01" usage={USAGE} onClose={() => {}} />);
    await click(submit());
    expect(document.querySelector('#dlg-title')!.textContent).toBe('Pruning on homelab-01');
    const lines = () => [...document.querySelectorAll('.pline')].map((l) => l.textContent);
    expect(lines()).toEqual(['Unused imageswaiting690 MB', 'Build cachewaiting1.4 GB', 'Stopped containerswaiting2 MB', 'Unused networks, unused volumesnothing selected']);

    const failed = [{ name: 'sha256:b21c7d93a015', message: 'A container started using it while this ran.', size: 288 * MB }];
    act(() => {
      jobs.value = {
        job1: { ...JOB, result: { steps: [{ key: 'images', label: 'Unused images', freed: 402 * MB, removed: 1, failed }], running: 'buildCache' } },
      };
    });
    expect(lines()[0]).toBe('Unused images1 removed · 1 skipped402 MB');
    expect(lines()[1]).toBe('Build cacheremoving…1.4 GB');
    expect(document.querySelector('.prunning')!.textContent).toBe('402 MB of 2.1 GB');

    act(() => {
      jobs.value = {
        job1: {
          ...JOB,
          state: 'done',
          finished: now + 14_000,
          result: {
            freed: 1824 * MB,
            steps: [
              { key: 'images', label: 'Unused images', freed: 402 * MB, removed: 1, failed },
              { key: 'buildCache', label: 'Build cache, older than 7 days', freed: 1420 * MB, removed: 38 },
              { key: 'stopped', label: 'Stopped containers', freed: 2 * MB, removed: 1 },
            ],
          },
        },
      };
    });
    await flush();
    expect(document.querySelector('.pdonetitle')!.textContent).toMatch(/^Freed 1\.8 GBhomelab-01 · took 14s · 84\.0 GB free now$/);
    expect(lines()).toEqual([
      '1 unused image402 MB',
      'Build cache, older than 7 days1.4 GB',
      '1 stopped container2 MB',
      '1 image skippedsha256:b21c7d93a015: A container started using it while this ran.288 MB',
    ]);
  });
});

async function page(p: 'images' | 'volumes' | 'networks') {
  await mount(<PagePrune host="local" hostName="homelab-01" page={p} onClose={() => {}} />);
}

describe("a page's Prune unused…", () => {
  it('Images: only images, untagged ticked', async () => {
    await page('images');
    expect(titles()).toEqual(['Unused images']);
    expect(submit().textContent).toBe('Prune 690 MB');
    expect(document.querySelector('.pnote')!.textContent).toBe('');
  });

  it('Volumes: every unused volume ticked, red, and the check first', async () => {
    await page('volumes');
    expect(titles()).toEqual(['Unused volumes']);
    expect(box('Select all unused volumes').checked).toBe(true);
    expect(submit().disabled).toBe(true);
    await click(document.querySelector('.pconfirm input')!);
    await click(submit());
    expect(posts[0].body).toMatchObject({ images: [], buildCacheOld: false, volumes: ['old_cache', '4c1e9b0a7d22ffff'] });
  });

  it('Networks: unused networks ticked, counted rather than sized', async () => {
    await page('networks');
    expect(titles()).toEqual(['Unused networks']);
    expect(document.querySelector('.pbig')!.textContent).toBe('1');
    expect(document.querySelector('.pof')!.textContent).toBe('selected of 1 unused network · they take no disk space');
    expect(submit().textContent).toBe('Prune 1 network');
    await click(submit());
    expect(posts[0].body).toMatchObject({ networks: ['n1'], volumes: [] });
  });

  it('calculates disk usage first when there is none', async () => {
    usage = { ...USAGE, at: 0 };
    await page('networks');
    expect(document.querySelector('.pcalc')!.textContent).toContain('Calculating disk usage');
    expect(submit().disabled).toBe(true);
    expect(posts).toEqual([{ path: '/api/hosts/local/diskusage', body: null }]);

    usage = USAGE;
    const job: Job = { id: 'du', host: 'local', kind: 'diskusage', title: 'Calculating disk usage', quiet: true, state: 'running', progress: 0, started: Date.now() };
    act(() => {
      jobs.value = { du: job };
    });
    act(() => {
      jobs.value = { du: { ...job, state: 'done' } };
    });
    await flush();
    expect(titles()).toEqual(['Unused networks']);
  });
});
