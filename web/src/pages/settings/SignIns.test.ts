import { afterEach, describe, expect, it } from 'vitest';
import type { ActivityEntry } from '../../lib/activity';
import { DEFAULTS, settings } from '../../lib/settings';
import { noteOf, resultOf } from './SignIns';

const e = (patch: Partial<ActivityEntry>): ActivityEntry => ({ time: '2026-12-05T08:47:00Z', who: 'unknown', type: 'signin', action: 'Failed sign-in', result: 'failed', host: 'panel', ip: '45.155.204.11', ...patch });

afterEach(() => (settings.value = DEFAULTS));

describe('recent sign-in activity', () => {
  it('names results as the board does', () => {
    expect(resultOf(e({ action: 'Signed in', result: 'ok' }))).toEqual(['Signed in', 'green']);
    expect(resultOf(e({}))).toEqual(['Failed', 'amber']);
    expect(resultOf(e({ action: 'Locked', result: 'locked' }))).toEqual(['Locked', 'red']);
    expect(resultOf(e({ action: 'Turned off 2FA', result: 'ok' }))).toEqual(['Turned off 2FA', 'muted']);
  });

  it("shows a live lock's end in Docklet's time zone", () => {
    settings.value = { ...DEFAULTS, timeZone: 'America/Toronto' };
    const locked = e({ action: 'Locked', result: 'locked', detail: 'Wrong email or password (10th attempt) · locked until 09:02' });
    expect(noteOf(locked, { ip: '45.155.204.11', until: '2026-12-05T09:02:00Z' })).toBe('Wrong email or password (10th attempt) · locked until 04:02');
    expect(noteOf(locked)).toBe('Wrong email or password (10th attempt)');
    const now = e({ action: 'Locked', result: 'locked', detail: 'Wrong email or password (10th attempt) · locked for 15 minutes' });
    expect(noteOf(now, { ip: '45.155.204.11', until: '2026-12-05T09:02:00Z' })).toBe('Wrong email or password (10th attempt) · locked until 04:02');
    expect(noteOf(now)).toBe('Wrong email or password (10th attempt)');
    expect(noteOf(e({ detail: '' }))).toBe('—');
  });
});
