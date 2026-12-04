// "Pull image" from the Images board: name, platform, live per-layer progress.
// The pull runs as a background job in the panel; closing the dialog hands its
// progress to a notification, and closing the tab doesn't stop it.
import { useEffect, useState } from 'preact/hooks';
import { type ApiError, dockerPath, get } from '../../lib/api';
import { hostLabel } from '../../lib/hosts';
import { bytes, duration } from '../../lib/format';
import { type PullState, pullTotals, startPull } from '../../lib/images';
import { cancelJob, holdNotice, type Job, jobs } from '../../lib/jobs';
import { Dialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert, Field, Select, TextInput } from '../../components/form';

const PLATFORMS = ['linux/amd64', 'linux/arm64', 'linux/arm/v7'];

export function PullDialog(props: { host: string; onClose: () => void; initial?: string }) {
  const [ref, setRef] = useState(props.initial ?? '');
  const [platform, setPlatform] = useState('');
  const [native, setNative] = useState('');
  const [started, setStarted] = useState<Job | null>(null);
  const [starting, setStarting] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    get<{ Os?: string; Arch?: string }>(dockerPath(props.host, 'version'))
      .then((v) => v.Os && v.Arch && setNative(`${v.Os}/${v.Arch}`))
      .catch(() => {});
  }, []);

  // While the dialog shows the pull, its notification waits; closing lets it go.
  useEffect(() => (started ? holdNotice(started.id) : undefined), [started?.id]);

  const job = started ? (jobs.value[started.id] ?? started) : null;
  const st = job?.result as PullState | undefined;
  const running = starting || job?.state === 'running';
  const failed = job?.state === 'failed';
  const done = job?.state === 'done';
  const cancelled = job?.state === 'cancelled';
  const cancelling = running && job?.step === 'Cancelling…';
  const editable = !running && !done;

  const begin = async () => {
    const r = ref.trim();
    if (!r) return setErr('Enter an image name, like nginx:1.27 or ghcr.io/owner/image:tag.');
    if (/\s/.test(r)) return setErr("Image names can't contain spaces.");
    setErr('');
    setStarting(true);
    try {
      setStarted(await startPull(props.host, [r], platform));
    } catch (e) {
      setErr((e as ApiError).message);
    } finally {
      setStarting(false);
    }
  };

  const name = st?.refs?.[0] ?? ref.trim();
  const layers = st?.layers ?? [];
  let title = '';
  let total = '';
  if (job) {
    const t = pullTotals(layers);
    const took = duration((job.finished ?? Date.now()) - job.started);
    if (done) {
      title = st?.upToDate ? `${name} is already up to date` : `Downloaded ${name}`;
      total = t.total ? `${bytes(t.total, 2)} · ${took}` : took;
    } else if (cancelled) {
      title = `Cancelled pulling ${name}`;
    } else if (cancelling) {
      title = `Cancelling the pull of ${name}…`;
    } else {
      title = `Pulling ${name}`;
      total = t.total ? `${bytes(t.have, 2)} of ${bytes(t.total, 2)}` : '';
    }
  }

  return (
    <Dialog
      title="Pull image"
      label="Pull image"
      onClose={props.onClose}
      closeButton
      meta={
        <span class="host-dot">
          <span class="dot" style="width: 6px; height: 6px; background: var(--green)" />
          on {hostLabel(props.host)}
        </span>
      }
      onSubmit={() => (done ? props.onClose() : running ? undefined : begin())}
      footer={
        <>
          <span class="note">{running ? 'Keeps going if you close this.' : done ? 'Ready to run.' : ''}</span>
          {running && started ? (
            <Button onClick={() => cancelJob(started.id)} disabled={cancelling}>
              {cancelling ? 'Cancelling…' : 'Cancel pull'}
            </Button>
          ) : null}
          <Button variant="cancel" onClick={props.onClose}>
            {running ? 'Run in background' : 'Cancel'}
          </Button>
          {running ? (
            <Button variant="primary" disabled>
              Pulling…
            </Button>
          ) : done ? (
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
          {(id) => <TextInput id={id} mono value={ref} onValue={setRef} placeholder="jellyfin/jellyfin:10.10" disabled={!editable} spellcheck={false} autocapitalize="off" autocomplete="off" />}
        </Field>
        <Field label="Platform" style="flex: 1 1 140px">
          {(id) => (
            <Select
              id={id}
              value={platform}
              onValue={setPlatform}
              disabled={!editable}
              options={[{ value: '', label: native ? `Auto (${native})` : 'Auto' }, ...PLATFORMS.filter((x) => x !== native).map((x) => ({ value: x, label: x }))]}
            />
          )}
        </Field>
      </div>
      <span class="muted" style="font-size: 11px">
        Docker Hub by default. Use a full name like ghcr.io/owner/image:tag for other registries.
      </span>
      <ErrorAlert>{err || (failed ? job?.error : '')}</ErrorAlert>
      {job && !failed && (layers.length || running || st?.upToDate || cancelled) ? (
        <div class="pullbox">
          <span class="h">
            <b>{title}</b>
            <span>{total}</span>
          </span>
          {layers.map((l) => {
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
          {!layers.length && !cancelled ? <span class="muted" style="font-size: 12px">{st?.status || 'Contacting the registry…'}</span> : null}
        </div>
      ) : null}
    </Dialog>
  );
}
