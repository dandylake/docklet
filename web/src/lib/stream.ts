// One Server-Sent Events stream per tab at /api/stream. Pages subscribe to topics;
// the client reference-counts them and tells the server which topics this stream
// wants (POST /api/stream/subscriptions), in batches.
//
// Reconnects: the browser's EventSource reconnects by itself and sends
// Last-Event-ID, so the server replays what was missed. When the server can't
// (the stream expired, or this tab fell too far behind), it starts a new stream:
// the client sees a hello with a different stream id, subscribes again and sends
// every listener a "resync" message so pages refetch what they show.
import { signal } from '@preact/signals';
import { request } from './api';

export interface Message<T = any> {
  topic: string;
  type: string; // producer event type, or "resync" after the stream was replaced
  data: T;
}
export type Listener = (msg: Message) => void;
export type Status = 'connecting' | 'open' | 'reconnecting' | 'closed';

type ESLike = Pick<EventSource, 'addEventListener' | 'close' | 'readyState'> & { onerror: ((ev: Event) => any) | null; onopen: ((ev: Event) => any) | null };

export interface Options {
  url?: string;
  /** Constructor for the event source (a fake in tests). */
  EventSource?: new (url: string, init?: EventSourceInit) => ESLike;
  /** Sends a subscription change; rejects with {status} on HTTP errors. */
  send?: (body: { stream: string; add: string[]; remove: string[] }) => Promise<void>;
  /** The server ended the stream because the session ended. */
  onSignedOut?: () => void;
  /** The connection was refused (not a dropped connection): the session may have ended. */
  onRefused?: () => void;
  /** Delays for reconnecting after a refused connection, in ms. */
  backoff?: number[];
}

const CLOSED = 2;

export class LiveStream {
  readonly status = signal<Status>('closed');
  private opt: Required<Pick<Options, 'url' | 'backoff'>> & Options;
  private es?: ESLike;
  private streamId = '';
  private hadStream = false;
  private lastId = '';
  private listeners = new Map<string, Set<Listener>>();
  private add = new Set<string>();
  private remove = new Set<string>();
  private flushQueued = false;
  private retry = 0;
  private timer?: ReturnType<typeof setTimeout>;
  private flushTimer?: ReturnType<typeof setTimeout>;
  private stopped = true;

  constructor(opt: Options = {}) {
    this.opt = { url: '/api/stream', backoff: [1000, 2000, 4000, 8000, 15000], ...opt };
  }

  start() {
    if (!this.stopped) return;
    this.stopped = false;
    this.connect(false);
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    clearTimeout(this.flushTimer);
    this.es?.close();
    this.es = undefined;
    this.streamId = '';
    this.hadStream = false;
    this.lastId = '';
    this.status.value = 'closed';
  }

  /** Listen to a topic. Returns the function that stops listening. */
  subscribe(topic: string, fn: Listener): () => void {
    let set = this.listeners.get(topic);
    if (!set) {
      set = new Set();
      this.listeners.set(topic, set);
      if (this.remove.has(topic)) this.remove.delete(topic);
      else this.add.add(topic);
      this.queueFlush();
    }
    set.add(fn);
    return () => {
      const s = this.listeners.get(topic);
      if (!s || !s.delete(fn) || s.size) return;
      this.listeners.delete(topic);
      if (this.add.has(topic)) this.add.delete(topic);
      else this.remove.add(topic);
      this.queueFlush();
    };
  }

  /** Topics with at least one listener (for tests and debugging). */
  topics() {
    return [...this.listeners.keys()];
  }

  private connect(resume: boolean) {
    const ES = this.opt.EventSource ?? (globalThis.EventSource as unknown as Options['EventSource'])!;
    // A new EventSource doesn't carry the last id over, so pass it in the query.
    const url = resume && this.lastId ? `${this.opt.url}?lastEventId=${encodeURIComponent(this.lastId)}` : this.opt.url;
    const es = new ES(url, { withCredentials: true });
    this.es = es;
    this.status.value = this.hadStream ? 'reconnecting' : 'connecting';
    es.onopen = () => {
      if (this.es !== es) return;
      this.retry = 0;
      this.status.value = 'open';
    };
    es.onerror = () => {
      if (this.es !== es || this.stopped) return;
      if (es.readyState !== CLOSED) {
        this.status.value = 'reconnecting'; // the browser retries by itself
        return;
      }
      // Refused (401, 5xx, proxy error): the browser gives up, so retry here.
      es.close();
      this.status.value = 'reconnecting';
      this.opt.onRefused?.();
      const delay = this.opt.backoff[Math.min(this.retry++, this.opt.backoff.length - 1)];
      this.timer = setTimeout(() => !this.stopped && this.connect(true), delay);
    };
    es.addEventListener('hello', (ev) => {
      if (this.es !== es) return;
      const e = ev as MessageEvent;
      if (e.lastEventId) this.lastId = e.lastEventId;
      const { stream } = JSON.parse(e.data) as { stream: string; reset: boolean };
      this.status.value = 'open';
      if (stream === this.streamId) return;
      const replaced = this.hadStream;
      this.streamId = stream;
      this.hadStream = true;
      // The server knows nothing of this stream's topics yet.
      this.add = new Set(this.listeners.keys());
      this.remove.clear();
      this.flush();
      if (replaced) {
        for (const [topic, set] of this.listeners) {
          set.forEach((fn) => fn({ topic, type: 'resync', data: null }));
        }
      }
    });
    es.addEventListener('message', (ev) => {
      if (this.es !== es) return;
      const e = ev as MessageEvent;
      if (e.lastEventId) this.lastId = e.lastEventId;
      let msg: Message;
      try {
        msg = JSON.parse(e.data);
      } catch {
        return;
      }
      this.listeners.get(msg.topic)?.forEach((fn) => fn(msg));
    });
    es.addEventListener('reset', () => {
      if (this.es !== es) return;
      // This tab fell behind: start a fresh stream (no Last-Event-ID).
      es.close();
      this.lastId = '';
      this.connect(false);
    });
    es.addEventListener('signedout', () => {
      if (this.es !== es) return;
      this.stop();
      this.opt.onSignedOut?.();
    });
  }

  private queueFlush() {
    if (this.flushQueued) return;
    this.flushQueued = true;
    queueMicrotask(() => {
      this.flushQueued = false;
      this.flush();
    });
  }

  private flush() {
    if (!this.streamId || (!this.add.size && !this.remove.size)) return;
    const body = { stream: this.streamId, add: [...this.add], remove: [...this.remove] };
    this.add.clear();
    this.remove.clear();
    const stream = this.streamId;
    const send = this.opt.send ?? defaultSend;
    send(body).catch((err: { status?: number }) => {
      if (stream !== this.streamId || this.stopped) return; // a new stream subscribes everything anyway
      if (err?.status && err.status < 500) return; // the stream is gone: its replacement's hello resubscribes
      // Network trouble: put the change back and try again.
      for (const t of body.add) if (this.listeners.has(t)) this.add.add(t);
      for (const t of body.remove) if (!this.listeners.has(t)) this.remove.add(t);
      this.flushTimer = setTimeout(() => this.flush(), 1000);
    });
  }
}

async function defaultSend(body: { stream: string; add: string[]; remove: string[] }) {
  await request('POST', '/api/stream/subscriptions', body);
}

/** The tab's stream. */
export const live = new LiveStream();

let nonce = 0;
/** A logs topic with its own nonce, so this viewer gets its own initial tail. */
export function logsTopic(host: string, id: string, tail: number) {
  return `logs/${host}/${id}?tail=${tail}&n=${Date.now().toString(36)}${(nonce++).toString(36)}`;
}
