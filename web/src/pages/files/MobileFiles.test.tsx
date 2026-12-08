import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { Entry, Locations } from '../../lib/files';
import { currentHost, hosts, type Host } from '../../lib/hosts';
import { navigate } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import { uploads, type Upload } from '../../lib/uploads';
import { closeAllDialogs, DialogHost } from '../../components/Dialog';
import { selectMode } from '../../components/SelectBar';
import { bars } from '../../components/MobileShell';
import { Files } from './Files';

const e = (name: string, type: Entry['type'] = 'file', size = 10): Entry => ({ name, type, size, mtime: 0, mode: 0o100644, perm: '', uid: 1000, gid: 1000, owner: 'me', group: 'me' });
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
const locs: Locations = { folders: [{ t: 'host:files', name: 'files', path: '/srv', free: 84e9 }], volumes: [{ t: 'vol:pg', name: 'pg_data', driver: 'local', size: -1, inUse: true }], containers: [] };
const tree: Record<string, Entry[]> = {
  '/': [e('stacks', 'dir'), e('backups', 'dir')],
  '/stacks': [e('media', 'dir')],
  '/stacks/media': [e('data', 'dir'), e('thumbnails.zip', 'file', 48e6), e('backup.tar.gz', 'file', 812e6), e('compose.yaml'), e('.env')],
  '/stacks/media/data': [],
  '/backups': [e('daily', 'dir'), e('weekly', 'dir')],
  '/backups/daily': [],
};

let posts: { url: string; body: Record<string, unknown> }[];
let root: HTMLElement;
const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const q = <T extends Element = HTMLElement>(sel: string) => document.querySelector<T>(sel)!;
const button = (name: string | RegExp) =>
  [...document.querySelectorAll<HTMLElement>('button, a')].find((b) => (typeof name === 'string' ? (b.getAttribute('aria-label') ?? b.textContent?.trim()) === name : name.test(b.textContent ?? '')))!;
const tap = async (el: Element) => {
  await act(() => (el as HTMLElement).click());
  await tick(10);
};

beforeEach(() => {
  vi.useFakeTimers();
  posts = [];
  narrow.value = true;
  uploads.value = [];
  hosts.value = [{ id: 'local', name: 'homelab-01', state: 'local', local: true, status: {} } as Host];
  currentHost.value = 'local';
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const route = url.pathname.replace('/api/hosts/local/', '');
    if (init.method === 'POST') {
      posts.push({ url: route, body: JSON.parse(init.body as string) });
      return json({ id: 'j1', kind: 'files', state: 'running' });
    }
    if (route === 'fs/locations') return json(locs);
    if (route === 'fs/list') {
      const path = url.searchParams.get('path') ?? '/';
      return json({ path, real: '/srv' + (path === '/' ? '' : path), entries: tree[path] ?? [] });
    }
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
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const open = async (path = '/stacks/media') => {
  navigate('/files?t=host:files&path=' + encodeURIComponent(path));
  act(() =>
    render(
      <>
        <Files />
        <DialogHost />
      </>,
      root,
    ),
  );
  await tick(10);
};
const names = () => [...document.querySelectorAll('.mfrow b')].map((b) => b.textContent);

describe('Files on a phone', () => {
  it('shows the folder as rows under its name, figures and path', async () => {
    await open();
    expect(q('.mpage h1').textContent).toBe('media');
    // Hidden files stay hidden; folders first.
    expect(names()).toEqual(['data', 'backup.tar.gz', 'compose.yaml', 'thumbnails.zip']);
    expect(q('.mpsub').textContent).toBe('4 items · 820 MB');
    expect(q('.mfrow[data-name="thumbnails.zip"] .mftext span').textContent).toMatch(/^45\.8 MB · /);
    expect(q('.mfrow[data-name="data"] a').getAttribute('href')).toContain('path=%2Fstacks%2Fmedia%2Fdata');
    expect([...document.querySelectorAll('.mpath .mcrumb')].map((c) => c.textContent)).toEqual(['files', 'stacks', 'media']);
    expect(q('.mpath [aria-current=page]').textContent).toBe('media');
    expect(bars('/files', false)).toEqual({ top: false, tabs: true });
  });

  it('opens the locations from the first crumb', async () => {
    await open();
    await tap(q('.mcrumb.loc'));
    const sheet = q('[role=dialog][aria-label=Locations]');
    expect([...sheet.querySelectorAll('.mlgroup')].map((g) => g.textContent)).toEqual(['Folders', 'Volumes']);
    expect(sheet.querySelector('a[aria-current=page]')!.textContent).toContain('files');
    expect(sheet.querySelector('a[href*="vol%3Apg"]')).not.toBeNull();
  });

  it('opens an archive on a tap, with Unzip here first, into a new folder', async () => {
    await open();
    await tap(q('.mfrow[data-name="thumbnails.zip"] .mfmain'));
    const labels = [...document.querySelectorAll('.mactions .malabel')].map((l) => l.textContent);
    expect(labels).toEqual(['Unzip here', 'Unzip to…', 'Download', 'Rename', 'Move…', 'Copy…', 'Permissions', 'Delete…']);
    expect(q('.maction.primary').textContent).toContain('→ media/thumbnails/');
    expect(button(/^Permissions/).textContent).toContain('644 · 1000:1000');
    await tap(button(/^Unzip here/));
    expect(posts).toEqual([{ url: 'fs/extract', body: { t: 'host:files', dir: '/stacks/media', names: ['thumbnails.zip'], name: 'thumbnails', conflict: 'fail' } }]);
  });

  it('starts select mode on a long-press, with that file selected', async () => {
    await open();
    await act(() => void q('.mfrow[data-name="compose.yaml"] .mfmain').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true })));
    await tick(10);
    expect(selectMode.value).toBe(true);
    expect(q('.mselcount b').textContent).toBe('1 selected');
    expect(q('[role=checkbox][aria-label="Select compose.yaml"]').getAttribute('aria-checked')).toBe('true');
    expect([...document.querySelectorAll('.mactbar button')].map((b) => b.textContent)).toEqual(['Move', 'Copy', 'Download', 'Compress', 'Delete']);
    // A tap on a row toggles it; Done leaves.
    await tap(q('.mfrow[data-name="thumbnails.zip"] .mfmain'));
    expect(q('.mselcount b').textContent).toBe('2 selected');
    await tap(button('Done'));
    expect(selectMode.value).toBe(false);
  });

  it('moves the selection by browsing to a folder in the Move to sheet', async () => {
    await open();
    await tap(button('Select'));
    await tap(q('[aria-label="Select thumbnails.zip"]'));
    await tap(q('[aria-label="Select backup.tar.gz"]'));
    await tap(button('Move'));
    const sheet = q('[role=dialog].mmove');
    expect(sheet.querySelector('.mstitle b')!.textContent).toBe('Move 2 items');
    // Already here: nothing to pick until another folder is open.
    expect(q<HTMLButtonElement>('.mmgo').disabled).toBe(true);
    await tap(q('.mmup'));
    await tap(q('.mmup'));
    expect(q('.mmwhere').textContent).toContain('/srv');
    await tap(button(/^backups/));
    await tap(button(/^daily/));
    expect(q('.mmgo').textContent).toBe('Move to ‎/srv/backups/daily‎');
    await tap(q('.mmgo'));
    expect(posts).toEqual([{ url: 'fs/move', body: { t: 'host:files', dir: '/stacks/media', names: ['backup.tar.gz', 'thumbnails.zip'], to: { t: 'host:files', dir: '/backups/daily' }, conflict: 'fail' } }]);
    expect(document.querySelector('.mmove')).toBeNull();
    expect(selectMode.value).toBe(false);
  });

  it('shows uploads as a card with Pause and Resume', async () => {
    await open();
    const up = (name: string, state: Upload['state'], sent: number): Upload => ({
      key: name.length,
      host: 'local',
      t: 'host:files',
      dir: '/stacks/media',
      real: '/srv/stacks/media',
      name,
      file: new File([new Uint8Array(100)], name),
      state,
      sent,
      chunkSize: 10,
      overwrite: false,
    });
    await act(() => void (uploads.value = [up('photos-2024.zip', 'sending', 62)]));
    expect(q('.mupcard b').textContent).toBe('Uploading photos-2024.zip');
    expect(q('.muptext > span').textContent).toBe('62 B of 100 B · 62% · resumes if you lose signal');
    await tap(button('Pause uploads'));
    expect(uploads.value[0].state).toBe('paused');
    expect(q('.mupcard b').textContent).toBe('Paused · photos-2024.zip');
    expect(button('Resume uploads')).toBeTruthy();
  });
});
