import { afterEach, describe, expect, it } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { type Notice, showNotice } from './notices';
import { dismiss, toasts } from '../components/Toasts';
import { hosts } from './hosts';
import { DialogHost, closeAllDialogs } from '../components/Dialog';

const st = { reachable: true, dockerHost: '', agentVersion: '1.0.0' };
const base = { n: 1, host: 'h2', hostName: 'nas-02', at: 0, id: '', name: '' };

afterEach(() => {
  toasts.value.forEach((t) => dismiss(t.id));
  hosts.value = undefined;
  closeAllDialogs();
  document.body.innerHTML = '';
});

describe('notices', () => {
  it("say a container's host and open its logs", () => {
    hosts.value = [
      { id: 'local', name: 'homelab-01', local: true, state: 'local', status: st },
      { id: 'h2', name: 'nas-02', local: false, state: 'online', status: st },
    ];
    showNotice({ ...base, kind: 'oom', level: 'error', id: 'c1', name: 'imgproxy', title: 'imgproxy ran out of memory' } as Notice);
    const t = toasts.value[0];
    expect(t.kind).toBe('err');
    expect(t.body).toBe('On nas-02.');
    expect(t.action?.label).toBe('View logs');
  });

  it("about a host's agent, name it once and offer Troubleshoot rather than logs", async () => {
    const root = document.createElement('div');
    document.body.appendChild(root);
    render(<DialogHost />, root);
    hosts.value = [
      { id: 'local', name: 'homelab-01', local: true, state: 'local', status: st },
      { id: 'h2', name: 'nas-02', local: false, state: 'online', status: st },
    ];
    showNotice({ ...base, kind: 'offline', level: 'warn', title: 'nas-02 is offline', body: "Its agent hasn't been heard from for 5 minutes." });
    showNotice({ ...base, n: 2, kind: 'online', level: 'info', title: 'nas-02 is back online' });
    const [off, on] = [...toasts.value].sort((a, b) => a.id - b.id);
    expect(off.kind).toBe('warn');
    expect(off.body).toBe("Its agent hasn't been heard from for 5 minutes.");
    expect(off.action?.label).toBe('Troubleshoot');
    await act(() => off.action!.run());
    expect(document.querySelector('[role=dialog]')?.textContent).toContain('nas-02 is offline');
    expect(on.kind).toBe('ok');
    expect(on.action).toBeUndefined();
  });
});
