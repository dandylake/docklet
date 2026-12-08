// Sign in: email and password, then the 2FA code (or a recovery code). After
// `docklet reset-password` on the server, the reset code and a new password first.
import { useState } from 'preact/hooks';
import { ApiError, post } from '../lib/api';
import { loadSession, session } from '../lib/session';
import { Logo } from '../components/Logo';
import { Button } from '../components/Button';
import { Checkbox, CodeInput, ErrorAlert, Field, PasswordInput, TextInput } from '../components/form';
import { StrengthMeter } from '../components/StrengthMeter';
import { notify } from '../components/Toasts';
import { navigate } from '../lib/router';
import { time } from '../lib/format';
import { narrow } from '../lib/viewport';
import { LockIcon } from '../components/icons';

type View = 'password' | 'code' | 'recovery' | 'reset';
const MIN = 12;

/** A lock's end in the reader's own time: the server only knows how long is left. */
export function lockedMessage(a: Pick<ApiError, 'code' | 'message' | 'retryAfter'>, now = Date.now()) {
  if (a.code !== 'locked' || !a.retryAfter) return a.message;
  return `Too many failed attempts from this IP. Sign-in is paused until ${time(new Date(now + a.retryAfter * 1000))}.`;
}

export function SignIn() {
  const s = session.value;
  const [view, setView] = useState<View>(s && !s.authenticated && s.passwordReset ? 'reset' : 'password');
  const [note, setNote] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const [recovery, setRecovery] = useState('');
  const [remember, setRemember] = useState(true);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const host = session.value?.displayName || session.value?.hostName;

  const fail = (e: unknown) => {
    const a = e as ApiError;
    if (a.code === 'pending_expired') {
      setView('password');
      setPassword('');
    }
    if (a.code === 'password_reset') {
      setView('reset');
      setPassword('');
    }
    setErr(lockedMessage(a));
  };

  const signIn = async () => {
    if (!email.trim() || !password) {
      setErr('Enter your email and password.');
      return;
    }
    setBusy(true);
    setErr('');
    try {
      const r = await post<{ status: string }>('/api/login', { email: email.trim(), password }, { public: true });
      if (r.status === '2fa') {
        setView('code');
        setCode('');
      } else {
        await loadSession();
      }
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  const verify = async (body: { code?: string; recoveryCode?: string }) => {
    setBusy(true);
    setErr('');
    try {
      const r = await post<{ status: string; recoveryLeft?: number }>('/api/2fa/verify', { ...body, remember }, { public: true });
      if (r.recoveryLeft !== undefined) {
        const n = r.recoveryLeft;
        const text = n === 0 ? 'That was your last recovery code. Generate new ones in Settings.' : `${n} recovery code${n === 1 ? '' : 's'} left. Generate new ones in Settings if you're running low.`;
        notify.warn('Signed in with a recovery code', text, { label: 'Open Settings', run: () => navigate('/settings/security') });
      }
      await loadSession();
    } catch (e) {
      fail(e);
      if (body.code) setCode('');
    } finally {
      setBusy(false);
    }
  };

  // A phone (boards Mobile · Sign in): no card, a large logo, full-width buttons and
  // how the page was reached at the bottom.
  const phone = narrow.value;
  return (
    <div class={'auth signin' + (phone ? ' mauth' : '')}>
      {phone ? (
        <span class="mlogo">
          <Logo size={56} />
        </span>
      ) : (
        <div class="brand">
          <Logo size={32} />
          Docklet
        </div>
      )}
      <div class="card">
        {view === 'reset' ? (
          <ResetForm
            onDone={(signedIn) => {
              setPassword('');
              setErr('');
              if (signedIn) return;
              setView('password');
              setNote('Password set. Sign in with it, then enter your authenticator code.');
            }}
          />
        ) : view === 'password' ? (
          <form onSubmit={(e) => (e.preventDefault(), signIn())}>
            <div class="intro">
              <h1>Sign in</h1>
              <span>{phone ? host || location.host : [host, location.host].filter(Boolean).join(' · ')}</span>
            </div>
            {note ? (
              <p class="note" role="status">
                {note}
              </p>
            ) : null}
            <Field label="Email">
              {(id) => <TextInput id={id} lg type="email" value={email} onValue={setEmail} autocomplete="username" autoFocus spellcheck={false} autocapitalize="off" />}
            </Field>
            <Field label="Password">
              {(id) => <PasswordInput id={id} lg value={password} onValue={setPassword} autocomplete="current-password" invalid={!!err} />}
            </Field>
            <ErrorAlert>{err}</ErrorAlert>
            <Button type="submit" variant="primary" class="go" busy={busy}>
              Sign in
            </Button>
          </form>
        ) : view === 'code' ? (
          <form onSubmit={(e) => (e.preventDefault(), code.length === 6 ? verify({ code }) : setErr('Enter all 6 digits of the code.'))}>
            <div class="intro">
              <h1>Two-factor code</h1>
              <span>Enter the 6-digit code from your authenticator app.</span>
            </div>
            <CodeInput value={code} onValue={setCode} onComplete={(c) => !busy && verify({ code: c })} invalid={!!err} autoFocus />
            {phone ? <span class="mcodenote">Paste works too. It signs in on the sixth digit.</span> : null}
            <Checkbox checked={remember} onChange={setRemember}>
              Remember this device for 30 days
            </Checkbox>
            <ErrorAlert>{err}</ErrorAlert>
            <Button type="submit" variant="primary" class="go" busy={busy}>
              Verify
            </Button>
            <div class="coderow">
              <button type="button" class="linkish" onClick={() => (setView('password'), setErr(''), setPassword(''))}>
                ← Back
              </button>
              <button type="button" class="linkish blue" onClick={() => (setView('recovery'), setErr(''))}>
                Use a recovery code
              </button>
            </div>
          </form>
        ) : (
          <form onSubmit={(e) => (e.preventDefault(), recovery.trim() ? verify({ recoveryCode: recovery.trim() }) : setErr('Enter one of your recovery codes.'))}>
            <div class="intro">
              <h1>Use a recovery code</h1>
              <span>Each recovery code works once. After signing in, set up 2FA again or generate new codes in Settings.</span>
            </div>
            <Field label="Recovery code">
              {(id) => <TextInput id={id} class="codebox" value={recovery} onValue={setRecovery} placeholder="XXXX-XXXX" autocomplete="off" spellcheck={false} autocapitalize="characters" autoFocus invalid={!!err} />}
            </Field>
            <Checkbox checked={remember} onChange={setRemember}>
              Remember this device for 30 days
            </Checkbox>
            <ErrorAlert>{err}</ErrorAlert>
            <Button type="submit" variant="primary" class="go" busy={busy}>
              Sign in
            </Button>
            <button type="button" class="linkish" style="align-self: flex-start" onClick={() => (setView('code'), setErr(''))}>
              ← Back to code
            </button>
          </form>
        )}
      </div>
      <p class="foot">
        {view === 'password' ? 'Forgot the password?' : view === 'reset' ? 'No code, or it expired?' : 'Lost both your authenticator and recovery codes?'} Run{' '}
        <span class="mono text-2">docker exec docklet docklet {view === 'code' || view === 'recovery' ? 'reset-2fa' : 'reset-password'}</span> on the server.
      </p>
      {phone ? (
        <p class="msecure">
          <LockIcon size={12} />
          {location.host} · {location.protocol === 'https:' ? 'secure connection' : 'not encrypted (HTTP)'}
        </p>
      ) : null}
    </div>
  );
}

/** The code `docklet reset-password` printed, and the new password. onDone says whether it signed in (it doesn't with 2FA on). */
function ResetForm(p: { onDone: (signedIn: boolean) => void }) {
  const [code, setCode] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const submit = async () => {
    if (!code.trim()) return setErr('Enter the reset code.');
    if ([...pw].length < MIN) return setErr(`The password needs at least ${MIN} characters.`);
    if (pw !== pw2) return setErr("The passwords don't match.");
    setBusy(true);
    setErr('');
    try {
      const r = await post<{ status: string }>('/api/setup', { code: code.trim(), password: pw }, { public: true });
      await loadSession();
      p.onDone(r.status === 'ok');
    } catch (e) {
      setErr(lockedMessage(e as ApiError));
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(e) => (e.preventDefault(), submit())}>
      <div class="intro">
        <h1>Choose a new password</h1>
        <span>The password was reset on the server. Enter the code it printed, then a new password.</span>
      </div>
      <Field label="Reset code">
        {(id) => <TextInput id={id} class="codebox" value={code} onValue={setCode} placeholder="XXXX-XXXX" autocomplete="one-time-code" spellcheck={false} autocapitalize="characters" autoFocus />}
      </Field>
      <Field label="New password">
        {(id) => <PasswordInput id={id} lg value={pw} onValue={setPw} autocomplete="new-password" />}
      </Field>
      <StrengthMeter password={pw} minLen={MIN} />
      <Field label="Confirm password">
        {(id) => <PasswordInput id={id} lg value={pw2} onValue={setPw2} autocomplete="new-password" />}
      </Field>
      <ErrorAlert>{err}</ErrorAlert>
      <Button type="submit" variant="primary" class="go" busy={busy}>
        Set password
      </Button>
    </form>
  );
}
