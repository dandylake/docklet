import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { HostSub, HostSwitcher, switchHost } from './HostSwitcher';
import { type Host, checkCurrentHost, containerHref, currentHost, hostFromQuery, hosts, withHost } from '../lib/hosts';
import { editorHref, locationHref } from '../lib/files';
import { navigate, path, query } from '../lib/router';

const host = (id: string, name: string, more: Partial<Host> = {}): Host => ({
  id,
  name,
  local: id === 'local',
  state: id === 'local' ? 'local' : 'online',
  status: { reachable: true, dockerHost: '', agentVersion: '1.0.0', containers: 3 },
  ...more,
});

const one = [host('local', 'homelab-01')];
const two = [host('local', 'homelab-01'), host('h2', 'nas-02', { status: { reachable: true, dockerHost: '', agentVersion: '1.0.0', containers: 12 } })];

function mount(node: preact.VNode) {
  const root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(node, root));
  return root;
}

beforeEach(() => {
  currentHost.value = 'local';
  navigate('/');
});

afterEach(() => {
  document.body.innerHTML = '';
  hosts.value = undefined;
});

describe('links between hosts', () => {
  it('carry ?host= only when there is more than one host', () => {
    hosts.value = one;
    expect(containerHref('web', 'logs')).toBe('/containers/web/logs');
    expect(locationHref('vol:data')).toBe('/files?t=vol%3Adata');
    hosts.value = two;
    expect(containerHref('web', 'logs', 'h2')).toBe('/containers/web/logs?host=h2');
    expect(containerHref('web')).toBe('/containers/web?host=local');
    expect(editorHref('srv', '/a.yml', 'h2')).toBe('/files/edit?t=srv&path=%2Fa.yml&host=h2');
    expect(withHost('/containers?project=x', 'h2')).toBe('/containers?project=x&host=h2');
  });

  it('switch the current host when they name one, but not on Activity', () => {
    hosts.value = two;
    hostFromQuery('/settings/activity', new URLSearchParams('host=h2'));
    expect(currentHost.value).toBe('local');
    hostFromQuery('/containers/web', new URLSearchParams('host=gone'));
    expect(currentHost.value).toBe('local');
    hostFromQuery('/containers/web', new URLSearchParams('host=h2'));
    expect(currentHost.value).toBe('h2');
    hostFromQuery('/', new URLSearchParams('host=local'));
    expect(currentHost.value).toBe('local');
  });

  it('fall back to a host that exists, and remember the choice', () => {
    currentHost.value = 'revoked1';
    hosts.value = two;
    checkCurrentHost();
    expect(currentHost.value).toBe('local');
    // No built-in agent (DOCKLET_LOCAL_AGENT=off): the first remote host.
    currentHost.value = 'local';
    hosts.value = [two[1]];
    checkCurrentHost();
    expect(currentHost.value).toBe('h2');
    expect(localStorage.getItem('docklet.host')).toBe('h2');
  });
});

describe('HostSwitcher', () => {
  it('is the plain name with one host', () => {
    hosts.value = one;
    const root = mount(<HostSwitcher host="local" />);
    expect(root.textContent).toBe('homelab-01');
    expect(root.querySelector('button')).toBeNull();
    const sub = mount(<HostSub host="local">3 images</HostSub>);
    expect(sub.textContent).toBe('3 images');
  });

  it('opens a menu of hosts with two, and switches', () => {
    hosts.value = two;
    const sub = mount(<HostSub host="local">3 images</HostSub>);
    expect(sub.textContent).toBe('homelab-01 · 3 images');
    const root = mount(<HostSwitcher host="local" />);
    const btn = root.querySelector('button')!;
    expect(btn.getAttribute('aria-label')).toBe('Host: homelab-01. Switch host');
    act(() => btn.click());
    const items = [...document.querySelectorAll<HTMLButtonElement>('[role=menuitemradio]')];
    expect(items.map((b) => b.textContent)).toEqual(['homelab-01Local · 3 containers', 'nas-02Remote · 12 containers']);
    expect(items[0].getAttribute('aria-checked')).toBe('true');
    act(() => items[1].click());
    expect(currentHost.value).toBe('h2');
  });

  it("leaves a container's page and a Files location for the list", () => {
    hosts.value = two;
    navigate('/containers/web/logs?host=local');
    switchHost('h2');
    expect(path.value).toBe('/containers');
    expect(currentHost.value).toBe('h2');
    navigate('/files?t=srv&path=%2Fa&host=h2');
    switchHost('local');
    expect(path.value + window.location.search).toBe('/files');
    navigate('/images?host=local&q=x');
    switchHost('h2');
    expect(query.value.get('host')).toBeNull();
    expect(query.value.get('q')).toBe('x');
  });
});
