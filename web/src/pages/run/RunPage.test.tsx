import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { type Job, jobs } from '../../lib/jobs';
import type { Preview } from '../../lib/run';
import { RunView } from './RunPage';
import { clearDraft, draft, setDraft } from './draft';
import { templates } from '../../lib/templates';

type Call = { method: string; path: string; body?: any };
let calls: Call[] = [];

/** Answers fetch from a table of "METHOD /path" → [status, json]. */
function serve(routes: Record<string, (c: Call) => [number, unknown]>) {
  calls = [];
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const c: Call = { method: init.method ?? 'GET', path: url.pathname.replace('/api/hosts/local', ''), body: init.body ? JSON.parse(init.body as string) : undefined };
    calls.push(c);
    const route = routes[`${c.method} ${c.path}`];
    const [status, json] = route ? route(c) : [404, { error: 'no route', code: 'not_found' }];
    return new Response(JSON.stringify(json), { status, headers: { 'Content-Type': 'application/json' } });
  });
}

const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));
/** Past the preview's 400 ms pause, and its answer. */
const settle = () => wait(450).then(() => wait());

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

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text) as HTMLButtonElement;
const link = (root: Element, text: string) => [...root.querySelectorAll('a')].find((a) => a.textContent?.trim() === text) as HTMLAnchorElement;

const ready: Preview = {
  rows: [
    { label: 'Image', value: 'nginx:alpine · will be pulled' },
    { label: 'Container', value: 'web' },
  ],
  checks: [
    { level: 'info', text: 'Runs in the background: -d added' },
    { level: 'ok', text: 'Port 18090 is free' },
  ],
  ready: true,
};

function job(id: string, patch: Partial<Job>): Job {
  return { id, host: 'local', kind: 'deploy', title: 'Running web', quiet: false, state: 'running', progress: -1, started: Date.now() - 3000, cancellable: true, ...patch };
}

afterEach(() => {
  document.body.innerHTML = '';
  jobs.value = {};
  clearDraft();
  templates.value = undefined;
  vi.unstubAllGlobals();
});

describe('Run page', () => {
  it('previews a command after typing stops, runs it and shows the result', async () => {
    serve({
      'POST /run/preview': (c) => [200, c.body.command.includes('postgres') ? { ...ready, checks: [{ level: 'error', text: 'Name postgres is used by another container' }], ready: false } : ready],
      'POST /run': () => [202, job('j1', {})],
      'GET /api/jobs/j1': () => [200, { job: job('j1', {}), lines: [{ n: 0, s: 'cmd', t: '$ docker run -d --name web … nginx:alpine' }] }],
    });
    const root = mount(<RunView host="local" />);
    act(() => button(root, 'docker run').click());
    const run = () => button(root, 'Run container');
    expect(root.textContent).toContain('Paste a command to see what it will do.');
    expect(run().disabled).toBe(true);

    type(root.querySelector('textarea'), 'docker run --name postgres nginx:alpine');
    await settle();
    expect(root.textContent).toContain('Name postgres is used by another container');
    expect(run().disabled).toBe(true);

    type(root.querySelector('textarea'), 'docker run --name web -p 18090:80 nginx:alpine');
    expect(run().disabled).toBe(true); // the old answer is for other text
    await settle();
    expect(calls.filter((c) => c.path === '/run/preview').length).toBe(2);
    expect(root.textContent).toContain('nginx:alpine · will be pulled');
    expect(root.textContent).toContain('Port 18090 is free');
    expect(run().disabled).toBe(false);

    act(() => run().click());
    await wait();
    await wait();
    expect(calls.find((c) => c.path === '/run')?.body).toEqual({ mode: 'run', command: 'docker run --name web -p 18090:80 nginx:alpine' });
    expect(root.textContent).toContain('Running web…');
    expect(root.querySelector('[role=log]')?.textContent).toContain('$ docker run -d --name web … nginx:alpine');
    expect(root.textContent).toContain('Keeps going if you leave this page.');
    expect(button(root, 'Cancel run')).toBeTruthy();

    const id = 'a'.repeat(64);
    act(() => {
      jobs.value = { j1: job('j1', { state: 'done', message: 'web is running', finished: Date.now(), result: { mode: 'run', name: 'web', image: 'nginx:alpine', openPort: 18090, code: 0, containerId: id } }) };
    });
    expect(root.textContent).toContain('web is running');
    expect(root.textContent).toContain('finished in 3 s');
    expect(link(root, 'Open container').getAttribute('href')).toBe(`/containers/${id}`);
    expect(link(root, `Open http://${location.hostname}:18090`)).toBeTruthy();

    act(() => button(root, 'Run another').click());
    expect(draft.value.command).toBe('');
    expect((root.querySelector('textarea') as HTMLTextAreaElement).value).toBe('');
  });

  it('shows why a run was refused', async () => {
    serve({
      'POST /run/preview': () => [200, ready],
      'POST /run': () => [409, { code: 'not_ready', error: 'Port 18090 is used by sonarr.' }],
    });
    setDraft({ mode: 'run', command: 'docker run --name web nginx:alpine' });
    const root = mount(<RunView host="local" />);
    await settle();
    act(() => button(root, 'Run container').click());
    await wait();
    await wait();
    expect(root.querySelector('[role=alert]')?.textContent).toContain('Port 18090 is used by sonarr.');
    expect(root.querySelector('textarea')).toBeTruthy();
  });

  it('goes back to edit after a failed deploy and may replace the file it left', async () => {
    serve({
      'POST /run/preview': (c) => [200, { ...ready, file: `/srv/stacks/${c.body.project}/compose.yaml` }],
      'POST /run': (c) => [202, job(c.body.after ? 'j2' : 'j1', { title: 'Deploying tv' })],
      'GET /api/jobs/j1': () => [200, { job: job('j1', {}), lines: [] }],
      'GET /api/jobs/j2': () => [200, { job: job('j2', {}), lines: [] }],
    });
    const root = mount(<RunView host="local" />);
    expect(button(root, 'Compose project').getAttribute('aria-pressed')).toBe('true'); // the default
    type(root.querySelector('input[aria-label="Project name"]'), 'tv');
    type(root.querySelector('textarea[aria-label="compose.yaml"]'), 'services:\n  web:\n    image: nginx:alpine\n');
    await settle();
    expect(root.textContent).toContain('/srv/stacks/tv/compose.yaml');
    expect(root.querySelector('.yamled .k')?.textContent).toBe('services:');
    act(() => button(root, 'Deploy project').click());
    await wait();
    await wait();
    expect(calls.find((c) => c.path === '/run')?.body).toEqual({ mode: 'compose', project: 'tv', yaml: 'services:\n  web:\n    image: nginx:alpine\n', pull: true });

    act(() => {
      jobs.value = { j1: job('j1', { title: 'Deploying tv', state: 'failed', error: 'docker compose up exited with code 1: port is already allocated', finished: Date.now(), result: { mode: 'compose', name: 'tv', code: 1 } }) };
    });
    expect(root.querySelector('[role=alert]')?.textContent).toContain("Couldn't deploy tv");
    expect(root.textContent).toContain('port is already allocated');

    act(() => button(root, 'Back to edit').click());
    expect((root.querySelector('textarea[aria-label="compose.yaml"]') as HTMLTextAreaElement).value).toContain('image: nginx:alpine');
    await settle();
    const previews = calls.filter((c) => c.path === '/run/preview');
    expect(previews[previews.length - 1].body.replace).toBe(true);
    act(() => button(root, 'Deploy project').click());
    await wait();
    expect(calls.filter((c) => c.path === '/run').pop()?.body.after).toBe('j1');
  });

  it('opens on a job from its notification, without editing', async () => {
    jobs.value = { j9: job('j9', { title: 'Redeploying media', state: 'done', message: 'Redeployed media · 2 containers', finished: Date.now(), result: { mode: 'redeploy', name: 'media', code: 0, containers: 2 } }) };
    serve({ 'GET /api/jobs/j9': () => [200, { job: jobs.value.j9, lines: [{ n: 4, s: 'out', t: ' Container media-worker-1 Started' }] }] });
    setDraft({ mode: 'compose', project: 'tv', yaml: 'services: {}\n' }); // typed earlier: still no Back to edit
    const root = mount(<RunView host="local" jobId="j9" />);
    await wait();
    expect(root.textContent).toContain('Redeployed media · 2 containers');
    expect(root.textContent).toContain('… 4 earlier lines not kept');
    expect(root.querySelector('.runlog .green')?.textContent).toBe(' Container media-worker-1 Started');
    expect(link(root, 'Open project').getAttribute('href')).toBe('/containers?project=media');
    expect(root.querySelector('[role=group]')).toBeNull(); // no form
    expect(button(root, 'Back to edit')).toBeUndefined();
  });

  it('starts a Compose project from a template and sends its values', async () => {
    const yaml = 'services:\n  db:\n    image: postgres:${PG_VERSION:-16}\n    environment:\n      - POSTGRES_PASSWORD=${DB_PASSWORD}\n';
    const tpl = {
      id: 'postgres',
      name: 'Postgres database',
      description: 'Postgres with a strong password',
      services: ['db'],
      used: 5,
      created: '',
      updated: '',
      vars: [
        { name: 'PG_VERSION', label: 'Postgres version', default: '16', hasDefault: true },
        { name: 'DB_PASSWORD', label: 'Password', secret: true },
      ],
    };
    serve({
      'GET /api/templates': () => [200, { templates: [tpl], dir: '/state/templates' }],
      'GET /api/templates/postgres': () => [200, { ...tpl, yaml }],
      'POST /run/preview': (c) => [200, c.body.values?.DB_PASSWORD ? ready : { rows: [], checks: [{ level: 'error', text: 'Fill in DB_PASSWORD: these values have no default.' }], ready: false }],
      'POST /run': () => [202, job('j1', { title: 'Deploying postgres' })],
      'GET /api/jobs/j1': () => [200, { job: job('j1', {}), lines: [] }],
    });
    const root = mount(<RunView host="local" />);
    await wait();
    const picker = root.querySelector('button[aria-haspopup=listbox]') as HTMLButtonElement;
    expect(picker.textContent).toContain('Blank');
    act(() => picker.click());
    const option = [...root.querySelectorAll('[role=option]')].find((o) => o.textContent?.includes('Postgres database')) as HTMLButtonElement;
    expect(option.textContent).toContain('2 values');
    expect(link(root, 'Manage templates →').getAttribute('href')).toBe('/run/templates');
    act(() => option.click());
    await wait();
    await wait();
    expect(picker.textContent).toContain('Postgres database · 2 values');
    expect((root.querySelector('input[aria-label="Project name"]') as HTMLInputElement).value).toBe('postgres');
    expect((root.querySelector('textarea[aria-label="compose.yaml"]') as HTMLTextAreaElement).value).toBe(yaml);
    expect([...root.querySelectorAll('.yamled .v')].map((e) => e.textContent)).toEqual(['${PG_VERSION:-16}', '${DB_PASSWORD}']);

    const values = root.querySelector('[aria-label="Template values"]')!;
    expect((values.querySelector('input[aria-label="Postgres version"]') as HTMLInputElement).value).toBe('16');
    const pw = values.querySelector('input[aria-label="Password"]') as HTMLInputElement;
    expect(pw.type).toBe('password');
    expect(pw.placeholder).toBe('Required');
    expect(values.textContent).toContain('secret');
    await settle();
    expect(root.textContent).toContain('Fill in DB_PASSWORD');
    expect(button(root, 'Deploy project').disabled).toBe(true);

    act(() => button(values, 'Generate').click());
    const secret = draft.value.values.DB_PASSWORD;
    expect(secret).toMatch(/^[A-Za-z0-9]{24}$/);
    await settle();
    const preview = calls.filter((c) => c.path === '/run/preview').pop()!;
    expect(preview.body).toMatchObject({ mode: 'compose', project: 'postgres', template: 'postgres', values: { PG_VERSION: '16', DB_PASSWORD: secret } });
    act(() => button(root, 'Deploy project').click());
    await wait();
    await wait();
    expect(calls.find((c) => c.path === '/run')?.body).toMatchObject({ template: 'postgres', values: { DB_PASSWORD: secret } });
  });

  it('asks for the values of a pasted file that has fill-ins', async () => {
    serve({ 'GET /api/templates': () => [200, { templates: [], dir: '' }], 'POST /run/preview': () => [200, ready] });
    const root = mount(<RunView host="local" />);
    type(root.querySelector('textarea[aria-label="compose.yaml"]'), 'services:\n  web:\n    ports:\n      - "${PORT:-8080}:80" # not ${THIS}\n');
    const input = root.querySelector('input[aria-label="Port"]') as HTMLInputElement;
    expect(input.value).toBe('');
    expect(input.placeholder).toBe('8080');
    expect(root.querySelectorAll('[aria-label="Template values"] input').length).toBe(1);
    type(root.querySelector('input[aria-label="Project name"]'), 'web');
    await settle();
    const last = calls.filter((c) => c.path === '/run/preview').pop()!;
    expect(last.body.values).toEqual({});
    expect(last.body.template).toBeUndefined();
  });
});
