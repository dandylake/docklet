// The spec's exposure warning: Docklet reached over plain HTTP from the internet, or
// without 2FA from a public IP. Styled like the States board's amber bar.
// Dismissing it hides that warning in this browser for 30 days.
import { useEffect, useState } from 'preact/hooks';
import { useSignalEffect } from '@preact/signals';
import { connection, dismiss, dismissed, exposure, loadConnection } from '../lib/connection';
import { session } from '../lib/session';
import { REPO } from '../pages/settings/About';
import { CloseIcon } from './icons';

const TEXT = {
  http: ["You're reaching Docklet over plain HTTP from the internet.", ' Anyone on the way can read your session.'],
  '2fa': ['Two-factor sign-in is off', ' and Docklet is reachable from the internet.'],
};

export function ExposureBar() {
  const [, redraw] = useState(0);
  useEffect(() => {
    loadConnection().catch(() => {});
  }, []);
  // Turning 2FA on or off changes the answer.
  useSignalEffect(() => {
    const s = session.value;
    const on = s?.authenticated ? s.account.twoFactor : undefined;
    if (connection.peek() && on !== undefined && on !== connection.peek()!.twoFactor) loadConnection().catch(() => {});
  });
  const kind = exposure(connection.value);
  if (!kind || dismissed(kind)) return null;
  return (
    <div role="alert" class="banner exposure">
      <span class="dot" />
      <span>
        <b>{TEXT[kind][0]}</b>
        {TEXT[kind][1]}
      </span>
      <a href={`${REPO}#https`} target="_blank" rel="noopener noreferrer">
        Exposure guide
      </a>
      <a href="/settings/security">Security settings</a>
      <button
        type="button"
        class="x"
        aria-label="Dismiss for 30 days"
        title="Dismiss for 30 days"
        onClick={() => {
          dismiss(kind);
          redraw((n) => n + 1);
        }}
      >
        <CloseIcon size={14} />
      </button>
    </div>
  );
}
