import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { ActivityEntry, ActivityPage } from '../../lib/activity';
import { location$ } from '../../lib/router';
import { Settings } from './Settings';

let asked: URLSearchParams[] = [];

/** Answers GET /api/activity with answer(query). */
function serve(answer: (q: URLSearchParams) => Partial<ActivityPage>) {
  asked = [];
  vi.stubGlobal('fetch', async (input: string) => {
    const url = new URL(input, 'http://x');
    if (url.pathname !== '/api/activity') return new Response('{}', { status: 404 });
    asked.push(url.searchParams);
    const page: ActivityPage = { entries: [], total: 0, file: { path: '/state/activity.jsonl', size: 4_400_000, cap: 50 << 20, oldest: '2026-09-14T10:00:00Z' }, hosts: ['homelab-01', 'panel'], ...answer(url.searchParams) };
    return new Response(JSON.stringify(page), { status: 200, headers: { 'Content-Type': 'application/json' } });
  });
}

const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));

let roots: HTMLElement[] = [];

function mount() {
  const root = document.createElement('div');
  roots.push(root);
  document.body.appendChild(root);
  act(() => render(<Settings section="activity" />, root));
  return root;
}

function go(url: string) {
  history.replaceState(null, '', url);
  location$.value = { path: window.location.pathname, search: window.location.search };
}

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text) as HTMLButtonElement;
const click = (el: Element) => act(() => (el as HTMLElement).click());
const rows = (root: Element) => [...root.querySelectorAll('tbody tr')].map((tr) => [...tr.querySelectorAll('td')].map((td) => td.textContent));

const now = new Date();
const today = (h: number, m: number, s: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate(), h, m, s).toISOString();

const entries: ActivityEntry[] = [
  { time: today(5, 31, 12), who: 'admin', type: 'settings', action: 'Revoked session', result: 'ok', target: 'Chrome 131 · Linux', host: 'panel', ip: '203.0.113.24', detail: 'Last used from 203.0.113.24.' },
  { time: today(3, 46, 58), who: 'unknown', type: 'signin', action: 'Failed sign-in', result: 'failed', host: 'panel', ip: '45.155.204.11', detail: 'Wrong password for admin' },
  { time: today(1, 5, 0), who: 'system', type: 'containers', action: 'Container exited', result: 'ok', target: 'backup-job', host: 'homelab-01', detail: 'Exit code 0.' },
];

beforeEach(() => go('/settings/activity'));

afterEach(() => {
  for (const r of roots) act(() => render(null, r));
  roots = [];
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

describe('Activity log', () => {
  it('lists entries as the board does, with the footer facts', async () => {
    serve(() => ({ entries, total: 2314 }));
    const root = mount();
    await wait();
    expect(root.querySelector('.snav a[aria-current=page]')?.textContent).toContain('Activity log');
    expect(root.querySelector('main')?.getAttribute('aria-label')).toBe('Activity log');
    expect(rows(root)).toEqual([
      ['05:31:12', 'admin', 'SettingsRevoked session', 'Chrome 131 · Linux (last used from 203.0.113.24)', 'panel', '203.0.113.24'],
      ['03:46:58', '—', 'Sign-inFailed sign-in', 'wrong password for admin', 'panel', '45.155.204.11'],
      ['01:05:00', 'system', 'ContainersContainer exited', 'backup-job (exit code 0)', 'homelab-01', '—'],
    ]);
    expect(root.querySelector('tbody tr:nth-child(2) .act')?.className).toBe('act red');
    expect(root.querySelector('.alogfoot')?.textContent).toContain('Showing 3 of 2,314 entries');
    expect(root.querySelector('.alogfoot .facts')?.textContent).toBe('Stored in /state/activity.jsonl · 4.2 MB of 50 MB · oldest entry 14 Sep 2026');
    // The default filter: the last 7 days, nothing else.
    expect([...asked[0].keys()]).toEqual(['since']);
    expect(Date.now() - Number(asked[0].get('since'))).toBeLessThan(7 * 86_400_000 + 5000);
  });

  it('keeps the filters in the URL and asks with them', async () => {
    serve(() => ({ entries }));
    const root = mount();
    await wait();
    await click(button(root, 'Sign-in'));
    await wait();
    expect(window.location.search).toBe('?type=signin');
    expect(asked.at(-1)!.get('type')).toBe('signin');

    await click(root.querySelector('[aria-label="Host: all hosts"]')!);
    await click(button(document.body, 'homelab-01'));
    await wait();
    expect(asked.at(-1)!.get('host')).toBe('homelab-01');
    expect(root.querySelector('[aria-label="Host: homelab-01"]')).not.toBeNull();

    await click(root.querySelector('[aria-label="Time: last 7 days"]')!);
    await click(button(document.body, 'All time'));
    await wait();
    expect(asked.at(-1)!.has('since')).toBe(false);
    expect(window.location.search).toBe('?type=signin&host=homelab-01&range=all');

    // Search waits for the typing to stop.
    const n = asked.length;
    const input = root.querySelector('[aria-label="Search activity"]') as HTMLInputElement;
    act(() => {
      input.value = '45.155 ';
      input.dispatchEvent(new Event('input', { bubbles: true }));
    });
    expect(asked.length).toBe(n);
    await wait(300);
    expect(asked.length).toBe(n + 1);
    expect(asked.at(-1)!.get('q')).toBe('45.155');
    expect(input.value).toBe('45.155 '); // what's typed stays as typed
  });

  it('shows more from where the page ended, within the same time range', async () => {
    serve((q) =>
      q.has('before') ? { entries: entries.slice(2), total: 3 } : { entries: entries.slice(0, 2), total: 3, next: entries[1].time },
    );
    const root = mount();
    await wait();
    expect(root.querySelector('.alogfoot')?.textContent).toContain('Showing 2 of 3 entries');
    await click(button(root, 'Show more'));
    await wait();
    expect(asked[1].get('before')).toBe(entries[1].time);
    expect(asked[1].get('since')).toBe(asked[0].get('since'));
    expect(rows(root).map((r) => r[3])).toEqual(['Chrome 131 · Linux (last used from 203.0.113.24)', 'wrong password for admin', 'backup-job (exit code 0)']);
    expect(button(root, 'Show more')).toBeUndefined();
  });

  it('exports what the filters show as CSV', async () => {
    go('/settings/activity?type=files&q=compose');
    serve(() => ({}));
    const clicked: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.getAttribute('href')!);
    });
    const root = mount();
    await wait();
    await click(button(root, 'Export CSV'));
    expect(clicked).toHaveLength(1);
    const url = new URL(clicked[0], 'http://x');
    expect(url.pathname).toBe('/api/activity.csv');
    expect(url.searchParams.get('type')).toBe('files');
    expect(url.searchParams.get('q')).toBe('compose');
    expect(url.searchParams.has('since')).toBe(true);
    vi.restoreAllMocks();
  });

  it('says when nothing matches, and clears the filters', async () => {
    go('/settings/activity?type=hosts&q=nothing');
    serve((q) => (q.has('type') ? {} : { entries, total: 3 }));
    const root = mount();
    await wait();
    expect(root.querySelector('.alogempty')?.textContent).toContain('No entries match these filters.');
    await click(button(root, 'Clear filters'));
    await wait();
    expect(window.location.search).toBe('');
    expect(rows(root)).toHaveLength(3);
    expect((root.querySelector('[aria-label="Search activity"]') as HTMLInputElement).value).toBe('');
  });
});
