import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { location$ } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import { jobs } from '../../lib/jobs';
import { closeAllDialogs, DialogHost } from '../../components/Dialog';
import { bars } from '../../components/MobileShell';
import { toasts } from '../../components/Toasts';
import { engine, resetBuffers } from './buffers';
import { Editor } from './Editor';
import { tabs } from './tabs';

type Call = { method: string; path: string; body?: any };
let calls: Call[];
const TEXT = 'services:\n  worker:\n    image: acme/worker:2.3\n    environment:\n      REDIS_URL: redis://redis:6379/0\n';
const entry = { name: 'compose.yaml', type: 'file', size: TEXT.length, mtime: 0, mode: 0o644, perm: '', uid: 1000, gid: 1000, owner: '', group: '' };

beforeEach(() => {
  calls = [];
  resetBuffers();
  tabs.value = [];
  narrow.value = true;
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const c: Call = { method: init.method ?? 'GET', path: url.pathname.replace('/api/hosts/local', ''), body: init.body ? JSON.parse(init.body as string) : undefined };
    calls.push(c);
    const answer = (status: number, v: unknown) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
    if (c.path === '/fs/read') return answer(200, { text: TEXT, version: 'v1', encoding: 'UTF-8', eol: 'LF', entry, stack: { project: 'media', uses: 'compose.yaml' } });
    if (c.path === '/fs/write') return answer(200, { version: 'v2', entry });
    if (c.path === '/run/preview') return answer(200, c.body.yaml.includes('"oops') ? { rows: [], checks: [{ level: 'error', text: 'yaml: line 3: did not find expected key' }], ready: false } : { rows: [{ label: 'Image', value: 'x' }], checks: [], ready: true });
    if (c.path === '/stacks/media/redeploy') return answer(200, { id: 'j1', kind: 'redeploy', state: 'running', title: 'Redeploying media', host: 'local' });
    if (c.path === '/fs/locations') return answer(200, { folders: [{ t: 'host:stacks', name: 'stacks', path: '/srv/stacks' }], volumes: [], containers: [] });
    return answer(404, { error: 'no route' });
  });
});

afterEach(() => {
  act(() => closeAllDialogs());
  act(() => render(null, root));
  document.body.innerHTML = '';
  narrow.value = false;
  jobs.value = {};
  toasts.value = [];
  vi.unstubAllGlobals();
});

const flush = async (n = 4) => {
  for (let i = 0; i < n; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 0))));
};
const wait = (ms: number) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));
let root: HTMLElement;
async function mount() {
  history.replaceState(null, '', '/files/edit?' + new URLSearchParams({ t: 'host:stacks', path: '/media/compose.yaml' }).toString());
  location$.value = { path: window.location.pathname, search: window.location.search };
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
const q = <T extends Element = HTMLElement>(s: string) => document.querySelector<T>(s)!;
const area = () => q<HTMLTextAreaElement>('.mebody textarea');
const byLabel = (l: string) => q(`[aria-label="${l}"]`);
const press = async (el: Element) => {
  await act(() => (el as HTMLElement).click());
  await flush(2);
};
/** Types at the cursor as a phone keyboard would: the selection is replaced, then input fires. */
function typeAt(offset: number, text: string) {
  act(() => {
    const el = area();
    el.setSelectionRange(offset, offset);
    el.dispatchEvent(new Event('beforeinput', { bubbles: true }));
    el.setRangeText(text, offset, offset, 'end');
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

describe('the editor on a phone', () => {
  it('opens full screen in the plain text box, without Monaco', async () => {
    await mount();
    expect(engine.value).toBe('plain');
    expect(bars('/files/edit', false)).toEqual({ top: false, tabs: false });
    expect(q('.metitle b').textContent).toBe('compose.yaml');
    expect(q('.metitle > span').textContent).toBe('‎/srv/stacks/media‎');
    expect([...document.querySelectorAll('.meinfo > *')].map((e) => e.textContent)).toEqual(['YAML', 'UTF-8', 'LF', 'Spaces: 2']);
    expect(area().value).toBe(TEXT);
    expect(q('.mebody pre .k').textContent).toBe('services:');
    expect(document.querySelectorAll('.megut > span')).toHaveLength(6);
    expect(q('.mesave').textContent).toBe('Saved');
  });

  it('marks unsaved changes and changed lines, and checks the Compose file', async () => {
    await mount();
    typeAt(TEXT.length, '  imgproxy:\n    image: "oops\n');
    await wait(250);
    expect(q('.medot').getAttribute('aria-label')).toBe('Unsaved changes');
    expect(q('.meinfo .amber').textContent).toBe('+2 lines');
    expect([...document.querySelectorAll('.megut > span.chg')].map((s) => s.textContent)).toEqual(['6', '7']);
    await wait(800);
    expect(q('.mevalid').textContent).toBe('yaml: line 3: did not find expected key');
    expect(q('.mevalid').classList.contains('red')).toBe(true);
    expect(calls.find((c) => c.path === '/run/preview')!.body).toMatchObject({ mode: 'compose', project: 'media', replace: true });
    // Undo takes the typing back, and the file is valid again.
    await press(byLabel('Undo'));
    expect(area().value).toBe(TEXT);
    expect(document.querySelector('.medot')).toBeNull();
    await wait(800);
    expect(q('.mevalid').textContent).toBe('Valid Compose file');
  });

  it('saves a project Compose file through a sheet that redeploys it', async () => {
    await mount();
    typeAt(0, '# v2\n');
    await press(q('.mesave'));
    const sheet = q('.msavesheet');
    expect(sheet.textContent).toContain('This file runs the media project.');
    await press([...sheet.querySelectorAll('button')].find((b) => b.textContent!.startsWith('Save and redeploy media'))!);
    await flush();
    const writes = calls.filter((c) => c.method !== 'GET' && c.path !== '/run/preview').map((c) => `${c.method} ${c.path}`);
    expect(writes).toEqual(['PUT /fs/write', 'POST /stacks/media/redeploy']);
    expect(document.querySelector('.msavesheet')).toBeNull();
    expect(q('.mesave').textContent).toBe('Saved');
  });

  it('finds and replaces in the text, one match at a time', async () => {
    await mount();
    await press(byLabel('Find and replace'));
    act(() => {
      const f = q<HTMLInputElement>('input[aria-label=Find]');
      f.value = 'redis';
      f.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await flush(2);
    expect(q('.mecount').textContent).toBe('1 of 3');
    expect(document.querySelectorAll('.mebody pre mark')).toHaveLength(3);
    await press(byLabel('Match case'));
    expect(q('.mecount').textContent).toBe('1 of 2');
    act(() => {
      const r = q<HTMLInputElement>('input[aria-label="Replace with"]');
      r.value = 'valkey';
      r.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await press([...document.querySelectorAll('.mebtn')].find((b) => b.textContent === 'Replace')!);
    expect(area().value).toContain('REDIS_URL: valkey://redis:6379/0');
    expect(q('.mecount').textContent).toBe('1 of 1');
  });
});
