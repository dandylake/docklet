import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { currentHost, hosts } from '../lib/hosts';
import { navigate, path } from '../lib/router';
import { session } from '../lib/session';
import { narrow } from '../lib/viewport';
import { ConfirmDialog, DialogHost, closeAllDialogs, openDialog } from './Dialog';
import { bars, MobileHeader, TabBar } from './MobileShell';
import { ChipRow } from './ChipRow';
import { RowMenu } from './RowMenu';
import { ActionBar, SelectHeader, selectMode } from './SelectBar';
import { indentLines, toggleComment, typeText } from './KeyBar';
import { settle } from './SwipeRow';
import { More } from '../pages/More';

const st = { reachable: true, dockerHost: '', agentVersion: '0.4.0', dockerVersion: '27.3.1' };
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

function mount(node: preact.ComponentChildren) {
  const root = document.createElement('div');
  document.body.appendChild(root);
  render(node, root);
  return root;
}

afterEach(() => {
  closeAllDialogs();
  document.body.innerHTML = '';
  hosts.value = undefined;
  currentHost.value = 'local';
  narrow.value = false;
  selectMode.value = false;
  vi.unstubAllGlobals();
});

describe('the bars rule', () => {
  it('keeps the shell top bar for Home only and hides the tab bar in select mode', () => {
    expect(bars('/', false)).toEqual({ top: true, tabs: true });
    expect(bars('/more', false)).toEqual({ top: false, tabs: true });
    expect(bars('/more', true)).toEqual({ top: false, tabs: false });
    for (const p of ['/containers', '/containers/web/logs', '/run/templates', '/settings/hosts', '/nope'])
      expect(bars(p, false)).toEqual({ top: false, tabs: true });
    expect(bars('/files/edit', false)).toEqual({ top: false, tabs: false });
  });

  it('makes More a link to /more, current on the pages it holds', async () => {
    narrow.value = true;
    navigate('/images');
    const root = mount(<TabBar />);
    const more = root.querySelector<HTMLAnchorElement>('a[href="/more"]')!;
    expect(more.getAttribute('aria-label')).toBe('More');
    expect(more.getAttribute('aria-current')).toBe('page');
    await act(() => navigate('/files'));
    expect(more.getAttribute('aria-current')).toBeNull();
  });
});

describe('the top bar', () => {
  it('switches host with the Switch host sheet, as every other phone page does', async () => {
    narrow.value = true;
    navigate('/');
    currentHost.value = 'local';
    hosts.value = [
      { id: 'local', name: 'homelab-01', local: true, state: 'local', status: st },
      { id: 'nas1', name: 'nas-01', local: false, state: 'online', status: st },
    ];
    const root = mount(
      <>
        <MobileHeader />
        <DialogHost />
      </>,
    );
    await act(async () => root.querySelector<HTMLButtonElement>('button.mhost')!.click());

    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(document.querySelector('.sheet h2')!.textContent).toBe('Switch host');
    const rows = [...document.querySelectorAll<HTMLButtonElement>('.sheet .hrow')];
    expect(rows.map((r) => r.querySelector('b')!.textContent)).toEqual(['homelab-01', 'nas-01']);
    expect(rows[0].getAttribute('aria-current')).toBe('true');

    await act(async () => rows[1].click());
    expect(currentHost.value).toBe('nas1');
    expect(document.querySelector('.sheet')).toBeNull();
  });
});

describe('More', () => {
  it('shows the host, the resources with counts, the settings and signs out', async () => {
    const calls: string[] = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      if (url.endsWith('/docker/images/json')) return json([{ Id: 'a', Size: 2e9 }, { Id: 'b', Size: 9e8 }, { Id: 'c', Size: 1e8 }]);
      if (url.endsWith('/containers')) return json([{ id: '1', name: 'web', imageId: 'c' }]);
      if (url.endsWith('/containers/json?all=1')) return json([{ Id: '1', Names: ['/web'], Mounts: [{ Type: 'volume', Name: 'data', Destination: '/data' }] }]);
      if (url.endsWith('/docker/volumes')) return json({ Volumes: [{ Name: 'data' }, { Name: 'old' }] });
      if (url.endsWith('/docker/networks')) return json([{ Name: 'bridge' }, { Name: 'host' }, { Name: 'none' }, { Name: 'cloud_default' }]);
      if (url === '/api/logout') return json({});
      return json({});
    });
    narrow.value = true;
    hosts.value = [{ id: 'local', name: 'homelab-01', local: true, state: 'local', status: st }];
    session.value = { authenticated: true, email: 'admin', hostName: 'homelab-01', account: { email: 'admin', twoFactor: true, recoveryLeft: 8, recoveryTotal: 10, passwordChangedAt: '', preset: false } };
    navigate('/more');
    const root = mount(<More />);
    await act(() => new Promise((r) => setTimeout(r, 20)));

    expect(root.querySelector('h1')!.textContent).toBe('More');
    expect(root.querySelector('.mhostcard')!.textContent).toContain('homelab-01');
    expect(root.querySelector('.mhostcard')!.textContent).toContain('Docker 27.3.1');
    // One host: no Switch.
    expect(root.querySelector('.mhostcard button')).toBeNull();
    const rows = [...root.querySelectorAll<HTMLAnchorElement>('a.msrow')].map((a) => [a.getAttribute('href'), a.textContent]);
    expect(rows[0]).toEqual(['/images', 'Images3 · 1 in use2.7 GB unused']);
    expect(rows[1]).toEqual(['/volumes', 'Volumes2 · 1 unused']);
    expect(rows[2]).toEqual(['/networks', 'Networks4 · 3 built in']);
    expect(rows.find(([h]) => h === '/settings/security')![1]).toContain('2FA on');
    expect(root.querySelector('.mfoot')!.textContent).toBe('Docklet 0.4.0 · signed in as admin');

    await act(async () => root.querySelector<HTMLButtonElement>('.msignout')!.click());
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(calls).toContain('POST /api/logout');
    expect(session.value?.authenticated).toBe(false);
  });

  it('goes to Settings on a wide window', async () => {
    narrow.value = false;
    navigate('/more');
    await act(async () => void mount(<More />));
    expect(path.value).toBe('/settings');
  });
});

describe('dialogs on a phone', () => {
  it('open as a bottom sheet with the same words and buttons', async () => {
    narrow.value = true;
    const root = mount(<DialogHost />);
    const done = vi.fn();
    await act(() => {
      openDialog((close) => (
        <ConfirmDialog title="Remove worker?" confirmLabel="Remove" danger onConfirm={done} onClose={close}>
          <p>It will be gone.</p>
        </ConfirmDialog>
      ));
    });
    const d = root.querySelector('[role=dialog]')!;
    expect(d.classList.contains('dsheet')).toBe(true);
    expect(d.closest('.sheetwrap')).not.toBeNull();
    expect(d.querySelector('h2')!.textContent).toBe('Remove worker?');
    expect([...d.querySelectorAll('footer .btn')].map((b) => b.textContent)).toEqual(['Cancel', 'Remove']);
    // Destructive: Cancel has focus, so Enter doesn't remove.
    expect(document.activeElement!.textContent).toBe('Cancel');
    await act(async () => d.querySelector<HTMLButtonElement>('footer .btn.danger')!.click());
    expect(done).toHaveBeenCalled();
  });
});

describe('the shared mobile pieces', () => {
  it('ChipRow presses one chip and shows counts', async () => {
    const pick = vi.fn();
    const root = mount(
      <ChipRow
        label="Filter"
        value="all"
        onChange={pick}
        options={[
          { value: 'all', label: 'All', count: 14 },
          { value: 'attention', label: 'Needs attention', count: 3, tone: 'amber' },
        ]}
      />,
    );
    const chips = root.querySelectorAll('button');
    expect(chips[0].getAttribute('aria-pressed')).toBe('true');
    expect(chips[1].querySelector('.n.amber')!.textContent).toBe('3');
    await act(() => chips[1].click());
    expect(pick).toHaveBeenCalledWith('attention');
  });

  it('RowMenu opens a sheet of actions and closes it before running one', async () => {
    narrow.value = true;
    const restart = vi.fn();
    const root = mount(
      <>
        <RowMenu
          buttonLabel="More actions for worker"
          title="worker"
          sub="acme/worker:2.3"
          actions={() => [
            { label: 'Restart', onSelect: restart },
            { label: 'Logs', href: '/containers/worker/logs' },
            { label: 'Remove…', danger: true, onSelect: () => {} },
          ]}
        />
        <DialogHost />
      </>,
    );
    await act(() => root.querySelector<HTMLButtonElement>('[aria-label="More actions for worker"]')!.click());
    const sheet = root.querySelector('[role=dialog]')!;
    expect(sheet.getAttribute('aria-label')).toBe('worker');
    expect([...sheet.querySelectorAll('.maction')].map((a) => a.textContent)).toEqual(['Restart', 'Logs', 'Remove…']);
    expect(sheet.querySelector('.maction.danger')!.textContent).toBe('Remove…');
    await act(() => sheet.querySelector<HTMLButtonElement>('.maction')!.click());
    expect(restart).toHaveBeenCalled();
    expect(root.querySelector('[role=dialog]')).toBeNull();
  });

  it('select mode hides the tab bar while its action bar shows', async () => {
    const all = vi.fn();
    let root!: HTMLElement;
    await act(() => {
      root = mount(
      <>
        <SelectHeader count={2} total={14} sub="860 MB" onAll={all} onDone={() => {}} />
        <ActionBar label="Selected containers" note="2 selected" actions={[{ label: 'Start', onClick: () => {} }, { label: 'Remove', danger: true, onClick: () => {} }]} />
      </>,
      );
    });
    expect(selectMode.value).toBe(true);
    expect(root.querySelector('.mselcount')!.textContent).toBe('2 selected860 MB');
    await act(() => root.querySelector<HTMLButtonElement>('.mselhead .mtextbtn')!.click());
    expect(all).toHaveBeenCalledWith(true);
    await act(() => render(null, root));
    expect(selectMode.value).toBe(false);
  });

  it('a released swipe opens past a third of the way', () => {
    expect(settle(-40, 152)).toBe(0);
    expect(settle(-60, 152)).toBe(-152);
  });
});

describe('the key bar', () => {
  const area = (value: string, a: number, b = a) => {
    const el = document.createElement('textarea');
    document.body.appendChild(el);
    el.value = value;
    el.setSelectionRange(a, b);
    return el;
  };

  it('types at the cursor and reports the change', () => {
    const el = area('ports:\n', 6);
    const seen = vi.fn();
    el.addEventListener('input', seen);
    typeText(el, ' "8080"', 2);
    expect(el.value).toBe('ports: "8080"\n');
    expect(el.selectionStart).toBe(8);
    expect(seen).toHaveBeenCalled();
  });

  it('indents and outdents the selected lines', () => {
    // A selection ending at the start of a line leaves that line alone.
    const el = area('a:\nb:\nc:', 3, 6);
    indentLines(el, 1);
    expect(el.value).toBe('a:\n  b:\nc:');
    indentLines(el, -1);
    expect(el.value).toBe('a:\nb:\nc:');
    el.setSelectionRange(3, 7);
    indentLines(el, 1);
    expect(el.value).toBe('a:\n  b:\n  c:');
    indentLines(el, -1);
    expect(el.value).toBe('a:\nb:\nc:');
  });

  it('comments lines out and back in', () => {
    const el = area('  image: x\n  ports: y', 0, 20);
    toggleComment(el);
    expect(el.value).toBe('  # image: x\n  # ports: y');
    toggleComment(el);
    expect(el.value).toBe('  image: x\n  ports: y');
  });
});
