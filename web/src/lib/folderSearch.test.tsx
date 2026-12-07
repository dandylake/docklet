import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { ReadonlySignal } from '@preact/signals';
import { useFolderSearch, type FolderSearch } from './search';

type Opts = Parameters<typeof useFolderSearch>[0];

describe('useFolderSearch', () => {
  let asked: URLSearchParams[];
  let seen: ReadonlySignal<FolderSearch>;
  const root = document.createElement('div');
  const Probe = (p: Opts) => {
    seen = useFolderSearch(p);
    return null;
  };
  const show = (p: Partial<Opts>) => act(() => render(<Probe host="local" t="host:files" dir="/stacks" query="" on hidden={false} {...p} />, root));
  const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });

  beforeEach(() => {
    vi.useFakeTimers();
    asked = [];
    vi.stubGlobal('fetch', async (input: string) => {
      const url = new URL(input, 'http://x');
      asked.push(url.searchParams);
      if (url.searchParams.get('t') === 'ctr:distroless') return json({ error: 'no find', code: 'no_tools' }, 422);
      return json({ path: url.searchParams.get('path'), matches: [{ path: '/stacks/web/compose.yaml', type: 'file', size: 2048, mtime: 1 }], stopped: true });
    });
  });
  afterEach(() => {
    act(() => render(null, root));
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('is idle while off or under two characters', async () => {
    show({ query: 'compose', on: false });
    await vi.advanceTimersByTimeAsync(1000);
    show({ query: 'c' });
    await vi.advanceTimersByTimeAsync(1000);
    expect(seen.value.state).toBe('idle');
    expect(asked).toEqual([]);
  });

  it('searches below the folder once typing pauses', async () => {
    show({ query: 'comp' });
    show({ query: 'compose', hidden: true });
    expect(seen.value.state).toBe('searching');
    await vi.advanceTimersByTimeAsync(300);
    expect(asked.map((q) => Object.fromEntries(q))).toEqual([{ t: 'host:files', path: '/stacks', q: 'compose', hidden: '1' }]);
    expect(seen.value).toMatchObject({ state: 'done', stopped: true, matches: [{ path: '/stacks/web/compose.yaml', size: 2048 }] });
  });

  it("says when a container can't be searched", async () => {
    show({ t: 'ctr:distroless', dir: '/', query: 'conf' });
    await vi.advanceTimersByTimeAsync(300);
    expect(seen.value.state).toBe('error');
    expect(seen.value.error?.code).toBe('no_tools');
  });
});
