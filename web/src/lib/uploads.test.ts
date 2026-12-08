import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { answer, cancel, chunkInfo, type ChunkResult, enqueue, onPaused, onUploaded, pauseAll, resume, resumeAll, setTransport, totals, uploads } from './uploads';
import { DEFAULTS, settings } from './settings';

// A fake agent: sessions by id with the bytes it has, and names already in the folder.
let sessions: Record<string, { name: string; size: number; have: number }>;
let taken: Set<string>;
let posts: Record<string, unknown>[];
let deletes: string[];
let chunks: { id: string; offset: number; size: number }[];
/** What the next chunk sends do, in order: 'ok', 'drop' (connection lost), or 'partial' (half arrives, then the connection drops). */
let script: string[];

const CHUNK = 10;

beforeEach(() => {
  sessions = {};
  taken = new Set();
  posts = [];
  deletes = [];
  chunks = [];
  script = [];
  uploads.value = [];
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
    if (init.method === 'POST') {
      const b = JSON.parse(init.body as string);
      posts.push(b);
      if (taken.has(b.name) && !b.overwrite) return json(409, { code: 'exists', error: `${b.name} is already there.`, names: [b.name], count: 1 });
      // Re-picking the same file finds its session.
      const id = Object.keys(sessions).find((k) => sessions[k].name === b.name) ?? 'u' + (Object.keys(sessions).length + 1);
      sessions[id] ??= { name: b.name, size: b.size, have: 0 };
      return json(201, { id, offset: sessions[id].have, size: b.size, chunkSize: CHUNK });
    }
    if (init.method === 'DELETE') {
      deletes.push(url.split('/').pop()!);
      return new Response(null, { status: 204 });
    }
    return json(404, {});
  });
  setTransport(
    async (url, offset, chunk, onProgress, signal): Promise<ChunkResult> => {
      const id = url.split('/').pop()!;
      const s = sessions[id];
      const step = script.shift() ?? 'ok';
      // 'hold': the chunk is on its way until the upload is paused or cancelled.
      if (step === 'hold') return new Promise((_, reject) => signal.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError'))));
      if (step === 'drop') throw new Error('Connection lost');
      if (offset !== s.have) return { status: 409, body: { code: 'offset', offset: s.have } };
      if (step === 'partial') {
        s.have += Math.floor(chunk.size / 2);
        throw new Error('Connection lost');
      }
      chunks.push({ id, offset, size: chunk.size });
      onProgress(chunk.size);
      s.have += chunk.size;
      return s.have === s.size
        ? { status: 201, body: { offset: s.have, done: true, entry: { name: s.name } } }
        : { status: 200, body: { offset: s.have } };
    },
    async () => {},
  );
});

afterEach(() => {
  setTransport(null);
  vi.unstubAllGlobals();
});

const file = (name: string, size: number) => new File([new Uint8Array(size)], name, { lastModified: 1000 });
const settle = async () => {
  for (let i = 0; i < 200 && uploads.value.some((u) => u.state === 'waiting' || u.state === 'sending'); i++) await new Promise((r) => setTimeout(r, 0));
};
const states = () => uploads.value.map((u) => `${u.name}:${u.state}`);

describe('uploads', () => {
  it('sends chunks in order and says when each file is done', async () => {
    const done: string[] = [];
    const stop = onUploaded((u) => done.push(u.name));
    enqueue('local', 'host:files', '/www', '/data/www', [{ file: file('a.bin', 25), name: 'a.bin' }, { file: file('b.txt', 3), name: 'photos/b.txt' }]);
    await settle();
    stop();
    expect(states()).toEqual(['a.bin:done', 'photos/b.txt:done']);
    expect(chunks.map((c) => [c.id, c.offset, c.size])).toEqual([['u1', 0, 10], ['u1', 10, 10], ['u1', 20, 5], ['u2', 0, 3]]);
    expect(posts[1]).toEqual({ t: 'host:files', dir: '/www', name: 'photos/b.txt', size: 3, mtime: 1000, overwrite: false });
    expect(done).toEqual(['a.bin', 'photos/b.txt']);
    expect(totals(uploads.value)).toEqual({ sent: 28, size: 28, pct: 100 });
  });

  it('retries a dropped chunk from where the agent is', async () => {
    script = ['ok', 'partial', 'drop', 'ok', 'ok'];
    enqueue('local', 'host:files', '/', '/data', [{ file: file('big.iso', 30), name: 'big.iso' }]);
    await settle();
    expect(states()).toEqual(['big.iso:done']);
    // Half of the second chunk arrived before the drop; it goes on from byte 15.
    expect(chunks.map((c) => c.offset)).toEqual([0, 15, 25]);
  });

  it('pauses after three failed tries, then resumes from the saved offset', async () => {
    const said: string[] = [];
    onPaused((u) => said.push(u.error!));
    script = ['ok', 'drop', 'drop', 'drop', 'drop'];
    enqueue('local', 'host:files', '/', '/data', [{ file: file('hero.mp4', 50), name: 'hero.mp4' }]);
    await settle();
    expect(states()).toEqual(['hero.mp4:paused']);
    expect(said).toEqual(['Connection lost at chunk 2 of 5. Resuming continues from there.']);
    expect(chunkInfo(uploads.value[0])).toEqual({ n: 2, of: 5 });
    resume(uploads.value[0].key);
    await settle();
    expect(states()).toEqual(['hero.mp4:done']);
    expect(chunks.map((c) => c.offset)).toEqual([0, 10, 20, 30, 40]);
  });

  it('pauses on request, keeps what arrived, and resumes from there', async () => {
    script = ['ok', 'hold'];
    enqueue('local', 'host:files', '/', '/data', [{ file: file('photos.zip', 30), name: 'photos.zip' }, { file: file('b.txt', 3), name: 'b.txt' }]);
    for (let i = 0; i < 50 && uploads.value[0].sent < 10; i++) await new Promise((r) => setTimeout(r, 0));
    pauseAll();
    await settle();
    expect(states()).toEqual(['photos.zip:paused', 'b.txt:paused']);
    expect(deletes).toEqual([]);
    resumeAll();
    await settle();
    expect(states()).toEqual(['photos.zip:done', 'b.txt:done']);
    expect(chunks.filter((c) => c.id === 'u1').map((c) => c.offset)).toEqual([0, 10, 20]);
  });

  it('asks about names already there and goes on with the others', async () => {
    taken.add('hero.mp4');
    enqueue('local', 'host:files', '/', '/data', [{ file: file('hero.mp4', 5), name: 'hero.mp4' }, { file: file('favicon.ico', 5), name: 'favicon.ico' }]);
    await settle();
    expect(states()).toEqual(['hero.mp4:asking', 'favicon.ico:done']);
    answer(uploads.value[0].key, true);
    await settle();
    expect(states()).toEqual(['hero.mp4:done', 'favicon.ico:done']);
    expect(posts.at(-1)).toMatchObject({ name: 'hero.mp4', overwrite: true });

    taken.add('again.txt');
    enqueue('local', 'host:files', '/', '/data', [{ file: file('again.txt', 5), name: 'again.txt' }]);
    await settle();
    answer(uploads.value[2].key, false);
    expect(uploads.value[2].state).toBe('skipped');
  });

  it('replaces without asking when "Confirm before overwriting" is off', async () => {
    settings.value = { ...DEFAULTS, confirmOverwrite: false };
    try {
      taken.add('hero.mp4');
      enqueue('local', 'host:files', '/', '/data', [{ file: file('hero.mp4', 5), name: 'hero.mp4' }]);
      await settle();
      expect(states()).toEqual(['hero.mp4:done']);
      expect(uploads.value[0].replaced).toBe(true);
      expect(posts.map((p) => p.overwrite)).toEqual([false, true]);
    } finally {
      settings.value = DEFAULTS;
    }
  });

  it('cancels and removes what arrived', async () => {
    script = ['ok', 'drop', 'drop', 'drop', 'drop'];
    enqueue('local', 'host:files', '/', '/data', [{ file: file('x.bin', 30), name: 'x.bin' }]);
    await settle();
    cancel(uploads.value[0].key);
    expect(states()).toEqual(['x.bin:cancelled']);
    await new Promise((r) => setTimeout(r, 0));
    expect(deletes).toEqual(['u1']);
  });
});
