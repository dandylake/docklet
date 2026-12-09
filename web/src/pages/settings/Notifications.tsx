// Settings › Notifications (board 25): where alerts go (push devices and channels),
// what sends one, quiet hours, and recent alerts.
import { useEffect, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import {
  type AlertRule,
  type AlertsView,
  type ChannelView,
  type Dest,
  CHANNELS,
  DEST_NAMES,
  PRIORITY_NAMES,
  alertText,
  alertTime,
  alertVia,
  destinations,
  removeChannel,
  removeDevice,
  rulesMap,
  saveAlerts,
  saveChannel,
  testChannel,
  testDevice,
  useAlerts,
} from '../../lib/alerts';
import { BLOCK_TEXT, browserName, currentEndpoint, pushBlock, turnOnPush, unsubscribe } from '../../lib/push';
import { dayMonth, lastActive } from '../../lib/format';
import { Button } from '../../components/Button';
import { Dialog, openDialog } from '../../components/Dialog';
import { Checkbox, ErrorAlert, Field, TextInput } from '../../components/form';
import { Switch } from '../../components/Switch';
import { notify } from '../../components/Toasts';
import { LoadError } from '../../components/States';
import { LaptopIcon, PhoneIcon } from '../../components/icons';

const failed = (title: string) => (e: unknown) => notify.err(title, (e as ApiError).message);

/** "added Dec 8 · last alert yesterday" */
export function deviceSub(d: { detail: string; added: number; lastSent?: number }) {
  const parts = [d.detail, `added ${dayMonth(d.added)}`];
  if (d.lastSent) parts.push(`last alert ${lastActive(d.lastSent).toLowerCase()}`);
  return parts.filter(Boolean).join(' · ');
}

/** This browser's subscription endpoint, once known. */
export function useEndpoint(devicesKey: string) {
  const [ep, setEp] = useState<string | null | undefined>(undefined);
  useEffect(() => {
    currentEndpoint().then(setEp);
  }, [devicesKey]);
  return ep;
}

export function Notifications() {
  const { data, recent, error, reload, set } = useAlerts();
  const ep = useEndpoint(data?.devices.map((d) => d.id).join() ?? '');
  if (error && !data) return <LoadError title="Couldn't load the notification settings" message={error.message} onRetry={reload} />;
  if (!data) return <section class="sbox snote">Loading…</section>;

  const save = (patch: Parameters<typeof saveAlerts>[0]) =>
    saveAlerts(patch)
      .then(set)
      .catch(failed("Couldn't save"));
  const setRule = (key: string, change: Partial<AlertRule>) => {
    const rules = data.rules.map((r) => (r.key === key ? { ...r, ...change } : r));
    set({ ...data, rules });
    return save({ rules: rulesMap(rules) });
  };
  const mine = data.devices.find((d) => d.endpoint === ep);
  const block = pushBlock();
  const dests = destinations(data);

  return (
    <div class="notif">
      <section class="sbox" aria-label="Where alerts go">
        <div class="shead">
          <div>
            <h2>Where alerts go</h2>
            <span>Push goes to browsers and installed apps you turn it on in. Channels send to other apps.</span>
          </div>
        </div>
        <div class="ndevices">
          {data.devices.map((d) => (
            <div key={d.id} class="ndevice">
              <span class="nicon">{/iPhone|iPad|Android/.test(d.name) ? <PhoneIcon size={16} /> : <LaptopIcon size={16} />}</span>
              <span class="ntext">
                <span>
                  {d.name}
                  {d.id === mine?.id ? <span class="muted"> (this browser)</span> : null}
                </span>
                <span class="muted">{deviceSub(d)}</span>
              </span>
              <span class="non">● Push on</span>
              <Button small onClick={() => testDevice(d.id).then(() => notify.ok('Test sent', `To ${d.name}.`)).catch(failed('Test not sent'))}>
                Send test
              </Button>
              <Button
                small
                variant="row"
                onClick={() =>
                  (d.id === mine?.id ? unsubscribe() : Promise.resolve())
                    .then(() => removeDevice(d.id))
                    .then(set)
                    .catch(failed("Couldn't remove it"))
                }
              >
                Remove
              </Button>
            </div>
          ))}
          {!mine ? (
            <div class="ndevice here">
              <span class="muted">{block && block !== 'denied' && block !== 'dev' ? BLOCK_TEXT[block] : `This browser (${browserName()}) isn’t getting push.`}</span>
              {block !== 'ios-browser' && block !== 'unsupported' && block !== 'insecure' ? (
                <Button
                  small
                  onClick={() =>
                    turnOnPush(data.push.key ?? '')
                      .then(() => {
                        notify.ok('Push is on', 'This browser gets alerts now.');
                        reload();
                      })
                      .catch(failed("Couldn't turn push on"))
                  }
                >
                  Turn on push here
                </Button>
              ) : null}
            </div>
          ) : null}
        </div>
        <div class="nchannels">
          {CHANNELS.map((c) => {
            const ch = data.channels[c.kind];
            return (
              <div key={c.kind} class={'nchannel' + (ch ? ' on' : '')}>
                <span class="nchead">
                  <b>{c.name}</b>
                  <span>{ch ? 'Connected' : 'Off'}</span>
                </span>
                <span class="mono nchdetail">{ch ? ch.summary : c.off}</span>
                <Button small onClick={() => openDialog((close) => <ChannelDialog kind={c.kind} name={c.name} ch={ch} onClose={close} onSaved={set} />)}>
                  {ch ? 'Edit' : 'Set up'}
                </Button>
              </div>
            );
          })}
        </div>
      </section>

      <section class="sbox nrules" aria-label="What sends an alert">
        <div class="shead">
          <div>
            <h2>What sends an alert</h2>
            <span>For every host. Each alert says which host and container, and links to it.</span>
          </div>
        </div>
        <div class="nrule nth">
          <span />
          <span>Event</span>
          <span>When</span>
          <span>Sends to</span>
          <span>Priority</span>
        </div>
        {data.rules.map((r) => (
          <div key={r.key} class={'nrule' + (r.on ? '' : ' off')}>
            <Switch on={r.on} label={r.title} lg onChange={(on) => setRule(r.key, { on })} />
            <span class="ntext">
              <span>{r.title}</span>
              <span class="muted">{r.hint}</span>
            </span>
            <span class="mono nwhen">{r.when}</span>
            <span class="nto">
              {dests.map((d) => {
                const on = r.to.includes(d);
                return (
                  <button
                    key={d}
                    type="button"
                    class={'nchip' + (on ? ' on' : '')}
                    aria-pressed={on}
                    title={on ? `Stop sending ${r.title} to ${DEST_NAMES[d]}` : `Also send to ${DEST_NAMES[d]}`}
                    onClick={() => setRule(r.key, { to: on ? r.to.filter((x) => x !== d) : [...r.to, d] })}
                  >
                    {DEST_NAMES[d]}
                  </button>
                );
              })}
            </span>
            <span class={'nprio ' + r.priority}>{PRIORITY_NAMES[r.priority]}</span>
          </div>
        ))}
      </section>

      <div class="nbottom">
        <QuietHours data={data} save={save} />
        <section class="sbox nrecent" aria-label="Recent alerts">
          <span class="nrecenthead">
            <h2>Recent alerts</h2>
            <a href="/settings/activity?type=alerts">All in Activity →</a>
          </span>
          {!recent?.length ? <span class="snote">No alerts yet.</span> : null}
          {recent?.slice(0, 8).map((a) => (
            <div key={a.id} class="nalert">
              <span class="mono muted">{alertTime(a.at)}</span>
              <span class={'ndot ' + a.tone} />
              {a.url ? (
                <a href={a.url} class="ntitle">
                  {alertText(a)}
                </a>
              ) : (
                <span class="ntitle">{alertText(a)}</span>
              )}
              <span class={'muted small' + (a.failed?.length ? ' red' : '')}>{alertVia(a)}</span>
            </div>
          ))}
        </section>
      </div>
    </div>
  );
}

export function QuietHours({ data, save }: { data: AlertsView; save: (p: Parameters<typeof saveAlerts>[0]) => Promise<unknown> }) {
  const [from, setFrom] = useState(data.quiet.from);
  const [to, setTo] = useState(data.quiet.to);
  useEffect(() => {
    setFrom(data.quiet.from);
    setTo(data.quiet.to);
  }, [data.quiet.from, data.quiet.to]);
  const ok = (t: string) => /^([01]\d|2[0-3]):[0-5]\d$/.test(t);
  const commit = () => {
    if (ok(from) && ok(to) && (from !== data.quiet.from || to !== data.quiet.to)) save({ quiet: { ...data.quiet, from, to } });
  };
  return (
    <section class="sbox nquiet" aria-label="Quiet hours">
      <span class="nquiethead">
        <span>
          <h2>Quiet hours</h2>
          <span class="muted">Normal alerts wait until morning. Critical ones still come through.</span>
        </span>
        <Switch on={data.quiet.on} label="Quiet hours" lg onChange={(on) => save({ quiet: { ...data.quiet, on } })} />
      </span>
      <span class="ntimes">
        <TextInput mono aria-label="From" value={from} onValue={setFrom} invalid={!ok(from)} onBlur={commit} onKeyDown={(e: KeyboardEvent) => e.key === 'Enter' && commit()} />
        <span class="muted">to</span>
        <TextInput mono aria-label="To" value={to} onValue={setTo} invalid={!ok(to)} onBlur={commit} onKeyDown={(e: KeyboardEvent) => e.key === 'Enter' && commit()} />
        <span class="muted small">{data.zone || Intl.DateTimeFormat().resolvedOptions().timeZone}</span>
      </span>
      <Checkbox checked={data.bundle} onChange={(bundle) => save({ bundle })}>
        Bundle alerts that happen within 5 minutes into one
      </Checkbox>
      <Checkbox checked={data.remind} onChange={(remind) => save({ remind })}>
        Remind every hour while a critical alert lasts
      </Checkbox>
    </section>
  );
}

// ---- channel set-up ----

interface FieldDef {
  key: string;
  label: string;
  placeholder?: string;
  hint?: string;
  secret?: boolean;
  mono?: boolean;
}

const FIELDS: Record<Exclude<Dest, 'push'>, FieldDef[]> = {
  ntfy: [
    { key: 'url', label: 'Topic URL', placeholder: 'https://ntfy.sh/docklet-homelab-7f3a', hint: 'Subscribe to the same topic in the ntfy app. Pick a name nobody can guess.', mono: true },
    { key: 'secret', label: 'Access token', placeholder: 'tk_… (optional)', hint: 'Only for a server or topic that needs one.', secret: true, mono: true },
  ],
  discord: [
    { key: 'secret', label: 'Webhook URL', placeholder: 'https://discord.com/api/webhooks/…', hint: 'In Discord: Edit channel › Integrations › Webhooks › Copy Webhook URL.', secret: true, mono: true },
    { key: 'channel', label: 'Channel name', placeholder: 'homelab (optional)', hint: 'Only for the card, so you know where alerts go.' },
  ],
  email: [
    { key: 'host', label: 'SMTP server', placeholder: 'smtp.example.com', mono: true },
    { key: 'port', label: 'Port', placeholder: '587', hint: '587 uses STARTTLS; 465 is TLS from the start.', mono: true },
    { key: 'user', label: 'User name', placeholder: 'optional', mono: true },
    { key: 'secret', label: 'Password', secret: true },
    { key: 'from', label: 'From', placeholder: 'Docklet <docklet@example.com>' },
    { key: 'to', label: 'To', placeholder: 'you@example.com', hint: 'Several addresses with commas.' },
  ],
  webhook: [
    { key: 'url', label: 'URL', placeholder: 'https://example.com/hooks/docklet', hint: 'Docklet posts JSON: title, body, priority, url, path and at.', mono: true },
    { key: 'header', label: 'Header name', placeholder: 'Authorization (optional)', mono: true },
    { key: 'secret', label: 'Header value', placeholder: 'optional', secret: true, mono: true },
  ],
};

export function ChannelDialog(p: { kind: Exclude<Dest, 'push'>; name: string; ch?: ChannelView; onClose: () => void; onSaved: (v: AlertsView) => void }) {
  const fields = FIELDS[p.kind];
  const [vals, setVals] = useState<Record<string, string>>(() => ({ ...(p.ch?.settings ?? {}), secret: '', ...(p.kind === 'email' && !p.ch ? { port: '587' } : {}) }));
  const [err, setErr] = useState('');
  const [tested, setTested] = useState('');
  const settings = () => Object.fromEntries(Object.entries(vals).filter(([k]) => k !== 'secret'));
  const run = (fn: () => Promise<unknown>) => () => {
    setErr('');
    setTested('');
    return fn().catch((e) => setErr((e as ApiError).message));
  };
  return (
    <Dialog
      title={p.ch ? `Edit ${p.name}` : `Set up ${p.name}`}
      onClose={p.onClose}
      size="md"
      footer={
        <>
          {p.ch ? (
            <Button
              variant="ghost"
              class="danger-text nleft"
              onClick={run(() =>
                removeChannel(p.kind).then((v) => {
                  p.onSaved(v);
                  p.onClose();
                }),
              )}
            >
              Turn off
            </Button>
          ) : null}
          <Button onClick={run(() => testChannel(p.kind, settings(), vals.secret ?? '').then(() => setTested(`Sent. Check ${p.name}.`)))}>Send test</Button>
          <Button
            variant="primary"
            onClick={run(() =>
              saveChannel(p.kind, settings(), vals.secret ?? '').then((v) => {
                p.onSaved(v);
                p.onClose();
              }),
            )}
          >
            Save
          </Button>
        </>
      }
    >
      <div class="nform">
        {fields.map((f) => (
          <Field key={f.key} label={f.label} hint={f.secret && p.ch?.hasSecret ? 'Saved. Leave empty to keep it.' : f.hint}>
            {(id, describedBy) => (
              <TextInput
                id={id}
                aria-describedby={describedBy}
                type={f.secret ? 'password' : 'text'}
                mono={f.mono}
                placeholder={f.secret && p.ch?.hasSecret ? '••••••••' : f.placeholder}
                value={vals[f.key] ?? ''}
                onValue={(v) => setVals({ ...vals, [f.key]: v })}
                autocomplete="off"
              />
            )}
          </Field>
        ))}
      </div>
      {tested ? <p class="ntested">{tested}</p> : null}
      {err ? <ErrorAlert>{err}</ErrorAlert> : null}
    </Dialog>
  );
}
