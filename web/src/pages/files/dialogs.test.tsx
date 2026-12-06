import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { Entry, Locations } from '../../lib/files';
import { DeleteDialog, ExtractDialog, type Here, newFile, newFolder, PermissionsDialog } from './dialogs';
import { MoveDialog } from './MoveDialog';
import { transfer } from './transfer';
import { DEFAULTS, settings } from '../../lib/settings';
import { type Host, hosts } from '../../lib/hosts';

const e = (name: string, type: Entry['type'] = 'file', extra: Partial<Entry> = {}): Entry => ({
  name, type, size: 10, mtime: 0, mode: 0o644, perm: '', uid: 1000, gid: 1000, owner: 'deploy', group: 'deploy', ...extra,
});

const here: Here = {
  host: 'local',
  t: 'host:files',
  dir: '/www/site-v2',
  real: '/data/www/site-v2',
  entries: [e('assets', 'dir', { mode: 0o755 }), e('css', 'dir'), e('site-v2.zip'), e('logo.png')],
};

type Call = { method: string; url: URL; body?: unknown };
let calls: Call[] = [];

/** Answers fetch from a table of "METHOD /path" → [status, json]. */
function serve(routes: Record<string, (c: Call) => [number, unknown]>) {
  calls = [];
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const c: Call = { method: init.method ?? 'GET', url, body: init.body ? JSON.parse(init.body as string) : undefined };
    calls.push(c);
    const route = routes[`${c.method} ${url.pathname.replace('/api/hosts/local', '')}`];
    const [status, json] = route ? route(c) : [404, { error: 'no route', code: 'not_found' }];
    return new Response(JSON.stringify(json), { status, headers: { 'Content-Type': 'application/json' } });
  });
}

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

function mount(node: preact.VNode) {
  const root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(node, root));
  return root;
}

function type(input: Element, value: string) {
  act(() => {
    (input as HTMLInputElement).value = value;
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text) as HTMLButtonElement;

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

describe('Delete', () => {
  it('asks for the folder name over 1,000 files', async () => {
    serve({
      'GET /fs/stat': () => [200, { ...e('assets', 'dir'), real: '/data/www/site-v2/assets', deep: { files: 1282, dirs: 4, bytes: 11.8 * 1024 * 1024 } }],
      'POST /fs/delete': () => [202, { id: 'j1', state: 'running' }],
    });
    const onDone = vi.fn();
    const root = mount(<DeleteDialog here={here} items={[here.entries[0], here.entries[2], here.entries[3]]} onDone={onDone} onClose={() => {}} />);
    const del = button(root, 'Delete 3 items');
    expect(del.disabled).toBe(true); // still counting
    await flush();
    expect(root.textContent).toContain('folder · 1,282 files · 11.8 MB');
    expect(root.textContent).toContain('This includes 1,284 files. Type assets to confirm.');
    expect(del.disabled).toBe(true);
    type(root.querySelector('input[aria-label="Type assets to confirm"]')!, 'asset');
    expect(del.disabled).toBe(true);
    type(root.querySelector('input[aria-label="Type assets to confirm"]')!, 'assets');
    expect(del.disabled).toBe(false);
    act(() => del.click());
    await flush();
    const post = calls.find((c) => c.method === 'POST')!;
    expect(post.body).toEqual({ t: 'host:files', dir: '/www/site-v2', names: ['assets', 'site-v2.zip', 'logo.png'] });
    expect(onDone).toHaveBeenCalled();
  });

  it("doesn't ask for small deletes, and starts on Cancel", async () => {
    serve({ 'GET /fs/stat': () => [200, { ...e('css', 'dir'), real: '', deep: { files: 3, dirs: 0, bytes: 30 } }] });
    const root = mount(<DeleteDialog here={here} items={[here.entries[1]]} onDone={() => {}} onClose={() => {}} />);
    await flush();
    expect(root.querySelector('input')).toBe(null);
    expect(button(root, 'Delete css').disabled).toBe(false);
    expect(document.activeElement?.textContent).toBe('Cancel');
    expect(root.textContent).toContain("Docklet has no trash, so this can't be undone.");
  });
});

describe('New folder', () => {
  it('says when the name is taken', async () => {
    serve({ 'POST /fs/mkdir': (c) => [201, e(c.url.searchParams.get('path')!.split('/').pop()!, 'dir')] });
    const made = vi.fn();
    const root = mount(newFolder(here, made)(() => {}));
    const input = root.querySelector('input')!;
    type(input, 'css');
    expect(root.querySelector('[role=alert]')?.textContent).toBe('A folder named css already exists here.');
    expect(button(root, 'Create').disabled).toBe(true);
    type(input, 'fonts');
    expect(root.querySelector('[role=alert]')).toBe(null);
    act(() => button(root, 'Create').click());
    await flush();
    expect(calls[0].url.searchParams.get('path')).toBe('/www/site-v2/fonts');
    expect(made).toHaveBeenCalledWith(expect.objectContaining({ name: 'fonts' }));
  });
});

describe('New file', () => {
  it('opens the new file in the editor, unless that box is unticked', async () => {
    serve({ 'POST /fs/newfile': (c) => [201, e(c.url.searchParams.get('path')!.split('/').pop()!)] });
    const made = vi.fn();
    const edit = vi.fn();
    let root = mount(newFile(here, made, edit)(() => {}));
    expect((root.querySelector('label.check input') as HTMLInputElement).checked).toBe(true);
    type(root.querySelector('input:not([type=checkbox])')!, 'notes.md');
    act(() => button(root, 'Create').click());
    await flush();
    expect(edit).toHaveBeenCalledWith(expect.objectContaining({ name: 'notes.md' }));

    document.body.innerHTML = '';
    root = mount(newFile(here, made, edit)(() => {}));
    act(() => (root.querySelector('label.check input') as HTMLInputElement).click());
    type(root.querySelector('input:not([type=checkbox])')!, 'todo.txt');
    act(() => button(root, 'Create').click());
    await flush();
    expect(made).toHaveBeenCalledTimes(2);
    expect(edit).toHaveBeenCalledTimes(1);
  });

  it('starts the tick from Settings · General', () => {
    settings.value = { ...DEFAULTS, openInEditor: false };
    try {
      const root = mount(newFile(here, vi.fn(), vi.fn())(() => {}));
      expect((root.querySelector('label.check input') as HTMLInputElement).checked).toBe(false);
    } finally {
      settings.value = DEFAULTS;
    }
  });
});

describe('Permissions', () => {
  it('keeps the boxes, numbers and letters in step', async () => {
    serve({ 'POST /fs/chmod': () => [200, e('assets', 'dir')] });
    const root = mount(<PermissionsDialog here={here} items={[here.entries[0]]} onDone={() => {}} onClose={() => {}} />);
    const num = root.querySelector('input[aria-label="Numeric mode"]') as HTMLInputElement;
    expect(num.value).toBe('0755');
    expect(root.textContent).toContain('rwxr-xr-x');
    act(() => (root.querySelector('input[aria-label="Group can write"]') as HTMLInputElement).click());
    expect(num.value).toBe('0775');
    type(num, '0700');
    expect((root.querySelector('input[aria-label="Others can read"]') as HTMLInputElement).checked).toBe(false);
    expect(root.textContent).toContain('rwx------');
    expect((root.querySelector('input[aria-label="Owner"]') as HTMLInputElement).value).toBe('1000 (deploy)');
    // Folders offer "Apply to everything inside".
    act(() => (root.querySelector('label.check input') as HTMLInputElement).click());
    act(() => button(root, 'Apply').click());
    await flush();
    const q = calls[0].url.searchParams;
    expect([q.get('path'), q.get('mode'), q.get('recursive'), q.get('uid')]).toEqual(['/www/site-v2/assets', '0700', '1', null]);
  });

  it('refuses owner names it cannot turn into ids', () => {
    serve({});
    const root = mount(<PermissionsDialog here={here} items={[here.entries[3]]} onDone={() => {}} onClose={() => {}} />);
    type(root.querySelector('input[aria-label="Owner"]')!, 'www-data');
    expect(root.textContent).toContain('Owner and group are numeric ids, like 1000.');
    expect(button(root, 'Apply').disabled).toBe(true);
    expect(root.textContent).not.toContain('Apply to everything inside'); // a file
  });
});

describe('Extract', () => {
  it('asks about names already there, then replaces them', async () => {
    let n = 0;
    serve({
      'GET /fs/stat': () => [200, { ...e('site-v2.zip'), real: '', archive: { format: 'zip', files: 128, dirs: 3, size: 24.3 * 1024 * 1024 } }],
      'POST /fs/extract': () => (n++ === 0 ? [409, { code: 'exists', error: '2 items are already there.', names: ['css', 'logo.png'], count: 2 }] : [202, { id: 'j' }]),
    });
    const closed = vi.fn();
    const root = mount(<ExtractDialog here={here} item={here.entries[2]} onClose={closed} />);
    await flush();
    expect(root.textContent).toContain('128 files · 24.3 MB unpacked · zip');
    expect(root.textContent).toContain('/data/www/site-v2/site-v2/');
    act(() => (root.querySelectorAll('[role=radio]')[1] as HTMLElement).click());
    act(() => button(root, 'Extract').click());
    await flush();
    expect(root.textContent).toContain('2 items are already in this folder.');
    expect(root.textContent).toContain('css, logo.png');
    act(() => button(root, 'Replace them').click());
    await flush();
    const posts = calls.filter((c) => c.method === 'POST');
    expect(posts.map((c) => (c.body as { conflict: string }).conflict)).toEqual(['fail', 'overwrite']);
    expect((posts[1].body as { name?: string }).name).toBe(undefined);
    expect(closed).toHaveBeenCalled();
  });
});

describe('Move to', () => {
  const locs: Locations = {
    folders: [{ t: 'host:files', name: 'files', path: '/data' }],
    volumes: [{ t: 'vol:pg_data', name: 'pg_data', driver: 'local', size: -1, inUse: true }],
    containers: [],
  };
  const listing = (path: string, real: string, dirs: string[]) => [200, { path, real, entries: dirs.map((d) => e(d, 'dir')) }] as [number, unknown];

  it('shows the real destination path and never the location name', async () => {
    serve({
      'GET /fs/list': (c) => {
        const p = c.url.searchParams.get('path');
        if (p === '/') return listing('/', '/data', ['www', 'shared']);
        if (p === '/www') return listing('/www', '/data/www', ['site-v2', 'archive']);
        return listing(p!, '/data' + p, []);
      },
      'POST /fs/move': () => [202, { id: 'j' }],
    });
    const done = vi.fn();
    const root = mount(<MoveDialog here={here} items={[here.entries[2], here.entries[3]]} locs={locs} showHidden={false} onDone={done} onClose={() => {}} />);
    await flush();
    await flush();
    const row = (name: string) => [...root.querySelectorAll('[role=treeitem]')].find((r) => r.querySelector('.mname')?.textContent === name) as HTMLElement;
    expect(row('site-v2').getAttribute('aria-disabled')).toBe('true');
    expect(row('site-v2').textContent).toContain('current');
    act(() => row('site-v2').click());
    expect(button(root, 'Move here').disabled).toBe(true);
    act(() => row('archive').click());
    expect(root.querySelector('footer .note')?.textContent).toBe('\u200e→ /data/www/archive/\u200e');
    act(() => button(root, 'Move here').click());
    await flush();
    expect(calls.find((c) => c.method === 'POST')?.body).toEqual({
      t: 'host:files', dir: '/www/site-v2', names: ['site-v2.zip', 'logo.png'], to: { t: 'host:files', dir: '/www/archive' }, conflict: 'fail',
    });
    expect(done).toHaveBeenCalled();
  });

  it('offers the other hosts, and copies there as a transfer', async () => {
    const st = { reachable: true, dockerHost: '', agentVersion: '1.0.0' };
    hosts.value = [
      { id: 'local', name: 'homelab-01', local: true, state: 'local', status: st },
      { id: 'nas1', name: 'nas-01', local: false, state: 'online', status: st },
    ] as Host[];
    serve({
      'GET /fs/list': (c) => listing(c.url.searchParams.get('path')!, '/data', []),
      'GET /api/hosts/nas1/fs/locations': () => [200, { folders: [{ t: 'host:srv', name: 'srv', path: '/srv' }], volumes: [{ t: 'vol:media', name: 'media', driver: 'local', size: -1, inUse: false }], containers: [] }],
      'POST /fs/transfer': () => [202, { id: 'j' }],
    });
    const root = mount(<MoveDialog here={here} items={[here.entries[3]]} locs={locs} showHidden={false} onDone={() => {}} onClose={() => {}} />);
    await flush();
    const row = (name: string) => [...root.querySelectorAll('[role=treeitem]')].find((r) => r.querySelector('.mname')?.textContent === name) as HTMLElement;
    expect(row('nas-01').textContent).toContain('Remote');
    act(() => row('nas-01').click());
    await flush();
    expect(row('nas-01').textContent).toContain('Remote · 2 locations');
    act(() => row('srv').click());
    expect(root.querySelector('footer .note')?.textContent).toBe('\u200e→ nas-01: /srv/\u200e');
    act(() => button(root, 'Copy here').click());
    await flush();
    expect(calls.find((c) => c.method === 'POST')?.url.pathname).toBe('/api/hosts/local/fs/transfer');
    expect(calls.find((c) => c.method === 'POST')?.body).toEqual({
      t: 'host:files', dir: '/www/site-v2', names: ['logo.png'], to: { host: 'nas1', t: 'host:srv', dir: '/' }, conflict: 'fail', move: false,
    });
    hosts.value = undefined;
  });
});

describe('Paste', () => {
  it('moves what was cut on another host from there', async () => {
    serve({ 'POST /api/hosts/nas1/fs/transfer': () => [202, { id: 'j' }] });
    const started = await transfer('nas1', 'move', { t: 'host:srv', dir: '/media' }, ['a.mkv'], { host: 'local', t: 'host:files', dir: '/www', label: 'www' });
    expect(started).toBe(true);
    expect(calls[0].body).toEqual({ t: 'host:srv', dir: '/media', names: ['a.mkv'], to: { host: 'local', t: 'host:files', dir: '/www' }, conflict: 'fail', move: true });
  });
});
