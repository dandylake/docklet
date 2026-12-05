import { afterEach, describe, expect, it } from 'vitest';
import { type Connection, dismiss, dismissed, exposure } from './connection';

const c = (patch: Partial<Connection>): Connection => ({ ip: '203.0.113.24', public: true, secure: true, twoFactor: true, checks: [], ...patch });

afterEach(() => localStorage.clear());

describe('exposure bar', () => {
  it('warns only from a public IP: plain HTTP first, then 2FA off', () => {
    expect(exposure(c({ secure: false, twoFactor: false }))).toBe('http');
    expect(exposure(c({ twoFactor: false }))).toBe('2fa');
    expect(exposure(c({}))).toBe(null);
    expect(exposure(c({ public: false, secure: false, twoFactor: false }))).toBe(null);
    expect(exposure(null)).toBe(null);
  });

  it('stays dismissed for 30 days in this browser, per warning', () => {
    const now = Date.UTC(2026, 11, 5);
    dismiss('http', now);
    expect(dismissed('http', now + 29 * 86400_000)).toBe(true);
    expect(dismissed('http', now + 31 * 86400_000)).toBe(false);
    expect(dismissed('2fa', now)).toBe(false);
  });
});
