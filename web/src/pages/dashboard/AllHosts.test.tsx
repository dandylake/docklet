import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { type Host, allHostsChosen, hosts } from '../../lib/hosts';
import { navigate } from '../../lib/router';
import { Dashboard } from './Dashboard';

const st = { reachable: true, dockerHost: '', agentVersion: '1.0.0', dockerVersion: '27.3.1' };
const list: Host[] = [
  { id: 'local', name: 'homelab-01', local: true, state: 'local', status: { ...st, containers: 2 } },
  { id: 'pi1', name: 'pi-garage', local: false, state: 'offline', lastSeen: new Date(Date.now() - 3 * 86400e3).toISOString(), status: { ...st, containers: 1 } },
];
const ctr = (id: string, kind: string, attention = false) => ({ id, name: id, image: 'img', kind, state: kind === 'running' ? 'running' : 'exited', attention, ports: [], restartCount: 0, memLimit: 0 });
const issue = (id: string, tone: 'red' | 'amber', since: number) => ({ id, name: id, image: 'img', kind: 'x', problem: tone === 'red' ? 'Crash loop' : 'Unhealthy', tone, detail: 'd', restarts: 1, since, action: 'restart' });

afterEach(() => {
  document.body.innerHTML = '';
  hosts.value = undefined;
  allHostsChosen.value = false;
  vi.unstubAllGlobals();
});

describe('All hosts dashboard', () => {
  it('shows a strip per host and Needs attention merged with a Host column', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
      if (url === '/api/hosts/local/containers') return json([ctr('web', 'running'), ctr('worker', 'crashloop', true)]);
      if (url === '/api/hosts/pi1/containers') return json([ctr('cam', 'exited', true)], 200);
      if (url === '/api/hosts/local/attention') return json([issue('worker', 'red', Date.now() - 60e3)]);
      if (url === '/api/hosts/pi1/attention') return json([issue('cam', 'amber', Date.now() - 600e3)]);
      if (url.includes('/metrics')) return json({ error: 'offline', code: 'agent_offline' }, 503);
      return json({});
    });
    hosts.value = list;
    allHostsChosen.value = true;
    navigate('/');
    const root = document.createElement('div');
    document.body.appendChild(root);
    await act(async () => render(<Dashboard />, root));
    await act(() => new Promise((r) => setTimeout(r, 20)));

    const strips = [...root.querySelectorAll<HTMLAnchorElement>('a.hoststrip')];
    expect(strips.map((a) => a.getAttribute('href'))).toEqual(['/?host=local', '/?host=pi1']);
    expect(strips[0].textContent).toContain('Running1 / 2');
    expect(strips[1].className).toContain('away');
    expect(strips[1].textContent).toContain('Remote · last seen 3 days ago');
    expect(root.querySelector('.allhead')!.textContent).toContain('2 hosts · 1 offline · 3 containers');

    const rows = [...root.querySelectorAll('.atable tbody tr')];
    expect(rows.map((r) => r.querySelectorAll('td')[1].textContent)).toEqual(['homelab-01', 'pi-garage']);
    expect(root.querySelector('.atable a')!.getAttribute('href')).toBe('/containers/worker?host=local');
    // The offline host's action waits for it.
    expect(rows[1].querySelector<HTMLButtonElement>('button')!.disabled).toBe(true);
  });
});
