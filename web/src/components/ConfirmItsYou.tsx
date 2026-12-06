// The Dialogs board's "Confirm it's you": the password again before a sensitive
// change (turning 2FA off, new recovery codes, revoking a host).
import { useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import type { ApiError } from '../lib/api';
import { Button } from './Button';
import { Dialog } from './Dialog';
import { ErrorAlert, PasswordInput } from './form';

export function ConfirmItsYou(props: { text: ComponentChildren; confirmLabel: string; danger?: boolean; onConfirm: (password: string) => Promise<void>; onClose: () => void }) {
  const [pw, setPw] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    if (!pw) return setErr('Enter your password.');
    setBusy(true);
    setErr('');
    try {
      await props.onConfirm(pw);
    } catch (e) {
      setErr((e as ApiError).message);
      setPw('');
      setBusy(false);
    }
  };
  return (
    <Dialog
      title="Confirm it's you"
      label="Confirm it's you"
      busy={busy}
      onClose={props.onClose}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant={props.danger ? 'danger' : 'primary'} type="submit" busy={busy}>
            {props.confirmLabel}
          </Button>
        </>
      }
    >
      <p>{props.text}</p>
      <PasswordInput aria-label="Password" value={pw} onValue={setPw} autocomplete="current-password" mono invalid={!!err} />
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

