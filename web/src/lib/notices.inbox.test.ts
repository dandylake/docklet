import { afterEach, describe, expect, it, vi } from 'vitest';
import { markNoticesSeen, noticeLog, unseenNotices, watchNotices } from './notices';
import { dismiss, toasts } from '../components/Toasts';

const notice = (n: number, at: number) => ({ n, at, host: 'local', hostName: 'homelab-01', kind: 'oom', level: 'error', id: 'c' + n, name: 'c' + n, title: `c${n} ran out of memory` });

afterEach(() => {
  toasts.value.forEach((t) => dismiss(t.id));
  noticeLog.value = [];
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("the bell's list", () => {
  it('keeps what the panel kept, newest first, and counts what came since it was opened', async () => {
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify([notice(1, 1000), notice(2, 2000)]), { headers: { 'Content-Type': 'application/json' } }));
    const stop = watchNotices();
    await new Promise((r) => setTimeout(r, 10));
    stop();
    expect(noticeLog.value.map((n) => n.n)).toEqual([2, 1]);
    // Kept from before the tab opened: in the list, not shown again as toasts.
    expect(toasts.value).toHaveLength(0);
    expect(unseenNotices.value).toBe(2);
    markNoticesSeen();
    expect(unseenNotices.value).toBe(0);
    expect(localStorage.getItem('docklet.noticesSeen')).toBe('2000');
  });
});
