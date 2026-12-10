import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { hosts } from '../../lib/hosts';
import { navigate } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import { DialogHost, closeAllDialogs } from '../../components/Dialog';
import { selectMode } from '../../components/SelectBar';
import { Containers } from './Containers';
import { stableOrder } from './MobileContainers';

const st = { reachable: true, dockerHost: '', agentVersion: '1.0.0', dockerVersion: '27.3.1' };
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const ctr = (name: string, kind: string, project?: string, extra: object = {}) => ({
  id: name,
  name,
  image: name + ':1',
  imageId: 'sha256:' + name,
  project,
  kind,
  state: ['running', 'unhealthy'].includes(kind) ? 'running' : 'exited',
  attention: ['unhealthy', 'crashloop', 'oom'].includes(kind),
  exitCode: 0,
  restartCount: kind === 'crashloop' ? 4 : 0,
  memLimit: 0,
  ports: [],
  ...extra,
});

let list: unknown[];
let calls: string[];
// Mounted trees, unmounted after each test so a signal reset can't re-render them
// (and schedule effects) once the test environment is gone.
let roots: HTMLElement[] = [];

beforeEach(() => {
  calls = [];
  list = [
    ctr('nextcloud', 'unhealthy', 'cloud', { ports: [{ PrivatePort: 80, PublicPort: 8080, Type: 'tcp' }] }),
    ctr('postgres', 'running', 'cloud'),
    ctr('worker', 'crashloop', 'media'),
    ctr('imgproxy', 'oom', 'media'),
    ctr('grafana', 'running', 'monitoring'),
    ctr('backup-job', 'exited'),
  ];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}`);
    if (url === '/api/hosts/local/containers') return json(list);
    return json({});
  });
  hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: st }];
  narrow.value = true;
});

afterEach(() => {
  closeAllDialogs();
  for (const r of roots) render(null, r);
  roots = [];
  document.body.innerHTML = '';
  hosts.value = undefined;
  narrow.value = false;
  vi.unstubAllGlobals();
});

async function mount(url = '/containers') {
  navigate(url);
  const root = document.createElement('div');
  document.body.appendChild(root);
  roots.push(root);
  await act(async () =>
    render(
      <>
        <Containers />
        <DialogHost />
      </>,
      root,
    ),
  );
  await act(() => new Promise((r) => setTimeout(r, 20)));
  return root;
}

const groupTitles = (root: HTMLElement) => [...root.querySelectorAll('.mgtitle')].map((t) => t.textContent);

describe('Containers on a phone', () => {
  it('shows the header, live counts and projects with the worst problems first', async () => {
    const root = await mount();
    expect(root.querySelector('h1')!.textContent).toBe('Containers');
    expect(root.querySelector('.mpsub')!.textContent).toBe('homelab-01 · 3 of 6 running');
    expect([...root.querySelectorAll('.mchip')].map((c) => c.textContent)).toEqual(['All6', 'Needs attention3', 'Running3', 'Stopped1']);
    // Down beats unhealthy; standalone is last.
    expect(groupTitles(root)).toEqual(['media', 'cloud', 'monitoring', 'Standalone']);
    const cloud = root.querySelectorAll('.mgroup')[1];
    expect(cloud.querySelector('.mgsum')!.textContent).toBe('· 2 of 2 running');
    expect(cloud.querySelector('.mgnote')!.textContent).toBe('1 needs attention');

    const rows = [...root.querySelectorAll('.mcrow')];
    const worker = rows.find((r) => r.textContent!.includes('worker'))!;
    expect(worker.querySelector('.pill')!.textContent).toBe('Crash loop');
    expect(worker.querySelector('.mcmem')!.textContent).toBe('4 restarts');
    expect(worker.querySelector('a')!.getAttribute('href')).toBe('/containers/worker');
    const next = rows.find((r) => r.textContent!.includes('nextcloud'))!;
    expect(next.querySelector('.mcsub')!.textContent).toBe('nextcloud:1 · :8080');
    // Plain running rows carry no pill.
    expect(rows.find((r) => r.textContent!.includes('postgres'))!.querySelector('.pill')).toBeNull();
  });

  it('filters by chip and text in the URL', async () => {
    const root = await mount('/containers?state=attention');
    expect(root.querySelector('.mchip[aria-pressed=true]')!.textContent).toBe('Needs attention3');
    expect(root.querySelectorAll('.mcrow').length).toBe(3);
    await act(() => navigate('/containers?q=post'));
    expect([...root.querySelectorAll('.mcname b')].map((b) => b.textContent)).toEqual(['postgres']);
  });

  it("keeps a project's place while its containers change state", async () => {
    const root = await mount();
    expect(groupTitles(root)).toEqual(['media', 'cloud', 'monitoring', 'Standalone']);
    // media recovers and monitoring breaks; an action's reload picks it up. Nothing moves.
    list = list.map((c: any) =>
      c.project === 'media' ? { ...c, kind: 'running', state: 'running', attention: false } : c.project === 'monitoring' ? { ...c, kind: 'crashloop', attention: true } : c,
    );
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for postgres"]')!.click());
    await act(async () => root.querySelector<HTMLButtonElement>('[role=dialog] .maction')!.click());
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(root.querySelector('[aria-label="Project monitoring"] .pill')!.textContent).toBe('Crash loop');
    expect(groupTitles(root)).toEqual(['media', 'cloud', 'monitoring', 'Standalone']);
    // A project seen for the first time goes last.
    expect(stableOrder(new Map([['a', 0], ['b', 1]]), ['b', 'c', 'a'])).toEqual(['a', 'b', 'c']);
  });

  it('opens the ⋮ sheet with the desktop actions', async () => {
    const root = await mount();
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    const sheet = root.querySelector('[role=dialog]')!;
    expect([...sheet.querySelectorAll('.maction')].map((a) => a.firstChild!.nextSibling!.firstChild!.textContent)).toEqual(['Restart', 'Stop', 'Logs', 'Console', 'Files', 'Remove…']);
    // Not running: no filesystem to browse, and the sheet says why.
    const files = sheet.querySelectorAll<HTMLButtonElement>('.maction')[4];
    expect(files.disabled).toBe(true);
    expect(files.querySelector('small')!.textContent).toBe('Start it to browse its files');
    expect(sheet.querySelectorAll('.maction')[2].getAttribute('href')).toBe('/containers/worker/logs');
    await act(async () => sheet.querySelector<HTMLButtonElement>('.maction')!.click());
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(calls).toContain('POST /api/hosts/local/docker/containers/worker/restart');
  });

  it('offers Start for a stopped container', async () => {
    const root = await mount();
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for backup-job"]')!.click());
    expect([...root.querySelectorAll('[role=dialog] .maction')].map((a) => a.textContent).slice(0, 2)).toEqual(['Restart', 'Start']);
  });

  it('selects containers and runs bulk actions from the bar that replaces the tab bar', async () => {
    const root = await mount();
    const select = [...root.querySelectorAll<HTMLButtonElement>('.mhbtn')].find((b) => b.textContent === 'Select')!;
    await act(() => select.click());
    expect(selectMode.value).toBe(true);
    expect(root.querySelector('.mabnote')!.textContent).toBe('Tap containers to select them');
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="Select worker"]')!.click());
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="Select imgproxy"]')!.click());
    expect(root.querySelector('.mselcount b')!.textContent).toBe('2 selected');
    expect(root.querySelector('.mabnote')!.textContent).toBe('2 selected');
    const bar = [...root.querySelectorAll<HTMLButtonElement>('.mabrow button')];
    expect(bar.map((b) => b.textContent)).toEqual(['Start', 'Stop', 'Restart', 'Remove']);
    await act(async () => bar[0].click());
    await act(() => new Promise((r) => setTimeout(r, 0)));
    // Both are down (the crash loop between restarts), so both start.
    expect(calls.filter((c) => c.startsWith('POST')).sort()).toEqual(['POST /api/hosts/local/docker/containers/imgproxy/start', 'POST /api/hosts/local/docker/containers/worker/start']);

    await act(() => bar[3].click());
    const sheet = root.querySelector('[role=dialog]')!;
    expect(sheet.classList.contains('dsheet')).toBe(true);
    expect(sheet.textContent).toContain('worker');

    await act(() => [...root.querySelectorAll<HTMLButtonElement>('.mhbtn')].find((b) => b.textContent === 'Done')!.click());
    expect(selectMode.value).toBe(false);
  });

  it('folds a project away', async () => {
    const root = await mount();
    const head = root.querySelector<HTMLButtonElement>('.mghead')!;
    expect(head.getAttribute('aria-expanded')).toBe('true');
    await act(() => head.click());
    expect(head.getAttribute('aria-expanded')).toBe('false');
    expect(root.querySelector('.mgroup')!.querySelector('.mgcard')).toBeNull();
  });
});

describe('Docklet itself in the list', () => {
  beforeEach(() => {
    list.push(ctr('docklet', 'running', 'docklet'), ctr('docklet-caddy-1', 'running', 'docklet'));
    hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: { ...st, self: 'docklet', selfProject: 'docklet' } }];
  });
  const posts = () => calls.filter((c) => c.startsWith('POST'));
  const settle = () => act(() => new Promise((r) => setTimeout(r, 0)));

  it("on a phone, doesn't offer to stop, remove or open a console in it", async () => {
    const root = await mount();
    const row = [...root.querySelectorAll('.mcrow')].find((r) => r.querySelector('.mcname b')!.textContent === 'docklet')!;
    expect(row.querySelector('.mcname .pill')!.textContent).toBe('Docklet');
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for docklet"]')!.click());
    const items = [...root.querySelectorAll<HTMLButtonElement>('[role=dialog] .maction')];
    const off = items.filter((b) => b.disabled || b.getAttribute('aria-disabled') === 'true').map((b) => b.firstChild!.nextSibling!.firstChild!.textContent);
    expect(off).toEqual(['Stop', 'Console', 'Remove…']);
    // Restart is fine: Docker brings it back.
    expect(items[0].disabled).toBe(false);
  });

  it('leaves it out of a bulk Stop and Remove', async () => {
    const root = await mount();
    await act(() => [...root.querySelectorAll<HTMLButtonElement>('.mhbtn')].find((b) => b.textContent === 'Select')!.click());
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="Select docklet"]')!.click());
    const bar = () => [...root.querySelectorAll<HTMLButtonElement>('.mabrow button')];
    // Docklet alone: nothing to stop, and Remove opens nothing.
    await act(async () => bar()[1].click());
    await settle();
    expect(posts()).toEqual([]);
    await act(() => bar()[3].click());
    expect(root.querySelector('[role=dialog]')).toBeNull();
    // With another: that one goes, Docklet stays and the dialog says so.
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="Select postgres"]')!.click());
    await act(async () => bar()[1].click());
    await settle();
    expect(posts()).toEqual(['POST /api/hosts/local/docker/containers/postgres/stop']);
    await act(() => bar()[3].click());
    const dialog = root.querySelector('[role=dialog]')!;
    expect(dialog.querySelector('h2')!.textContent).toBe('Remove postgres?');
    expect(dialog.textContent).toContain('docklet stays: part of Docklet');
  });

  it("on a desktop, marks it and doesn't offer Stop or Remove", async () => {
    narrow.value = false;
    const root = await mount();
    const row = [...root.querySelectorAll('tr')].find((r) => r.querySelector('a')?.textContent === 'docklet')!;
    expect(row.querySelector('.chip')!.textContent).toBe('Docklet');
    const stop = [...row.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === 'Stop')!;
    expect(stop.disabled).toBe(true);
    await act(() => row.querySelector<HTMLButtonElement>('[aria-label="More actions for docklet"]')!.click());
    const remove = [...document.querySelectorAll<HTMLButtonElement>('.menu [role=menuitem]')].find((b) => b.textContent === 'Remove…')!;
    expect(remove.disabled).toBe(true);
    // Caddy, in Docklet's project, is guarded the same way.
    const caddy = [...root.querySelectorAll('tr')].find((r) => r.querySelector('a')?.textContent === 'docklet-caddy-1')!;
    expect(caddy.querySelector('.chip')!.textContent).toBe('Docklet');
    expect([...caddy.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === 'Stop')!.disabled).toBe(true);
    // Its project's Stop all stops nothing: all of it is Docklet's.
    const group = [...root.querySelectorAll('tr')].find((r) => r.textContent?.startsWith('docklet') && r.textContent.includes('Compose project'))!;
    await act(async () => [...group.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === 'Stop all')!.click());
    await settle();
    expect(posts()).toEqual([]);
  });
});
