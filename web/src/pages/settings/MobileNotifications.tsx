// Notifications on a phone (m43): push on this device, a switch per alert rule,
// quiet hours, and the other places alerts go.
import { useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { type AlertRule, type AlertsView, type Device, CHANNELS, removeDevice, rulesMap, saveAlerts, testDevice, useAlerts } from '../../lib/alerts';
import { BLOCK_TEXT, pushBlock, standalone, thisDevice, turnOnPush, unsubscribe } from '../../lib/push';
import { navigate } from '../../lib/router';
import { GroupList } from '../../components/GroupList';
import { MobilePage } from '../../components/MobilePage';
import { SRow } from '../../components/SettingsRows';
import { Sheet } from '../../components/Sheet';
import { LoadError } from '../../components/States';
import { notify } from '../../components/Toasts';
import { openDialog } from '../../components/Dialog';
import { TextInput } from '../../components/form';
import { BellIcon } from '../../components/icons';
import { ChannelDialog, deviceSub, useEndpoint } from './Notifications';

const failed = (title: string) => (e: unknown) => notify.err(title, (e as ApiError).message);

// The phone's second line per rule, as the board words them.
const SUBS: Record<string, string> = {
  crashloop: '3 restarts in 10 min',
  oom: 'Right away',
  hostoffline: 'For 1 min',
  disk: 'Over 85%',
  unhealthy: 'For 2 min',
  stopped: 'Exit code other than 0',
  jobfailed: 'Deploy, prune, pull, backup',
  updates: 'Daily digest at 09:00',
  signin: 'From a new browser',
};
// Critical rules first, as on the board.
const ORDER = ['crashloop', 'oom', 'hostoffline', 'disk', 'unhealthy', 'stopped', 'jobfailed', 'updates', 'signin'];
const DOT = { critical: 'var(--red)', normal: 'var(--text-2)', digest: 'var(--blue)' };

export function MobileNotifications() {
  const { data, error, reload, set } = useAlerts();
  const ep = useEndpoint(data?.devices.map((d) => d.id).join() ?? '');
  const [busy, setBusy] = useState(false);
  const page = (children: preact.ComponentChildren) => (
    <MobilePage title="Notifications" back={{ href: '/more', label: 'More' }} class="msettings mnotif">
      {children}
    </MobilePage>
  );
  if (error && !data) return page(<LoadError title="Couldn't load the notification settings" message={error.message} onRetry={reload} />);
  if (!data) return page(null);

  const save = (patch: Parameters<typeof saveAlerts>[0]) => saveAlerts(patch).then(set).catch(failed("Couldn't save"));
  const setRule = (r: AlertRule, on: boolean) => {
    const rules = data.rules.map((x) => (x.key === r.key ? { ...x, on } : x));
    set({ ...data, rules });
    save({ rules: rulesMap(rules) });
  };
  const mine = data.devices.find((d) => d.endpoint === ep);
  const block = pushBlock();
  const togglePush = async (on: boolean) => {
    if (on && block === 'ios-browser') return navigate('/settings/notifications/push');
    setBusy(true);
    try {
      if (on) {
        await turnOnPush(data.push.key ?? '');
        notify.ok('Push is on', `Alerts come to ${thisDevice()} now.`);
      } else if (mine) {
        await unsubscribe();
        await removeDevice(mine.id);
      }
      await reload();
    } catch (e) {
      failed(on ? "Couldn't turn push on" : "Couldn't turn push off")(e);
    } finally {
      setBusy(false);
    }
  };
  const rules = ORDER.map((k) => data.rules.find((r) => r.key === k)).filter((r): r is AlertRule => !!r);
  const others = data.devices.filter((d) => d.id !== mine?.id);
  const off = CHANNELS.filter((c) => !data.channels[c.kind]);
  const here = thisDevice();

  return page(
    <>
      <div class="mpushcard">
        <span class="mpushhead">
          <span class="mpushicon">
            <BellIcon size={20} />
          </span>
          <span class="mpushtext">
            <b>Push on {here}</b>
            <span>{mine ? (standalone() ? 'From the Docklet app on your Home Screen' : 'From this browser') : block && block !== 'ios-browser' ? BLOCK_TEXT[block] : 'Off. Turn it on to get alerts here.'}</span>
          </span>
          <button type="button" role="switch" class="mswitch" aria-checked={!!mine} aria-label={`Push on ${here}`} disabled={busy || (!!block && block !== 'ios-browser' && !mine)} onClick={() => togglePush(!mine)}>
            <span />
          </button>
        </span>
        <span class="mpushbtns">
          <button type="button" class="mupdbtn" disabled={!mine} onClick={() => mine && testDevice(mine.id).then(() => notify.ok('Test sent', `To ${here}.`)).catch(failed('Test not sent'))}>
            Send a test
          </button>
          <button type="button" class="mupdbtn" onClick={() => openDialog((close) => <OtherDevices list={data.devices} mine={mine?.id} onClose={close} onChanged={set} />)}>
            Other devices
          </button>
        </span>
      </div>

      <GroupList title="Alerts" summary="all hosts" foot="Critical alerts ignore quiet hours. Tap an alert to open the container or host it’s about.">
        {rules.map((r) => (
          <SRow key={r.key} dot={DOT[r.priority]} label={r.title} sub={SUBS[r.key] + (r.priority === 'critical' ? ' · critical' : '')} toggle={{ on: r.on, label: r.title, onChange: (on) => setRule(r, on) }} />
        ))}
      </GroupList>

      <GroupList title="Quiet hours">
        <SRow label="Quiet hours" sub={`${data.quiet.from} to ${data.quiet.to}`} toggle={{ on: data.quiet.on, label: 'Quiet hours', onChange: (on) => save({ quiet: { ...data.quiet, on } }) }} />
        <SRow label="Hours" sub={data.zone || Intl.DateTimeFormat().resolvedOptions().timeZone} value={`${data.quiet.from} to ${data.quiet.to}`} nav onClick={() => openDialog((close) => <QuietSheet data={data} onClose={close} save={save} />)} />
        <SRow label="Bundle alerts" sub="Within 5 minutes into one" toggle={{ on: data.bundle, label: 'Bundle alerts', onChange: (bundle) => save({ bundle }) }} />
        <SRow label="Remind while it lasts" sub="Every hour, for critical alerts" toggle={{ on: data.remind, label: 'Remind while it lasts', onChange: (remind) => save({ remind }) }} />
      </GroupList>

      <GroupList title="Other places">
        {others.map((d) => (
          <SRow key={d.id} dot="var(--green)" label={d.name} sub={(d.detail ? d.detail + ' · ' : '') + 'push on'} nav onClick={() => openDialog((close) => <DeviceSheet d={d} onClose={close} onChanged={set} />)} />
        ))}
        {CHANNELS.filter((c) => data.channels[c.kind]).map((c) => (
          <SRow
            key={c.kind}
            label={c.name}
            sub={data.channels[c.kind].summary}
            monoSub
            value="Connected"
            valueTone="green"
            nav
            onClick={() => openDialog((close) => <ChannelDialog kind={c.kind} name={c.name} ch={data.channels[c.kind]} onClose={close} onSaved={set} />)}
          />
        ))}
        {off.length ? (
          <SRow
            label={off.map((c) => (c.kind === 'ntfy' || c.kind === 'discord' ? c.name : c.name.toLowerCase())).join(', ').replace(/^./, (x) => x.toUpperCase())}
            sub="Not set up"
            nav
            onClick={() => openDialog((close) => <SetUpSheet kinds={off} data={data} onClose={close} onSaved={set} />)}
          />
        ) : null}
      </GroupList>
    </>,
  );
}

function OtherDevices(p: { list: Device[]; mine?: string; onClose: () => void; onChanged: (v: AlertsView) => void }) {
  return (
    <Sheet label="Devices getting push" onClose={p.onClose}>
      <h2 class="msheettitle">Devices getting push</h2>
      {p.list.length ? (
        <div class="mgcard">
          {p.list.map((d) => (
            <SRow key={d.id} dot="var(--green)" label={d.name + (d.id === p.mine ? ' (this one)' : '')} sub={deviceSub(d)} nav onClick={() => openDialog((close) => <DeviceSheet d={d} onClose={() => (close(), p.onClose())} onChanged={p.onChanged} />)} />
          ))}
        </div>
      ) : (
        <p class="snote">No device gets push yet.</p>
      )}
      <p class="snote">On a computer, use Settings › Notifications › Turn on push here. On Android, Chrome can turn it on from this page.</p>
    </Sheet>
  );
}

function DeviceSheet(p: { d: Device; onClose: () => void; onChanged: (v: AlertsView) => void }) {
  return (
    <Sheet label={p.d.name} onClose={p.onClose}>
      <span class="mupdcardtext">
        <b>{p.d.name}</b>
        <span>{deviceSub(p.d)}</span>
      </span>
      <button type="button" class="mupdbtn" onClick={() => testDevice(p.d.id).then(() => notify.ok('Test sent', `To ${p.d.name}.`)).catch(failed('Test not sent'))}>
        Send a test
      </button>
      <button
        type="button"
        class="mupdbtn red"
        onClick={() =>
          removeDevice(p.d.id)
            .then((v) => {
              p.onChanged(v);
              p.onClose();
            })
            .catch(failed("Couldn't remove it"))
        }
      >
        Stop push to {p.d.name}
      </button>
    </Sheet>
  );
}

function SetUpSheet(p: { kinds: typeof CHANNELS; data: AlertsView; onClose: () => void; onSaved: (v: AlertsView) => void }) {
  return (
    <Sheet label="Set up a channel" onClose={p.onClose}>
      <h2 class="msheettitle">Set up a channel</h2>
      <div class="mgcard">
        {p.kinds.map((c) => (
          <SRow key={c.kind} label={c.name} sub={c.off} nav onClick={() => (p.onClose(), openDialog((close) => <ChannelDialog kind={c.kind} name={c.name} onClose={close} onSaved={p.onSaved} />))} />
        ))}
      </div>
    </Sheet>
  );
}

function QuietSheet(p: { data: AlertsView; onClose: () => void; save: (patch: Parameters<typeof saveAlerts>[0]) => Promise<unknown> }) {
  const [from, setFrom] = useState(p.data.quiet.from);
  const [to, setTo] = useState(p.data.quiet.to);
  const ok = (t: string) => /^([01]\d|2[0-3]):[0-5]\d$/.test(t);
  return (
    <Sheet label="Quiet hours" onClose={p.onClose}>
      <h2 class="msheettitle">Quiet hours</h2>
      <span class="mquiettimes">
        <TextInput mono lg aria-label="From" value={from} onValue={setFrom} invalid={!ok(from)} inputMode="numeric" />
        <span>to</span>
        <TextInput mono lg aria-label="To" value={to} onValue={setTo} invalid={!ok(to)} inputMode="numeric" />
      </span>
      <p class="snote">Normal alerts wait until then. Critical ones still come through. Times are in {p.data.zone || 'this server’s time zone'}.</p>
      <button type="button" class="mupdbtn blue" disabled={!ok(from) || !ok(to)} onClick={() => p.save({ quiet: { ...p.data.quiet, from, to } }).then(p.onClose)}>
        Save
      </button>
    </Sheet>
  );
}
