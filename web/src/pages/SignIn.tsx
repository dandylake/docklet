// Sign in: email and password, then the 2FA code (or a recovery code).
import { useState } from 'preact/hooks';
import { ApiError, post } from '../lib/api';
import { loadSession, session } from '../lib/session';
import { Logo } from '../components/Logo';
import { Button } from '../components/Button';
import { Checkbox, CodeInput, ErrorAlert, Field, PasswordInput, TextInput } from '../components/form';
import { notify } from '../components/Toasts';
import { navigate } from '../lib/router';
import { time } from '../lib/format';

type View = 'password' | 'code' | 'recovery';

/** A lock's end in the reader's own time: the server only knows how long is left. */
export function lockedMessage(a: Pick<ApiError, 'code' | 'message' | 'retryAfter'>, now = Date.now()) {
  if (a.code !== 'locked' || !a.retryAfter) return a.message;
  return `Too many failed attempts from this IP. Sign-in is paused until ${time(new Date(now + a.retryAfter * 1000))}.`;
}

export function SignIn() {
  const [view, setView] = useState<View>('password');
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

  return (
    <div class="auth signin">
      <div class="brand">
        <Logo size={32} />
        Docklet
      </div>
      <div class="card">
        {view === 'password' ? (
          <form onSubmit={(e) => (e.preventDefault(), signIn())}>
            <div class="intro">
              <h1>Sign in</h1>
              <span>{[host, location.host].filter(Boolean).join(' · ')}</span>
            </div>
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
            <Checkbox checked={remember} onChange={setRemember}>
              Remember this device for 30 days
            </Checkbox>
            <ErrorAlert>{err}</ErrorAlert>
            <Button type="submit" variant="primary" class="go" busy={busy}>
              Verify
            </Button>
            <div style="display: flex; justify-content: space-between; font-size: 12px">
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
        Lost both your authenticator and recovery codes? Run <span class="mono text-2">docker exec docklet docklet reset-2fa</span> on the server.
      </p>
    </div>
  );
}
