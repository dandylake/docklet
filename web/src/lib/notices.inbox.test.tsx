import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { alertLog, bellItems, markNoticesSeen, noticeLog, unseenNotices, watchNotices } from './notices';
import { live, type Listener } from './stream';
import { currentHost } from './hosts';
import { location$, navigate } from './router';
import { dismiss, toasts } from '../components/Toasts';
import { NoticesSheet } from '../components/MobileShell';
import { DesktopBell } from '../components/Bell';

const notice = (n: number, at: number) => ({ n, at, host: 'local', hostName: 'homelab-01', kind: 'oom', level: 'error', id: 'c' + n, name: 'c' + n, title: `c${n} ran out of memory` });
const alert = (id: string, rule: string, at: number, extra: object = {}) => ({ id, rule, at, priority: 'normal', tone: 'amber', title: `${rule} ${id}`, sent: [], ...extra });
const json = (v: unknown) => new Response(JSON.stringify(v), { headers: { 'Content-Type': 'application/json' } });
const tick = () => new Promise((r) => setTimeout(r, 10));

let listeners: Record<string, Listener>;
let served: { notices: unknown[]; alerts: unknown[] };

beforeEach(() => {
  listeners = {};
  served = { notices: [], alerts: [] };
  vi.spyOn(live, 'subscribe').mockImplementation((topic: string, fn: Listener) => {
    listeners[topic] = fn;
    return () => {};
  });
  vi.stubGlobal('fetch', async (url: string) => json(url === '/api/alerts/recent' ? served.alerts : served.notices));
});

afterEach(() => {
  toasts.value.forEach((t) => dismiss(t.id));
  noticeLog.value = [];
  alertLog.value = [];
  localStorage.clear();
  document.body.innerHTML = '';
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("the bell's list", () => {
  it('keeps what the panel kept, newest first, and counts what came since it was opened', async () => {
    served.notices = [notice(1, 1000), notice(2, 2000)];
    const stop = watchNotices();
    await tick();
    stop();
    expect(noticeLog.value.map((n) => n.n)).toEqual([2, 1]);
    // Kept from before the tab opened: in the list, not shown again as toasts.
    expect(toasts.value).toHaveLength(0);
    expect(unseenNotices.value).toBe(2);
    markNoticesSeen();
    expect(unseenNotices.value).toBe(0);
    expect(localStorage.getItem('docklet.noticesSeen')).toBe('2000');
  });

  it("adds the alerts notices don't cover, so whatever was pushed is there", async () => {
    served.notices = [notice(1, 1000)];
    served.alerts = [
      alert('s1', 'signin', 4000, { tone: 'amber', url: '/settings/security' }),
      alert('o1', 'oom', 1001, { tone: 'red' }), // the notice says it already
      alert('d1', 'disk', 3000, { tone: 'red', host: 'local', url: '/?host=local' }),
      alert('u1', 'updates', 2000, { tone: 'blue', held: 'held for 09:00 digest' }),
      alert('j1', 'jobfailed', 1500),
    ];
    const stop = watchNotices();
    await tick();
    expect(bellItems.value.map((b) => b.title)).toEqual(['signin s1', 'disk d1', 'updates u1', 'jobfailed j1', 'c1 ran out of memory']);
    // The bell was last opened at 2000 (above): the sign-in and the disk are new.
    expect(unseenNotices.value).toBe(2);
    markNoticesSeen();
    expect(localStorage.getItem('docklet.noticesSeen')).toBe('4000');

    // A new one as it comes, and an update to one already there (sent once the digest went out).
    act(() => listeners.alerts({ topic: 'alerts', type: 'alert', data: alert('s2', 'signin', 5000) }));
    act(() => listeners.alerts({ topic: 'alerts', type: 'alert', data: alert('u1', 'updates', 2000, { tone: 'blue', sent: ['Push'] }) }));
    act(() => listeners.alerts({ topic: 'alerts', type: 'alert', data: alert('c9', 'crashloop', 6000) }));
    expect(bellItems.value.map((b) => b.title)).toEqual(['signin s2', 'signin s1', 'disk d1', 'updates u1', 'jobfailed j1', 'c1 ran out of memory']);
    expect(unseenNotices.value).toBe(1);
    stop();
  });

  it('opens what an item is about, on its host', async () => {
    served.notices = [notice(1, 1000)];
    served.alerts = [alert('d1', 'disk', 3000, { tone: 'red', host: 'nas', hostName: 'nas', url: '/?host=nas' })];
    const stop = watchNotices();
    await tick();
    stop();
    const root = document.createElement('div');
    document.body.appendChild(root);
    const onClose = vi.fn();
    await act(async () => render(<NoticesSheet onClose={onClose} />, root));
    const rows = [...root.querySelectorAll<HTMLButtonElement>('button.nrow')];
    expect(rows.map((r) => r.querySelector('b')!.textContent)).toEqual(['disk d1', 'c1 ran out of memory']);
    expect(rows[0].querySelector('i')!.getAttribute('style')).toContain('var(--red)');
    navigate('/containers');
    await act(() => rows[0].click());
    expect(onClose).toHaveBeenCalled();
    expect(currentHost.value).toBe('nas');
    expect(location$.value).toEqual({ path: '/', search: '?host=nas' });
    render(null, root);
  });
});

describe('the bell on a desktop', () => {
  it('shows a dot for new ones, opens the list under it, and goes where an item points', async () => {
    served.alerts = [alert('s1', 'signin', Date.now(), { url: '/settings/security' })];
    const stop = watchNotices();
    await tick();
    stop();
    navigate('/containers');
    const root = document.createElement('div');
    document.body.appendChild(root);
    await act(async () => render(<DesktopBell />, root));
    const bell = root.querySelector<HTMLButtonElement>('.bellbtn')!;
    expect(bell.getAttribute('aria-label')).toBe('Notifications, 1 new');
    expect(bell.querySelector('.mnew')).not.toBeNull();

    await act(() => bell.click());
    const panel = root.querySelector('.bellpop')!;
    expect(panel.getAttribute('role')).toBe('dialog');
    expect(panel.querySelector('.bellhead a')!.getAttribute('href')).toBe('/settings/notifications');
    // Opening it marks them seen.
    expect(bell.getAttribute('aria-label')).toBe('Notifications');
    expect(bell.querySelector('.mnew')).toBeNull();

    // Esc closes it; a click elsewhere too.
    await act(() => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });
    expect(root.querySelector('.bellpop')).toBeNull();
    await act(() => bell.click());
    await act(() => {
      document.body.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    });
    expect(root.querySelector('.bellpop')).toBeNull();

    await act(() => bell.click());
    await act(() => root.querySelector<HTMLButtonElement>('.bellpop button.nrow')!.click());
    expect(location$.value.path).toBe('/settings/security');
    expect(root.querySelector('.bellpop')).toBeNull();
    render(null, root);
  });
});
