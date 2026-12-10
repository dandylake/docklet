import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { DEFAULTS } from '../../lib/settings';
import { location$ } from '../../lib/router';
import { DialogHost } from '../../components/Dialog';
import { Settings } from './Settings';
import { type DockletRun, POLL_MS, showRun } from './UpdateDocklet';

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

let version = '0.4.0';
let run: DockletRun | null = null;
let down = false; // the panel is restarting
let posts = 0;

const running = (): DockletRun => ({
  state: 'running',
  target: '0.5.0',
  from: '0.4.0',
  startedAt: new Date().toISOString(),
  hosts: [
    { id: 'h1', name: 'nas', state: 'restarting', from: 'ghcr.io/dandylake/docklet:0.4.0', to: 'ghcr.io/dandylake/docklet:0.5.0' },
    { id: 'h2', name: 'pi', state: 'skipped', message: "Offline. Update it once it's back." },
    { id: 'local', name: 'local', local: true, state: 'waiting' },
  ],
});

beforeEach(() => {
  version = '0.4.0';
  run = null;
  down = false;
  posts = 0;
  history.replaceState(null, '', '/settings/general');
  location$.value = { path: window.location.pathname, search: window.location.search };
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const url = new URL(input, 'http://x');
    if (down) throw new TypeError('Failed to fetch');
    if (url.pathname === '/api/settings') return json({ settings: DEFAULTS, defaultDisplayName: 'homelab-01', fixed: {}, storage: { metricsHours: 24, events: 1000, activity: { path: '/state/a', size: 1, cap: 2 } } });
    if (url.pathname === '/api/updates') return json({ state: 'available', current: '0.4.0', dev: false, latest: '0.5.0', checkedAt: new Date().toISOString(), enabled: true });
    if (url.pathname === '/api/updates/docklet' && init?.method === 'POST') {
      posts++;
      run = running();
      return json({ version, run }, 202);
    }
    if (url.pathname === '/api/updates/docklet') return json({ version, run });
    if (url.pathname === '/api/session') return json({ authenticated: false, needsSetup: false, hostName: 'homelab-01' });
    return json({}, 404);
  });
});

let roots: HTMLElement[] = [];
afterEach(() => {
  for (const r of roots) act(() => render(null, r));
  roots = [];
  document.body.innerHTML = '';
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));

async function mount() {
  const root = document.createElement('div');
  roots.push(root);
  document.body.appendChild(root);
  act(() =>
    render(
      <>
        <Settings section="general" />
        <DialogHost />
      </>,
      root,
    ),
  );
  await wait();
  await wait();
  return root;
}

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text) as HTMLButtonElement;
const click = (el: Element) => act(() => (el as HTMLElement).click());

describe('Update Docklet', () => {
  it('asks first, then shows each host as it goes', async () => {
    const root = await mount();
    const btn = button(root, 'Update Docklet');
    expect(btn).toBeTruthy();
    expect(btn.className).toContain('primary'); // 0.5.0 is available
    await click(btn);
    const dialog = document.querySelector('[role=dialog]')!;
    expect(dialog.textContent).toContain('Docklet pulls its newest image (0.5.0) on each host');
    expect(posts).toBe(0);
    await click(button(dialog, 'Update Docklet'));
    await wait();
    expect(posts).toBe(1);
    const prog = root.querySelector('[aria-label="Update Docklet"]')!;
    expect(prog.textContent).toContain('Updating Docklet…');
    const rows = [...prog.querySelectorAll('li')].map((li) => li.textContent);
    expect(rows[0]).toBe('nasRestarting its agentghcr.io/dandylake/docklet:0.4.0 → ghcr.io/dandylake/docklet:0.5.0');
    expect(rows[1]).toBe("piSkippedOffline. Update it once it's back.");
    expect(rows[2]).toBe('localWaiting');
    expect(button(root, 'Updating…').disabled).toBe(true);
  });

  it('rides out the panel restarting and reloads once it answers', async () => {
    run = running();
    const reload = vi.fn();
    vi.stubGlobal('location', { ...window.location, reload });
    const root = await mount();
    expect(root.querySelector('[aria-label="Update Docklet"]')).toBeTruthy();
    down = true;
    await wait(POLL_MS + 50);
    expect(root.querySelector('[aria-label="Update Docklet"]')!.textContent).toContain('Docklet is restarting on its new image…');
    expect(reload).not.toHaveBeenCalled();
    down = false;
    version = '0.5.0';
    await wait(POLL_MS + 50);
    expect(reload).toHaveBeenCalled();
  });

  it('keeps a finished run on the page for a day', () => {
    const done = { ...running(), state: 'done' as const, finishedAt: new Date(Date.now() - 3600_000).toISOString() };
    expect(showRun(done)).toBe(true);
    expect(showRun({ ...done, finishedAt: new Date(Date.now() - 25 * 3600_000).toISOString() })).toBe(false);
    expect(showRun(null)).toBe(false);
  });
});
