import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { ActivityEntry, ActivityPage } from '../../lib/activity';
import { type Host, hosts } from '../../lib/hosts';
import { location$ } from '../../lib/router';
import { session } from '../../lib/session';
import { DEFAULTS, type Settings as S, settings } from '../../lib/settings';
import { narrow } from '../../lib/viewport';
import { closeAllDialogs, DialogHost } from '../../components/Dialog';
import { bars } from '../../components/MobileShell';
import { Settings } from './Settings';
import type { SessionView } from './Settings';

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));
const qa = (sel: string) => [...document.querySelectorAll<HTMLElement>(sel)];
const byText = (sel: string, text: string) => qa(sel).find((b) => b.textContent?.includes(text))!;
const row = (text: string) => byText('.msrow', text);

const now = new Date();
const at = (daysBack: number, h: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() - daysBack, h, 0, 0).toISOString();

let saved: S;
let calls: string[];
let root: HTMLElement;

const sessions: SessionView[] = [
  { id: 's1', browser: 'Safari', os: 'iOS', kind: 'phone', ip: '192.168.1.20', signedIn: at(0, 1), lastActive: at(0, 1), rememberedUntil: null, current: true },
  { id: 's2', browser: 'Chrome 131', os: 'Linux', kind: 'laptop', ip: '192.168.1.30', signedIn: at(2, 1), lastActive: at(1, 1), rememberedUntil: null, current: false },
];
const entries: ActivityEntry[] = [
  { time: at(0, 5), who: 'admin', type: 'containers', action: 'Restarted container', result: 'ok', target: 'nextcloud', host: 'homelab-01', ip: '192.168.1.20' },
  { time: at(0, 3), who: 'unknown', type: 'signin', action: 'Failed sign-in', result: 'failed', host: 'panel', ip: '45.155.204.11' },
  { time: at(1, 9), who: 'system', type: 'containers', action: 'Container exited', result: 'ok', target: 'backup-job', host: 'homelab-01' },
];

function go(url: string) {
  history.replaceState(null, '', url);
  location$.value = { path: window.location.pathname, search: window.location.search };
}

beforeEach(() => {
  narrow.value = true;
  saved = { ...DEFAULTS };
  settings.value = DEFAULTS;
  calls = [];
  session.value = {
    authenticated: true,
    email: 'admin@example.com',
    hostName: 'homelab-01',
    account: { email: 'admin@example.com', twoFactor: true, twoFactorAddedAt: at(30, 1), recoveryLeft: 2, recoveryTotal: 10, passwordChangedAt: at(40, 1), preset: false },
  };
  hosts.value = [{ id: 'local', name: 'homelab-01', state: 'local', local: true, status: { reachable: true, dockerHost: '', dockerVersion: '27.3.1', agentVersion: '1.0.0', containers: 14 } } as Host];
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const method = init.method ?? 'GET';
    calls.push(`${method} ${url.pathname}`);
    switch (url.pathname) {
      case '/api/settings':
        if (method === 'PUT') saved = JSON.parse(init.body as string) as S;
        return json({ settings: saved, defaultDisplayName: 'homelab-01', fixed: {}, storage: { metricsHours: 24, events: 1000, activity: { path: '/state/activity.jsonl', size: 4400, cap: 50 << 20 } } });
      case '/api/updates':
        return json({ state: 'up_to_date', current: '0.4.0', dev: false, latest: '0.4.0', checkedAt: now.toISOString(), enabled: true });
      case '/api/sessions':
        return json(sessions);
      case '/api/lockouts':
        return json([]);
      case '/api/connection':
        return json({ ip: '192.168.1.20', https: false, checks: [{ key: 'https', state: 'warn', title: 'Plain HTTP', detail: 'Fine on a trusted LAN.' }] });
      case '/api/activity': {
        const page: ActivityPage = { entries: url.searchParams.get('type') === 'signin' ? [] : entries, total: 3, file: { path: '/state/activity.jsonl', size: 4400, cap: 50 << 20, oldest: at(3, 1) }, hosts: ['homelab-01', 'panel'] };
        return json(page);
      }
      case '/api/hosts':
        if (method === 'POST') return json({ id: 'j1', token: 'djt_abc', expiresAt: new Date(Date.now() + 30 * 60e3).toISOString(), panel: 'https://docklet.example.com', panelFrom: 'settings', image: 'ghcr.io/dandylake/docklet:1.0.0' }, 201);
        return json(hosts.value);
    }
    if (url.pathname.startsWith('/api/hosts/joins/')) return json({ state: 'waiting' });
    return json({});
  });
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  act(() => closeAllDialogs());
  act(() => render(null, root));
  document.body.innerHTML = '';
  narrow.value = false;
  vi.unstubAllGlobals();
});

async function mount(section: string) {
  go('/settings/' + section);
  act(() =>
    render(
      <>
        <Settings section={section} />
        <DialogHost />
      </>,
      root,
    ),
  );
  await wait();
  await wait();
}

describe('Settings on a phone', () => {
  it('has its own header and keeps the tab bar', () => {
    expect(bars('/settings/general', false)).toEqual({ top: false, tabs: true });
  });

  it('Security lists the password, two-factor and sessions as rows', async () => {
    await mount('security');
    expect(document.querySelector('.msettings h1')?.textContent).toBe('Security');
    expect(row('Change password').textContent).toContain('admin@example.com');
    expect(row('Authenticator app').querySelector<HTMLElement>('[role=switch]')!.getAttribute('aria-checked')).toBe('true');
    // Two codes left is worth a warning.
    expect(row('Recovery codes').querySelector('.srvalue.amber')?.textContent).toBe('2 of 10 left');
    expect(row('Safari on iOS').textContent).toContain('This device');
    expect(row('Chrome 131 on Linux').querySelector('button')?.textContent).toBe('Sign out');
    expect(row('Plain HTTP').textContent).toContain('Fine on a trusted LAN.');

    act(() => row('Change password').click());
    expect(document.querySelector('[role=dialog]')?.textContent).toContain('Current password');
  });

  it('General saves each change as it is made', async () => {
    await mount('general');
    act(() => row('Show hidden files').querySelector<HTMLElement>('[role=switch]')!.click());
    await wait();
    expect(saved.showHidden).toBe(true);
    expect(calls.filter((c) => c === 'PUT /api/settings')).toHaveLength(1);

    act(() => row('Time format').click());
    act(() => byText('.maction', '12-hour').click());
    await wait();
    expect(saved).toMatchObject({ showHidden: true, timeFormat: '12h' });
    expect(row('Time format').textContent).toContain('12-hour');
  });

  it('Activity groups entries by day and opens one as a sheet', async () => {
    await mount('activity');
    const titles = qa('.msettings .mgtitle').map((h) => h.textContent);
    expect(titles).toEqual(expect.arrayContaining(['Today', 'Yesterday']));
    expect(row('Failed sign-in').querySelector('.srvalue')?.textContent).toBe('03:00');

    act(() => row('Container exited').click());
    const sheet = document.querySelector('[role=dialog]')!;
    expect(sheet.textContent).toContain('backup-job');
    expect(sheet.textContent).toContain('homelab-01');
    expect(row('Export CSV')).toBeTruthy();
  });

  it('Hosts makes a join token only when Add a host is tapped', async () => {
    await mount('hosts');
    expect(row('homelab-01').textContent).toContain('This server · built-in agent · 14 containers');
    expect(calls).not.toContain('POST /api/hosts');

    act(() => row('Add a host').click());
    await wait();
    await wait();
    expect(calls).toContain('POST /api/hosts');
    expect(document.querySelector('.srcode pre')?.textContent).toContain('djt_abc');
    expect(row('Waiting for').querySelector('button')?.textContent).toBe('Cancel');
  });
});
