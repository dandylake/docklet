// Settings · Security › How you're connected (board 12): the address, the client IP
// and proxy, and four checks, each with its one-line fix.
import { useEffect, useState } from 'preact/hooks';
import { type Check, connection, loadConnection } from '../../lib/connection';
import { session } from '../../lib/session';

const GLYPH: Record<Check['state'], string> = { ok: '✓', warn: '!', bad: '!', info: 'i', unknown: '?' };

export function ConnectionBox() {
  const [err, setErr] = useState('');
  const twoFactor = session.value?.authenticated ? session.value.account.twoFactor : undefined;
  useEffect(() => {
    loadConnection().then(
      () => setErr(''),
      (e) => setErr((e as Error).message),
    );
  }, [twoFactor]);
  const c = connection.value;
  return (
    <section class="sbox howconn" aria-label="How you're connected">
      <div class="connhead">
        <h2>How you're connected</h2>
        {c ? (
          <span class="mono">
            {window.location.origin} · from {c.ip}
            {c.proxy ? ` via trusted proxy ${c.proxy}` : ''}
          </span>
        ) : null}
      </div>
      {err && !c ? <span class="snote">Couldn't check the connection: {err}</span> : null}
      {c ? (
        <div class="checks">
          {c.checks.map((k) => (
            <div key={k.key} class={'check ' + k.state}>
              <span class="glyph" aria-hidden="true">
                {GLYPH[k.state]}
              </span>
              <span>
                <span>{k.title}</span>
                <span>{k.detail}</span>
              </span>
            </div>
          ))}
        </div>
      ) : null}
    </section>
  );
}
