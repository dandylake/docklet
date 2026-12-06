import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { type Host, hosts } from '../../lib/hosts';
import { HostsSettings, hostConnection } from './Hosts';

const now = Date.parse('2026-12-05T12:00:00Z');
const list: Host[] = [
  {
    id: 'local', name: 'homelab-01', local: true, state: 'local',
    status: { reachable: true, dockerHost: 'unix:///var/run/docker.sock', dockerVersion: '27.3.1', agentVersion: '1.0.0', containers: 14, cpu: 23.2, memUsed: 6.1 * 2 ** 30 },
  },
  {
    id: 'h7k2m9xq', name: 'nas-01', local: false, state: 'online', connectedAt: new Date(now - 6 * 86400e3).toISOString(), latencyMs: 18.3, joinedAt: '2026-11-18T10:00:00Z',
    status: { reachable: true, dockerHost: 'unix:///var/run/docker.sock', dockerVersion: '26.1.4', agentVersion: '1.0.0', containers: 6, cpu: 4, memUsed: 2.3 * 2 ** 30 },
  },
  {
    id: 'p1garage', name: 'pi-garage', local: false, state: 'offline', lastSeen: new Date(now - 3 * 86400e3).toISOString(), joinedAt: '2026-10-02T10:00:00Z', updateAvailable: true,
    status: { reachable: false, dockerHost: '', dockerVersion: '25.0.3', agentVersion: '0.9.2' },
  },
];

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('Settings · Hosts', () => {
  it('describes each connection as the board does', () => {
    expect(hostConnection(list[0], now)).toBe('Local');
    expect(hostConnection(list[1], now)).toBe('Connected 6d · 18 ms');
    expect(hostConnection(list[2], now)).toBe('Last seen 3 days ago');
  });

  it('lists hosts and makes a join command', async () => {
    const calls: string[] = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
      if (url === '/api/hosts' && init?.method === 'POST')
        return json({ id: 'j1', token: 'djt_abc', expiresAt: new Date(Date.now() + 30 * 60e3).toISOString(), panel: 'https://docklet.example.com', panelFrom: 'settings', image: 'ghcr.io/dandylake/docklet:1.0.0' }, 201);
      if (url === '/api/hosts') return json(list);
      if (url.startsWith('/api/hosts/joins/')) return init?.method === 'DELETE' ? new Response(null, { status: 204 }) : json({ state: 'waiting' });
      return json({});
    });
    hosts.value = list;
    const root = document.createElement('div');
    document.body.appendChild(root);
    await act(async () => render(<HostsSettings />, root));
    const rows = [...root.querySelectorAll('tbody tr')].map((r) => r.textContent);
    expect(rows[0]).toContain('homelab-01This machine · built-in agent');
    expect(rows[0]).toContain('23% · 6.1 GB');
    expect(rows[2]).toContain('Offline');
    expect(rows[2]).toContain('Update available');
    expect(root.querySelectorAll('tbody tr')[0].textContent).not.toContain('Revoke');

    const add = [...root.querySelectorAll('button')].find((b) => b.textContent?.includes('Add host'))!;
    await act(async () => add.click());
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    const pre = root.querySelector('pre')!;
    expect(pre.textContent).toContain('--name host-4 --token djt_abc');
    const input = root.querySelector<HTMLInputElement>('.addhost input.input')!;
    await act(async () => {
      input.value = 'nas-02';
      input.dispatchEvent(new Event('input'));
    });
    expect(root.querySelector('pre')!.textContent).toContain('--name nas-02 --token djt_abc');
    expect(root.textContent).toContain('Waiting for nas-02 to connect…');
    expect(root.textContent).toMatch(/Single-use token · expires in (29:5\d|30:00)/);

    const cancel = [...root.querySelectorAll('button')].find((b) => b.textContent?.includes('Cancel'))!;
    await act(async () => cancel.click());
    expect(calls).toContain('DELETE /api/hosts/joins/j1');
  });

  it('shows the join and no name problem once the agent connects', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let joined = false;
    const after = [...list, { ...list[1], id: 'n2', name: 'nas-02' }];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
      if (url === '/api/hosts' && init?.method === 'POST')
        return json({ id: 'j1', token: 'djt_abc', expiresAt: new Date(Date.now() + 30 * 60e3).toISOString(), panel: 'https://docklet.example.com', panelFrom: 'settings', image: 'i' }, 201);
      if (url === '/api/hosts') return json(joined ? after : list);
      if (url.startsWith('/api/hosts/joins/')) return json(joined ? { state: 'joined', host: { id: 'n2', name: 'nas-02' } } : { state: 'waiting' });
      return json({});
    });
    hosts.value = list;
    const root = document.createElement('div');
    document.body.appendChild(root);
    await act(async () => render(<HostsSettings />, root));
    await act(async () => [...root.querySelectorAll('button')].find((b) => b.textContent?.includes('Add host'))!.click());
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    const input = root.querySelector<HTMLInputElement>('.addhost input.input')!;
    await act(async () => {
      input.value = 'nas-02';
      input.dispatchEvent(new Event('input'));
    });
    joined = true;
    await act(async () => void vi.advanceTimersByTime(5000));
    await act(async () => new Promise((r) => setTimeout(r, 10)));
    expect(root.textContent).toContain("nas-02 joined. It's in the list below.");
    expect(root.textContent).not.toContain("There's already a host called nas-02");
  });
});

