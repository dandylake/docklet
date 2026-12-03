// "Pull image" from the Images board: name, platform, live per-layer progress.
// Closing it while a pull runs hands the pull to a toast with a progress bar.
import type { Signal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import { dockerPath, get } from '../../lib/api';
import { hostLabel } from '../../lib/hosts';
import { bytes, duration } from '../../lib/format';
import { type Pull, pullTotals, startPull } from '../../lib/images';
import { Dialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert, Field, Select, TextInput } from '../../components/form';
import { toast } from '../../components/Toasts';

const PLATFORMS = ['linux/amd64', 'linux/arm64', 'linux/arm/v7'];

export function PullDialog(props: { host: string; onClose: () => void; initial?: string }) {
  const [ref, setRef] = useState(props.initial ?? '');
  const [platform, setPlatform] = useState('');
  const [native, setNative] = useState('');
  const [pull, setPull] = useState<Signal<Pull> | null>(null);
  const [err, setErr] = useState('');

  useEffect(() => {
    get<{ Os?: string; Arch?: string }>(dockerPath(props.host, 'version'))
      .then((v) => v.Os && v.Arch && setNative(`${v.Os}/${v.Arch}`))
      .catch(() => {});
  }, []);

  const p = pull?.value;
  const running = p?.state === 'running';

  const begin = () => {
    const r = ref.trim();
    if (!r) return setErr('Enter an image name, like nginx:1.27 or ghcr.io/owner/image:tag.');
    if (/\s/.test(r)) return setErr("Image names can't contain spaces.");
    setErr('');
    setPull(startPull(props.host, r, platform));
  };

  const close = () => {
    if (pull && running) background(pull);
    props.onClose();
  };

  let title = '';
  let total = '';
  if (p) {
    const t = pullTotals(p);
    const took = duration((p.endedAt ?? Date.now()) - p.startedAt);
    if (p.state === 'done') {
      title = p.upToDate ? `${p.ref} is already up to date` : `Downloaded ${p.ref}`;
      total = t.total ? `${bytes(t.total, 2)} · ${took}` : took;
    } else {
      title = `Pulling ${p.ref}`;
      total = t.total ? `${bytes(t.have, 2)} of ${bytes(t.total, 2)}` : '';
    }
  }

  return (
    <Dialog
      title="Pull image"
      label="Pull image"
      onClose={close}
      closeButton
      meta={
        <span class="host-dot">
          <span class="dot" style="width: 6px; height: 6px; background: var(--green)" />
          on {hostLabel(props.host)}
        </span>
      }
      onSubmit={() => (!p || p.state === 'error' || p.state === 'cancelled' ? begin() : p.state === 'done' ? props.onClose() : undefined)}
      footer={
        <>
          <span class="note">{running ? 'Keeps going if you close this.' : p?.state === 'done' ? 'Ready to run.' : ''}</span>
          <Button variant="cancel" onClick={close}>
            {running ? 'Run in background' : 'Cancel'}
          </Button>
          {running ? (
            <Button variant="primary" disabled>
              Pulling…
            </Button>
          ) : p?.state === 'done' ? (
            <Button variant="primary" type="submit">
              Done
            </Button>
          ) : (
            <Button variant="primary" type="submit">
              Pull
            </Button>
          )}
        </>
      }
    >
      <div style="display: flex; flex-wrap: wrap; gap: 10px">
        <Field label="Image" style="flex: 3 1 240px">
          {(id) => <TextInput id={id} mono value={ref} onValue={setRef} placeholder="jellyfin/jellyfin:10.10" disabled={!!p && p.state !== 'error' && p.state !== 'cancelled'} spellcheck={false} autocapitalize="off" autocomplete="off" />}
        </Field>
        <Field label="Platform" style="flex: 1 1 140px">
          {(id) => (
            <Select
              id={id}
              value={platform}
              onValue={setPlatform}
              disabled={!!p && p.state !== 'error' && p.state !== 'cancelled'}
              options={[{ value: '', label: native ? `Auto (${native})` : 'Auto' }, ...PLATFORMS.filter((x) => x !== native).map((x) => ({ value: x, label: x }))]}
            />
          )}
        </Field>
      </div>
      <span class="muted" style="font-size: 11px">
        Docker Hub by default. Use a full name like ghcr.io/owner/image:tag for other registries.
      </span>
      <ErrorAlert>{err || (p?.state === 'error' ? p.message : '')}</ErrorAlert>
      {p && p.state !== 'error' && (p.layers.length || p.state === 'running') ? (
        <div class="pullbox">
          <span class="h">
            <b>{title}</b>
            <span>{total}</span>
          </span>
          {p.layers.map((l) => {
            const pct = l.done ? 100 : l.total ? Math.round((l.current / l.total) * 100) : l.status === 'Extracting' || l.status === 'Verifying Checksum' || l.status === 'Download complete' ? 100 : 0;
            const green = l.done;
            const word = l.done ? l.status : l.status === 'Downloading' && l.total ? `${bytes(l.current)} / ${bytes(l.total)}` : l.status === 'Pulling fs layer' ? 'Waiting' : l.status;
            return (
              <div class="pl" key={l.id}>
                <span>{l.id}</span>
                <span class="track">
                  <span style={`width: ${pct}%; background: var(--${green ? 'green' : 'blue'})`} />
                </span>
                <span style={green ? 'color: var(--green)' : undefined}>{word}</span>
              </div>
            );
          })}
          {!p.layers.length ? <span class="muted" style="font-size: 12px">{p.message ?? 'Contacting the registry…'}</span> : null}
        </div>
      ) : null}
    </Dialog>
  );
}

/** Keeps showing a pull's progress in a toast after its dialog closed. */
export function background(pull: Signal<Pull>) {
  const t = toast({ kind: 'info', title: `Pulling ${pull.value.ref}`, body: 'Starting…', progress: 0, glyph: '↓' });
  const stop = watch(pull, (p) => {
    const tot = pullTotals(p);
    if (p.state === 'running') {
      t.update({ body: tot.total ? `${bytes(tot.have, 2)} of ${bytes(tot.total, 2)}` : 'Starting…', progress: tot.total ? tot.have / tot.total : 0 });
      return false;
    }
    if (p.state === 'done') t.update({ kind: 'ok', glyph: undefined, title: p.upToDate ? `${p.ref} is up to date` : `Pulled ${p.ref}`, body: tot.total ? bytes(tot.total, 2) : undefined, progress: undefined });
    else if (p.state === 'error') t.update({ kind: 'err', glyph: undefined, title: `Couldn't pull ${p.ref}`, body: p.message, progress: undefined });
    else t.dismiss();
    return true;
  });
  return stop;
}

function watch<T>(s: Signal<T>, fn: (v: T) => boolean) {
  let off = () => {};
  off = s.subscribe((v) => {
    if (fn(v)) queueMicrotask(() => off());
  });
  return off;
}

