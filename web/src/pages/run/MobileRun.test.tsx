import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { currentHost, hosts, type Host } from '../../lib/hosts';
import { jobs } from '../../lib/jobs';
import type { Preview } from '../../lib/run';
import { navigate } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import { type Template, templates } from '../../lib/templates';
import { closeAllDialogs, DialogHost } from '../../components/Dialog';
import { clearDraft, draft } from './draft';
import { RunPage } from './RunPage';

type Call = { method: string; path: string; body?: any };
let calls: Call[] = [];
let root: HTMLElement;

const yaml = 'services:\n  db:\n    image: postgres:${PG_VERSION:-16}\n    environment:\n      POSTGRES_PASSWORD: ${DB_PASSWORD}\n    ports:\n      - "${PORT:-5432}:5432"\n';
const tpl: Template = {
  id: 'postgres',
  name: 'Postgres',
  services: ['db'],
  used: 2,
  created: '',
  updated: '',
  vars: [
    { name: 'PG_VERSION', label: 'Postgres version', default: '16', hasDefault: true },
    { name: 'DB_PASSWORD', label: 'Password', secret: true },
    { name: 'PORT', label: 'Port', default: '5432', hasDefault: true },
  ],
};

/** The preview a file with this port gets: 5432 is taken by another project. */
function preview(body: any): Preview {
  const port = body.values?.PORT || '5432';
  if (port === '5432') return { rows: [], checks: [{ level: 'error', text: 'Port 5432 is used by pg-old', port: 5432, suggest: 5433 }], ready: false };
  return { rows: [{ label: 'Ports', value: port }], checks: [{ level: 'ok', text: `Port ${port} is free` }], ready: !!body.values?.DB_PASSWORD };
}

beforeEach(() => {
  narrow.value = true;
  hosts.value = [{ id: 'local', name: 'homelab-01', state: 'local', local: true, status: {} } as Host];
  currentHost.value = 'local';
  calls = [];
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const c: Call = { method: init.method ?? 'GET', path: url.pathname.replace('/api/hosts/local', ''), body: init.body ? JSON.parse(init.body as string) : undefined };
    calls.push(c);
    const routes: Record<string, () => [number, unknown]> = {
      'GET /api/templates': () => [200, { templates: [tpl], dir: '/state/templates' }],
      'GET /api/templates/postgres': () => [200, { ...tpl, yaml }],
      'POST /run/preview': () => [200, preview(c.body)],
      'POST /run': () => [202, { id: 'j1', host: 'local', kind: 'deploy', title: 'Deploying postgres', state: 'running', progress: -1, started: Date.now(), cancellable: true }],
      'GET /api/jobs/j1': () => [200, { job: { id: 'j1', state: 'running' }, lines: [] }],
    };
    const route = routes[`${c.method} ${c.path}`];
    const [status, json] = route ? route() : [404, { error: 'no route', code: 'not_found' }];
    return new Response(JSON.stringify(json), { status, headers: { 'Content-Type': 'application/json' } });
  });
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  act(() => closeAllDialogs());
  act(() => render(null, root));
  document.body.innerHTML = '';
  narrow.value = false;
  jobs.value = {};
  clearDraft();
  templates.value = undefined;
  vi.unstubAllGlobals();
});

const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));
/** Past the preview's 400 ms pause, and its answer. */
const settle = () => wait(450).then(() => wait());
const q = <T extends Element = HTMLElement>(sel: string) => document.querySelector<T>(sel)!;
const button = (text: string) => [...document.querySelectorAll<HTMLElement>('button, a')].find((b) => (b.getAttribute('aria-label') ?? b.textContent?.trim()) === text)!;
function type(el: Element, value: string) {
  act(() => {
    (el as HTMLInputElement).value = value;
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

async function open(path: string, section = 'run') {
  navigate(path);
  act(() =>
    render(
      <>
        <RunPage section={section} />
        <DialogHost />
      </>,
      root,
    ),
  );
  await wait();
  await wait();
}

describe('Run on a phone', () => {
  it('picks a template from the sheet, offers a free port and deploys', async () => {
    await open('/run');
    expect(q('.mseg').textContent).toContain('Templates1');
    expect(q('.mtplrow').textContent).toContain('None');

    act(() => q('.mtplrow').click());
    const sheet = q('.mpicker');
    expect(sheet.textContent).toContain('3 fill-ins · used 2 times');
    act(() => [...sheet.querySelectorAll('button')].find((b) => b.textContent?.includes('Postgres'))!.click());
    await wait();
    await wait();
    expect(document.querySelector('.mpicker')).toBeNull();
    expect(q('.mtplrow').textContent).toContain('Postgres');
    expect(q<HTMLInputElement>('input[aria-label="Project name"]').value).toBe('postgres');

    const values = q('[aria-label="Template values"]');
    const pw = values.querySelector<HTMLInputElement>('input[aria-label="Password"]')!;
    expect(pw.type).toBe('password');
    act(() => button('Show Password').click());
    expect(pw.type).toBe('text');
    type(pw, 's3cret');
    await settle();

    // 5432 (the default) is taken: the hint says by whom and offers the free one.
    const hint = q('#tv-PORT-hint');
    expect(hint.textContent).toBe('5432 is used by pg-old — use 5433, it\'s free');
    expect(q('.mdeploybtn').hasAttribute('disabled')).toBe(true);
    act(() => button('use 5433').click());
    expect(draft.value.values.PORT).toBe('5433');
    await settle();
    expect(q('#tv-PORT-hint').textContent).toBe('Default 5432');
    expect(q('.mwill').textContent).toContain('5433');

    const deploy = q<HTMLButtonElement>('.mdeploybtn');
    expect(deploy.textContent).toBe('Deploy postgres');
    expect(deploy.disabled).toBe(false);
    act(() => deploy.click());
    await wait();
    await wait();
    expect(calls.find((c) => c.method === 'POST' && c.path === '/run')?.body).toMatchObject({ mode: 'compose', template: 'postgres', values: { DB_PASSWORD: 's3cret', PORT: '5433' } });
  });

  it('shows the file with the values filled in, secrets hidden', async () => {
    await open('/run?template=postgres');
    await wait();
    type(q('input[aria-label="Password"]'), 'hunter2');
    act(() => button('Show compose.yaml with these values').click());
    const text = q('.mfpre').textContent!;
    expect(text).toContain('image: postgres:16');
    expect(text).toContain('POSTGRES_PASSWORD: ••••••••');
    expect(text).not.toContain('hunter2');
    expect(text).toContain('"5432:5432"');
  });

  it('lists templates as cards with their fill-ins', async () => {
    await open('/run/templates', 'templates');
    const card = q('.mtplcard');
    expect(card.textContent).toContain('Postgres');
    expect(card.textContent).toContain('1 service · used 2 times');
    expect([...card.querySelectorAll('.mtplvars span')].map((s) => [s.textContent, s.classList.contains('secret')])).toEqual([
      ['PG_VERSION', false],
      ['DB_PASSWORD', true],
      ['PORT', false],
    ]);
    expect(button('Use template').getAttribute('href')).toBe('/run?template=postgres');
  });
});
