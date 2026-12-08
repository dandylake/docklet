// Settings · Security › Recent sign-in activity (board 12): the last five Sign-in
// entries of the activity log, with Unlock IP on a lock that's still on.
import { useEffect, useState } from 'preact/hooks';
import { del, get } from '../../lib/api';
import type { ActivityEntry, ActivityPage } from '../../lib/activity';
import { dayOrDate, fullTime, time } from '../../lib/format';
import { notify } from '../../components/Toasts';

interface Lock {
  ip: string;
  until: string;
}

const LABEL: Record<string, [string, string]> = { ok: ['Signed in', 'green'], failed: ['Failed', 'amber'], locked: ['Locked', 'red'] };

/** The result column: Signed in, Failed, Locked, or the action for anything else. */
export function resultOf(e: ActivityEntry): [string, string] {
  if (e.action === 'Signed in' || e.result !== 'ok') return LABEL[e.result] ?? [e.action, 'muted'];
  return [e.action, 'muted'];
}

/**
 * The detail, with the lock's end in Docklet's time zone: the stored "locked until
 * 04:02" is in the server's zone, so it's replaced by the live lock's end or dropped.
 */
export function noteOf(e: ActivityEntry, lock?: Lock): string {
  let d = (e.detail ?? '').replace(/ · locked (until \d\d:\d\d|for \d+ minutes)$/, '');
  if (lock) d += ` · locked until ${time(lock.until)}`;
  return d || '—';
}

/** The last five sign-in entries and the IPs locked out now, with Unlock. */
export function useSignIns() {
  const [entries, setEntries] = useState<ActivityEntry[] | null>(null);
  const [locks, setLocks] = useState<Lock[]>([]);
  const [err, setErr] = useState('');
  const load = () =>
    Promise.all([get<ActivityPage>('/api/activity?type=signin&limit=5'), get<Lock[]>('/api/lockouts')]).then(
      ([p, l]) => {
        setEntries(p.entries);
        setLocks(l);
        setErr('');
      },
      (e) => setErr((e as Error).message),
    );
  useEffect(() => void load(), []);

  const unlock = async (ip: string) => {
    try {
      await del(`/api/lockouts/${encodeURIComponent(ip)}`);
      notify.ok(`Unlocked ${ip}`, 'Sign-in from that IP is allowed again.');
    } catch (e) {
      notify.err(`Couldn't unlock ${ip}`, (e as Error).message);
    }
    await load();
  };

  const lockOf = (ip?: string) => locks.find((l) => l.ip === ip);
  return { entries, err, unlock, lockOf };
}

export function SignInsBox() {
  const { entries, err, unlock, lockOf } = useSignIns();
  // Unlock IP shows once per locked IP: on its newest Locked row.
  const offered = new Set<string>();
  return (
    <section class="sbox signins" aria-label="Recent sign-in activity">
      <div class="shead">
        <div>
          <h2>Recent sign-in activity</h2>
        </div>
        <a href="/settings/activity?type=signin&range=all" class="btn link sm">
          Full activity log →
        </a>
      </div>
      {err ? <span class="snote">Couldn't load sign-in activity: {err}</span> : null}
      {entries && !entries.length ? <span class="snote">No sign-ins yet.</span> : null}
      {entries?.length ? (
        <div class="silist">
          {entries.map((e, i) => {
            const [label, tone] = resultOf(e);
            const lock = e.result === 'locked' ? lockOf(e.ip) : undefined;
            const canUnlock = !!lock && !offered.has(lock.ip);
            if (canUnlock) offered.add(lock!.ip);
            return (
              <div key={i}>
                <span class="mono muted" title={fullTime(e.time)}>
                  {dayOrDate(e.time)}
                </span>
                <span class={'sires ' + tone}>{label}</span>
                <span class="mono">{e.ip || '—'}</span>
                <span class="muted">{noteOf(e, canUnlock ? lock : undefined)}</span>
                {canUnlock ? (
                  <button type="button" class="btn sm outline" onClick={() => unlock(lock!.ip)}>
                    Unlock IP
                  </button>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}
      <span class="snote">After 5 failed attempts an IP is slowed down; after 10 it's locked for 15 minutes.</span>
    </section>
  );
}
