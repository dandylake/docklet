import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { hosts, type Host } from '../lib/hosts';
import { location$, navigate } from '../lib/router';
import { GlobalSearch } from './GlobalSearch';

const host = (id: string, name: string, state: Host['state'] = 'online') => ({ id, name, state, local: id === 'local', status: {} }) as Host;
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const ctr = (name: string, image = 'x') => ({ id: name + '0000', name, image, kind: 'running' });

let root: HTMLElement;
const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const input = () => root.querySelector('input') as HTMLInputElement;
const type = (text: string) =>
  act(() => {
    input().value = text;
    input().dispatchEvent(new Event('input', { bubbles: true }));
  });
const key = (k: string, target: EventTarget = input()) => act(() => void target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true })));
const options = () => [...root.querySelectorAll('[role=option]')].map((o) => o.textContent);
const text = () => root.querySelector('[role=listbox]')?.textContent ?? '';

beforeEach(() => {
  vi.useFakeTimers();
  navigate('/');
  hosts.value = [host('local', 'homelab-01', 'local'), host('nas', 'nas'), host('old', 'old-pi'), host('pi', 'pi', 'offline')];
  vi.stubGlobal('fetch', async (input: string) => {
    const url = new URL(input, 'http://x');
    const [, , , id, ...rest] = url.pathname.split('/');
    const route = rest.join('/');
    if (route === 'containers') return json(id === 'local' ? ['jellyfin', 'jellyseerr', 'my-jelly-1', 'my-jelly-2', 'my-jelly-3', 'my-jelly-4'].map((n) => ctr(n)) : []);
    if (route === 'docker/images/json') return json([]);
    if (route === 'docker/volumes') return json({ Volumes: [] });
    if (route === 'fs/find') {
      if (id === 'old') return json({ error: 'No such agent endpoint.', code: 'not_found' }, 404);
      return json({ matches: id === 'nas' ? [{ t: 'host:media', path: '/films/jelly.nfo', type: 'file' }] : [], stopped: id === 'nas' });
    }
    return json({}, 404);
  });
  root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(<GlobalSearch />, root));
});

afterEach(() => {
  act(() => render(null, root));
  document.body.innerHTML = '';
  vi.useRealTimers();
  vi.unstubAllGlobals();
  hosts.value = undefined;
});

describe('GlobalSearch', () => {
  it('takes focus on /, unless you are typing somewhere else', () => {
    key('/', document.body);
    expect(document.activeElement).toBe(input());
    input().blur();
    const other = document.body.appendChild(document.createElement('textarea'));
    other.focus();
    key('/', other);
    expect(document.activeElement).toBe(other);
  });

  it('groups what it finds, and says what it could not search', async () => {
    act(() => input().focus());
    await tick();
    type('jelly');
    await tick(310);
    expect(options()[0]).toContain('jellyfin');
    expect(options().filter((o) => o?.includes('my-jelly-'))).toHaveLength(3); // five containers shown
    expect(text()).toContain('Containers');
    expect(text()).toContain('1 more, refine the search');
    expect(text()).toContain('Files');
    expect(text()).toContain('jelly.nfo');
    expect(text()).toContain('Stopped early on nas');
    expect(text()).toContain('pi is offline');
    expect(text()).toContain("old-pi can't search files: update its agent");
  });

  it('opens the highlighted hit with Enter, moved with the arrows', async () => {
    act(() => input().focus());
    await tick();
    type('jelly');
    await tick(310);
    key('ArrowDown');
    key('ArrowDown');
    key('ArrowUp');
    expect(root.querySelector('[aria-selected=true]')?.textContent).toContain('jellyseerr');
    key('Enter');
    expect(location$.value.path).toBe('/containers/jellyseerr');
    expect(input().value).toBe('');
  });

  it('clears on Esc, then lets go of focus', async () => {
    act(() => input().focus());
    type('jelly');
    key('Escape');
    expect(input().value).toBe('');
    expect(document.activeElement).toBe(input());
    key('Escape');
    expect(document.activeElement).not.toBe(input());
  });
});
