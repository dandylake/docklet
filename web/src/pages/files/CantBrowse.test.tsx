import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { CantBrowse } from './CantBrowse';

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

describe("Can't be browsed", () => {
  it('offers the filesystem as a .tar and each volume', async () => {
    vi.stubGlobal('fetch', async () =>
      new Response(
        JSON.stringify({
          Id: 'abc123',
          Name: '/static-site',
          Config: { Image: 'gcr.io/distroless/static' },
          Mounts: [
            { Type: 'volume', Name: 'site_content', Source: '/var/lib/docker/volumes/site_content/_data', Destination: '/srv', RW: true },
            { Type: 'bind', Source: '/etc/ssl', Destination: '/ssl', RW: false },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    const root = document.createElement('div');
    document.body.appendChild(root);
    act(() => render(<CantBrowse host="local" id="abc123" reason="no_tools" />, root));
    await act(async () => void (await new Promise((r) => setTimeout(r, 0))));
    expect(root.querySelector('h2')?.textContent).toBe("static-site can't be browsed file by file");
    expect(root.textContent).toContain('Its image (gcr.io/distroless/static) has no shell or stat program');
    expect(root.textContent).toContain('Download the whole filesystem as a .tar');
    expect(root.textContent).toContain('Browse its volume site_content → /srv');
    expect(root.querySelector('a.btn')?.getAttribute('href')).toBe('/files?t=vol%3Asite_content');
    expect(root.querySelectorAll('a.btn').length).toBe(1); // bind mounts aren't volumes
  });
});
