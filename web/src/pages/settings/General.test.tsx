import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { DEFAULTS, type Settings as S, type SettingsAnswer } from '../../lib/settings';
import { location$, navigate } from '../../lib/router';
import { DialogHost } from '../../components/Dialog';
import { Settings } from './Settings';

let saved: S;
let puts: S[] = [];
let fixed: SettingsAnswer['fixed'] = {};

function answer(): SettingsAnswer {
  return {
    settings: saved,
    defaultDisplayName: 'homelab-01',
    fixed,
    storage: { metricsHours: 24, events: 1000, activity: { path: '/state/activity.jsonl', size: 4_400_000, cap: 50 << 20 } },
  };
}

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  saved = { ...DEFAULTS };
  puts = [];
  fixed = {};
  go('/settings/general');
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const url = new URL(input, 'http://x');
    if (url.pathname === '/api/settings' && init?.method === 'PUT') {
      const next = JSON.parse(init.body as string) as S;
      puts.push(next);
      if (next.publicUrl === 'nope') return json({ error: 'Enter a full address such as https://docklet.example.com.', code: 'invalid_setting', field: 'publicUrl' }, 400);
      saved = next;
      return json(answer());
    }
    if (url.pathname === '/api/settings') return json(answer());
    if (url.pathname === '/api/updates') return json({ state: 'up_to_date', current: '0.4.0', dev: false, latest: '0.4.0', checkedAt: new Date().toISOString(), enabled: true });
    if (url.pathname === '/api/session') return json({ authenticated: false, needsSetup: false, hostName: 'homelab-01' });
    return json({}, 404);
  });
});

let roots: HTMLElement[] = [];
afterEach(() => {
  for (const r of roots) act(() => render(null, r));
  roots = [];
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

function go(url: string) {
  history.replaceState(null, '', url);
  location$.value = { path: window.location.pathname, search: window.location.search };
}

const wait = (ms = 0) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));

async function mount() {
  const root = document.createElement('div');
  roots.push(root);
  document.body.appendChild(root);
  act(() =>
    render(
      <>
        <Settings section="general" />
        <DialogHost />
      </>,
      root,
    ),
  );
  await wait();
  await wait();
  return root;
}

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text) as HTMLButtonElement;
const sw = (root: Element, label: string) => root.querySelector(`[role=switch][aria-label="${label}"]`) as HTMLButtonElement;
const click = (el: Element) => act(() => (el as HTMLElement).click());
function type(input: HTMLInputElement, v: string) {
  act(() => {
    input.value = v;
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

describe('Settings · General', () => {
  it('shows the stored settings and the storage facts', async () => {
    const root = await mount();
    expect(sw(root, 'Open text files in the editor').getAttribute('aria-checked')).toBe('true');
    expect(sw(root, 'Show hidden files').getAttribute('aria-checked')).toBe('false');
    expect((root.querySelector('input[placeholder="homelab-01"]') as HTMLInputElement).value).toBe('');
    expect(root.textContent).toContain('last 1,000 · in memory');
    expect(root.textContent).toContain('4 MB of 50 MB · /state/activity.jsonl');
    expect(root.textContent).toContain('Up to date');
    expect(root.querySelector('.savebar')).toBeNull();
  });

  it('collects edits and saves them all at once', async () => {
    const root = await mount();
    await click(sw(root, 'Show hidden files'));
    await click(button(root, '20 MB'));
    await click(button(root, 'tar.gz'));
    expect(root.querySelector('.savebar')?.textContent).toContain('You have unsaved changes');
    await click(button(root, 'Save changes'));
    await wait();
    expect(puts).toHaveLength(1);
    expect(puts[0]).toMatchObject({ showHidden: true, maxEditMB: 20, downloadFormat: 'tar.gz', openInEditor: true });
    expect(root.querySelector('.savebar')).toBeNull();
  });

  it('shows a save error next to its field', async () => {
    const root = await mount();
    type(root.querySelector('input[type=url]') as HTMLInputElement, 'nope');
    await click(button(root, 'Save changes'));
    await wait();
    const field = (root.querySelector('input[type=url]') as HTMLElement).closest('.field')!;
    expect(field.querySelector('.error')?.textContent).toContain('Enter a full address');
    expect(saved.publicUrl).toBe('');
  });

  it('discards edits', async () => {
    const root = await mount();
    await click(sw(root, 'Confirm before overwriting'));
    await click(button(root, 'Discard'));
    expect(sw(root, 'Confirm before overwriting').getAttribute('aria-checked')).toBe('true');
    expect(root.querySelector('.savebar')).toBeNull();
  });

  it('asks before leaving with unsaved changes', async () => {
    const root = await mount();
    await click(sw(root, 'Show hidden files'));
    act(() => navigate('/containers'));
    expect(window.location.pathname).toBe('/settings/general');
    expect(document.body.textContent).toContain('Leave without saving?');
    await click(button(document.body, 'Leave'));
    await wait();
    expect(window.location.pathname).toBe('/containers');
    void root;
  });

  it('says when the environment fixes the editor limit', async () => {
    fixed = { maxEditMB: 'DOCKLET_MAX_EDIT_MB' };
    saved = { ...DEFAULTS, maxEditMB: 8 };
    const root = await mount();
    expect(root.textContent).toContain('Set with DOCKLET_MAX_EDIT_MB (8 MB)');
    expect(button(root, '5 MB')).toBeUndefined();
  });
});
