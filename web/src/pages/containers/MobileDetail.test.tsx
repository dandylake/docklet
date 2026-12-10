import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { hosts } from '../../lib/hosts';
import { navigate } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import { live, type Listener } from '../../lib/stream';
import { DialogHost, closeAllDialogs } from '../../components/Dialog';
import { ContainerDetail } from './Detail';
import { LogBuffer, startMark, stopMark } from './LogsTab';
import { SECRET_NAME } from './MobileDetail';
import { locations } from '../files/Files';
import { jobs, type Job } from '../../lib/jobs';
import { pullAndRecreate } from '../../lib/run';

const st = { reachable: true, dockerHost: '', agentVersion: '1.0.0', dockerVersion: '27.3.1' };
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

const inspect = (over: Record<string, unknown> = {}) => ({
  Id: 'abc123def4567890',
  Name: '/worker',
  Created: '2026-11-28T09:14:00Z',
  Image: 'sha256:7c1e0000a90b',
  RestartCount: 4,
  State: { Status: 'restarting', Running: false, Paused: false, Restarting: true, OOMKilled: false, Dead: false, ExitCode: 1, StartedAt: '2026-12-08T14:02:29Z', FinishedAt: '2026-12-08T14:02:35Z' },
  Config: {
    Image: 'acme/worker:2.3',
    User: '',
    WorkingDir: '/app',
    Cmd: ['node', 'dist/worker.js'],
    Env: ['REDIS_URL=redis://redis:6379/0', 'S3_SECRET_KEY=hunter2', 'QUEUE=jobs'],
    Labels: { 'com.docker.compose.project': 'media', 'com.docker.compose.service': 'worker' },
  },
  HostConfig: { RestartPolicy: { Name: 'always' }, Memory: 256 * 1024 * 1024 },
  NetworkSettings: { Ports: {}, Networks: { media_default: { IPAddress: '172.21.0.4' } } },
  Mounts: [],
  ...over,
});

let listeners: Record<string, Listener>;
let calls: string[];

beforeEach(() => {
  listeners = {};
  calls = [];
  vi.spyOn(live, 'subscribe').mockImplementation((topic: string, fn: Listener) => {
    listeners[topic.split('?')[0]] = fn;
    return () => {};
  });
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}`);
    if (url.endsWith('/containers/worker/json')) return json(inspect());
    if (url.endsWith('/fs/locations')) return json({ folders: [], volumes: [], containers: [] });
    return json({});
  });
  hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: st }];
  narrow.value = true;
});

afterEach(() => {
  closeAllDialogs();
  document.body.innerHTML = '';
  hosts.value = undefined;
  narrow.value = false;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function mount(tab?: string) {
  navigate('/containers/worker' + (tab ? '/' + tab : ''));
  const root = document.createElement('div');
  document.body.appendChild(root);
  await act(async () =>
    render(
      <>
        <ContainerDetail name="worker" tab={tab} />
        <DialogHost />
      </>,
      root,
    ),
  );
  await act(() => new Promise((r) => setTimeout(r, 20)));
  return root;
}

describe('the restart markers', () => {
  it('reads a stop and a restart by the policy', () => {
    const ended = { exitCode: 1, restarts: 3, policy: 'always' };
    expect(stopMark('worker', ended)).toEqual({ x: 'worker stopped · exit 1', warn: true });
    expect(stopMark('worker', { exitCode: 0, restarts: 0 })).toEqual({ x: 'worker stopped · exit 0', warn: false });
    expect(stopMark('worker', null)).toEqual({ x: 'worker stopped' });
    expect(startMark('worker', ended, { ...ended, restarts: 4 })).toEqual({ x: 'Restarted · exit 1 · try 4 of ∞', warn: true, replace: true });
    expect(startMark('worker', { exitCode: 137, oomKilled: true, restarts: 1, policy: 'on-failure', maxRetries: 5 }, { exitCode: 0, restarts: 2, policy: 'on-failure', maxRetries: 5 }).x).toBe(
      'Restarted · out of memory · try 2 of 5',
    );
    // Started by hand: the count doesn't move.
    expect(startMark('worker', ended, ended)).toEqual({ x: 'worker started again', replace: false });
  });

  it('LogBuffer replaces its newest line', () => {
    const b = new LogBuffer();
    b.push([{ s: 'out', t: '', x: 'a' }, { s: 'mark', t: '', x: 'stopped' }]);
    const before = b.blocks[0];
    b.replaceLast({ s: 'mark', t: '', x: 'Restarted' });
    expect(b.last()!.x).toBe('Restarted');
    expect(b.blocks[0]).not.toBe(before);
    expect(b.count).toBe(2);
  });
});

describe('container detail on a phone', () => {
  it('shows the header, actions and the tabs at the desktop URLs', async () => {
    const root = await mount();
    expect(root.querySelector('.mback')!.getAttribute('href')).toBe('/containers');
    expect(root.querySelector('h1')!.textContent).toBe('worker');
    expect(root.querySelector('.mdline .pill')!.textContent).toBe('Crash loop');
    expect(root.querySelector('.mdsub')!.textContent).toBe('acme/worker:2.3 · media · 4 restarts');
    // A crash loop: Stop ends it; nothing to browse while it's down.
    expect([...root.querySelectorAll('.mdacts > *')].map((b) => b.textContent)).toEqual(['Restart', 'Stop', 'Files']);
    expect((root.querySelectorAll('.mdacts > *')[2] as HTMLButtonElement).disabled).toBe(true);
    expect([...root.querySelectorAll('.mdtabs a')].map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')])).toEqual([
      ['Logs', '/containers/worker', 'page'],
      ['Stats', '/containers/worker/stats', null],
      ['Console', '/containers/worker/console', null],
      ['Details', '/containers/worker/details', null],
    ]);
  });

  it('draws a restart marker between runs and counts lines by level', async () => {
    const root = await mount();
    const send = (type: string, data?: unknown) => act(() => listeners['logs/local/abc123def4567890']({ topic: '', type, data }));
    await send('open');
    await send('lines', [
      { s: 'out', t: '2026-12-08T14:02:11Z', x: 'INFO worker starting' },
      { s: 'err', t: '2026-12-08T14:02:17Z', x: 'ERROR connect ECONNREFUSED' },
      { s: 'out', t: '2026-12-08T14:02:17Z', x: 'WARN retrying' },
    ]);
    await send('ended', { exitCode: 1, restarts: 3, policy: 'always' });
    expect(root.querySelector('.l.mark')!.textContent).toBe('worker stopped · exit 1');
    await send('resumed', { exitCode: 0, restarts: 4, policy: 'always' });
    const marks = root.querySelectorAll('.l.mark');
    expect(marks.length).toBe(1);
    expect(marks[0].textContent).toBe('Restarted · exit 1 · try 4 of ∞');
    expect(marks[0].classList.contains('warn')).toBe(true);

    expect([...root.querySelectorAll('.mchip')].map((c) => c.textContent)).toEqual(['All3', 'Warnings2', 'Errors1']);
    await act(() => root.querySelectorAll<HTMLButtonElement>('.mchip')[2].click());
    expect([...root.querySelectorAll('.mlogbox .l:not(.mark) .x')].map((x) => x.textContent)).toEqual(['ERROR connect ECONNREFUSED']);
    // Wrap is on by default on a phone.
    expect(root.querySelector('.mlogbox')!.classList.contains('wrap')).toBe(true);
    expect(root.querySelector('.mfollow')!.textContent).toBe('Following');
  });

  it('hides secret-looking environment values until tapped', async () => {
    expect(['DB_PASSWORD', 'API_TOKEN', 'S3_SECRET_KEY', 'SSH_KEY', 'APIKEY'].every((k) => SECRET_NAME.test(k))).toBe(true);
    expect(['KEYBOARD', 'QUEUE', 'TZ'].some((k) => SECRET_NAME.test(k))).toBe(false);
    const root = await mount('details');
    const env = [...root.querySelectorAll('[aria-label=Environment] .mkv')];
    expect(env.map((e) => e.textContent)).toEqual(['REDIS_URLredis://redis:6379/0', 'S3_SECRET_KEY••••••••••••', 'QUEUEjobs']);
    await act(() => (env[1] as HTMLButtonElement).click());
    expect(env[1].textContent).toBe('S3_SECRET_KEYhunter2');
    expect(root.querySelector('[aria-label=Environment] .mgnote')!.textContent).toBe('3 · tap to reveal secrets');
  });

  it("says the console waits while it's down", async () => {
    const root = await mount('console');
    expect(root.querySelector('.mbanner')!.textContent).toContain('worker keeps restarting');
    expect(root.querySelector<HTMLInputElement>('.mcmd input')!.disabled).toBe(true);
    expect(root.querySelector('.mhint')!.textContent).toContain('as root in /app');
  });

  it('opens the ⋯ sheet with the rest of the actions', async () => {
    const root = await mount();
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    const labels = [...root.querySelectorAll('[role=dialog] .malabel')].map((a) => a.firstChild!.textContent);
    expect(labels).toEqual(['Edit Compose file', 'Pull image and recreate', 'Download logs', 'Download filesystem (.tar)', 'Copy ID', 'Rename', 'Remove…']);
  });

  it("links Edit Compose file to the editor when the project's folder is one Docklet opens", async () => {
    locations.value = {};
    const labels = { 'com.docker.compose.project': 'media', 'com.docker.compose.service': 'worker', 'com.docker.compose.project.config_files': '/srv/stacks/media/compose.yaml' };
    vi.stubGlobal('fetch', async (url: string) => {
      if (url.endsWith('/containers/worker/json')) return json(inspect({ Config: { ...inspect().Config, Labels: labels } }));
      if (url.endsWith('/fs/locations')) return json({ folders: [{ t: 'host:stacks', name: 'stacks', path: '/srv/stacks' }], volumes: [], containers: [] });
      return json({});
    });
    // Straight to Logs: nothing has loaded the host's folders yet.
    const root = await mount('logs');
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    const edit = [...root.querySelectorAll<HTMLAnchorElement>('[role=dialog] a.maction')].find((a) => a.textContent?.includes('Edit Compose file'));
    expect(edit?.getAttribute('href')).toBe('/files/edit?t=host%3Astacks&path=%2Fmedia%2Fcompose.yaml');
  });
});

describe('container detail on a desktop', () => {
  beforeEach(() => {
    narrow.value = false;
  });
  afterEach(() => {
    jobs.value = {};
  });

  const menu = async (root: HTMLElement) => {
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    return [...document.querySelectorAll<HTMLButtonElement>('.menu [role=menuitem]')];
  };

  it("pulls a Compose container's image, then redeploys its project", async () => {
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      if (url.endsWith('/containers/worker/json')) return json(inspect());
      if (url.endsWith('/pull')) return json({ id: 'p1', state: 'running' }, 202);
      return json({});
    });
    const root = await mount();
    const items = await menu(root);
    expect(items.map((b) => b.textContent)).toEqual(['Copy ID', 'Download logs', 'Download filesystem (.tar)', 'Pull image and recreate', 'Remove…']);
    await act(async () => items[3].click());
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(calls).toContain('POST /api/hosts/local/pull');
    expect(calls.some((c) => c.endsWith('/redeploy'))).toBe(false);
    // The redeploy waits for the pull to finish.
    await act(async () => {
      jobs.value = { p1: { id: 'p1', state: 'done' } as Job };
    });
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(calls).toContain('POST /api/hosts/local/stacks/media/redeploy');
  });

  it("leaves it out for a container that isn't part of a Compose project", async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      if (url.endsWith('/containers/worker/json')) return json(inspect({ Config: { ...inspect().Config, Labels: {} } }));
      return json({});
    });
    const root = await mount();
    expect((await menu(root)).map((b) => b.textContent)).toEqual(['Copy ID', 'Download logs', 'Download filesystem (.tar)', 'Remove…']);
  });
});

describe('Pull image and recreate', () => {
  afterEach(() => {
    jobs.value = {};
  });

  it('still redeploys when the pull has finished before the request returns', async () => {
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      // An image that's already up to date: the job's done event beats the response.
      if (url.endsWith('/pull')) {
        jobs.value = { p1: { id: 'p1', state: 'done' } as Job };
        return json({ id: 'p1', state: 'running' }, 202);
      }
      return json({});
    });
    await pullAndRecreate('local', 'acme/worker:2.3', 'media');
    await new Promise((r) => setTimeout(r, 0));
    expect(calls).toEqual(['POST /api/hosts/local/pull', 'POST /api/hosts/local/stacks/media/redeploy']);
  });
});

describe("Docklet's own container page", () => {
  beforeEach(() => {
    hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: { ...st, self: 'abc123def4567890' } }];
    vi.stubGlobal('fetch', async (url: string) => {
      if (url.endsWith('/containers/worker/json')) return json(inspect({ State: { ...inspect().State, Status: 'running', Running: true, Restarting: false } }));
      return json({});
    });
  });

  it("on a desktop, has no Stop, Remove, Pull image and recreate or console", async () => {
    narrow.value = false;
    const root = await mount('console');
    const stop = [...root.querySelectorAll<HTMLButtonElement>('.buttons > button')].find((b) => b.textContent === 'Stop')!;
    expect(stop.disabled).toBe(true);
    expect(root.querySelector('.empty h3')!.textContent).toBe("No console for Docklet's containers");
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    const items = [...document.querySelectorAll<HTMLButtonElement>('.menu [role=menuitem]')];
    expect(items.map((b) => b.textContent)).toEqual(['Copy ID', 'Download logs', 'Download filesystem (.tar)', 'Remove…']);
    expect(items[3].disabled).toBe(true);
  });

  it('on a phone, the same', async () => {
    const root = await mount('console');
    const stop = [...root.querySelectorAll<HTMLButtonElement>('.mdacts > button')].find((b) => b.textContent === 'Stop')!;
    expect(stop.disabled).toBe(true);
    expect(root.querySelector('.mbanner b')!.textContent).toBe("No console for Docklet's containers");
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    const items = [...root.querySelectorAll<HTMLElement>('[role=dialog] .maction')];
    const label = (a: HTMLElement) => a.querySelector('.malabel')!.firstChild!.textContent;
    expect(items.map(label)).not.toContain('Pull image and recreate');
    const off = items.filter((a) => (a as HTMLButtonElement).disabled).map(label);
    expect(off).toEqual(expect.arrayContaining(['Rename', 'Remove…']));
  });

  it("treats another container in Docklet's project, like Caddy, the same", async () => {
    narrow.value = false;
    // worker is in project media; say Docklet's own container is elsewhere in it.
    hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: { ...st, self: 'f00', selfProject: 'media' } }];
    const root = await mount();
    const stop = [...root.querySelectorAll<HTMLButtonElement>('.buttons > button')].find((b) => b.textContent === 'Stop')!;
    expect(stop.disabled).toBe(true);
    expect(stop.title).toBe('Part of Docklet. Stop, remove or update it on the host, with docker compose.');
  });
});
