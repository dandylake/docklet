// Settings on a phone (boards Mobile · Settings: Security, General, Hosts, Activity
// and About). Grouped rows with a value, a chevron, a switch or an inline button; a
// row that edits something opens a sheet with the desktop form. Only real settings
// have rows: where a board row has nothing behind it, it's left out, and the
// desktop's rows the board lacks join the nearest group. General saves each change
// as it's made, as phone settings do, instead of the desktop's save bar.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { type ApiError, api, get, post } from '../../lib/api';
import { type ActivityEntry, csvUrl, DEFAULT_RANGE, factsText, RANGES, TYPES, targetText, typeLabel, whoText } from '../../lib/activity';
import { connection, loadConnection } from '../../lib/connection';
import { ago, bytes, date, dayMonth, dayOrDate, daysAgo, fullTime, int, lastActive, plural, time } from '../../lib/format';
import { copyText, useTick } from '../../lib/hooks';
import { type Host, MOUNTS, dotTone, hostStatus, hosts, isLoopback, loadHosts, nameProblem } from '../../lib/hosts';
import { COMPONENTS, DOCKLET_LICENSE } from '../../lib/licenses';
import { setQuery } from '../../lib/router';
import { loadSession, session } from '../../lib/session';
import { type Settings as SettingsData, type SettingsAnswer, loadSettings, saveSettings } from '../../lib/settings';
import { startDownload } from '../../lib/files';
import { MobilePage, MobileSearch } from '../../components/MobilePage';
import { GroupList } from '../../components/GroupList';
import { ChipRow } from '../../components/ChipRow';
import { SCode, SRow } from '../../components/SettingsRows';
import { ActionSheet, openActions } from '../../components/RowMenu';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { Checkbox, ErrorAlert, Field, PasswordInput, TextInput } from '../../components/form';
import { TimeZonePicker } from '../../components/TimeZonePicker';
import { LoadError } from '../../components/States';
import { notify } from '../../components/Toasts';
import { Fact, Facts } from '../../components/SidePanel';
import { CheckIcon, ChevronDown, HostsIcon } from '../../components/icons';
import { type AboutInfo, HELP, REPO, releaseNotes, systemText } from './About';
import { useActivity } from './Activity';
import { type UpdateStatus, updateLine, useUpdates } from './General';
import { confirmUpdate, hostDetail, hostWords, runHead, showRun, useDockletUpdate } from './UpdateDocklet';
import { hostConnection, mmss, panelAddress, RevokeHost, useAddHost } from './Hosts';
import { MIN, NewCodes, Setup2FA, TurnOff2FA, sessionsChanged, useSessions } from './Settings';
import { noteOf, resultOf, useSignIns } from './SignIns';
import { MobileNotifications } from './MobileNotifications';

const TITLES: Record<string, string> = { general: 'General', security: 'Security', notifications: 'Notifications', hosts: 'Hosts', activity: 'Activity', about: 'About' };
const TONE: Record<string, string> = { green: 'var(--green)', amber: 'var(--amber)', red: 'var(--red)', blue: 'var(--blue)', muted: '#4A4F59' };

export function MobileSettings({ section }: { section: string }) {
  switch (section) {
    case 'general':
      return <MobileGeneral />;
    case 'notifications':
      return <MobileNotifications />;
    case 'hosts':
      return <MobileHosts />;
    case 'activity':
      return <MobileActivity />;
    case 'about':
      return <MobileAbout />;
    default:
      return <MobileSecurity />;
  }
}

function Page(p: { section: string; below?: ComponentChildren; children: ComponentChildren }) {
  return (
    <MobilePage title={TITLES[p.section]} back={{ href: '/more', label: 'More' }} below={p.below} class="msettings">
      {p.children}
    </MobilePage>
  );
}

/** A list of choices as an action sheet, the current one ticked. */
function choose<T extends string>(title: string, options: { value: T; label: string }[], value: T, onPick: (v: T) => void) {
  openActions({
    title,
    actions: options.map((o) => ({ label: o.label, primary: o.value === value, meta: o.value === value ? <CheckIcon size={16} /> : undefined, onSelect: () => onPick(o.value) })),
  });
}

// ---- Security ----

function MobileSecurity() {
  useTick(60_000);
  const s = session.value;
  const sess = useSessions();
  const si = useSignIns();
  const [connErr, setConnErr] = useState('');
  const twoFactor = s?.authenticated ? s.account.twoFactor : undefined;
  useEffect(() => {
    loadConnection().then(
      () => setConnErr(''),
      (e) => setConnErr((e as Error).message),
    );
  }, [twoFactor]);
  if (!s || !s.authenticated) return null;
  const acct = s.account;
  const on = acct.twoFactor;
  const c = connection.value;
  const offered = new Set<string>();
  return (
    <Page section="security">
      <GroupList title="Password">
        <SRow
          label="Change password"
          sub={`${acct.email} · ${acct.preset ? 'set from DOCKLET_PASSWORD' : `last changed ${ago(acct.passwordChangedAt)}`}`}
          nav
          onClick={() => openDialog((close) => <PasswordSheet email={acct.email} onClose={close} />)}
        />
      </GroupList>
      <GroupList title="Two-factor" note={on ? 'On' : 'Off'} noteTone={on ? 'green' : 'amber'}>
        <SRow
          label="Authenticator app"
          sub={on ? `Asked at every sign-in · added ${dayMonth(acct.twoFactorAddedAt)}` : 'Anyone with your password can sign in'}
          toggle={{ on, label: 'Two-factor sign-in', onChange: () => openDialog((close) => (on ? <TurnOff2FA onClose={close} /> : <Setup2FA onClose={close} />)) }}
        />
        {on ? (
          <SRow
            label="Recovery codes"
            sub="For when your phone is lost · new ones need your password"
            value={`${acct.recoveryLeft} of ${acct.recoveryTotal} left`}
            valueTone={acct.recoveryLeft <= 2 ? 'amber' : undefined}
            nav
            onClick={() => openDialog((close) => <NewCodes onClose={close} />)}
          />
        ) : null}
      </GroupList>
      <GroupList title="Signed in" note={sess.list ? plural(sess.list.length, 'session') : undefined} foot="Sessions end after 7 days without use. Remembered devices skip the 2FA code for 30 days.">
        {sess.err && !sess.list ? <SRow label="Couldn't load sessions" sub={sess.err} /> : null}
        {(sess.list ?? []).map((x) => (
          <SRow
            key={x.id}
            dot={x.current ? TONE.green : TONE.muted}
            label={`${x.browser} on ${x.os}`}
            sub={[x.ip || null, x.current ? 'now' : lastActive(x.lastActive), x.rememberedUntil ? `2FA remembered until ${dayMonth(x.rememberedUntil)}` : null].filter(Boolean).join(' · ')}
            value={x.current ? 'This device' : undefined}
            valueTone="green"
            action={x.current ? undefined : { label: sess.ending === x.id ? 'Signing out…' : 'Sign out', busy: sess.ending === x.id, onClick: () => sess.end(x), aria: `Sign out ${x.browser} on ${x.os}` }}
          />
        ))}
        <SRow label="Sign out everywhere else" danger disabled={!sess.others} onClick={sess.endOthers} />
      </GroupList>
      <GroupList title="Recent sign-ins" note={<a href="/settings/activity?type=signin&range=all">Full log</a>} foot="After 5 failed attempts an IP is slowed down; after 10 it's locked for 15 minutes.">
        {si.err ? <SRow label="Couldn't load sign-ins" sub={si.err} /> : null}
        {si.entries && !si.entries.length ? <SRow label="No sign-ins yet" /> : null}
        {(si.entries ?? []).map((e, i) => {
          const [label, tone] = resultOf(e);
          const lock = e.result === 'locked' ? si.lockOf(e.ip) : undefined;
          const canUnlock = !!lock && !offered.has(lock.ip);
          if (canUnlock) offered.add(lock!.ip);
          return (
            <SRow
              key={i}
              dot={TONE[tone] ?? TONE.muted}
              label={label}
              sub={[dayOrDate(e.time), e.ip || null, noteOf(e, canUnlock ? lock : undefined)].filter((x) => x && x !== '—').join(' · ')}
              action={canUnlock ? { label: 'Unlock IP', onClick: () => si.unlock(lock!.ip) } : undefined}
            />
          );
        })}
      </GroupList>
      <GroupList title="How you're connected" foot={c ? `${location.origin} · from ${c.ip}${c.proxy ? ` via trusted proxy ${c.proxy}` : ''}` : undefined}>
        {connErr && !c ? <SRow label="Couldn't check the connection" sub={connErr} /> : null}
        {(c?.checks ?? []).map((k) => (
          <SRow key={k.key} dot={TONE[k.state === 'ok' ? 'green' : k.state === 'bad' ? 'red' : k.state === 'warn' ? 'amber' : 'muted']} label={k.title} sub={k.detail} />
        ))}
      </GroupList>
    </Page>
  );
}

/** Change password, as a sheet: the desktop form's three fields. */
function PasswordSheet(p: { email: string; onClose: () => void }) {
  const [cur, setCur] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const mismatch = pw2 !== '' && pw !== pw2;
  const save = async () => {
    if (!cur) return setErr('Enter your current password.');
    if ([...pw].length < MIN) return setErr(`The new password needs at least ${MIN} characters.`);
    if (pw !== pw2) return setErr("The new passwords don't match.");
    setBusy(true);
    setErr('');
    try {
      await post('/api/password', { current: cur, new: pw });
      p.onClose();
      notify.ok('Password changed', 'Every other session was signed out.');
      sessionsChanged();
      await loadSession();
    } catch (e) {
      setErr((e as ApiError).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title="Change password"
      busy={busy}
      onClose={p.onClose}
      onSubmit={save}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            Save password
          </Button>
        </>
      }
    >
      <Field label="Current password">{(id) => <PasswordInput id={id} value={cur} onValue={setCur} autocomplete="current-password" />}</Field>
      <Field label="New password">{(id) => <PasswordInput id={id} value={pw} onValue={setPw} autocomplete="new-password" />}</Field>
      <Field label="Confirm new password" error={mismatch ? "The passwords don't match." : null}>
        {(id, d) => <PasswordInput id={id} value={pw2} onValue={setPw2} autocomplete="new-password" invalid={mismatch} aria-describedby={d} />}
      </Field>
      <p class="muted">Saving signs out every other session. At least {MIN} characters.</p>
      <ErrorAlert>{err}</ErrorAlert>
      <input type="email" autocomplete="username" value={p.email} hidden readOnly />
    </Dialog>
  );
}

// ---- General ----

function MobileGeneral() {
  const [ans, setAns] = useState<SettingsAnswer | null>(null);
  const [loadErr, setLoadErr] = useState('');
  const upd = useUpdates();
  const self = useDockletUpdate();
  const load = () => {
    setLoadErr('');
    loadSettings().then(setAns, (e) => setLoadErr((e as Error).message));
  };
  useEffect(load, []);
  if (loadErr) {
    return (
      <Page section="general">
        <LoadError title="Couldn't load settings" message={loadErr} onRetry={load} />
      </Page>
    );
  }
  if (!ans) return <Page section="general">{null}</Page>;
  const st = ans.settings;
  /** Saves one change at once; a sheet shows the error, a switch a toast. */
  const save = async (patch: Partial<SettingsData>) => {
    const a = await saveSettings({ ...st, ...patch });
    setAns(a);
    if ('displayName' in patch) loadSession().catch(() => {});
  };
  const quick = (patch: Partial<SettingsData>) => save(patch).catch((e) => notify.err("Couldn't save", (e as Error).message));
  const edit = (title: string, k: 'displayName' | 'publicUrl', hint: string, placeholder: string, mono = false) =>
    openDialog((close) => <TextSheet title={title} hint={hint} value={st[k]} placeholder={placeholder} mono={mono} onSave={(v) => save({ [k]: v.trim() })} onClose={close} />);
  const fixedEdit = ans.fixed.maxEditMB;
  const act = ans.storage.activity;
  return (
    <Page section="general">
      <GroupList title="This server">
        <SRow label="Name" sub="In the browser tab and on the sign-in page" value={st.displayName || ans.defaultDisplayName} nav onClick={() => edit('Display name', 'displayName', 'Shown in the browser tab and on the sign-in page. Empty uses Docker’s host name.', ans.defaultDisplayName)} />
        <SRow label="Public URL" sub="Used in agent join commands and links" value={st.publicUrl || 'not set'} mono={!!st.publicUrl} nav onClick={() => edit('Public URL', 'publicUrl', 'Agents must be able to reach it.', 'https://docklet.example.com', true)} />
        <SRow label="Time zone" value={st.timeZone || 'This device’s'} nav onClick={() => openDialog((close) => <ZoneSheet value={st.timeZone} onSave={(timeZone) => save({ timeZone })} onClose={close} />)} />
        <SRow
          label="Time format"
          value={st.timeFormat === '12h' ? '12-hour' : '24-hour'}
          nav
          onClick={() =>
            choose(
              'Time format',
              [
                { value: '24h', label: '24-hour (16:05)' },
                { value: '12h', label: '12-hour (4:05 PM)' },
              ],
              st.timeFormat,
              (timeFormat) => quick({ timeFormat }),
            )
          }
        />
      </GroupList>
      <GroupList title="Files and editor" foot="Folder roots are set with DOCKLET_ROOTS.">
        <SRow label="Show hidden files" sub="Dotfiles such as .env and .git" toggle={{ on: st.showHidden, label: 'Show hidden files', onChange: (showHidden) => quick({ showHidden }) }} />
        <SRow label="Open text files in the editor" sub="Instead of downloading them" toggle={{ on: st.openInEditor, label: 'Open text files in the editor', onChange: (openInEditor) => quick({ openInEditor }) }} />
        <SRow label="Confirm before overwriting" sub="When an upload, paste or extract would replace files" toggle={{ on: st.confirmOverwrite, label: 'Confirm before overwriting', onChange: (confirmOverwrite) => quick({ confirmOverwrite }) }} />
        <SRow
          label="Largest file the editor opens"
          sub={fixedEdit ? `Set with ${fixedEdit}` : undefined}
          value={`${st.maxEditMB} MB`}
          nav={!fixedEdit}
          onClick={fixedEdit ? undefined : () => choose('Largest file the editor opens', ['1', '5', '20', '50'].map((n) => ({ value: n, label: `${n} MB` })), String(st.maxEditMB), (v) => quick({ maxEditMB: Number(v) }))}
        />
        <SRow
          label="Folder download format"
          value={st.downloadFormat}
          mono
          nav
          onClick={() =>
            choose(
              'Folder download format',
              (['zip', 'tar.gz', 'tar'] as const).map((v) => ({ value: v, label: v })),
              st.downloadFormat,
              (downloadFormat) => quick({ downloadFormat }),
            )
          }
        />
      </GroupList>
      <GroupList title="Updates" foot="Update Docklet pulls its newest image on every host and restarts on it, the panel last.">
        <SRow label="Docklet" sub={upd.st ? updateLine(upd.st) : undefined} value={upd.st ? updateWord(upd.st)[0] : undefined} valueTone={upd.st ? updateWord(upd.st)[1] : undefined} />
        <SRow label="Check daily for new releases" toggle={{ on: st.checkUpdates, label: 'Check daily for new releases', onChange: (checkUpdates) => quick({ checkUpdates }) }} />
        {upd.st?.state === 'available' && upd.st.notesUrl ? <SRow label="Release notes" href={upd.st.notesUrl} external nav /> : null}
        <SRow label={upd.busy ? 'Checking…' : 'Check now'} onClick={upd.check} disabled={upd.busy} />
        <SRow label={self.running ? 'Updating…' : 'Update Docklet'} onClick={() => confirmUpdate(upd.st?.latest, self.start)} disabled={self.running} />
      </GroupList>
      {self.run && (self.away || showRun(self.run)) ? (
        <GroupList title={runHead(self.run, self.away)}>
          {self.run.hosts.map((h) => {
            const [word, tone] = hostWords(h);
            return <SRow key={h.id} label={h.name} sub={hostDetail(h) || undefined} value={word} valueTone={tone === 'gray' ? 'muted' : tone} />;
          })}
        </GroupList>
      ) : null}
      <GroupList title="History and storage" foot="Metrics and events live in memory and reset when Docklet restarts.">
        <SRow label="Metrics history" value={`${ans.storage.metricsHours} hours`} />
        <SRow label="Events" value={`last ${int(ans.storage.events)}`} />
        <SRow label="Activity log" sub={act.path} monoSub value={`${bytes(act.size)} of ${bytes(act.cap)}`} />
      </GroupList>
    </Page>
  );
}

/** The update status's word and colour, for a row's value. */
function updateWord(st: UpdateStatus): [string, 'green' | 'blue' | 'amber' | 'muted'] {
  if (st.state === 'available') return [`${st.latest} available`, 'blue'];
  if (st.state === 'up_to_date') return [st.dev ? 'Development build' : 'Up to date', 'green'];
  if (st.state === 'failed') return ["Couldn't check", 'amber'];
  return [st.dev ? 'Development build' : 'Not checked yet', 'muted'];
}

function TextSheet(p: { title: string; hint: string; value: string; placeholder: string; mono?: boolean; onSave: (v: string) => Promise<void>; onClose: () => void }) {
  const [v, setV] = useState(p.value);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setBusy(true);
    setErr('');
    try {
      await p.onSave(v);
      p.onClose();
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={p.title}
      busy={busy}
      onClose={p.onClose}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            Save
          </Button>
        </>
      }
    >
      <Field label={p.title} hint={p.hint}>
        {(id, d) => <TextInput id={id} aria-describedby={d} mono={p.mono} value={v} onValue={setV} placeholder={p.placeholder} spellcheck={false} autocapitalize="off" invalid={!!err} />}
      </Field>
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

function ZoneSheet(p: { value: string; onSave: (v: string) => Promise<void>; onClose: () => void }) {
  const [v, setV] = useState(p.value);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setBusy(true);
    try {
      await p.onSave(v);
      p.onClose();
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title="Time zone"
      busy={busy}
      onClose={p.onClose}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            Save
          </Button>
        </>
      }
    >
      <Field label="Time zone" hint="For times in logs, events and the activity log.">
        {(id, d) => <TimeZonePicker id={id} describedBy={d} value={v} onValue={setV} invalid={!!err} />}
      </Field>
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

// ---- Hosts ----

function MobileHosts() {
  useTick(30_000);
  const [adding, setAdding] = useState(false);
  useEffect(() => {
    loadHosts().catch(() => {});
  }, []);
  const list = hosts.value;
  return (
    <Page section="hosts">
      <GroupList title="Connected" note={list ? String(list.length) : undefined}>
        {(list ?? []).map((h) => {
          const st = hostStatus(h);
          const figures = h.state !== 'offline' && h.state !== 'reconnecting' && h.status.reachable && h.status.containers !== undefined;
          return (
            <SRow
              key={h.id}
              dot={TONE[dotTone(h)]}
              label={h.name}
              sub={[h.local ? 'This server · built-in agent' : 'Remote agent', figures ? plural(h.status.containers!, 'container') : null, h.updateAvailable ? 'agent update available' : null].filter(Boolean).join(' · ')}
              value={st.word}
              valueTone={st.tone === 'gray' ? 'muted' : st.tone}
              nav
              onClick={() => openDialog((close) => <HostSheet h={h} onClose={close} />)}
            />
          );
        })}
      </GroupList>
      <GroupList title="Add a host" foot="An agent dials out to this panel, so no ports need opening on the other machine. A join token works once and expires after 30 minutes.">
        {adding ? <AddHostRows onDone={() => setAdding(false)} /> : <SRow label="Add a host" sub={`Run one command on the other machine; its agent connects to ${panelAddress()}`} nav onClick={() => setAdding(true)} />}
      </GroupList>
    </Page>
  );
}

function AddHostRows(p: { onDone: () => void }) {
  const a = useAddHost();
  const share = typeof navigator.share === 'function';
  return (
    <>
      <div class="msfield">
        <Field label="Host name" error={a.problem && a.name.trim() ? a.problem : null}>
          {(id, d) => <TextInput id={id} value={a.name} onValue={a.setName} invalid={!!a.problem && !!a.name.trim()} aria-describedby={d} spellcheck={false} autocapitalize="off" disabled={!!a.joined} />}
        </Field>
      </div>
      <div class="msfield" role="group" aria-label="Give the agent access to">
        <span class="label">Give the agent access to</span>
        {MOUNTS.map((m) => (
          <Checkbox key={m.key} class="two" checked={m.key === 'docker.sock' || a.mounts.has(m.key)} disabled={m.key === 'docker.sock' || !!a.joined} onChange={(on) => a.toggle(m.key, on)}>
            <span>
              <span class="mono">{m.path}</span>
              <span>{m.why}</span>
            </span>
          </Checkbox>
        ))}
      </div>
      {a.join && a.join.panelFrom === 'browser' && isLoopback(a.join.panel) ? (
        <SRow label="Another machine can’t reach this address" sub={`Set the address it can use as the Public URL in General, or open Docklet by its network address.`} href="/settings/general" nav />
      ) : null}
      <SCode
        sub={a.join ? (a.joined ? 'Token used' : a.expired ? 'Token expired' : `Run this on the other machine · single-use token, expires in ${mmss(a.left)}`) : 'Making a token…'}
        code={a.cmd || ' '}
        label="Join command"
      >
        {a.expired ? (
          <button type="button" onClick={a.renew}>
            New token
          </button>
        ) : (
          <>
            <button type="button" onClick={a.copy} disabled={!a.join || !!a.joined}>
              {a.copied ? 'Copied' : 'Copy command'}
            </button>
            {share ? (
              <button type="button" disabled={!a.join || !!a.joined} onClick={() => navigator.share({ title: 'Docklet agent', text: a.cmd }).catch(() => {})}>
                Share
              </button>
            ) : null}
          </>
        )}
      </SCode>
      <ErrorAlert>{a.err}</ErrorAlert>
      {a.joined ? (
        <SRow dot={TONE.green} label={`${a.joined.name} joined`} sub="It's in the list above." action={{ label: 'Done', onClick: p.onDone }} />
      ) : a.join && !a.expired ? (
        <SRow dot={TONE.amber} label={`Waiting for ${a.name.trim() || 'the new host'} to connect…`} action={{ label: 'Cancel', onClick: p.onDone }} />
      ) : (
        <SRow label="Cancel" onClick={p.onDone} />
      )}
    </>
  );
}

function HostSheet(p: { h: Host; onClose: () => void }) {
  const { h } = p;
  const st = hostStatus(h);
  const away = h.state === 'offline' || h.state === 'reconnecting';
  const figures = !away && h.status.reachable;
  return (
    <ActionSheet
      title={h.name}
      label="Host details"
      sub={h.local ? 'This server · built-in agent' : `Remote agent${h.joinedAt ? ` · joined ${dayMonth(h.joinedAt)}` : ''}`}
      icon={<HostsIcon size={20} />}
      body={
        <Facts>
          <Fact k="Status" plain>
            {st.word}
          </Fact>
          <Fact k="Connection" plain>
            {hostConnection(h)}
          </Fact>
          <Fact k="Docker">{h.status.dockerVersion || '—'}</Fact>
          <Fact k="Agent">
            {h.status.agentVersion || '—'}
            {h.updateAvailable ? ' · update available' : ''}
          </Fact>
          <Fact k="Containers">{figures && h.status.containers !== undefined ? h.status.containers : '—'}</Fact>
          <Fact k="CPU · Mem">{figures && h.status.memUsed ? `${Math.round(h.status.cpu ?? 0)}% · ${bytes(h.status.memUsed)}` : '—'}</Fact>
        </Facts>
      }
      actions={[
        { label: 'Rename…', onSelect: () => openDialog((close) => <RenameHost h={h} onClose={close} />) },
        ...(h.local ? [] : [{ label: 'Revoke…', danger: true, onSelect: () => openDialog((close) => <RevokeHost h={h} onClose={close} />) }]),
      ]}
      closeLabel="Close"
      onClose={p.onClose}
    />
  );
}

function RenameHost(p: { h: Host; onClose: () => void }) {
  const others = (hosts.value ?? []).filter((o) => o.id !== p.h.id).map((o) => o.name);
  const [name, setName] = useState(p.h.name);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const problem = nameProblem(name, others);
  const save = async () => {
    if (problem) return setErr(problem);
    if (name.trim() === p.h.name) return p.onClose();
    setBusy(true);
    try {
      await api('PATCH', `/api/hosts/${encodeURIComponent(p.h.id)}`, { name: name.trim() });
      await loadHosts().catch(() => {});
      p.onClose();
    } catch (e) {
      setErr((e as ApiError).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={`Rename ${p.h.name}`}
      busy={busy}
      onClose={p.onClose}
      onSubmit={save}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            Save
          </Button>
        </>
      }
    >
      <Field label="Name" error={err || null}>
        {(id, d) => <TextInput id={id} aria-describedby={d} value={name} onValue={(v) => (setName(v), setErr(''))} invalid={!!err} spellcheck={false} autocapitalize="off" />}
      </Field>
    </Dialog>
  );
}

// ---- Activity ----

const DOT: Record<string, string> = { signin: TONE.green, containers: TONE.blue, files: TONE.blue, hosts: TONE.blue, settings: TONE.blue };

function dayLabel(t: string) {
  const n = daysAgo(t);
  return n === 0 ? 'Today' : n === 1 ? 'Yesterday' : date(t);
}

function MobileActivity() {
  const a = useActivity();
  const { f, page } = a;
  const range = RANGES.find((r) => r.value === f.range)!;
  const hostsList = page?.hosts ?? [];
  const groups: { day: string; entries: ActivityEntry[] }[] = [];
  for (const e of page?.entries ?? []) {
    const day = dayLabel(e.time);
    const last = groups[groups.length - 1];
    if (last?.day === day) last.entries.push(e);
    else groups.push({ day, entries: [e] });
  }
  const below = (
    <>
      <MobileSearch label="Search activity" placeholder="Actions, targets, IPs" value={a.text} onValue={a.type} />
      <ChipRow label="Type" value={f.type || 'all'} onChange={(v) => setQuery({ type: v === 'all' ? null : v })} options={TYPES.map((t) => ({ value: t.value || 'all', label: t.label }))} />
      <div class="mchips" role="group" aria-label="Time and host">
        <button
          type="button"
          class="mchip"
          aria-haspopup="dialog"
          aria-pressed={f.range !== DEFAULT_RANGE}
          onClick={() => choose('Time', RANGES, f.range, (v) => setQuery({ range: v === DEFAULT_RANGE ? null : v }))}
        >
          {range.label}
          <ChevronDown size={11} />
        </button>
        <button
          type="button"
          class="mchip"
          aria-haspopup="dialog"
          aria-pressed={!!f.host}
          onClick={() => choose('Host', [{ value: '', label: 'All hosts' }, ...hostsList.map((h) => ({ value: h, label: h }))], f.host, (v) => setQuery({ host: v || null }))}
        >
          {f.host || 'All hosts'}
          <ChevronDown size={11} />
        </button>
      </div>
    </>
  );
  return (
    <Page section="activity" below={below}>
      <ErrorAlert>{a.err}</ErrorAlert>
      {!page ? (a.late ? <p class="mempty mpad">Loading the activity log…</p> : null) : null}
      {page && !page.entries.length ? (
        <div class="mnone">
          <b>{a.filtered ? 'No entries match' : 'Nothing has happened yet'}</b>
          {a.filtered ? (
            <button type="button" class="mtextbtn" onClick={() => setQuery({ type: null, host: null, range: null, q: null })}>
              Clear the filters
            </button>
          ) : null}
        </div>
      ) : null}
      {groups.map((g) => (
        <GroupList key={g.day} title={g.day}>
          {g.entries.map((e, i) => (
            <SRow
              key={e.time + i}
              dot={e.result === 'failed' || e.result === 'locked' ? TONE.red : e.result === 'warning' ? TONE.amber : (DOT[e.type] ?? TONE.blue)}
              label={e.action}
              sub={[targetText(e), whoText(e.who), e.ip].filter((x) => x && x !== '—').join(' · ')}
              value={time(e.time)}
              mono
              nav
              onClick={() => openDialog((close) => <EntrySheet e={e} onClose={close} />)}
            />
          ))}
        </GroupList>
      ))}
      {page?.next ? (
        <button type="button" class="mcancelbtn" disabled={a.more} onClick={a.showMore}>
          {a.more ? 'Loading…' : 'Show more'}
        </button>
      ) : null}
      {page ? (
        <GroupList foot={`Showing ${int(page.entries.length)} of ${int(page.total)} · ${factsText(page.file)}`}>
          <SRow label="Export CSV" sub="These filters, every page" nav onClick={() => startDownload(csvUrl(f))} />
        </GroupList>
      ) : null}
    </Page>
  );
}

function EntrySheet(p: { e: ActivityEntry; onClose: () => void }) {
  const { e } = p;
  return (
    <ActionSheet
      title={e.action}
      label="Activity entry"
      sub={typeLabel(e.type)}
      body={
        <Facts>
          <Fact k="When">{fullTime(e.time)}</Fact>
          <Fact k="Who">{whoText(e.who)}</Fact>
          <Fact k="Target" plain>
            {targetText(e)}
          </Fact>
          <Fact k="Host">{e.host || '—'}</Fact>
          <Fact k="IP">{e.ip || '—'}</Fact>
          <Fact k="Result">{e.result}</Fact>
        </Facts>
      }
      actions={[]}
      closeLabel="Close"
      onClose={p.onClose}
    />
  );
}

// ---- About ----

function MobileAbout() {
  const [a, setA] = useState<AboutInfo | null>(null);
  const [err, setErr] = useState('');
  const [copied, setCopied] = useState(false);
  const load = () => {
    setErr('');
    get<AboutInfo>('/api/about').then(setA, (e) => setErr((e as Error).message));
  };
  useEffect(load, []);
  if (err) {
    return (
      <Page section="about">
        <LoadError title="Couldn't load About" message={err} onRetry={load} />
      </Page>
    );
  }
  if (!a) return <Page section="about">{null}</Page>;
  const [word, tone] = updateWord(a.update);
  const copy = async () => {
    if (await copyText(systemText(a))) {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } else notify.err("Couldn't copy", 'Your browser blocked the clipboard.');
  };
  return (
    <Page section="about">
      <GroupList title="Docklet">
        <SRow label="Version" value={a.version} mono />
        <SRow label="Build" value={a.commit ? `${a.commit}${a.date ? ' · ' + a.date : ''}` : 'development build'} mono />
        <SRow label="Updates" sub={updateLine(a.update)} value={word} valueTone={tone} />
        <SRow
          label={a.update.state === 'available' ? `${a.update.latest} release notes` : 'Release notes'}
          href={a.update.state === 'available' && a.update.notesUrl ? a.update.notesUrl : releaseNotes(a)}
          external
          nav
        />
      </GroupList>
      <GroupList title="This host">
        {a.system.map((r) => (
          <SRow key={r.label} label={r.label} value={r.value} mono />
        ))}
      </GroupList>
      <GroupList title="Help">
        <SRow label="Documentation" href={`${REPO}#readme`} external nav />
        {HELP.map((l) => (
          <SRow key={l.t} label={l.t} sub={l.d} href={l.href} external nav />
        ))}
        <SRow label="Download diagnostics" sub="Versions, settings and recent logs. Passwords, 2FA secrets, tokens and environment values are removed." href="/api/about/diagnostics" download nav />
        <SRow label={copied ? 'Copied' : 'Copy system info'} onClick={copy} />
      </GroupList>
      <GroupList title="Licenses" foot={`Docklet is released under ${DOCKLET_LICENSE}.`}>
        {COMPONENTS.map((c) => (
          <SRow key={c.name} label={c.name} sub={c.use} value={c.license} />
        ))}
      </GroupList>
    </Page>
  );
}
