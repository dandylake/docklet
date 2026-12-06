// A run or deploy that started: its state, its output, and where to go next.
// It's a view of the job in the panel; leaving the page leaves the job running.
import { useEffect, useRef } from 'preact/hooks';
import { containerHref, hosts, withHost } from '../../lib/hosts';
import { cancelJob, holdNotice, type Job, jobs } from '../../lib/jobs';
import { useTick } from '../../lib/hooks';
import { type Deploy, type Line, lineView, took, useJobOutput } from '../../lib/run';
import { Button } from '../../components/Button';
import { CheckIcon, CloseIcon } from '../../components/icons';

const VERB: Record<Deploy['mode'], string> = { run: 'run', compose: 'deploy', redeploy: 'redeploy' };

export function JobView(p: {
  host: string;
  jobId: string;
  /** The job as the start call returned it, until the live list has it. */
  started?: Job | null;
  /** Back to edit is offered when there's something to go back to. */
  canEdit: boolean;
  onBack: (deploy?: Deploy) => void;
  onAnother: () => void;
}) {
  const { host, jobId } = p;
  // While the page shows the job, its notification waits; leaving lets it go.
  useEffect(() => holdNotice(jobId), [jobId]);
  const job = jobs.value[jobId] ?? (p.started?.id === jobId ? p.started : undefined);
  const deploy = job?.result as Deploy | undefined;
  const mode: Deploy['mode'] = deploy?.mode ?? 'run';
  const lines = useJobOutput(jobId);
  const state = job?.state ?? 'running';
  const running = state === 'running';
  const cancelling = running && job?.step === 'Cancelling…';
  const local = hosts.value?.find((h) => h.id === host)?.local ?? host === 'local';
  const port = deploy?.openPort;
  const label = deploy?.name || deploy?.image || '';

  return (
    <section class="panel runresult" aria-label="Result">
      <Outcome job={job} mode={mode} label={label} />
      <OutputLog lines={lines} mode={mode} />
      <div class="runnext">
        {running ? (
          <>
            <span class="note">Keeps going if you leave this page.</span>
            <Button onClick={() => cancelJob(jobId)} disabled={cancelling || !job?.cancellable}>
              {cancelling ? 'Cancelling…' : `Cancel ${VERB[mode]}`}
            </Button>
          </>
        ) : state === 'done' ? (
          <>
            <Button variant="cancel" class="runanother" onClick={p.onAnother}>
              Run another
            </Button>
            <span class="note" />
            {mode === 'run' ? (
              <a class="btn" href={containerHref(deploy?.containerId || deploy?.name || '', undefined, host)}>
                Open container
              </a>
            ) : (
              <a class="btn" href={withHost(`/containers?project=${encodeURIComponent(deploy?.name ?? '')}`, host)}>
                Open project
              </a>
            )}
            {port && local ? (
              <a class="btn" href={`http://${location.hostname}:${port}`} target="_blank" rel="noopener">
                Open http://{location.hostname}:{port}
              </a>
            ) : null}
          </>
        ) : (
          <>
            <Button variant="cancel" class="runanother" onClick={p.onAnother}>
              Run another
            </Button>
            <span class="note" />
            {p.canEdit ? (
              <Button variant="primary" onClick={() => p.onBack(deploy)}>
                Back to edit
              </Button>
            ) : null}
          </>
        )}
      </div>
    </section>
  );
}

/** The line above the output: running, up, failed or cancelled, and for how long. */
function Outcome({ job, mode, label }: { job?: Job; mode: Deploy['mode']; label: string }) {
  useTick(1000);
  const state = job?.state ?? 'running';
  const time = job ? took((job.finished ?? Date.now()) - job.started) : '';
  if (state === 'running') {
    return (
      <div class="runstatus run">
        <span class="spinner" aria-hidden="true" />
        <b>{job?.title ? `${job.title}…` : 'Starting…'}</b>
        <span class="t">{time}</span>
      </div>
    );
  }
  if (state === 'done') {
    return (
      <div class="runstatus ok" role="status">
        <CheckIcon />
        <b>{job?.message}</b>
        <span class="t">finished in {time}</span>
      </div>
    );
  }
  const what = label ? `${VERB[mode]} ${label}` : VERB[mode];
  if (state === 'cancelled') {
    return (
      <div class="runstatus warn" role="status">
        <b>
          Cancelled the {VERB[mode]}
          {mode === 'run' ? '' : '. Some containers may have started.'}
        </b>
        <span class="t">after {time}</span>
      </div>
    );
  }
  return (
    <div class="runstatus err" role="alert">
      <CloseIcon />
      <span class="msg">
        <b>Couldn't {what}</b>
        <span>{job?.error}</span>
      </span>
      <span class="t">after {time}</span>
    </div>
  );
}

function OutputLog({ lines, mode }: { lines: Line[]; mode: Deploy['mode'] }) {
  const ref = useRef<HTMLDivElement>(null);
  // Stays at the bottom while it runs, unless scrolled up to read.
  const stuck = useRef(true);
  useEffect(() => {
    const el = ref.current;
    if (el && stuck.current) el.scrollTop = el.scrollHeight;
  }, [lines.length]);
  const first = lines[0]?.n ?? 0;
  return (
    <div
      ref={ref}
      class="runlog"
      role="log"
      aria-label="Output"
      tabIndex={0}
      onScroll={(e) => {
        const el = e.currentTarget;
        stuck.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
      }}
    >
      {first > 0 ? <div class="muted">… {first} earlier lines not kept</div> : null}
      {lines.map((l) => {
        const v = lineView(l, mode);
        return (
          <div key={l.n} class={v.tone}>
            {v.text || ' '}
          </div>
        );
      })}
      {!lines.length ? <div class="muted">Waiting for output…</div> : null}
    </div>
  );
}
