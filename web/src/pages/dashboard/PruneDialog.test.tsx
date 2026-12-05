import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { DiskUsage } from '../../lib/dashboard';
import { type Job, jobs } from '../../lib/jobs';
import { PagePrune } from './PruneDialog';

const g = (items: { id: string; name: string; size: number }[]) => ({ count: items.length, size: items.reduce((s, i) => s + i.size, 0), items });
const USAGE: DiskUsage = {
  at: Date.now() - 60_000,
  images: g([{ id: 'sha256:d1', name: '<none>', size: 300 * 2 ** 20 }, { id: 'sha256:t1', name: 'old/app:1', size: 200e6 }]),
  dangling: g([{ id: 'sha256:d1', name: '<none>', size: 300 * 2 ** 20 }]),
  tagged: g([{ id: 'sha256:t1', name: 'old/app:1', size: 200e6 }]),
  buildCache: g([{ id: 'b', name: 'cache', size: 1e9 }]),
  stopped: g([{ id: 'c1', name: 'cron', size: 1e6 }]),
  networks: g([{ id: 'n1', name: 'docklet-test-net', size: 0 }]),
  volumes: g([{ id: 'v1', name: 'docklet-test-vol', size: 64e6 }]),
};

let usage: DiskUsage;
let posts: { path: string; body: unknown }[];
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  usage = USAGE;
  posts = [];
  jobs.value = {};
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const path = new URL(input, 'http://x').pathname;
    if (init?.method === 'POST') {
      posts.push({ path, body: init.body ? JSON.parse(init.body as string) : null });
      return json({ id: 'job1' }, 202);
    }
    if (path === '/api/hosts/local/diskusage') return json(usage);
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

async function open(page: 'images' | 'volumes' | 'networks') {
  root = document.createElement('div');
  document.body.append(root);
  act(() => render(<PagePrune host="local" hostName="homelab-01" page={page} onClose={() => {}} />, root));
  await flush();
}

const rowTitles = () => [...document.querySelectorAll('.prow .ptitle')].map((e) => e.textContent);
const box = (label: string) => document.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`)!;
const submit = () => document.querySelector<HTMLButtonElement>('footer button[type=submit]')!;

describe("a page's Prune unused…", () => {
  it('Images: only image rows, dangling ticked, tagged not', async () => {
    await open('images');
    expect(rowTitles()).toEqual(['Dangling images', 'Unused tagged images']);
    expect(box('Dangling images').checked).toBe(true);
    expect(box('Unused tagged images').checked).toBe(false);
    expect(submit().textContent).toBe('Prune 300 MB');
    expect(document.querySelector('.pnote')!.textContent).toBe('');
    await act(async () => submit().click());
    await flush();
    expect(posts).toEqual([
      { path: '/api/hosts/local/prune', body: { dangling: true, tagged: [], buildCache: false, containers: [], networks: [], volumes: [] } },
    ]);
  });

  it('Volumes: unused volumes ticked, with the red warning', async () => {
    await open('volumes');
    expect(rowTitles()).toEqual(['Unused volumes']);
    expect(box('Unused volumes').checked).toBe(true);
    expect(document.querySelector('.ptitle.red')).not.toBeNull();
    expect(submit().className).toContain('danger');
    expect(document.querySelector('.pnote')!.textContent).toBe('Includes volume data. This can’t be undone.');
    await act(async () => submit().click());
    await flush();
    expect(posts[0].body).toMatchObject({ dangling: false, buildCache: false, volumes: ['docklet-test-vol'] });
  });

  it('Networks: unused networks ticked', async () => {
    await open('networks');
    expect(rowTitles()).toEqual(['Unused networks']);
    expect(box('Unused networks').checked).toBe(true);
    await act(async () => submit().click());
    await flush();
    expect(posts[0].body).toMatchObject({ networks: ['n1'], volumes: [] });
  });

  it('calculates disk usage first when there is none', async () => {
    usage = { ...USAGE, at: 0 };
    await open('networks');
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
    expect(rowTitles()).toEqual(['Unused networks']);
  });
});
