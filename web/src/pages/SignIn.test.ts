import { afterEach, describe, expect, it } from 'vitest';
import { DEFAULTS, settings } from '../lib/settings';
import { lockedMessage } from './SignIn';

afterEach(() => (settings.value = DEFAULTS));

describe('sign-in lock message', () => {
  it("shows the lock's end in the reader's time, not the server's", () => {
    settings.value = { ...DEFAULTS, timeZone: 'Asia/Tokyo' };
    const now = Date.UTC(2026, 11, 5, 20, 58);
    const a = { code: 'locked', retryAfter: 900, message: 'Too many failed attempts from this IP. Sign-in is paused for 15 more minutes.' };
    expect(lockedMessage(a, now)).toBe('Too many failed attempts from this IP. Sign-in is paused until 06:13.');
    expect(lockedMessage({ code: 'wrong_login', message: 'Wrong email or password.' }, now)).toBe('Wrong email or password.');
  });
});
