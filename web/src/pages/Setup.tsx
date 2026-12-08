// First-run setup: setup code, admin account, optional 2FA, recovery codes.
import { signal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import { ApiError, post } from '../lib/api';
import { loadSession } from '../lib/session';
import { navigate } from '../lib/router';
import { Logo } from '../components/Logo';
import { Button } from '../components/Button';
import { Checkbox, ErrorAlert, Field, PasswordInput, TextInput } from '../components/form';
import { RecoveryCodes, TotpEnroll } from '../components/TwoFactor';
import { StrengthMeter } from '../components/StrengthMeter';
import { copyText } from '../lib/hooks';
import { narrow } from '../lib/viewport';

const MIN = 12;
const STEPS = ['Setup code', 'Password', 'Two-factor', 'Recovery codes'];

/** The step survives the session change in the middle of setup (step 2 signs in). */
export const setupStep = signal<1 | 2 | 3 | 4>(1);

export function Setup({ signedIn }: { signedIn: boolean }) {
  const step = setupStep.value;
  // Signed in but not in the middle of setup (a reload, or a bookmark): nothing to do here.
  useEffect(() => {
    if (signedIn && step < 3) navigate('/', { replace: true });
  }, [signedIn, step]);

  // A phone (boards Mobile · Setup): a title row with "Step n of 4" over a bar of four
  // segments, no card, and the step's button at the bottom.
  if (narrow.value) {
    return (
      <div class="auth setup mauth">
        <div class="msetuphead">
          <Logo size={26} />
          <b>Set up Docklet</b>
          <span>
            Step {step} of {STEPS.length}
          </span>
        </div>
        <ol class="msegs" aria-label="Setup steps">
          {STEPS.map((label, i) => (
            <li key={label} class={i + 1 <= step ? 'on' : undefined} aria-current={i + 1 === step ? 'step' : undefined}>
              <span class="sr-only">{label}</span>
            </li>
          ))}
        </ol>
        <div class="card">{step === 1 ? <ClaimStep /> : step === 2 ? <PasswordStep /> : step === 3 ? <TwoFactorStep /> : <RecoveryStep />}</div>
      </div>
    );
  }
  return (
    <div class="auth setup">
      <div class="brand">
        <Logo size={32} />
        Docklet
      </div>
      <ol class="steps" aria-label="Setup steps">
        {STEPS.map((label, i) => {
          const n = i + 1;
          const done = n < step;
          return (
            <li key={label} class={done ? 'done' : undefined} aria-current={n === step ? 'step' : undefined}>
              <span class="num">{done ? '✓' : n}</span>
              {label}
              {n < STEPS.length ? <span class="line" /> : null}
            </li>
          );
        })}
      </ol>
      <div class="card">{step === 1 ? <ClaimStep /> : step === 2 ? <PasswordStep /> : step === 3 ? <TwoFactorStep /> : <RecoveryStep />}</div>
      <p class="foot">Planning to reach Docklet from the internet? Put it behind HTTPS (a reverse proxy or a tunnel) and keep 2FA on.</p>
    </div>
  );
}

const claimed = signal('');
const codes = signal<string[]>([]);

function ClaimStep() {
  const [code, setCode] = useState(claimed.value);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const submit = async () => {
    const c = code.trim();
    if (!c) return setErr('Enter the setup code from the logs.');
    setBusy(true);
    setErr('');
    try {
      await post('/api/setup', { code: c }, { public: true });
      claimed.value = c;
      setupStep.value = 2;
    } catch (e) {
      const a = e as ApiError;
      if (a.code === 'setup_done') await loadSession();
      setErr(a.message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(e) => (e.preventDefault(), submit())}>
      <div class="intro">
        <h1>Claim this Docklet</h1>
        <p>Docklet printed a one-time setup code when it started. Only someone who can read the server's logs can finish setup.</p>
      </div>
      <CommandBox text={'docker logs docklet 2>&1 | grep "Setup code"'} />
      <Field label="Setup code">
        {(id) => <TextInput id={id} class="codebox" value={code} onValue={setCode} placeholder="XXXX-XXXX" autocomplete="off" spellcheck={false} autocapitalize="characters" autoFocus invalid={!!err} />}
      </Field>
      <ErrorAlert>{err}</ErrorAlert>
      <Button type="submit" variant="primary" class="go" busy={busy}>
        Continue
      </Button>
      <span class="muted" style="font-size: 12px">
        The code expires after 1 hour or when setup finishes. Restart Docklet to get a new one.
      </span>
    </form>
  );
}

function PasswordStep() {
  const [email, setEmail] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [touched, setTouched] = useState(false);
  const mismatch = touched && pw2 !== '' && pw !== pw2;
  const submit = async () => {
    setTouched(true);
    if (!/^[^\s@]+@[^\s@]+$/.test(email.trim())) return setErr('Enter an email address, like you@example.com.');
    if ([...pw].length < MIN) return setErr(`The password needs at least ${MIN} characters.`);
    if (pw !== pw2) return setErr("The passwords don't match.");
    setBusy(true);
    setErr('');
    try {
      await post('/api/setup', { code: claimed.value, email: email.trim(), password: pw }, { public: true });
      setupStep.value = 3;
      await loadSession();
    } catch (e) {
      const a = e as ApiError;
      if (a.code === 'wrong_setup_code' || a.code === 'setup_expired') setupStep.value = 1;
      setErr(a.message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(e) => (e.preventDefault(), submit())}>
      <div class="intro">
        <h1>Create the admin password</h1>
        <p>This account can control every container and file Docklet can reach. Use a long, unique password.</p>
      </div>
      <Field label="Email">
        {(id) => <TextInput id={id} lg type="email" value={email} onValue={setEmail} autocomplete="username" autoFocus spellcheck={false} autocapitalize="off" />}
      </Field>
      <Field label="Password">
        {(id) => <PasswordInput id={id} lg value={pw} onValue={setPw} autocomplete="new-password" />}
      </Field>
      <StrengthMeter password={pw} minLen={MIN} />
      <Field label="Confirm password" error={mismatch ? "The passwords don't match." : null}>
        {(id, d) => <PasswordInput id={id} lg value={pw2} onValue={setPw2} autocomplete="new-password" invalid={mismatch} aria-describedby={d} onBlur={() => setTouched(true)} />}
      </Field>
      <span class="muted" style="font-size: 12px">
        At least {MIN} characters. Passphrases work well.
      </span>
      <ErrorAlert>{err && !(mismatch && err.includes("don't match")) ? err : ''}</ErrorAlert>
      <div class="setupnav">
        <Button class="tall" onClick={() => (setupStep.value = 1)} disabled={busy} style="padding: 0 16px; font-weight: 400">
          Back
        </Button>
        <Button type="submit" variant="primary" class="go" busy={busy}>
          Create account
        </Button>
      </div>
    </form>
  );
}

/** The command to run on the server, with Copy. */
function CommandBox(p: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div class="cmd">
      <span>{p.text}</span>
      <button
        type="button"
        class="btn sm"
        onClick={async () => {
          if (await copyText(p.text)) {
            setCopied(true);
            setTimeout(() => setCopied(false), 2000);
          }
        }}
      >
        {copied ? 'Copied' : 'Copy'}
      </button>
    </div>
  );
}

function TwoFactorStep() {
  return (
    <TotpEnroll
      onDone={(list) => {
        codes.value = list;
        setupStep.value = 4;
        loadSession().catch(() => {});
      }}
      submit={(busy, ready) => (
        <>
          <Button type="submit" variant="primary" class="go" busy={busy} disabled={!ready}>
            Turn on 2FA
          </Button>
          <a href="/" class="linkish" style="align-self: center" onClick={() => (setupStep.value = 1)}>
            Skip for now · you can turn it on later in Settings
          </a>
        </>
      )}
    >
      <div class="intro">
        <h1>Turn on two-factor sign-in</h1>
        <p>Scan with an authenticator app (1Password, Bitwarden, Google Authenticator, Aegis). Strongly recommended if Docklet is reachable from the internet.</p>
      </div>
    </TotpEnroll>
  );
}

function RecoveryStep() {
  const [saved, setSaved] = useState(false);
  return (
    <>
      <div class="intro">
        <h1>Save your recovery codes</h1>
        <p>Each code signs you in once if you lose your authenticator. They won't be shown again.</p>
      </div>
      <RecoveryCodes codes={codes.value} />
      <Checkbox checked={saved} onChange={setSaved}>
        I've stored these codes somewhere safe
      </Checkbox>
      <Button
        variant="primary"
        class="go"
        disabled={!saved}
        onClick={() => {
          setupStep.value = 1;
          codes.value = [];
          navigate('/');
        }}
      >
        Go to dashboard
      </Button>
    </>
  );
}
