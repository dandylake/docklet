import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { toasts } from '../components/Toasts';
import { currentHost, hosts } from './hosts';
import { location$ } from './router';
import { type Notice, watchNotices } from './notices';

let listener: ((m: { type: string; data?: unknown }) => void) | undefined;
vi.mock('./stream', () => ({
  live: {
    subscribe: (topic: string, fn: typeof listener) => {
      expect(topic).toBe('notices');
      listener = fn;
      return () => (listener = undefined);
    },
  },
}));

let kept: Notice[] = [];
const notice = (n: number, p: Partial<Notice> = {}): Notice => ({
  n, host: 'local', hostName: 'homelab-01', at: 0, kind: 'unhealthy', level: 'warn', id: 'c1', name: 'nextcloud',
  title: 'nextcloud became unhealthy', body: 'Health check failed 3 times in a row.', ...p,
});
const flush = () => new Promise((r) => setTimeout(r, 0));
const shown = () => toasts.value.map((t) => `${t.kind}: ${t.title} · ${t.body ?? ''}`).reverse();

beforeEach(() => {
  kept = [];
  toasts.value = [];
  hosts.value = [{ id: 'local', name: 'local', local: true, status: {} } as never];
  vi.stubGlobal('fetch', async () => new Response(JSON.stringify(kept), { status: 200, headers: { 'Content-Type': 'application/json' } }));
});
afterEach(() => vi.unstubAllGlobals());

describe('notices', () => {
  it("show what's new as warnings and errors with View logs, not what came before the tab", async () => {
    kept = [notice(1), notice(2)];
    const stop = watchNotices();
    await flush();
    expect(shown()).toEqual([]);

    listener!({ type: 'notice', data: notice(3, { kind: 'oom', level: 'error', name: 'imgproxy', id: 'c2', title: 'imgproxy ran out of memory', body: 'Killed at its 512 MB limit.' }) });
    expect(shown()).toEqual(['err: imgproxy ran out of memory · Killed at its 512 MB limit.']);

    toasts.value[0].action!.run();
    expect(location$.value.path).toBe('/containers/c2');
    expect(currentHost.value).toBe('local');

    // After a reconnect, the ones missed meanwhile, once each.
    kept = [notice(2), notice(3), notice(4, { title: 'worker keeps crashing', level: 'error', body: 'Restarted 3 times in 2 minutes, exiting with code 1.' })];
    listener!({ type: 'resync' });
    await flush();
    listener!({ type: 'notice', data: notice(4) });
    expect(shown()).toEqual(['err: imgproxy ran out of memory · Killed at its 512 MB limit.', 'err: worker keeps crashing · Restarted 3 times in 2 minutes, exiting with code 1.']);
    stop();
    expect(listener).toBeUndefined();
  });

  it('say which host when there are several', async () => {
    hosts.value = [{ id: 'local' }, { id: 'pi' }] as never;
    watchNotices();
    await flush();
    listener!({ type: 'notice', data: notice(1, { host: 'pi', hostName: 'pi-garage' }) });
    expect(shown()).toEqual(['warn: nextcloud became unhealthy · Health check failed 3 times in a row. On pi-garage.']);
    toasts.value[0].action!.run();
    expect(currentHost.value).toBe('pi');
  });
});
