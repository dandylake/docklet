import { afterEach, describe, expect, it } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { OfflineBanner, pauseActions } from './OfflineBanner';
import { DialogHost } from './Dialog';
import { type Host, awayHost, currentHost, hosts } from '../lib/hosts';
import { navigate } from '../lib/router';

const pi: Host = {
  id: 'pi1',
  name: 'pi-garage',
  local: false,
  state: 'offline',
  lastSeen: new Date(Date.now() - 3 * 86400_000).toISOString(),
  status: { reachable: true, dockerHost: '', agentVersion: '1.0.0' },
};
const local: Host = { id: 'local', name: 'homelab-01', local: true, state: 'local', status: { reachable: true, dockerHost: '', agentVersion: '1.0.0' } };

function mount(node: preact.VNode) {
  const root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(node, root));
  return root;
}

afterEach(() => {
  document.body.innerHTML = '';
  hosts.value = undefined;
  currentHost.value = 'local';
});

describe('OfflineBanner', () => {
  it("shows over an away host's pages, not over Settings or other hosts", () => {
    hosts.value = [local, pi];
    currentHost.value = 'pi1';
    navigate('/containers');
    const root = mount(<OfflineBanner />);
    expect(root.textContent).toContain('pi-garage is offline. Last seen 3 days ago. Showing its last known state; actions are paused.');
    act(() => navigate('/settings/hosts'));
    expect(root.textContent).toBe('');
    act(() => navigate('/'));
    expect(awayHost.value?.id).toBe('pi1');
    act(() => {
      currentHost.value = 'local';
    });
    expect(root.textContent).toBe('');
    act(() => {
      currentHost.value = 'pi1';
      hosts.value = [local, { ...pi, state: 'reconnecting' }];
    });
    expect(root.textContent).toContain('pi-garage is reconnecting.');
    act(() => {
      hosts.value = [local, { ...pi, state: 'online' }];
    });
    expect(root.textContent).toBe('');
  });

  it('opens the troubleshooting note', () => {
    hosts.value = [local, pi];
    currentHost.value = 'pi1';
    navigate('/images');
    const root = mount(
      <>
        <OfflineBanner />
        <DialogHost />
      </>,
    );
    act(() => root.querySelector<HTMLButtonElement>('button')!.click());
    const dlg = document.querySelector('[role=dialog]')!;
    expect(dlg.textContent).toContain('docker logs docklet-agent');
  });
});

describe('pauseActions', () => {
  it("stops a page's buttons but not filters or ones marked keep", () => {
    let clicked = '';
    const root = mount(
      <main onClickCapture={pauseActions}>
        <button class="btn" onClick={() => (clicked += 'restart ')}>Restart</button>
        <button class="btn keep" onClick={() => (clicked += 'keep ')}>Keep</button>
        <button onClick={() => (clicked += 'filter ')}>Running</button>
      </main>,
    );
    root.querySelectorAll('button').forEach((b) => b.click());
    expect(clicked).toBe('keep filter ');
  });
});
