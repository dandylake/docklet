import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { location$ } from '../../lib/router';
import { loadEngine, resetBuffers } from './buffers';
import { Editor } from './Editor';
import { tabs } from './tabs';
import { DialogHost } from '../../components/Dialog';
import { toasts } from '../../components/Toasts';
import { jobs } from '../../lib/jobs';

type Call = { method: string; url: URL; body?: any; headers: Record<string, string> };
let calls: Call[] = [];

const entry = (name: string, extra = {}) => ({ name, type: 'file', size: 200, mtime: 1_700_000_000_000, mode: 0o644, perm: '', uid: 1000, gid: 1000, owner: '', group: '', ...extra });

/** Answers fetch from "METHOD /fs/route" → handler. */
function serve(routes: Record<string, (c: Call) => [number, unknown]>) {
  calls = [];
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const c: Call = { method: init.method ?? 'GET', url, body: init.body ? JSON.parse(init.body as string) : undefined, headers: (init.headers ?? {}) as Record<string, string> };
    calls.push(c);
    const route = routes[`${c.method} ${url.pathname.replace('/api/hosts/local', '')}`];
    const [status, json] = route ? route(c) : [404, { error: 'no route', code: 'not_found' }];
    return new Response(JSON.stringify(json), { status, headers: { 'Content-Type': 'application/json' } });
  });
}

const flush = async (n = 3) => {
  for (let i = 0; i < n; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 0))));
};

function go(path: string) {
  history.replaceState(null, '', '/files/edit?' + new URLSearchParams({ t: 'host:files', path }).toString());
  location$.value = { path: window.location.pathname, search: window.location.search };
}

let root: HTMLElement;
async function mount(path: string) {
  go(path);
  root = document.createElement('div');
  document.body.appendChild(root);
  act(() =>
    render(
      <>
        <Editor />
        <DialogHost />
      </>,
      root,
    ),
  );
  await flush();
}

const button = (text: string) => [...document.querySelectorAll('button')].find((b) => b.textContent?.trim().startsWith(text)) as HTMLButtonElement;
const saveButton = () => root.querySelector('.edbar > :last-child') as HTMLButtonElement;
const area = () => root.querySelector('textarea') as HTMLTextAreaElement;
function type(text: string) {
  act(() => {
    area().value = text;
    area().dispatchEvent(new Event('input', { bubbles: true }));
  });
}

beforeEach(async () => {
  resetBuffers();
  tabs.value = [];
  // jsdom can't run Monaco: the page uses its plain fallback, as when Monaco fails to load.
  await loadEngine(() => Promise.reject(new Error('no monaco here')));
});

afterEach(() => {
  render(null, root);
  document.body.innerHTML = '';
  jobs.value = {};
  toasts.value = [];
  vi.unstubAllGlobals();
});

const text = 'services:\n  web:\n    image: nginx:1.27\n';

describe('Editor', () => {
  it('opens a file, marks it unsaved, and saves with the version it read', async () => {
    serve({
      'GET /fs/read': () => [200, { text, version: 'v1', encoding: 'UTF-8', eol: 'LF', entry: entry('compose.yaml') }],
      'GET /fs/stat': () => [200, entry('compose.yaml')],
      'PUT /fs/write': (c) => [200, { version: 'v2', entry: entry('compose.yaml', { size: c.body.text.length }) }],
    });
    await mount('/www/compose.yaml');
    expect(area().value).toBe(text);
    expect(root.querySelector('.edpath')?.textContent).toBe('local · files / www / compose.yaml');
    expect(root.textContent).toContain("The code editor couldn't load, so this is a plain text box.");
    expect(saveButton().textContent).toBe('Saved');
    expect(root.querySelector('.edstatus')?.textContent).toContain('YAML');
    expect(root.querySelector('.edstatus')?.textContent).toContain('200 B · 0644 · 1000:1000');

    type(text + '    restart: unless-stopped\n');
    expect(root.querySelector('.edtab.on .edx')?.getAttribute('aria-label')).toBe('Close compose.yaml (unsaved changes)');
    act(() => saveButton().click());
    await flush();
    const put = calls.find((c) => c.method === 'PUT')!;
    expect(put.headers['If-Match']).toBe('"v1"');
    expect(put.body).toEqual({ text: text + '    restart: unless-stopped\n', encoding: 'UTF-8', eol: 'LF' });
    expect(saveButton().textContent).toBe('Saved');
    expect(root.querySelector('.edtab.on .edx')?.getAttribute('aria-label')).toBe('Close compose.yaml');

    // Typing it back to what's saved isn't a change.
    type(text + '    restart: unless-stopped\n!');
    type(text + '    restart: unless-stopped\n');
    expect(saveButton().textContent).toBe('Saved');
  });

  it('shows the conflict banner when the file changed, and Overwrite saves over it', async () => {
    let disk = { text, version: 'v1' };
    serve({
      'GET /fs/read': () => [200, { ...disk, encoding: 'UTF-8', eol: 'LF', entry: entry('compose.yaml') }],
      'GET /fs/stat': () => [200, entry('compose.yaml')],
      'PUT /fs/write': (c) =>
        c.headers['If-Match'] === `"${disk.version}"`
          ? [200, { version: 'v3', entry: entry('compose.yaml') }]
          : [409, { code: 'conflict', error: 'compose.yaml changed since you opened it.', version: disk.version, entry: entry('compose.yaml') }],
    });
    await mount('/www/compose.yaml');
    type('mine\n');
    disk = { text: 'theirs\n', version: 'v2' };
    act(() => saveButton().click());
    await flush();
    const banner = root.querySelector('.edbanner.warn')!;
    expect(banner.textContent).toContain('compose.yaml changed on disk');
    expect(banner.textContent).toContain('Saving now would overwrite that change.');
    expect(area().value).toBe('mine\n'); // nothing lost
    act(() => button('Overwrite').click());
    await flush();
    const puts = calls.filter((c) => c.method === 'PUT');
    expect(puts.map((c) => c.headers['If-Match'])).toEqual(['"v1"', '"v2"']);
    expect(root.querySelector('.edbanner.warn')).toBe(null);
    expect(saveButton().textContent).toBe('Saved');
  });

  it('takes a change on disk quietly when nothing is unsaved', async () => {
    let disk = { text, version: 'v1', size: 200 };
    serve({
      'GET /fs/read': () => [200, { text: disk.text, version: disk.version, encoding: 'UTF-8', eol: 'LF', entry: entry('compose.yaml', { size: disk.size }) }],
      'GET /fs/stat': () => [200, entry('compose.yaml', { size: disk.size })],
    });
    await mount('/www/compose.yaml');
    disk = { text: 'new\n', version: 'v2', size: 4 };
    act(() => void window.dispatchEvent(new Event('focus')));
    await flush(4);
    expect(area().value).toBe('new\n');
    expect(root.querySelector('.edbanner.warn')).toBe(null);
  });

  it('says why a save was refused and saves a copy elsewhere', async () => {
    serve({
      'GET /fs/read': (c) => [200, { text: c.url.searchParams.get('path')!.includes('copy') ? '' : text, version: 'v1', encoding: 'UTF-8', eol: 'LF', entry: entry('default.conf', { mode: 0o444 }) }],
      'GET /fs/stat': () => [200, entry('default.conf', { mode: 0o444 })],
      'PUT /fs/write': (c) =>
        c.url.searchParams.get('path')!.includes('copy') ? [200, { version: 'c2', entry: entry('default (copy).conf') }] : [403, { code: 'permission', error: 'Permission denied for /locked/default.conf.' }],
      'POST /fs/newfile': () => [201, entry('default (copy).conf')],
    });
    await mount('/locked/default.conf');
    type('changed\n');
    act(() => saveButton().click());
    await flush();
    const banner = root.querySelector('.edbanner.err')!;
    expect(banner.textContent).toContain("Couldn't save: permission denied");
    expect(banner.textContent).toContain('The file is owned by 1000 with mode 0444. Your changes are still in the editor.');
    act(() => button('Save as a copy').click());
    const to = document.querySelector('input[aria-label="Save to"]') as HTMLInputElement;
    expect(to.value).toBe('/locked/default (copy).conf');
    act(() => {
      to.value = '/default (copy).conf';
      to.dispatchEvent(new Event('input', { bubbles: true }));
    });
    act(() => button('Save copy').click());
    await flush(4);
    expect(calls.find((c) => c.method === 'POST')!.url.searchParams.get('path')).toBe('/default (copy).conf');
    const put = calls.filter((c) => c.method === 'PUT').at(-1)!;
    expect([put.url.searchParams.get('path'), put.headers['If-Match'], put.body.text]).toEqual(['/default (copy).conf', '"v1"', 'changed\n']);
    expect(new URLSearchParams(window.location.search).get('path')).toBe('/default (copy).conf');
    expect(tabs.value.map((t) => t.path)).toEqual(['/default (copy).conf']);
    expect(tabs.value[0].dirty).toBe(false);
  });

  it('refuses binary files until asked, and shows the end of large ones read-only', async () => {
    serve({
      'GET /fs/read': (c) => {
        const q = c.url.searchParams;
        if (q.get('path') === '/photos.db') {
          return q.get('force') ? [200, { text: '\u0000x', version: 'b', encoding: 'Latin-1', eol: '', entry: entry('photos.db') }] : [415, { code: 'binary', error: 'photos.db looks like a binary file.', entry: entry('photos.db') }];
        }
        return q.get('tail')
          ? [200, { text: 'last line\n', version: '', encoding: 'UTF-8', eol: 'LF', tail: true, entry: entry('access.log', { size: 212 * 1024 * 1024 }) }]
          : [413, { code: 'too_large', error: 'too large', limit: 5 * 1024 * 1024, entry: entry('access.log', { size: 212 * 1024 * 1024 }) }];
      },
      'GET /fs/stat': () => [200, entry('x')],
    });
    await mount('/photos.db');
    expect(root.querySelector('.edrefuse h3')?.textContent).toBe('This looks like a binary file');
    act(() => button('Open as text anyway').click());
    await flush();
    expect(calls.at(-1)!.url.searchParams.get('force')).toBe('1');
    expect(area().value).toBe('\u0000x');

    go('/access.log');
    await flush();
    expect(root.querySelector('.edrefuse .card')?.textContent).toContain('access.log · 212 MB');
    expect(root.textContent).toContain('The editor opens files up to 5.0 MB (change in Settings → General)');
    expect(calls.find((c) => c.url.searchParams.get('path') === '/access.log')!.url.searchParams.get('max')).toBe(String(5 * 1024 * 1024));
    act(() => button('View last 1,000 lines').click());
    await flush();
    expect(calls.at(-1)!.url.searchParams.get('tail')).toBe('1000');
    expect(area().readOnly).toBe(true);
    expect(root.textContent).toContain('Showing the last 1,000 lines of access.log (212 MB), read-only.');
    expect(saveButton().disabled).toBe(true);
    expect(tabs.value.map((t) => t.path)).toEqual(['/photos.db', '/access.log']);
  });

  it('asks before closing a tab with unsaved changes', async () => {
    serve({
      'GET /fs/read': () => [200, { text, version: 'v1', encoding: 'UTF-8', eol: 'LF', entry: entry('compose.yaml') }],
      'GET /fs/stat': () => [200, entry('compose.yaml')],
    });
    await mount('/www/compose.yaml');
    type('mine');
    act(() => (root.querySelector('.edtab.on .edx') as HTMLButtonElement).click());
    expect(document.querySelector('.dialog')?.textContent).toContain('Save changes to compose.yaml?');
    act(() => button('Cancel').click());
    expect(tabs.value.length).toBe(1);
    act(() => (root.querySelector('.edtab.on .edx') as HTMLButtonElement).click());
    act(() => button("Don't save").click());
    expect(tabs.value.length).toBe(0);
    expect(window.location.pathname + window.location.search).toBe('/files?t=host%3Afiles&path=%2Fwww');
  });

  describe('Save & redeploy', () => {
    const stackFile = (stack?: { project: string; uses: string }) => ({ text, version: 'v1', encoding: 'UTF-8', eol: 'LF', entry: entry('compose.yaml'), stack });
    const redeployButton = () => button('Save & redeploy');
    const job = (state: string) => ({ id: 'j1', host: 'local', kind: 'deploy', title: 'Redeploying media', quiet: false, state, progress: -1, started: Date.now(), cancellable: true });

    it('saves the changes first, then redeploys the project', async () => {
      serve({
        'GET /fs/read': () => [200, stackFile({ project: 'media', uses: 'compose.yaml' })],
        'GET /fs/stat': () => [200, entry('compose.yaml')],
        'PUT /fs/write': () => [200, { version: 'v2', entry: entry('compose.yaml') }],
        'POST /stacks/media/redeploy': () => [202, job('running')],
      });
      await mount('/stacks/media/compose.yaml');
      expect(redeployButton().disabled).toBe(false);
      type(text.replace('1.27', '1.28'));
      act(() => redeployButton().click());
      await flush();
      const sent = calls.filter((c) => c.method !== 'GET').map((c) => `${c.method} ${c.url.pathname}`);
      expect(sent).toEqual(['PUT /api/hosts/local/fs/write', 'POST /api/hosts/local/stacks/media/redeploy']);
      expect(saveButton().textContent).toBe('Saved');
      expect(redeployButton().getAttribute('aria-busy')).toBe('true');

      act(() => {
        jobs.value = { j1: { ...job('done'), message: 'Redeployed media · 2 containers' } as never };
      });
      expect(redeployButton().getAttribute('aria-busy')).toBeNull();

      // Nothing unsaved: it only redeploys.
      calls = [];
      act(() => redeployButton().click());
      await flush();
      expect(calls.filter((c) => c.method !== 'GET').map((c) => c.url.pathname)).toEqual(['/api/hosts/local/stacks/media/redeploy']);
    });

    it("doesn't redeploy when the save fails, and says why a redeploy was refused", async () => {
      let refuse = true;
      serve({
        'GET /fs/read': () => [200, stackFile({ project: 'media', uses: 'compose.yaml' })],
        'GET /fs/stat': () => [200, entry('compose.yaml')],
        'PUT /fs/write': () => (refuse ? [403, { code: 'permission', error: 'Permission denied.' }] : [200, { version: 'v2', entry: entry('compose.yaml') }]),
        'POST /stacks/media/redeploy': () => [409, { code: 'already_deploying', error: 'media is already deploying.' }],
      });
      await mount('/stacks/media/compose.yaml');
      type(text + '\n');
      act(() => redeployButton().click());
      await flush();
      expect(calls.some((c) => c.url.pathname.endsWith('/redeploy'))).toBe(false);
      expect(root.textContent).toContain("Couldn't save: permission denied");

      refuse = false;
      act(() => redeployButton().click());
      await flush();
      expect(toasts.value.map((t) => `${t.title}: ${t.body}`)).toContain("Couldn't redeploy media: media is already deploying.");
    });

    it.each([
      [undefined, 'Only for projects in the stacks folder'],
      [{ project: 'media', uses: 'docker-compose.yml' }, 'Compose reads docker-compose.yml in this folder, not this file'],
    ])('is off for other Compose files (%j)', async (stack, why) => {
      serve({ 'GET /fs/read': () => [200, stackFile(stack)], 'GET /fs/stat': () => [200, entry('compose.yaml')] });
      await mount('/www/compose.yaml');
      expect(redeployButton().getAttribute('aria-disabled')).toBe('true');
      expect(redeployButton().title).toBe(why);
      act(() => redeployButton().click());
      await flush();
      expect(calls.some((c) => c.method === 'POST')).toBe(false);
    });
  });
});
