// Settings · General (board 13): Instance, Files and editor, History and storage,
// Updates. Edits collect in a draft; the sticky bar saves or discards them all, and
// leaving with unsaved changes asks first.
import { useEffect, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { ApiError, get, post } from '../../lib/api';
import { type Settings, type SettingsAnswer, loadSettings, saveSettings } from '../../lib/settings';
import { loadSession } from '../../lib/session';
import { navigate, setLeaveGuard } from '../../lib/router';
import { bytes, dayOrDate, int } from '../../lib/format';
import { useTick } from '../../lib/hooks';
import { Button } from '../../components/Button';
import { ErrorAlert, Field, Select, TextInput } from '../../components/form';
import { Switch } from '../../components/Switch';
import { Segmented } from '../../components/Segmented';
import { Pill } from '../../components/Status';
import { TimeZonePicker } from '../../components/TimeZonePicker';
import { ConfirmDialog, openDialog } from '../../components/Dialog';
import { LoadError } from '../../components/States';
import { notify } from '../../components/Toasts';
import { UpdateDocklet, UpdateProgress, showRun, useDockletUpdate } from './UpdateDocklet';

interface FieldError {
  field?: string;
  message: string;
}

export function General() {
  const [ans, setAns] = useState<SettingsAnswer | null>(null);
  const [draft, setDraft] = useState<Settings | null>(null);
  const [loadErr, setLoadErr] = useState('');
  const [err, setErr] = useState<FieldError | null>(null);
  const [busy, setBusy] = useState(false);

  const load = () => {
    setLoadErr('');
    loadSettings().then(
      (a) => {
        setAns(a);
        setDraft(a.settings);
      },
      (e) => setLoadErr((e as Error).message),
    );
  };
  useEffect(load, []);

  const dirty = !!ans && !!draft && JSON.stringify(draft) !== JSON.stringify(ans.settings);

  useEffect(() => {
    if (!dirty) return;
    const unload = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', unload);
    const unguard = setLeaveGuard((to) => {
      openDialog((close) => (
        <ConfirmDialog title="Leave without saving?" confirmLabel="Leave" danger onClose={close} onConfirm={() => navigate(to, { force: true })}>
          <p>Your changes to General settings haven't been saved.</p>
        </ConfirmDialog>
      ));
      return false;
    });
    return () => {
      window.removeEventListener('beforeunload', unload);
      unguard();
    };
  }, [dirty]);

  if (loadErr) return <LoadError title="Couldn't load settings" message={loadErr} onRetry={load} />;
  if (!ans || !draft) return null;

  const set = <K extends keyof Settings>(k: K, v: Settings[K]) => {
    setDraft({ ...draft, [k]: v });
    if (err?.field === k) setErr(null);
  };
  const fieldErr = (k: keyof Settings) => (err?.field === k ? err.message : null);

  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      const a = await saveSettings(draft);
      setAns(a);
      setDraft(a.settings);
      notify.ok('Settings saved');
      loadSession().catch(() => {}); // the tab title follows the display name
    } catch (e) {
      const ae = e as ApiError;
      setErr({ field: ae.body?.field as string | undefined, message: ae.message });
    } finally {
      setBusy(false);
    }
  };
  const discard = () => {
    setDraft(ans.settings);
    setErr(null);
  };

  const fixedEdit = ans.fixed.maxEditMB;
  const act = ans.storage.activity;
  return (
    <>
      <section class="sbox" aria-label="Instance">
        <Head title="Instance" sub="How this Docklet names itself and where it can be reached." />
        <div class="sgrid">
          <Field label="Display name" hint="Shown in the browser tab and on the sign-in page." error={fieldErr('displayName')}>
            {(id, d) => (
              <TextInput id={id} aria-describedby={d} value={draft.displayName} onValue={(v) => set('displayName', v)} placeholder={ans.defaultDisplayName} maxLength={64} invalid={!!fieldErr('displayName')} />
            )}
          </Field>
          <Field label="Public URL" hint="Used in agent join commands and links. Agents must be able to reach it." error={fieldErr('publicUrl')}>
            {(id, d) => (
              <TextInput id={id} aria-describedby={d} mono type="url" value={draft.publicUrl} onValue={(v) => set('publicUrl', v)} placeholder="https://docklet.example.com" spellcheck={false} invalid={!!fieldErr('publicUrl')} />
            )}
          </Field>
          <Field label="Time zone" hint="For times in logs, events and the activity log." error={fieldErr('timeZone')}>
            {(id, d) => <TimeZonePicker id={id} describedBy={d} value={draft.timeZone} onValue={(v) => set('timeZone', v)} invalid={!!fieldErr('timeZone')} />}
          </Field>
          <Field label="Time format" error={fieldErr('timeFormat')}>
            {(id) => (
              <Select
                id={id}
                value={draft.timeFormat}
                onValue={(v) => set('timeFormat', v)}
                options={[
                  { value: '24h', label: '24-hour (16:05)' },
                  { value: '12h', label: '12-hour (4:05 PM)' },
                ]}
              />
            )}
          </Field>
        </div>
      </section>

      <section class="sbox rows" aria-label="Files and editor">
        <Head title="Files and editor" sub="Defaults for the file explorer. Folder roots are set with DOCKLET_ROOTS." />
        <Row label="Show hidden files" hint="Show dotfiles such as .env and .git by default.">
          <Switch lg label="Show hidden files" on={draft.showHidden} onChange={(v) => set('showHidden', v)} />
        </Row>
        <Row label="Open text files in the editor" hint="Double-click opens the editor instead of downloading.">
          <Switch lg label="Open text files in the editor" on={draft.openInEditor} onChange={(v) => set('openInEditor', v)} />
        </Row>
        <Row label="Confirm before overwriting" hint="Ask when an upload, paste or extract would replace files.">
          <Switch lg label="Confirm before overwriting" on={draft.confirmOverwrite} onChange={(v) => set('confirmOverwrite', v)} />
        </Row>
        <Row label="Largest file the editor opens" hint="Bigger files can still be downloaded." error={fieldErr('maxEditMB')}>
          {fixedEdit ? (
            <span class="sval">
              Set with {fixedEdit} ({draft.maxEditMB} MB)
            </span>
          ) : (
            <Segmented
              label="Editor size limit"
              value={String(draft.maxEditMB)}
              onChange={(v) => set('maxEditMB', Number(v))}
              options={[1, 5, 20, 50].map((n) => ({ value: String(n), label: `${n} MB` }))}
            />
          )}
        </Row>
        <Row label="Folder download format" hint="Used when you download a folder or several files." error={fieldErr('downloadFormat')}>
          <Segmented
            label="Archive format"
            value={draft.downloadFormat}
            onChange={(v) => set('downloadFormat', v)}
            options={[
              { value: 'zip', label: 'zip' },
              { value: 'tar.gz', label: 'tar.gz' },
              { value: 'tar', label: 'tar' },
            ]}
          />
        </Row>
      </section>

      <section class="sbox rows" aria-label="History and storage">
        <Head title="History and storage" sub="Metrics and events live in memory and reset when Docklet restarts. The activity log is kept on disk." />
        <Row label="Metrics history" hint="Host CPU, memory and network, 1-minute resolution.">
          <span class="sval">{ans.storage.metricsHours} hours · in memory</span>
        </Row>
        <Row label="Events" hint="Filtered Docker events shown on the dashboard.">
          <span class="sval">last {int(ans.storage.events)} · in memory</span>
        </Row>
        <Row label="Activity log" hint="Sign-ins and every change. Oldest entries are dropped past the cap.">
          <span class="sval">
            {bytes(act.size)} of {bytes(act.cap)} · {act.path}
          </span>
        </Row>
      </section>

      <UpdatesBox on={draft.checkUpdates} onChange={(v) => set('checkUpdates', v)} />

      {dirty || err ? (
        <div class="savebar" role="region" aria-label="Unsaved changes">
          <span>You have unsaved changes</span>
          {err && !err.field ? <ErrorAlert>{err.message}</ErrorAlert> : null}
          <Button variant="ghost" onClick={discard} disabled={busy}>
            Discard
          </Button>
          <Button variant="primary" onClick={save} busy={busy} disabled={!dirty}>
            Save changes
          </Button>
        </div>
      ) : null}
    </>
  );
}

function Head(props: { title: ComponentChildren; sub?: ComponentChildren; children?: ComponentChildren }) {
  return (
    <div class="shead">
      <div>
        <h2>{props.title}</h2>
        {props.sub ? <span>{props.sub}</span> : null}
      </div>
      {props.children}
    </div>
  );
}

function Row(props: { label: string; hint: string; error?: string | null; children: ComponentChildren }) {
  return (
    <div class="srow">
      <span>
        <span>{props.label}</span>
        <span>{props.hint}</span>
        {props.error ? (
          <span class="error" role="alert">
            {props.error}
          </span>
        ) : null}
      </span>
      {props.children}
    </div>
  );
}

export interface UpdateStatus {
  state: 'up_to_date' | 'available' | 'failed' | 'unchecked';
  current: string;
  dev: boolean;
  latest?: string;
  notesUrl?: string;
  checkedAt?: string;
  error?: string;
  failedAt?: string;
  enabled: boolean;
}

/** The status pill shared by General and About. */
export function UpdatePill({ st }: { st: UpdateStatus }) {
  switch (st.state) {
    case 'available':
      return <Pill tone="blue">{st.latest} available</Pill>;
    case 'up_to_date':
      return <Pill tone="green">{st.dev ? 'Development build' : 'Up to date'}</Pill>;
    case 'failed':
      return <Pill tone="amber">Couldn't check</Pill>;
    default:
      return <Pill tone="gray">{st.dev ? 'Development build' : 'Not checked yet'}</Pill>;
  }
}

/** "checked today 04:00", "couldn't check: GitHub answered 502". */
export function updateLine(st: UpdateStatus) {
  const parts = [`Docklet ${st.current}`];
  if (st.error) parts.push(`couldn't check ${dayOrDate(st.failedAt).replace(/^(Today|Yesterday)/, (m) => m.toLowerCase())}: ${st.error}`);
  else if (st.checkedAt) parts.push(`checked ${dayOrDate(st.checkedAt).replace(/^(Today|Yesterday)/, (m) => m.toLowerCase())}`);
  else if (!st.enabled) parts.push('daily check off');
  return parts.join(' · ');
}

/** The update status, and Check now. */
export function useUpdates() {
  useTick(60_000);
  const [st, setSt] = useState<UpdateStatus | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    get<UpdateStatus>('/api/updates').then(setSt, () => {});
  }, []);
  const check = async () => {
    setBusy(true);
    try {
      setSt(await post<UpdateStatus>('/api/updates'));
    } catch (e) {
      notify.err("Couldn't check for updates", (e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return { st, busy, check };
}

function UpdatesBox(props: { on: boolean; onChange: (on: boolean) => void }) {
  const { st, busy, check } = useUpdates();
  const upd = useDockletUpdate();
  return (
    <section class="sbox supd" aria-label="Updates">
      <span>
        <span>
          <h2>Updates</h2>
          {st ? <UpdatePill st={st} /> : null}
          {st?.state === 'available' && st.notesUrl ? (
            <a href={st.notesUrl} target="_blank" rel="noopener noreferrer" class="btn link">
              Release notes
            </a>
          ) : null}
        </span>
        <span>{st ? updateLine(st) + '. ' : ''}Update Docklet pulls its newest image on every host and restarts on it, the panel last.</span>
      </span>
      <span>
        <span>Check daily for new releases</span>
        <Switch lg label="Check daily for new releases" on={props.on} onChange={props.onChange} />
      </span>
      <Button onClick={check} busy={busy}>
        Check now
      </Button>
      <UpdateDocklet primary={st?.state === 'available'} latest={st?.latest} running={upd.running} start={upd.start} />
      {upd.run && (upd.away || showRun(upd.run)) ? <UpdateProgress run={upd.run} away={upd.away} /> : null}
    </section>
  );
}
