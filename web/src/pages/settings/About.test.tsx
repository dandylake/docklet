import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { location$ } from '../../lib/router';
import { type AboutInfo, releaseNotes, systemText } from './About';
import { Settings } from './Settings';

const info: AboutInfo = {
  version: '0.4.0',
  commit: 'a1c9e04',
  date: '2026-12-01',
  update: { state: 'available', current: '0.4.0', dev: false, latest: '0.5.0', notesUrl: 'https://github.com/dandylake/docklet/releases/tag/v0.5.0', enabled: true },
  system: [
    { label: 'Panel uptime', value: '12 days 4 hours' },
    { label: 'Docker Engine', value: '27.3.1 · API 1.47' },
  ],
};

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

describe('Settings · About', () => {
  it('shows the version, update and system rows', async () => {
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify(info), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    history.replaceState(null, '', '/settings/about');
    location$.value = { path: '/settings/about', search: '' };
    const root = document.createElement('div');
    document.body.appendChild(root);
    act(() => render(<Settings section="about" />, root));
    await act(async () => void (await new Promise((r) => setTimeout(r, 0))));
    expect(root.textContent).toContain('0.5.0 available');
    expect(root.textContent).toContain('build a1c9e04 · released 1 Dec 2026');
    expect(root.textContent).toContain('27.3.1 · API 1.47');
    expect(root.textContent).toContain('Docklet is released under Apache-2.0');
    expect(root.querySelector('a[href="/api/about/diagnostics"]')?.hasAttribute('download')).toBe(true);
    expect((root.querySelector('.aboutver a') as HTMLAnchorElement).href).toBe(info.update.notesUrl);
    act(() => render(null, root));
  });

  it('copies plain text and links release notes', () => {
    expect(systemText(info)).toBe('Docklet 0.4.0 (build a1c9e04, released 2026-12-01)\nPanel uptime: 12 days 4 hours\nDocker Engine: 27.3.1 · API 1.47');
    expect(systemText({ ...info, commit: undefined })).toMatch(/^Docklet 0.4.0 \(development build\)/);
    expect(releaseNotes(info)).toBe('https://github.com/dandylake/docklet/releases/tag/v0.4.0');
    expect(releaseNotes({ ...info, update: { ...info.update, dev: true } })).toBe('https://github.com/dandylake/docklet/releases');
  });
});
