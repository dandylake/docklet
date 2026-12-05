import { describe, expect, it } from 'vitest';
import { type ActivityEntry, activityParams, factsText, resultTone, targetText, when, whoText } from './activity';

const e = (p: Partial<ActivityEntry>): ActivityEntry => ({ time: '', who: 'admin', type: 'containers', action: 'Restarted', result: 'ok', ...p });

describe('activity', () => {
  it('writes times as the board does', () => {
    const now = new Date(2026, 11, 5, 9, 0, 0);
    expect(when(new Date(2026, 11, 5, 5, 31, 12).toISOString(), now)).toBe('05:31:12');
    expect(when(new Date(2026, 11, 4, 22, 14, 3).toISOString(), now)).toBe('Yesterday 22:14');
    expect(when(new Date(2026, 10, 30, 16, 20).toISOString(), now)).toBe('30 Nov 16:20');
    expect(when(new Date(2025, 10, 30, 16, 20).toISOString(), now)).toBe('30 Nov 2025 16:20');
    expect(when('nonsense', now)).toBe('—');
  });

  it.each([
    [{ target: 'grafana' }, 'grafana'],
    [{ action: 'Deployed project', target: 'media', detail: '2 containers' }, 'media (2 containers)'],
    [{ action: 'Container exited', target: 'backup-job', detail: 'Exit code 0.' }, 'backup-job (exit code 0)'],
    [{ action: 'Ran command', target: 'nextcloud', detail: 'php occ status' }, 'nextcloud: php occ status'],
    [{ action: 'Signed in', detail: 'Password · Chrome 131 on Linux' }, 'password · Chrome 131 on Linux'],
    [{ action: 'Revoked session', target: 'Chrome 131 · Linux', detail: 'Last used from 203.0.113.24.' }, 'Chrome 131 · Linux (last used from 203.0.113.24)'],
    [{ action: 'IP locked', detail: 'IP locked for 15 minutes.' }, 'IP locked for 15 minutes'],
    [{ action: 'Turned on 2FA' }, '—'],
  ])('target %j', (p, want) => expect(targetText(e(p))).toBe(want));

  it('marks problems', () => {
    expect(resultTone('failed')).toBe('red');
    expect(resultTone('locked')).toBe('red');
    expect(resultTone('warning')).toBe('amber');
    expect(resultTone('cancelled')).toBe('muted');
    expect(resultTone('ok')).toBeUndefined();
    expect(whoText('unknown')).toBe('—');
    expect(whoText('system')).toBe('system');
  });

  it('asks for what the filters say', () => {
    const now = 1_800_000_000_000;
    expect(activityParams({ type: '', host: '', range: 'all', q: '' }, now).toString()).toBe('');
    expect(activityParams({ type: 'signin', host: 'panel', range: 'week', q: ' 45.155 ' }, now, '2026-12-01T00:00:00Z').toString()).toBe(
      `type=signin&host=panel&since=${now - 7 * 86_400_000}&q=45.155&before=2026-12-01T00%3A00%3A00Z`,
    );
  });

  it('describes the file', () => {
    expect(factsText({ path: '/state/activity.jsonl', size: 4.2 * 1024 * 1024, cap: 50 * 1024 * 1024, oldest: new Date(2026, 8, 14, 12).toISOString() })).toBe(
      'Stored in /state/activity.jsonl · 4.2 MB of 50 MB · oldest entry 14 Sep 2026',
    );
    expect(factsText({ path: '/state/activity.jsonl', size: 0, cap: 50 * 1024 * 1024 })).toBe('Stored in /state/activity.jsonl · 0 B of 50 MB');
  });
});
