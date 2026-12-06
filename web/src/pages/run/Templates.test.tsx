import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { DialogHost, closeAllDialogs } from '../../components/Dialog';
import { type Template, templates } from '../../lib/templates';
import { Templates } from './Templates';
import { SaveTemplateDialog } from './SaveTemplateDialog';

type Call = { method: string; path: string; body?: any };
let calls: Call[] = [];

function serve(routes: Record<string, (c: Call) => [number, unknown]>) {
  calls = [];
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const c: Call = { method: init.method ?? 'GET', path: url.pathname, body: init.body ? JSON.parse(init.body as string) : undefined };
    calls.push(c);
    const route = routes[`${c.method} ${c.path}`];
    const [status, json] = route ? route(c) : [404, { error: 'no route', code: 'not_found' }];
    return new Response(status === 204 ? null : JSON.stringify(json), { status, headers: { 'Content-Type': 'application/json' } });
  });
}

const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));

function mount(node: preact.VNode) {
  const root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(node, root));
  return root;
}

function type(el: Element | null, value: string) {
  act(() => {
    (el as HTMLInputElement).value = value;
    el!.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

function tick(el: Element | null, checked: boolean) {
  act(() => {
    (el as HTMLInputElement).checked = checked;
    el!.dispatchEvent(new Event('change', { bubbles: true }));
  });
}

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text) as HTMLButtonElement;
const link = (root: Element, text: string) => [...root.querySelectorAll('a')].find((a) => a.textContent?.trim() === text) as HTMLAnchorElement;

const media: Template = {
  id: 'media-stack',
  name: 'Media stack',
  description: 'Jellyfin with Jellyseerr requests',
  services: ['jellyfin', 'jellyseerr'],
  vars: [
    { name: 'JELLYFIN_PORT', label: 'Jellyfin port', default: '8096', hasDefault: true },
    { name: 'SEERR_API_KEY', label: 'API key', secret: true },
  ],
  used: 3,
  created: '2026-12-01T10:00:00Z',
  updated: new Date(Date.now() - 2 * 86400_000).toISOString(),
};

afterEach(() => {
  act(() => closeAllDialogs());
  document.body.innerHTML = '';
  templates.value = undefined;
  vi.unstubAllGlobals();
});

describe('Templates', () => {
  it('lists the templates with what to fill in and what to do with each', async () => {
    let list = [media];
    serve({
      'GET /api/templates': () => [200, { templates: list, dir: '/state/templates' }],
      'POST /api/templates/media-stack/duplicate': () => {
        list = [media, { ...media, id: 'media-stack-copy', name: 'Media stack copy', used: 0 }];
        return [201, list[1]];
      },
      'DELETE /api/templates/media-stack-copy': () => {
        list = [media];
        return [204, null];
      },
    });
    const root = mount(
      <>
        <Templates />
        <DialogHost />
      </>,
    );
    await wait();
    expect(root.textContent).toContain('Stored in /state/templates.');
    const row = root.querySelector('tbody tr')!;
    expect(row.textContent).toContain('Media stack');
    expect(row.textContent).toContain('Jellyfin with Jellyseerr requests');
    expect(row.textContent).toContain('jellyfin, jellyseerr');
    expect(row.textContent).toContain('Used 3 times');
    expect(row.textContent).toContain('2 days ago');
    expect([...row.querySelectorAll('.vchip')].map((c) => [c.textContent, c.classList.contains('secret')])).toEqual([
      ['JELLYFIN_PORT', false],
      ['SEERR_API_KEY', true],
    ]);
    expect(link(row, 'Use').getAttribute('href')).toBe('/run?template=media-stack');
    expect(link(row, 'Edit').getAttribute('href')).toBe('/files/edit?t=host%3Atemplates&path=%2Fmedia-stack%2Fcompose.yaml'); // with one host there's no ?host=

    act(() => button(row, 'Duplicate').click());
    await wait();
    await wait();
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/templates/media-stack/duplicate')).toBe(true);
    const copy = [...root.querySelectorAll('tbody tr')].find((r) => r.textContent?.includes('Media stack copy'))!;
    expect(copy.textContent).toContain('Not used yet');

    act(() => button(copy, 'Delete…').click());
    const dialog = document.querySelector('[role=dialog]')!;
    expect(dialog.textContent).toContain('Delete Media stack copy?');
    expect(dialog.textContent).toContain('Projects deployed from it keep running');
    act(() => button(dialog as Element, 'Delete template').click());
    await wait();
    await wait();
    expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/templates/media-stack-copy')).toBe(true);
    expect(root.querySelectorAll('tbody tr').length).toBe(1);
  });

  it('says how to start when there are none', async () => {
    serve({ 'GET /api/templates': () => [200, { templates: [], dir: '/state/templates' }] });
    const root = mount(<Templates />);
    await wait();
    expect(root.textContent).toContain('No templates yet');
    expect(button(root, 'New template')).toBeTruthy();
    expect(link(root, 'Go to Run').getAttribute('href')).toBe('/run');
  });
});

describe('Save as template', () => {
  const yaml = 'services:\n  web:\n    ports:\n      - "8080:80"\n    environment:\n      - API_KEY=s3cr3t\n';
  const candidates = [
    { id: 'c1', value: '8080', where: 'web · ports', name: 'WEB_PORT', label: 'Web port', on: true },
    { id: 'c2', value: 's3cr3t', where: 'web · API_KEY', name: 'API_KEY', label: 'API key', secret: true, on: true },
    { id: 'c3', value: '1.27', where: 'web · image tag', name: 'WEB_TAG', label: 'Web image tag', on: false },
  ];

  it('turns the ticked values into fill-ins', async () => {
    serve({
      'POST /api/templates/detect': () => [200, { candidates, services: ['web'] }],
      'POST /api/templates': (c) => [201, { ...media, id: 'web', name: c.body.name }],
    });
    let saved: Template | undefined;
    const root = mount(<SaveTemplateDialog yaml={yaml} name="web" onClose={() => {}} onSaved={(t) => (saved = t)} />);
    await wait();
    expect(calls[0].body).toEqual({ yaml });
    const rows = [...root.querySelectorAll('.tplcand:not(.head)')];
    expect(rows.map((r) => r.querySelector('.tplval .mono')?.textContent)).toEqual(['8080', '••••••••', '1.27']);
    expect((rows[2].querySelector('input[type=checkbox]') as HTMLInputElement).checked).toBe(false);

    // One name for two different values isn't allowed.
    type(rows[1].querySelector('input.input'), 'WEB_PORT');
    expect(root.textContent).toContain('WEB_PORT is used for two different values');
    expect(button(root, 'Save template').disabled).toBe(true);
    type(rows[1].querySelector('input.input'), 'SEERR_API_KEY');
    tick(rows[2].querySelector('input[type=checkbox]'), true);
    type(root.querySelector('input[aria-label="Template name"]'), 'Web server');
    type(root.querySelector('input[aria-label="Description"]'), 'nginx');

    act(() => button(root, 'Save template').click());
    await wait();
    await wait();
    expect(calls.find((c) => c.path === '/api/templates')?.body).toEqual({
      name: 'Web server',
      description: 'nginx',
      yaml,
      fillIns: [
        { id: 'c1', name: 'WEB_PORT', secret: false },
        { id: 'c2', name: 'SEERR_API_KEY', secret: true },
        { id: 'c3', name: 'WEB_TAG', secret: false },
      ],
    });
    expect(saved?.name).toBe('Web server');
  });

  it('shows why the panel refused it', async () => {
    serve({
      'POST /api/templates/detect': () => [200, { candidates: [], services: [] }],
      'POST /api/templates': () => [400, { code: 'invalid_template', error: 'The Compose file is empty.' }],
    });
    const root = mount(<SaveTemplateDialog yaml=" " name="x" onClose={() => {}} onSaved={() => {}} />);
    await wait();
    expect(root.textContent).toContain('No values that usually change were found');
    act(() => button(root, 'Save template').click());
    await wait();
    await wait();
    expect(root.querySelector('[role=alert]')?.textContent).toContain('The Compose file is empty.');
  });
});
