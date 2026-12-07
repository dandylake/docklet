import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { hosts } from '../../lib/hosts';
import { navigate } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import { DialogHost, closeAllDialogs } from '../../components/Dialog';
import { Dashboard } from './Dashboard';

const st = { reachable: true, dockerHost: '', agentVersion: '1.0.0', dockerVersion: '27.3.1' };
const ctr = (id: string, kind: string, attention = false) => ({ id, name: id, image: 'img', kind, state: kind === 'running' ? 'running' : 'exited', attention, ports: [], restartCount: 0, memLimit: 0 });
const issue = { id: 'worker', name: 'worker', image: 'acme/worker:2.3', kind: 'crashloop', problem: 'Crash loop', tone: 'red', detail: 'Exit 1 · 4 restarts in 10 min', restarts: 4, since: Date.now() - 60e3, action: 'stop' };

afterEach(() => {
  closeAllDialogs();
  document.body.innerHTML = '';
  hosts.value = undefined;
  narrow.value = false;
  vi.unstubAllGlobals();
});

describe('mobile Home', () => {
  it('sums the containers up, lists what needs attention and opens its quick actions', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
      if (url === '/api/hosts/local/containers') return json([ctr('web', 'running'), ctr('db', 'running'), ctr('cache', 'unhealthy', true), ctr('worker', 'crashloop', true), ctr('old', 'exited')]);
      if (url === '/api/hosts/local/attention') return json([issue]);
      if (url.includes('/events/recent')) return json([{ seq: 1, t: Date.now(), type: 'container', id: 'worker', object: 'worker', what: 'restarted ×4', tone: 'bad' }]);
      if (url.includes('/diskusage')) return json({ at: 0 });
      return json({});
    });
    hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: { ...st, containers: 5 } }];
    narrow.value = true;
    navigate('/');
    const root = document.createElement('div');
    document.body.appendChild(root);
    await act(async () =>
      render(
        <>
          <Dashboard />
          <DialogHost />
        </>,
        root,
      ),
    );
    await act(() => new Promise((r) => setTimeout(r, 20)));

    const sum = root.querySelector<HTMLAnchorElement>('.msum')!;
    expect(sum.textContent).toContain('2 need attention');
    expect(sum.textContent).toContain('3 of 5 running · 1 stopped');
    expect(sum.querySelector('.mlegend')!.textContent).toBe('2 healthy1 unhealthy1 down');
    expect(sum.getAttribute('href')).toBe('/containers?state=attention');

    const card = root.querySelector('.missue')!;
    expect(card.textContent).toContain('workerCrash loop');
    expect(card.querySelector('.mact')!.textContent).toBe('Stop');
    expect(root.querySelector('.mevents li')!.textContent).toContain('worker restarted ×4');
    expect(root.querySelector('.mreclaim')!.textContent).toContain('Not calculated yet');

    await act(() => card.querySelector<HTMLButtonElement>('.mopen')!.click());
    const sheet = root.querySelector('[role=dialog]')!;
    expect(sheet.getAttribute('aria-label')).toBe('worker');
    expect(sheet.querySelector('.simage')!.textContent).toBe('acme/worker:2.3');
    expect(sheet.querySelector('.sprimary')!.textContent).toBe('Stop restarting');
    expect([...sheet.querySelectorAll('.qgrid a')].map((a) => a.getAttribute('href'))).toEqual([
      '/containers/worker',
      '/containers/worker/console',
      '/files?t=ctr%3Aworker',
      '/containers/worker/details',
    ]);
  });
});
