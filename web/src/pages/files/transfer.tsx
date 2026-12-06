// Copy, Cut and Paste, and dragging rows onto a folder: both start a copy or move
// job. Names already at the destination are asked about first, in a dialog with
// Skip and Replace. The clipboard lives as long as the tab and works across
// locations, so it carries files into and out of containers.
import { effect, signal } from '@preact/signals';
import { useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { type Conflict, existing, startCopyOrMove } from '../../lib/files';
import { int, plural } from '../../lib/format';
import { settings } from '../../lib/settings';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert } from '../../components/form';
import { notify } from '../../components/Toasts';

export interface Clip {
  op: 'copy' | 'cut';
  host: string;
  t: string;
  dir: string;
  names: string[];
}

// Kept in the tab's session storage, so a reload doesn't lose what was copied.
const KEY = 'docklet.files.clipboard';
function saved(): Clip | null {
  try {
    return JSON.parse(sessionStorage.getItem(KEY) ?? 'null');
  } catch {
    return null;
  }
}
export const clipboard = signal<Clip | null>(saved());
effect(() => {
  if (clipboard.value) sessionStorage.setItem(KEY, JSON.stringify(clipboard.value));
  else sessionStorage.removeItem(KEY);
});

export interface Dest {
  /** The host the folder is on, when it isn't the one the items come from. */
  host?: string;
  t: string;
  dir: string;
  /** What to call it in messages: the folder's name. */
  label: string;
}

/**
 * Starts copying or moving names from one folder to another, on host or from it to
 * to.host; resolves once started (or given up).
 */
export async function transfer(host: string, op: 'copy' | 'move', from: { t: string; dir: string }, names: string[], to: Dest): Promise<boolean> {
  const start = (conflict: Conflict) => startCopyOrMove(host, op, { t: from.t, dir: from.dir, names }, { host: to.host ?? host, t: to.t, dir: to.dir }, conflict);
  try {
    // "Confirm before overwriting" off: replace without asking; the finished notice says how many.
    await start(settings.value.confirmOverwrite ? 'fail' : 'overwrite');
    return true;
  } catch (e) {
    const ex = existing(e);
    if (!ex) {
      notify.err(`Couldn't ${op} ${names.length === 1 ? names[0] : plural(names.length, 'item')}`, (e as ApiError).message);
      return false;
    }
    return new Promise((resolve) =>
      openDialog((close) => (
        <ReplaceDialog
          names={ex.names}
          count={ex.count}
          where={to.label}
          run={start}
          onClose={(started) => {
            close();
            resolve(started);
          }}
        />
      )),
    );
  }
}

function ReplaceDialog(p: { names: string[]; count: number; where: string; run: (c: Conflict) => Promise<unknown>; onClose: (started: boolean) => void }) {
  const [busy, setBusy] = useState<Conflict | null>(null);
  const [err, setErr] = useState('');
  const one = p.count === 1;
  const go = async (c: Conflict) => {
    setBusy(c);
    setErr('');
    try {
      await p.run(c);
      p.onClose(true);
    } catch (e) {
      setErr((e as ApiError).message);
      setBusy(null);
    }
  };
  const more = p.count - p.names.length;
  return (
    <Dialog
      title={one ? `Replace ${p.names[0]}?` : `Replace ${int(p.count)} items?`}
      size="sm"
      onClose={() => p.onClose(false)}
      busy={!!busy}
      initialFocus="footer .btn.cancel"
      footer={
        <>
          <Button variant="cancel" onClick={() => p.onClose(false)} disabled={!!busy}>
            Cancel
          </Button>
          <Button onClick={() => go('skip')} busy={busy === 'skip'} disabled={!!busy}>
            Skip {one ? 'it' : 'them'}
          </Button>
          <Button variant="danger" onClick={() => go('overwrite')} busy={busy === 'overwrite'} disabled={!!busy}>
            Replace {one ? 'it' : 'them'}
          </Button>
        </>
      }
    >
      <p>
        {one ? (
          <>
            <b class="mono">{p.names[0]}</b> is already in {p.where}. Replacing it overwrites what's there.
          </>
        ) : (
          <>
            {int(p.count)} items are already in {p.where}. Replacing them overwrites what's there; skipping them leaves those as they are.
          </>
        )}
      </p>
      {!one ? (
        <span class="mono replist">
          {p.names.join(', ')}
          {more > 0 ? ` and ${int(more)} more` : ''}
        </span>
      ) : null}
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}
