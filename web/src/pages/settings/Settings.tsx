// Settings (board 12). General (board 13); Security has the password, two-factor
// sign-in and active sessions; Activity log (board 15); About (board 16). Hosts
// comes with M5.
import { useEffect, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { ApiError, del, get, post } from '../../lib/api';
import { type Account, loadSession, session } from '../../lib/session';
import { ago, date, dayMonth, dayOrDate, lastActive, plural } from '../../lib/format';
import { useTick } from '../../lib/hooks';
import { Button } from '../../components/Button';
import { Checkbox, ErrorAlert, Field, PasswordInput } from '../../components/form';
import { Dialog, openDialog } from '../../components/Dialog';
import { notify } from '../../components/Toasts';
import { RecoveryCodes, TotpEnroll } from '../../components/TwoFactor';
import { LATER } from '../../components/Header';
import { ClockIcon, HostsIcon, InfoIcon, LaptopIcon, MenuLinesIcon, PhoneIcon, ShieldIcon } from '../../components/icons';
import { NotFound } from '../NotFound';
import { Activity } from './Activity';
import { General } from './General';
import { About } from './About';
import { ConnectionBox } from './Connection';
import { SignInsBox } from './SignIns';

const MIN = 12;

const SECTIONS = [
  { key: 'general', label: 'General', hint: 'Name, time zone, updates', Icon: MenuLinesIcon },
  { key: 'security', label: 'Security', hint: 'Password, 2FA, sessions', Icon: ShieldIcon },
  { key: 'hosts', label: 'Hosts', hint: 'Machines and agents', Icon: HostsIcon },
  { key: 'activity', label: 'Activity log', hint: 'Who did what, and when', Icon: ClockIcon },
  { key: 'about', label: 'About', hint: 'Version and licenses', Icon: InfoIcon },
];

// The sections this version has.
const READY = ['general', 'security', 'activity', 'about'];

export function Settings({ section }: { section?: string }) {
  if (section && !SECTIONS.some((s) => s.key === section)) return <NotFound />;
  const current = SECTIONS.find((s) => s.key === (section ?? 'security'))!;
  return (
    <div class="settings">
      <nav aria-label="Settings" class="snav">
        <span class="stitle">Settings</span>
        {SECTIONS.map(({ key, label, hint, Icon }) =>
          READY.includes(key) ? (
            <a key={key} href={'/settings/' + key} aria-current={key === current.key ? 'page' : undefined}>
              <Icon size={16} />
              <span>
                <span>{label}</span>
                <span>{hint}</span>
              </span>
            </a>
          ) : (
            <span key={key} class="off" aria-disabled="true" title={LATER}>
              <Icon size={16} />
              <span>
                <span>{label}</span>
                <span>{hint}</span>
              </span>
            </span>
          ),
        )}
      </nav>
      <main class="smain" aria-label={current.label}>
        {current.key === 'general' ? <General /> : current.key === 'security' ? <Security /> : current.key === 'activity' ? <Activity /> : current.key === 'about' ? <About /> : <Later />}
      </main>
    </div>
  );
}

function Later() {
  return (
    <section class="sbox">
      <div class="shead">
        <div>
          <h2>Coming in a later milestone</h2>
          <span>This part of Settings isn't in this version yet.</span>
        </div>
        <a class="btn" href="/settings/security">
          Go to Security
        </a>
      </div>
    </section>
  );
}

function Security() {
  const s = session.value;
  if (!s || !s.authenticated) return null;
  const acct = s.account;
  return (
    <>
      <ConnectionBox />
      <PasswordBox acct={acct} />
      <TwoFactorBox acct={acct} />
      <SessionsBox />
      <SignInsBox />
    </>
  );
}

function Head(props: { title: ComponentChildren; sub: ComponentChildren; children?: ComponentChildren }) {
  return (
    <div class="shead">
      <div>
        <h2>{props.title}</h2>
        <span>{props.sub}</span>
      </div>
      {props.children}
    </div>
  );
}

function PasswordBox({ acct }: { acct: Account }) {
  useTick(60_000);
  const [open, setOpen] = useState(false);
  const [cur, setCur] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const close = () => {
    setOpen(false);
    setCur('');
    setPw('');
    setPw2('');
    setErr('');
  };
  const mismatch = pw2 !== '' && pw !== pw2;
  const save = async () => {
    if (!cur) return setErr('Enter your current password.');
    if ([...pw].length < MIN) return setErr(`The new password needs at least ${MIN} characters.`);
    if (pw !== pw2) return setErr("The new passwords don't match.");
    setBusy(true);
    setErr('');
    try {
      await post('/api/password', { current: cur, new: pw });
      close();
      notify.ok('Password changed', 'Every other session was signed out.');
      sessionsChanged();
      await loadSession();
    } catch (e) {
      setErr((e as ApiError).message);
    } finally {
      setBusy(false);
    }
  };
  const when = acct.preset ? 'set from DOCKLET_PASSWORD' : `last changed ${ago(acct.passwordChangedAt)}`;
  return (
    <section class="sbox" aria-label="Password">
      <Head title="Password" sub={`Account ${acct.email} · ${when}`}>
        <button type="button" class="btn" aria-expanded={open} onClick={() => (open ? close() : setOpen(true))}>
          {open ? 'Cancel' : 'Change password'}
        </button>
      </Head>
      {open ? (
        <form style="display: contents" onSubmit={(e) => (e.preventDefault(), save())}>
          <div class="pwgrid">
            <Field label="Current password">{(id) => <PasswordInput id={id} value={cur} onValue={setCur} autocomplete="current-password" autoFocus />}</Field>
            <Field label="New password">{(id) => <PasswordInput id={id} value={pw} onValue={setPw} autocomplete="new-password" />}</Field>
            <Field label="Confirm new password" error={mismatch ? "The passwords don't match." : null}>
              {(id, d) => <PasswordInput id={id} value={pw2} onValue={setPw2} autocomplete="new-password" invalid={mismatch} aria-describedby={d} />}
            </Field>
          </div>
          <ErrorAlert>{err}</ErrorAlert>
          <div class="sfoot">
            <span>Saving signs out every other session. At least {MIN} characters.</span>
            <Button type="submit" variant="primary" busy={busy}>
              Save password
            </Button>
          </div>
          {/* Lets password managers pair the new password with the account. */}
          <input type="email" autocomplete="username" value={acct.email} hidden readOnly />
        </form>
      ) : null}
    </section>
  );
}

function TwoFactorBox({ acct }: { acct: Account }) {
  const on = acct.twoFactor;
  const used = acct.recoveryTotal - acct.recoveryLeft;
  const low = acct.recoveryLeft <= 2;
  return (
    <section class="sbox" aria-label="Two-factor authentication">
      <Head
        title={
          <>
            Two-factor authentication <span class={'pill ' + (on ? 'green' : 'amber')}>{on ? 'On' : 'Off'}</span>
          </>
        }
        sub={on ? `Authenticator app added ${date(acct.twoFactorAddedAt)}` : 'Anyone with your password can sign in. Strongly recommended for internet-facing installs.'}
      >
        {on ? (
          <button type="button" class="btn danger-text" onClick={() => openDialog((close) => <TurnOff2FA onClose={close} />)}>
            Turn off…
          </button>
        ) : (
          <button type="button" class="btn primary" style="font-weight: 600" onClick={() => openDialog((close) => <Setup2FA onClose={close} />)}>
            Set up 2FA
          </button>
        )}
      </Head>
      {on ? (
        <>
          <div class="rbox">
            <div>
              <span style="font-weight: 500">Recovery codes</span>
              <div class="rbars">
                <div aria-hidden="true">
                  {Array.from({ length: acct.recoveryTotal }, (_, i) => (
                    <span key={i} class={i < acct.recoveryLeft ? 'on' : ''} />
                  ))}
                </div>
                <span class={low ? 'amber' : 'muted'}>
                  {acct.recoveryLeft} of {acct.recoveryTotal} left · {used} used{low ? ' · generate new ones soon' : ''}
                </span>
              </div>
            </div>
            <button type="button" class="btn" onClick={() => openDialog((close) => <NewCodes onClose={close} />)}>
              Generate new codes…
            </button>
          </div>
          <span class="snote">Turning 2FA off or generating new codes asks for your password again.</span>
        </>
      ) : null}
    </section>
  );
}

/** The Dialogs board's "Confirm it's you": a password, then the action. */
function ConfirmItsYou(props: { text: ComponentChildren; confirmLabel: string; danger?: boolean; onConfirm: (password: string) => Promise<void>; onClose: () => void }) {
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

function TurnOff2FA({ onClose }: { onClose: () => void }) {
  return (
    <ConfirmItsYou
      text="Turning off two-factor sign-in needs your password. Every other session is signed out, and remembered devices are forgotten."
      confirmLabel="Turn off 2FA"
      danger
      onClose={onClose}
      onConfirm={async (password) => {
        await post('/api/2fa/disable', { password });
        onClose();
        notify.warn('Two-factor sign-in is off', 'Anyone with your password can sign in now.');
        sessionsChanged();
        await loadSession();
      }}
    />
  );
}

/** After new codes: show them until the user says they're stored. */
function CodesDialog(props: { title: string; intro: string; codes: string[]; onClose: () => void }) {
  const [saved, setSaved] = useState(false);
  return (
    <Dialog
      title={props.title}
      busy={!saved}
      onClose={props.onClose}
      footer={
        <Button variant="primary" disabled={!saved} onClick={props.onClose}>
          Done
        </Button>
      }
    >
      <p>{props.intro}</p>
      <RecoveryCodes codes={props.codes} />
      <Checkbox checked={saved} onChange={setSaved}>
        I've stored these codes somewhere safe
      </Checkbox>
    </Dialog>
  );
}

function NewCodes({ onClose }: { onClose: () => void }) {
  const [codes, setCodes] = useState<string[] | null>(null);
  if (codes) return <CodesDialog title="New recovery codes" intro="Your old codes no longer work. Each new code signs you in once. They won't be shown again." codes={codes} onClose={onClose} />;
  return (
    <ConfirmItsYou
      text="New recovery codes need your password. Your current codes stop working as soon as the new ones are made."
      confirmLabel="Generate new codes"
      onClose={onClose}
      onConfirm={async (password) => {
        const r = await post<{ codes: string[] }>('/api/2fa/recovery', { password });
        setCodes(r.codes);
        loadSession().catch(() => {});
      }}
    />
  );
}

function Setup2FA({ onClose }: { onClose: () => void }) {
  const [codes, setCodes] = useState<string[] | null>(null);
  if (codes) return <CodesDialog title="Save your recovery codes" intro="Each code signs you in once if you lose your authenticator. They won't be shown again." codes={codes} onClose={onClose} />;
  return (
    <Dialog title="Turn on two-factor sign-in" closeButton onClose={onClose}>
      <TotpEnroll
        onDone={(c) => {
          setCodes(c);
          notify.ok('Two-factor sign-in is on', 'Every other session was signed out.');
          sessionsChanged();
          loadSession().catch(() => {});
        }}
        submit={(busy, ready) => (
          <Button type="submit" variant="primary" busy={busy} disabled={!ready} style="align-self: flex-end">
            Turn on 2FA
          </Button>
        )}
      >
        <p>Scan with an authenticator app (1Password, Bitwarden, Google Authenticator, Aegis), then enter the code it shows. Turning it on signs out every other session.</p>
      </TotpEnroll>
    </Dialog>
  );
}

interface SessionView {
  id: string;
  browser: string;
  os: string;
  kind: 'laptop' | 'phone';
  ip: string;
  signedIn: string;
  lastActive: string;
  rememberedUntil: string | null;
  current: boolean;
}

// Other boxes end sessions too (password change, 2FA on or off); this nudges the list.
let refreshSessions: (() => void) | null = null;
const sessionsChanged = () => refreshSessions?.();

function SessionsBox() {
  useTick(30_000);
  const [list, setList] = useState<SessionView[] | null>(null);
  const [err, setErr] = useState('');
  const [ending, setEnding] = useState<string | null>(null);
  const load = () =>
    get<SessionView[]>('/api/sessions').then(
      (l) => (setList(l), setErr('')),
      (e: Error) => setErr(e.message),
    );
  useEffect(() => {
    load();
    refreshSessions = load;
    return () => {
      refreshSessions = null;
    };
  }, []);
  const others = (list ?? []).filter((s) => !s.current).length;
  const end = async (s: SessionView) => {
    setEnding(s.id);
    try {
      await del(`/api/sessions/${encodeURIComponent(s.id)}`);
      notify.ok(`Signed out ${s.browser} on ${s.os}`);
    } catch (e) {
      notify.err("Couldn't sign out that session", (e as Error).message);
    } finally {
      setEnding(null);
      load();
    }
  };
  const endOthers = async () => {
    try {
      await del('/api/sessions');
      notify.ok(`Signed out ${plural(others, 'other session')}`);
    } catch (e) {
      notify.err("Couldn't sign out the other sessions", (e as Error).message);
    }
    load();
  };
  return (
    <section class="sbox flush" aria-label="Active sessions">
      <Head title="Active sessions" sub="Sessions expire after 7 days without use. Remembered devices skip the 2FA code for 30 days.">
        <Button onClick={endOthers} disabled={!others} title={others ? undefined : 'No other sessions'}>
          Sign out all other sessions
        </Button>
      </Head>
      {err && !list ? (
        <div style="padding: 0 20px 18px">
          <ErrorAlert>{err}</ErrorAlert>
        </div>
      ) : (
        <div style="overflow-x: auto">
          <table class="stable">
            <thead>
              <tr>
                <th>Device</th>
                <th>IP address</th>
                <th>Signed in</th>
                <th>Last active</th>
                <th>2FA remembered</th>
                <th>
                  <span class="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(list ?? []).map((s) => (
                <tr key={s.id}>
                  <td>
                    <span class="dev">
                      <span class="ico">{s.kind === 'phone' ? <PhoneIcon /> : <LaptopIcon />}</span>
                      <span>
                        <span style="font-weight: 500">{s.browser}</span>
                        <span class="muted" style="font-size: 11px">
                          {s.os}
                        </span>
                      </span>
                      {s.current ? <span class="pill green">This device</span> : null}
                    </span>
                  </td>
                  <td class="mono">{s.ip || '—'}</td>
                  <td>{dayOrDate(s.signedIn)}</td>
                  <td>{s.current ? 'Now' : lastActive(s.lastActive)}</td>
                  <td>{s.rememberedUntil ? `Until ${dayMonth(s.rememberedUntil)}` : 'No'}</td>
                  <td class="r">
                    {s.current ? null : (
                      <button type="button" class="btn row" disabled={ending === s.id} onClick={() => end(s)}>
                        {ending === s.id ? 'Signing out…' : 'Sign out'}
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
