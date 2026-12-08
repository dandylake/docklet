import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { currentHost, hosts, type Host } from '../../lib/hosts';
import type { ImageSummary } from '../../lib/images';
import type { Network } from '../../lib/networks';
import { navigate, query } from '../../lib/router';
import { narrow } from '../../lib/viewport';
import type { ContainerSummary, Volume } from '../../lib/volumes';
import { closeAllDialogs, DialogHost } from '../../components/Dialog';
import { bars } from '../../components/MobileShell';
import { Images } from '../images/Images';
import { Volumes } from '../volumes/Volumes';
import { Networks } from '../networks/Networks';

const DAY = 86400;
const now = Math.floor(Date.now() / 1000);
const img = (id: string, tags: string[], size: number, ageDays: number): ImageSummary => ({ Id: 'sha256:' + id.padEnd(64, '0'), RepoTags: tags, Size: size, Created: now - ageDays * DAY }) as ImageSummary;
const images = [
  img('aa', ['nextcloud:29-apache'], 1.3e9, 10),
  img('bb', ['nextcloud:28-apache'], 1.1e9, 60),
  img('cc', ['<none>:<none>'], 96e6, 5),
  img('dd', ['node:20-alpine'], 133e6, 30),
];
/** The docklet API's container list: nextcloud:29 is used. */
const apiContainers = [{ id: 'c1', name: 'nextcloud', imageId: images[0].Id, project: 'cloud', service: 'nextcloud', kind: 'running' }];

const vol = (Name: string, labels: Record<string, string> = {}): Volume => ({ Name, Driver: 'local', Mountpoint: `/var/lib/docker/volumes/${Name}/_data`, CreatedAt: '2026-08-02T10:00:00Z', Labels: labels, Scope: 'local', Options: {} }) as Volume;
const volumes = [vol('nextcloud_data', { 'com.docker.compose.project': 'cloud' }), vol('old_cache')];
const net = (Name: string, Id: string, Subnet = ''): Network => ({ Name, Id, Driver: Name === 'host' || Name === 'none' ? Name : 'bridge', Scope: 'local', Internal: false, EnableIPv6: false, Created: '2026-08-02T10:00:00Z', IPAM: { Config: Subnet ? [{ Subnet }] : [] }, Labels: {}, Options: {} }) as unknown as Network;
const networks = [net('bridge', 'n0', '172.17.0.0/16'), net('host', 'n1'), net('none', 'n2'), net('cloud_default', 'n3', '172.18.0.0/16'), net('old_test', 'n4', '172.22.0.0/16')];
const summaries: ContainerSummary[] = [
  {
    Id: 'c1',
    Names: ['/nextcloud'],
    State: 'running',
    Mounts: [{ Type: 'volume', Name: 'nextcloud_data', Destination: '/var/www/html', RW: true }],
    NetworkSettings: { Networks: { cloud_default: { NetworkID: 'n3', IPAddress: '172.18.0.2' } } },
    Labels: { 'com.docker.compose.project': 'cloud' },
  } as unknown as ContainerSummary,
];

let deletes: string[];
let root: HTMLElement;
const wait = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const q = <T extends Element = HTMLElement>(sel: string) => document.querySelector<T>(sel)!;
const qa = (sel: string) => [...document.querySelectorAll<HTMLElement>(sel)];
const byText = (sel: string, text: string) => qa(sel).find((b) => b.textContent?.includes(text))!;
const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  narrow.value = true;
  deletes = [];
  hosts.value = [{ id: 'local', name: 'homelab-01', state: 'local', local: true, status: {} } as Host];
  currentHost.value = 'local';
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, 'http://x');
    const p = url.pathname.replace('/api/hosts/local', '');
    if (init.method === 'DELETE') {
      deletes.push(decodeURIComponent(p));
      return json({});
    }
    if (p === '/docker/images/json') return json(images);
    if (p === '/containers') return json(apiContainers);
    if (p === '/docker/volumes') return json({ Volumes: volumes });
    if (p === '/docker/containers/json') return json(summaries);
    if (p === '/docker/networks') return json(networks);
    if (p.startsWith('/docker/networks/')) return json(networks.find((n) => n.Id === p.split('/').pop()));
    if (p.endsWith('/history')) return json([{ CreatedBy: 'FROM scratch', Size: 1 }]);
    if (p.startsWith('/docker/images/')) return json({ Id: 'x', Os: 'linux', Architecture: 'amd64' });
    return json({});
  });
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  act(() => closeAllDialogs());
  act(() => render(null, root));
  document.body.innerHTML = '';
  narrow.value = false;
  vi.unstubAllGlobals();
});

async function open(path: string, Page: () => preact.JSX.Element) {
  navigate(path);
  act(() =>
    render(
      <>
        <Page />
        <DialogHost />
      </>,
      root,
    ),
  );
  await wait();
  await wait();
}

describe('resources on a phone', () => {
  it('have their own header with a way back to More', () => {
    for (const p of ['/images', '/volumes', '/networks']) expect(bars(p, false)).toEqual({ top: false, tabs: true });
  });

  it('lists unused images first and cleans up the ticked ones', async () => {
    await open('/images', Images);
    expect(q('.mback').getAttribute('href')).toBe('/more');
    expect(q('.mpsub').textContent).toBe('homelab-01 · 4 images · 2.4 GB on disk');
    expect(qa('.mchip').map((c) => c.textContent)).toEqual(['All4', 'In use1', 'Unused3']);
    expect(qa('.mgtitle').map((t) => t.textContent)).toEqual(['Not used by any container', 'In use']);
    const names = qa('.mresname').map((n) => n.textContent);
    expect(names).toEqual(['nextcloud:28-apacheUnused', 'node:20-alpineUnused', '<none> cc0000000000Dangling', 'nextcloud:29-apache']);
    const subs = qa('.mressub').map((n) => n.textContent);
    expect(subs[0]).toMatch(/^replaced by 29-apache · /);
    expect(subs[1]).toMatch(/^not used · /);
    expect(subs[2]).toBe('left over from a build');
    expect(subs[3]).toBe('used by cloud/nextcloud');
    expect(q('.mcallout').textContent).toContain('1.2 GB can be freed');
    expect(q('.mcallout').textContent).toContain('1 old version, 1 unused image and 1 leftover build layer');

    await act(() => byText('.mcallout button', 'Clean up').click());
    const sheet = q('.mclean');
    const boxes = [...sheet.querySelectorAll<HTMLInputElement>('input[type=checkbox]')];
    expect(boxes.map((b) => b.checked)).toEqual([true, true, true]);
    expect(byText('.mdangerbtn', 'Remove').textContent).toBe('Remove 3 images');
    await act(() => boxes[1].click());
    expect(q('.mdangerbtn').textContent).toBe('Remove 2 images');
    await act(() => q('.mdangerbtn').click());
    await wait();
    expect(deletes).toEqual(['/docker/images/nextcloud:28-apache', '/docker/images/' + images[2].Id]);
    expect(document.querySelector('.mclean')).toBeNull();
  });

  it('opens an image in a sheet through ?inspect, with Remove off while it is used', async () => {
    await open('/images', Images);
    await act(() => byText('.mresmain', 'nextcloud:29-apache').click());
    await wait();
    expect(query.value.get('inspect')).toBe('nextcloud:29-apache');
    const sheet = q('[role=dialog][aria-label="Image details"]');
    expect(sheet.textContent).toContain('Platformlinux/amd64');
    const remove = byText('.maction', 'Remove…') as HTMLButtonElement;
    expect(remove.disabled).toBe(true);
    expect(remove.textContent).toContain('Used by nextcloud. Remove the container first.');
    await act(() => byText('.mcancelbtn', 'Close').click());
    expect(query.value.get('inspect')).toBeNull();
    expect(document.querySelector('[aria-label="Image details"]')).toBeNull();
  });

  it('sends an in-use volume to Files and reviews the unattached one', async () => {
    await open('/volumes', Volumes);
    expect(qa('.mgtitle').map((t) => t.textContent)).toEqual(['Not attached', 'In use']);
    expect(q('a.mresmain').getAttribute('href')).toBe('/files?t=vol%3Anextcloud_data');
    expect(q('a.mresmain').textContent).toContain('nextcloud → /var/www/html');
    expect(q('.mcallout').textContent).toContain('old_cache isn’t attached');
    await act(() => byText('.mcallout button', 'Review').click());
    await wait();
    const sheet = q('[role=dialog][aria-label="Volume details"]');
    expect(sheet.textContent).toContain('Not used by any container');
    expect((byText('.maction', 'Remove…') as HTMLButtonElement).disabled).toBe(false);
    expect(byText('.maction', 'Browse files').getAttribute('href')).toBe('/files?t=vol%3Aold_cache');
    await act(() => byText('.maction', 'Remove…').click());
    expect(q('.dialog').textContent).toContain('Remove volume old_cache?');

    // The in-use row's chevron opens its details instead of Files.
    act(() => closeAllDialogs());
    await act(() => q<HTMLButtonElement>('button[aria-label="Details of nextcloud_data"]').click());
    await wait();
    expect((byText('.maction', 'Remove…') as HTMLButtonElement).disabled).toBe(true);
  });

  it('puts built-in networks last, and filters to the unused one', async () => {
    await open('/networks', Networks);
    expect(qa('.mgtitle').map((t) => t.textContent)).toEqual(['Compose and custom', 'Unused', 'Built in']);
    expect(q('.mpsub').textContent).toBe('homelab-01 · 5 networks · 1 unused');
    const rows = qa('.mresmain').map((r) => r.textContent);
    expect(rows[0]).toContain('bridge · 172.18.0.0/16 · nextcloud');
    expect(rows[1]).toContain('old_testUnused');
    expect(rows[1]).toContain('no containers');
    expect(rows.slice(2).map((r) => r.split(' ')[0])).toEqual(['bridgeBuilt', 'hostBuilt', 'noneBuilt']);

    await act(() => byText('.mchip', 'Unused').click());
    expect(qa('.mresmain').map((r) => r.querySelector('.mono')!.textContent)).toEqual(['old_test']);

    await act(() => byText('.mchip', 'All').click());
    await act(() => byText('.mresmain', 'host').click());
    await wait();
    const remove = byText('.maction', 'Remove network…') as HTMLButtonElement;
    expect(remove.disabled).toBe(true);
    expect(remove.textContent).toContain('Built into Docker.');
  });
});
