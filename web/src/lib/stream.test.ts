import { describe, it, expect, beforeEach, vi } from 'vitest';
import { LiveStream, type Message } from './stream';

// A stand-in for the browser's EventSource that the test drives by hand.
class FakeES {
  static all: FakeES[] = [];
  url: string;
  readyState = 0;
  onopen: ((ev: Event) => any) | null = null;
  onerror: ((ev: Event) => any) | null = null;
  closed = false;
  private handlers = new Map<string, ((ev: Event) => void)[]>();
  constructor(url: string) {
    this.url = url;
    FakeES.all.push(this);
  }
  addEventListener(type: string, fn: (ev: Event) => void) {
    this.handlers.set(type, [...(this.handlers.get(type) ?? []), fn]);
  }
  close() {
    this.closed = true;
    this.readyState = 2;
  }
  open() {
    this.readyState = 1;
    this.onopen?.(new Event('open'));
  }
  emit(type: string, data: unknown, id = '') {
    const ev = new MessageEvent(type, { data: JSON.stringify(data), lastEventId: id });
    this.handlers.get(type)?.forEach((fn) => fn(ev));
  }
  hello(stream: string, seq = 0, reset = false) {
    this.emit('hello', { stream, reset }, `${stream}.${seq}`);
  }
  fail(closed: boolean) {
    this.readyState = closed ? 2 : 0;
    this.onerror?.(new Event('error'));
  }
  static last() {
    return FakeES.all[FakeES.all.length - 1];
  }
}

const tick = () => new Promise((r) => setTimeout(r, 0));

function setup(send?: (b: any) => Promise<void>) {
  const sent: { stream: string; add: string[]; remove: string[] }[] = [];
  const s = new LiveStream({
    EventSource: FakeES as any,
    send: send ?? (async (b) => void sent.push(b)),
    backoff: [10],
  });
  return { s, sent };
}

beforeEach(() => {
  FakeES.all = [];
});

describe('LiveStream', () => {
  it('subscribes after hello and batches changes', async () => {
    const { s, sent } = setup();
    s.start();
    const got: Message[] = [];
    s.subscribe('events/local', (m) => got.push(m));
    s.subscribe('stats/local', () => {});
    await tick();
    expect(sent).toEqual([]); // no stream id yet

    const es = FakeES.last();
    es.open();
    es.hello('abc');
    expect(sent).toEqual([{ stream: 'abc', add: ['events/local', 'stats/local'], remove: [] }]);

    es.emit('message', { topic: 'events/local', type: 'docker', data: { action: 'stop' } }, 'abc.1');
    es.emit('message', { topic: 'other', type: 'x', data: 1 }, 'abc.2');
    expect(got).toEqual([{ topic: 'events/local', type: 'docker', data: { action: 'stop' } }]);
    expect(s.status.value).toBe('open');
  });

  it('reference-counts topics and cancels add+remove in one batch', async () => {
    const { s, sent } = setup();
    s.start();
    const es = FakeES.last();
    es.hello('abc');
    const a = s.subscribe('stats/local', () => {});
    const b = s.subscribe('stats/local', () => {});
    await tick();
    expect(sent).toEqual([{ stream: 'abc', add: ['stats/local'], remove: [] }]);
    a();
    await tick();
    expect(sent.length).toBe(1); // still one listener
    b();
    const c = s.subscribe('logs/local/x?n=1', () => {});
    c();
    await tick();
    expect(sent[1]).toEqual({ stream: 'abc', add: [], remove: ['stats/local'] });
    expect(sent.length).toBe(2);
  });

  it('resumes with the last event id when the browser gave up on the connection', async () => {
    const refused = vi.fn();
    const s = new LiveStream({ EventSource: FakeES as any, send: async () => {}, backoff: [5], onRefused: refused });
    s.start();
    const es = FakeES.last();
    es.open();
    es.hello('abc', 0);
    es.emit('message', { topic: 't', type: 'x', data: 1 }, 'abc.7');

    // A dropped connection the browser retries by itself: no new source.
    es.fail(false);
    expect(s.status.value).toBe('reconnecting');
    expect(FakeES.all.length).toBe(1);

    // A refused one (proxy error, 502): we reconnect ourselves and ask for a replay.
    es.fail(true);
    expect(refused).toHaveBeenCalledOnce();
    await new Promise((r) => setTimeout(r, 20));
    expect(FakeES.all.length).toBe(2);
    expect(FakeES.last().url).toBe('/api/stream?lastEventId=abc.7');
  });

  it('resubscribes and asks pages to refetch when the server replaced the stream', async () => {
    const { s, sent } = setup();
    s.start();
    const got: Message[] = [];
    s.subscribe('events/local', (m) => got.push(m));
    const es = FakeES.last();
    es.hello('abc');
    await tick();
    expect(sent.length).toBe(1);

    // The stream expired while the tab slept; the browser reconnected with
    // Last-Event-ID and the server answered with a fresh stream.
    es.hello('def', 0, true);
    expect(sent[1]).toEqual({ stream: 'def', add: ['events/local'], remove: [] });
    expect(got).toEqual([{ topic: 'events/local', type: 'resync', data: null }]);

    // A hello for the same stream (a resumed connection) changes nothing.
    es.hello('def', 3);
    expect(sent.length).toBe(2);
    expect(got.length).toBe(1);
  });

  it('starts a fresh stream after a reset for falling behind', async () => {
    const { s, sent } = setup();
    s.start();
    const got: Message[] = [];
    s.subscribe('events/local', (m) => got.push(m));
    const first = FakeES.last();
    first.hello('abc');
    first.emit('message', { topic: 'events/local', type: 'docker', data: 1 }, 'abc.5');
    first.emit('reset', { reason: 'behind' });
    expect(first.closed).toBe(true);
    const second = FakeES.last();
    expect(second).not.toBe(first);
    expect(second.url).toBe('/api/stream'); // no replay: start over
    second.hello('xyz');
    expect(sent.at(-1)).toEqual({ stream: 'xyz', add: ['events/local'], remove: [] });
    expect(got.at(-1)?.type).toBe('resync');
    // Events from the old source are ignored.
    first.emit('message', { topic: 'events/local', type: 'docker', data: 2 }, 'abc.6');
    expect(got.length).toBe(2);
  });

  it('stops and reports when the session ended', () => {
    const signedOut = vi.fn();
    const s = new LiveStream({ EventSource: FakeES as any, send: async () => {}, onSignedOut: signedOut });
    s.start();
    FakeES.last().hello('abc');
    FakeES.last().emit('signedout', {});
    expect(signedOut).toHaveBeenCalledOnce();
    expect(FakeES.last().closed).toBe(true);
    expect(s.status.value).toBe('closed');
  });

  it('retries a subscription that failed on the network, not one the server refused', async () => {
    vi.useFakeTimers();
    try {
      let calls = 0;
      const bodies: any[] = [];
      const s = new LiveStream({
        EventSource: FakeES as any,
        send: async (b) => {
          bodies.push(b);
          calls++;
          if (calls === 1) throw { status: 0 };
          if (calls === 3) throw { status: 400 };
        },
      });
      s.start();
      s.subscribe('a', () => {});
      FakeES.last().hello('abc');
      await vi.advanceTimersByTimeAsync(0);
      expect(calls).toBe(1);
      await vi.advanceTimersByTimeAsync(1000);
      expect(calls).toBe(2);
      expect(bodies[1].add).toEqual(['a']);
      s.subscribe('b', () => {});
      await vi.advanceTimersByTimeAsync(5000);
      expect(calls).toBe(3); // refused: not retried
    } finally {
      vi.useRealTimers();
    }
  });
});
