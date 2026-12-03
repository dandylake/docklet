import { describe, it, expect, vi, afterEach } from 'vitest';
import { api, ApiError, onUnauthorized } from './api';

const respond = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } }));

afterEach(() => vi.restoreAllMocks());

describe('api', () => {
  it('sends X-Docklet and JSON', async () => {
    const f = respond(200, { ok: true });
    await api('POST', '/api/x', { a: 1 });
    const [, init] = f.mock.calls[0];
    expect((init!.headers as Record<string, string>)['X-Docklet']).toBe('1');
    expect(init!.body).toBe('{"a":1}');
  });

  it('reports a signed-out 401 but not a wrong-code 401', async () => {
    const seen = vi.fn();
    const off = onUnauthorized(seen);
    respond(401, { error: "That code didn't work.", code: 'wrong_code' });
    await expect(api('POST', '/api/2fa/setup/confirm', { code: '1' })).rejects.toMatchObject({ status: 401, code: 'wrong_code' });
    expect(seen).not.toHaveBeenCalled();
    respond(401, { error: "You're signed out.", code: 'signed_out' });
    await expect(api('GET', '/api/hosts')).rejects.toBeInstanceOf(ApiError);
    expect(seen).toHaveBeenCalledOnce();
    off();
  });

  it('reads throttle details and Docker messages', async () => {
    respond(429, { error: 'Too many attempts.', code: 'throttled', retryAfter: 4 });
    await expect(api('POST', '/api/login', {}, { public: true })).rejects.toMatchObject({ status: 429, retryAfter: 4 });
    respond(409, { message: 'conflict: unable to remove repository reference' });
    await expect(api('DELETE', '/api/hosts/local/docker/images/x')).rejects.toMatchObject({ message: 'conflict: unable to remove repository reference' });
    respond(502, { error: "Can't reach Docker", code: 'docker_unreachable' });
    const e = (await api('GET', '/api/hosts/local/containers').catch((e) => e)) as ApiError;
    expect(e.unreachable).toBe(true);
  });
});
