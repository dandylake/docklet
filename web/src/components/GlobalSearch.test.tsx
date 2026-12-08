import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { hosts, type Host } from '../lib/hosts';
import { installRouter, location$, navigate, path } from '../lib/router';
import { recentSearches } from '../lib/search';
import { narrow } from '../lib/viewport';
import { SearchPage } from '../pages/search/Search';
import { GlobalSearch } from './GlobalSearch';

const host = (id: string, name: string, state: Host['state'] = 'online') => ({ id, name, state, local: id === 'local', status: {} }) as Host;
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const ctr = (name: string, image = 'x') => ({ id: name + '0000', name, image, imageId: 'sha256:' + image, kind: 'running', exitCode: 0, ports: null });

let root: HTMLElement;
const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const input = () => root.querySelector('input[type=search]') as HTMLInputElement;
const type = (text: string) =>
  act(() => {
    input().value = text;
    input().dispatchEvent(new Event('input', { bubbles: true }));
  });
const key = (k: string, target: EventTarget = input()) => act(() => void target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true })));
const text = () => root.textContent ?? '';
const rows = () => [...root.querySelectorAll('.sr-row, .msr-row')].map((r) => r.querySelector('.sr-name')?.textContent);
const click = (el: Element | null | undefined) => act(() => void (el as HTMLElement).click());
const button = (label: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim().startsWith(label));

/** The header box, and the page when the address is /search: what the app shows. */
function Shell() {
  return (
    <>
      {narrow.value ? null : <GlobalSearch />}
      {path.value === '/search' ? <SearchPage /> : null}
    </>
  );
}

beforeEach(() => {
  vi.useFakeTimers();
  navigate('/');
  narrow.value = false;
  recentSearches.value = [];
  hosts.value = [host('local', 'homelab-01', 'local'), host('nas', 'nas'), host('old', 'old-pi'), host('pi', 'pi', 'offline')];
  vi.stubGlobal('fetch', async (input: string) => {
    const url = new URL(input, 'http://x');
    if (url.pathname === '/api/templates') return json({ templates: [], dir: '' });
    const [, , , id, ...rest] = url.pathname.split('/');
    const route = rest.join('/');
    if (route === 'containers') return json(id === 'local' ? ['jelly', 'jellyfin', 'jellyseerr', 'my-jelly-1', 'my-jelly-2'].map((n) => ctr(n)) : []);
    if (route === 'docker/containers/json' || route === 'docker/images/json' || route === 'docker/networks') return json([]);
    if (route === 'docker/volumes') return json({ Volumes: [] });
    if (route === 'fs/find') {
      if (id === 'old') return json({ error: 'No such agent endpoint.', code: 'not_found' }, 404);
      const contents = url.searchParams.get('contents') === '1';
      const matches = id === 'nas' ? [{ t: 'host:media', path: '/films/jelly.nfo', type: 'file', by: 'name' }] : [];
      if (contents && id === 'local') matches.push({ t: 'host:files', path: '/stacks/compose.yaml', type: 'file', by: 'contents', lines: [{ n: 13, text: 'image: jellyfin/jellyfin' }] } as never);
      return json({ matches, stopped: id === 'nas', stoppedBy: 'time', contents: contents || undefined });
    }
    return json({}, 404);
  });
  root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(<Shell />, root));
});

afterEach(() => {
  act(() => render(null, root));
  document.body.innerHTML = '';
  vi.useRealTimers();
  vi.unstubAllGlobals();
  hosts.value = undefined;
  narrow.value = false;
});

describe('Global search', () => {
  it('takes focus on /, unless you are typing somewhere else', () => {
    key('/', document.body);
    expect(document.activeElement).toBe(input());
    input().blur();
    const other = document.body.appendChild(document.createElement('textarea'));
    other.focus();
    key('/', other);
    expect(document.activeElement).toBe(other);
  });

  it('opens the page from two characters, and the page follows the box', async () => {
    act(() => input().focus());
    type('j');
    expect(location$.value.path).toBe('/');
    type('je');
    expect(location$.value.path + location$.value.search).toBe('/search?q=je');
    type('jelly');
    expect(location$.value.search).toBe('?q=jelly');
    expect(document.activeElement).toBe(input());
    await tick(310);
    expect(text()).toContain('Results for “jelly”');
    expect(text()).toContain('Best match · container');
    expect(rows().slice(0, 3)).toEqual(['jelly', 'jellyfin', 'jellyseerr']); // three in All
    expect(text()).toContain('Show all 5 →');
    expect(text()).toContain('nas stopped after 3 s. Add more of the name to see the rest.');
    expect(text()).toContain('pi is offline, not searched.');
    expect(text()).toContain("old-pi can't search files: update its agent.");
  });

  it('shows one group whole, from Show all', async () => {
    navigate('/search?q=jelly');
    await tick(310);
    await click(button('Show all 5'));
    expect(location$.value.search).toBe('?q=jelly&show=containers');
    expect(rows()).toEqual(['jelly', 'jellyfin', 'jellyseerr', 'my-jelly-1', 'my-jelly-2']);
    expect(text()).toContain('Open Containers page →');
    expect(text()).not.toContain('Best match');
  });

  it('opens the highlighted row with Enter, and remembers the search', async () => {
    act(() => input().focus());
    type('jelly');
    await tick(310);
    key('ArrowDown');
    key('ArrowDown');
    key('ArrowUp');
    expect(root.querySelector('[aria-selected=true] .sr-name')?.textContent).toBe('jellyfin');
    key('Enter');
    expect(location$.value.path).toBe('/containers/jellyfin');
    expect(input().value).toBe('');
    expect(recentSearches.value).toEqual(['jelly']);
  });

  it('searches inside text files when asked, and shows the lines that matched', async () => {
    navigate('/search?q=jelly&show=data');
    await tick(310);
    expect(text()).toContain('jelly.nfo');
    expect(text()).not.toContain('compose.yaml');
    await click(button('Names and contents'));
    expect(location$.value.search).toBe('?q=jelly&show=data&contents=1');
    await tick(310);
    expect(text()).toContain('/stacks/compose.yaml');
    expect(root.querySelector('.sr-lines')?.textContent).toBe('13image: jellyfin/jellyfin');
    expect(root.querySelector('.sr-lines mark')?.textContent).toBe('jelly');
    expect(text()).toContain('nas stopped after 5 s. Make the search longer to see the rest.');
  });

  it('clears on Esc, then lets go of focus', async () => {
    act(() => input().focus());
    type('jelly');
    key('Escape');
    expect(input().value).toBe('');
    expect(location$.value.search).toBe('');
    expect(document.activeElement).toBe(input());
    key('Escape');
    expect(document.activeElement).not.toBe(input());
  });

  it('on a phone, is a page of its own with chips and Cancel', async () => {
    navigate('/containers');
    act(() => void (narrow.value = true));
    navigate('/search');
    await tick();
    expect(document.activeElement).toBe(input());
    type('jelly');
    await tick(310);
    expect([...root.querySelectorAll('.mchip')].map((c) => c.textContent)).toEqual(['All6', 'Containers5', 'Images0', 'Volumes0', 'Networks0', 'Data1', 'Templates0']);
    expect(rows().slice(0, 2)).toEqual(['jelly', 'jellyfin']); // two in All
    expect(text()).toContain('See all');
    installRouter(); // Back moves the router through popstate
    await click(button('Cancel'));
    await tick(10); // jsdom moves back on a timer
    expect(location$.value.path).toBe('/containers');
  });
});
