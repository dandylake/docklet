import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { Entry, Locations } from '../../lib/files';
import { currentHost, hosts, type Host } from '../../lib/hosts';
import { location$, navigate } from '../../lib/router';
import { Files } from './Files';

const e = (name: string, type: Entry['type'] = 'file'): Entry => ({ name, type, size: 10, mtime: 0, mode: 0o644, perm: '', uid: 0, gid: 0, owner: 'root', group: 'root' });
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const locs: Locations = { folders: [{ t: 'host:files', name: 'files', path: '/srv' }], volumes: [], containers: [{ t: 'ctr:distroless', id: 'distroless', name: 'distroless', image: 'x', browsable: true }] };

let searches: URLSearchParams[];
let stopped: boolean;
let root: HTMLElement;
const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const rowNames = () => [...root.querySelectorAll('tbody tr')].map((tr) => tr.querySelector('.fname')?.textContent);
const typeFilter = (text: string) =>
  act(() => {
    const box = root.querySelector('input[aria-label="Filter this folder"]') as HTMLInputElement;
    box.value = text;
    box.dispatchEvent(new Event('input', { bubbles: true }));
  });
const subfolders = () => act(() => (root.querySelector('[role=switch][aria-label="Search in subfolders"]') as HTMLElement).click());

beforeEach(() => {
  vi.useFakeTimers();
  searches = [];
  stopped = false;
  hosts.value = [{ id: 'local', name: 'homelab-01', state: 'local', local: true, status: {} } as Host];
  currentHost.value = 'local';
  vi.stubGlobal('fetch', async (input: string) => {
    const url = new URL(input, 'http://x');
    const route = url.pathname.replace('/api/hosts/local/', '');
    if (route === 'fs/locations') return json(locs);
    if (route === 'fs/list') return json({ path: url.searchParams.get('path'), real: '/srv/stacks', entries: [e('a.yaml'), e('b.yaml'), e('web', 'dir')] });
    if (route === 'fs/search') {
      searches.push(url.searchParams);
      if (url.searchParams.get('t') === 'ctr:distroless') return json({ error: 'no find', code: 'no_tools' }, 422);
      return json({ path: '/stacks', matches: [{ path: '/stacks/web/compose.yaml', type: 'file', size: 2048, mtime: 0 }, { path: '/stacks/old/compose', type: 'dir', size: 0, mtime: 0 }, { path: '/stacks/b.yaml', type: 'file', size: 10, mtime: 0 }], stopped });
    }
    return json({});
  });
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  act(() => render(null, root));
  document.body.innerHTML = '';
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const open = async (url: string) => {
  navigate(url);
  act(() => render(<Files />, root));
  await tick(10);
};

describe('Files from a search', () => {
  it('clears a filter that would hide the file', async () => {
    await open('/files?t=host:files&path=/stacks');
    typeFilter('xyz');
    navigate('/files?t=host:files&path=/stacks&select=b.yaml');
    await tick(10);
    expect((root.querySelector('input[aria-label="Select b.yaml"]') as HTMLInputElement)?.checked).toBe(true);
  });

  it('selects the file named by ?select=, then drops it from the address', async () => {
    await open('/files?t=host:files&path=/stacks&select=b.yaml');
    expect((root.querySelector('input[aria-label="Select b.yaml"]') as HTMLInputElement).checked).toBe(true);
    expect((root.querySelector('input[aria-label="Select a.yaml"]') as HTMLInputElement).checked).toBe(false);
    expect(location$.value.search).not.toContain('select');
  });
});

describe('Search in subfolders', () => {
  it('lists names found below the folder, by their path from it', async () => {
    await open('/files?t=host:files&path=/stacks');
    subfolders();
    typeFilter('compose');
    await tick(310);
    expect(Object.fromEntries(searches[0])).toEqual({ t: 'host:files', path: '/stacks', q: 'compose' });
    expect(rowNames()).toEqual(['b.yaml', 'old/compose', 'web/compose.yaml']);
    expect(root.textContent).toContain('3 matches below /stacks');
  });

  it('opens a found file in its folder, selected', async () => {
    await open('/files?t=host:files&path=/stacks');
    subfolders();
    typeFilter('compose');
    await tick(310);
    act(() => ([...root.querySelectorAll('.fname')].find((a) => a.textContent === 'web/compose.yaml') as HTMLElement).click());
    expect(location$.value.path + location$.value.search).toBe('/files?t=host%3Afiles&path=%2Fstacks%2Fweb&select=compose.yaml');
  });

  it('opens a file found in this very folder, selected in its listing', async () => {
    await open('/files?t=host:files&path=/stacks');
    subfolders();
    typeFilter('yaml');
    await tick(310);
    act(() => ([...root.querySelectorAll('.fname')].find((a) => a.textContent === 'b.yaml') as HTMLElement).click());
    await tick(10);
    expect(rowNames()).toEqual(['web', 'a.yaml', 'b.yaml']);
    expect((root.querySelector('input[aria-label="Select b.yaml"]') as HTMLInputElement).checked).toBe(true);
  });

  it('leaves what was selected in the listing behind', async () => {
    await open('/files?t=host:files&path=/stacks');
    act(() => (root.querySelector('input[aria-label="Select a.yaml"]') as HTMLInputElement).click());
    expect(root.textContent).toContain('1 selected');
    subfolders();
    typeFilter('yaml');
    await tick(310);
    expect(root.textContent).not.toContain('1 selected');
  });

  it('says when it stopped early', async () => {
    stopped = true;
    await open('/files?t=host:files&path=/stacks');
    subfolders();
    typeFilter('compose');
    await tick(310);
    expect(root.textContent).toContain('Stopped early, refine the search');
  });

  it("says when a container can't be searched", async () => {
    await open('/files?t=ctr:distroless&path=/');
    subfolders();
    typeFilter('conf');
    await tick(310);
    expect(root.textContent).toContain("Can't search this container");
  });
});
