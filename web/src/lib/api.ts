// Fetch wrapper for /api. Every request carries X-Docklet (the server refuses
// state-changing requests without it, a CSRF guard). A 401 with code "signed_out"
// means the session ended: listeners send the user back to sign in. Other 401s
// (a wrong password or 2FA code in Settings) are ordinary form errors.

export class ApiError extends Error {
  status: number;
  code?: string;
  retryAfter?: number;
  remaining?: number;
  /** The whole JSON error body, for errors that carry more (409 "exists" lists the names). */
  body?: Record<string, unknown>;
  constructor(status: number, message: string, extra: { code?: string; retryAfter?: number; remaining?: number; body?: Record<string, unknown> } = {}) {
    super(message);
    this.status = status;
    this.code = extra.code;
    this.retryAfter = extra.retryAfter;
    this.remaining = extra.remaining;
    this.body = extra.body;
  }
  /** Docker on the host can't be reached: pages show the "Docker unreachable" panel. */
  get unreachable() {
    return this.code === 'docker_unreachable';
  }
}

type Unauthorized = () => void;
const unauthorized = new Set<Unauthorized>();
export function onUnauthorized(fn: Unauthorized) {
  unauthorized.add(fn);
  return () => unauthorized.delete(fn);
}

export interface RequestOptions {
  signal?: AbortSignal;
  /** Don't treat 401 as "signed out" (sign-in and setup forms). */
  public?: boolean;
  headers?: Record<string, string>;
}

export async function request(method: string, path: string, body?: unknown, opts: RequestOptions = {}): Promise<Response> {
  const headers: Record<string, string> = { 'X-Docklet': '1', ...opts.headers };
  let payload: BodyInit | undefined;
  if (body !== undefined) {
    if (typeof body === 'string' || body instanceof Blob || body instanceof FormData) {
      payload = body as BodyInit;
    } else {
      headers['Content-Type'] = 'application/json';
      payload = JSON.stringify(body);
    }
  }
  let res: Response;
  try {
    res = await fetch(path, { method, headers, body: payload, signal: opts.signal, credentials: 'same-origin' });
  } catch (err) {
    if ((err as Error).name === 'AbortError') throw err;
    throw new ApiError(0, "Can't reach Docklet. Check your connection.", { code: 'network' });
  }
  if (!res.ok) throw await toError(res, opts);
  return res;
}

async function toError(res: Response, opts: RequestOptions): Promise<ApiError> {
  let msg = res.statusText || 'Request failed';
  let extra: { code?: string; retryAfter?: number; remaining?: number; body?: Record<string, unknown> } = {};
  const text = await res.text().catch(() => '');
  try {
    const j = JSON.parse(text);
    // Docklet's own errors use {error, code}; Docker's (through the passthrough) use {message}.
    msg = j.error ?? j.message ?? msg;
    extra = { code: j.code, retryAfter: j.retryAfter, remaining: j.remaining, body: j && typeof j === 'object' ? j : undefined };
  } catch {
    if (text.trim()) msg = text.trim();
  }
  if (!extra.retryAfter) {
    const ra = Number(res.headers.get('Retry-After'));
    if (ra > 0) extra.retryAfter = ra;
  }
  if (res.status === 401 && extra.code === 'signed_out' && !opts.public) unauthorized.forEach((fn) => fn());
  return new ApiError(res.status, msg, extra);
}

export async function api<T = unknown>(method: string, path: string, body?: unknown, opts?: RequestOptions): Promise<T> {
  const res = await request(method, path, body, opts);
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  if (!text) return undefined as T;
  try {
    return JSON.parse(text) as T;
  } catch {
    return text as T;
  }
}

export const get = <T>(path: string, opts?: RequestOptions) => api<T>('GET', path, undefined, opts);
export const post = <T>(path: string, body?: unknown, opts?: RequestOptions) => api<T>('POST', path, body, opts);
export const del = <T>(path: string, opts?: RequestOptions) => api<T>('DELETE', path, undefined, opts);

/**
 * Reads a newline-delimited JSON response (exec output, pull progress) and calls
 * onItem for each object as it arrives. Docker's own progress streams are JSON
 * objects separated by newlines as well, so the same reader works for both.
 */
export async function ndjson<T = any>(res: Response, onItem: (item: T) => void): Promise<void> {
  if (!res.body) return;
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = '';
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    let nl: number;
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (line) onItem(JSON.parse(line));
    }
  }
  const rest = (buf + dec.decode()).trim();
  if (rest) onItem(JSON.parse(rest));
}

/** Path helpers for the host routes. M1 has one host, "local". */
export const hostPath = (host: string, rest: string) => `/api/hosts/${encodeURIComponent(host)}/${rest.replace(/^\//, '')}`;
export const dockerPath = (host: string, rest: string) => hostPath(host, 'docker/' + rest.replace(/^\//, ''));
