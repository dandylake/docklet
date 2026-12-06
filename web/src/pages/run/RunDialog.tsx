// The Run dialog (board 04): paste a docker run command or a Compose file, see what
// will happen, run it. Running is a background job in the panel; this dialog is a
// view of it. Closing it mid-run leaves a progress notification, and "View output"
// on the finished notification opens the dialog again on that job.
import { useEffect, useRef, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { containerHref, hostLabel, hosts, withHost } from '../../lib/hosts';
import { cancelJob, holdNotice, type Job, jobs } from '../../lib/jobs';
import { editorHref } from '../../lib/files';
import { useTick } from '../../lib/hooks';
import { type Deploy, type Line, type Mode, type Preview, type PreviewRequest, lineView, previewRun, startRun, took, useJobOutput, yamlParts } from '../../lib/run';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { Segmented } from '../../components/Segmented';
import { Checkbox, ErrorAlert } from '../../components/form';
import { CheckIcon, CloseIcon } from '../../components/icons';

export interface RunDialogProps {
  host: string;
  onClose: () => void;
  /** Start on this tab, with this command (Run… on an image row). */
  tab?: Mode;
  command?: string;
  /** Show a job that already started (View output on a notification). */
  jobId?: string;
}

/** Opens the Run dialog over the page. */
export function openRun(p: Omit<RunDialogProps, 'onClose'>) {
  return openDialog((close) => <RunDialog {...p} onClose={close} />);
}

const VERB: Record<Deploy['mode'], string> = { run: 'run', compose: 'deploy', redeploy: 'redeploy' };

export function RunDialog(props: RunDialogProps) {
  const { host } = props;
  const [tab, setTab] = useState<Mode>(props.tab ?? 'run');
  const [command, setCommand] = useState(props.command ?? '');
  const [project, setProject] = useState('');
  const [yaml, setYaml] = useState('');
  const [pull, setPull] = useState(true);
  const [jobId, setJobId] = useState(props.jobId);
  const [started, setStarted] = useState<Job | null>(null);
  // A failed deploy from this dialog may leave its file behind; the next try replaces it.
  const [after, setAfter] = useState<{ id: string; project: string } | null>(null);
  const [starting, setStarting] = useState(false);
  const [startErr, setStartErr] = useState('');

  const name = project.trim();
  const replacing = tab === 'compose' && after?.project === name;
  const req: PreviewRequest = tab === 'run' ? { mode: 'run', command } : { mode: 'compose', project: name, yaml, pull, ...(replacing ? { replace: true } : {}) };
  const key = JSON.stringify(req);
  const empty = tab === 'run' ? !command.trim() : !name && !yaml.trim();
  const editing = !jobId;

  // What will happen: asked 400 ms after typing stops; an answer for older text is ignored.
  const [pv, setPv] = useState<{ key: string; preview?: Preview; err?: string } | null>(null);
  useEffect(() => {
    if (!editing || empty) return;
    const ac = new AbortController();
    const t = setTimeout(() => {
      previewRun(host, req, ac.signal).then(
        (preview) => setPv({ key, preview }),
        (e: ApiError) => e.name !== 'AbortError' && setPv({ key, err: e.message }),
      );
    }, 400);
    return () => {
      clearTimeout(t);
      ac.abort();
    };
  }, [key, editing, host]);
  const current = pv?.key === key ? pv : null;
  const preview = current?.preview;
  const ready = !!preview?.ready && !starting;

  // While the dialog shows the job, its notification waits; closing lets it go.
  useEffect(() => (jobId ? holdNotice(jobId) : undefined), [jobId]);
  const job = jobId ? (jobs.value[jobId] ?? (started?.id === jobId ? started : undefined)) : undefined;
  const deploy = job?.result as Deploy | undefined;
  const mode: Deploy['mode'] = deploy?.mode ?? tab;
  const lines = useJobOutput(jobId);

  const start = async () => {
    setStarting(true);
    setStartErr('');
    try {
      const j = await startRun(host, { ...req, ...(replacing ? { after: after!.id } : {}) });
      setStarted(j);
      setJobId(j.id);
    } catch (e) {
      setStartErr((e as ApiError).message);
    } finally {
      setStarting(false);
    }
  };
  // Back to edit keeps what was typed. A failed deploy's file may be replaced.
  const backToEdit = () => {
    if (deploy?.mode === 'compose' && deploy.name && jobId) setAfter({ id: jobId, project: deploy.name });
    setJobId(undefined);
    setStarted(null);
  };
  const runAnother = () => {
    setCommand('');
    setProject('');
    setYaml('');
    setAfter(null);
    setJobId(undefined);
    setStarted(null);
  };
  // Back to edit needs something to go back to: not for a job opened from a notification.
  const canEdit = !!(command || yaml || project);

  const hostName = hostLabel(host);
  const meta = (
    <>
      {editing ? <Segmented label="What to run" value={tab} onChange={(v) => setTab(v)} options={[{ value: 'run', label: 'docker run' }, { value: 'compose', label: 'compose.yaml' }]} /> : null}
      <span class="host-dot">
        <span class="dot" style="width: 6px; height: 6px; background: var(--green)" />
        on {hostName}
      </span>
    </>
  );
  const runLabel = tab === 'run' ? 'Run container' : 'Deploy project';

  if (editing) {
    return (
      <Dialog
        title="Run"
        label="Run"
        meta={meta}
        onClose={props.onClose}
        closeButton
        busy={starting}
        size="xl"
        class="rundlg"
        bodyClass="runcols"
        footer={
          <>
            <span class="note">{tab === 'run' ? `Equivalent to running the command on ${hostName}.` : 'Runs docker compose up -d. Edit the file later in Files and redeploy.'}</span>
            <Button variant="cancel" onClick={props.onClose} disabled={starting}>
              Cancel
            </Button>
            <Button variant="primary" onClick={start} busy={starting} disabled={!ready}>
              {runLabel}
            </Button>
          </>
        }
      >
        <div class="runleft">
          {tab === 'run' ? (
            <>
              <label class="runfield">
                <span>Paste a docker run command</span>
                <textarea
                  class="runcmd"
                  aria-label="docker run command"
                  rows={7}
                  value={command}
                  onInput={(e) => setCommand((e.target as HTMLTextAreaElement).value)}
                  placeholder={'docker run -d --name web \\\n  -p 8080:80 \\\n  nginx:alpine'}
                  spellcheck={false}
                  autocapitalize="off"
                  autocomplete="off"
                />
              </label>
              <span class="runhint">Runs exactly as typed with the Docker CLI on this host. Multi-line commands with \ are fine.</span>
            </>
          ) : (
            <>
              <div class="runproject">
                <label class="runfield" style="flex: 1 1 160px">
                  <span>Project name</span>
                  <input class="input mono" aria-label="Project name" value={project} onInput={(e) => setProject((e.target as HTMLInputElement).value)} placeholder="media" spellcheck={false} autocapitalize="off" autocomplete="off" />
                </label>
                <div class="runfield" style="flex: 2 1 240px">
                  <span>Saved to</span>
                  {/* A long path keeps its end; the marks keep its slashes in place under rtl. */}
                  <span class="runpath" title={preview?.file}>
                    {'‎' + (preview?.file ?? (name ? `stacks folder/${name}/compose.yaml` : '—')) + '‎'}
                  </span>
                </div>
              </div>
              <YamlEditor value={yaml} onValue={setYaml} />
              <Checkbox small checked={pull} onChange={setPull}>
                Pull newer images before starting
              </Checkbox>
            </>
          )}
          <ErrorAlert>{startErr}</ErrorAlert>
        </div>
        <WhatWillHappen host={host} tab={tab} empty={empty} pending={!current} preview={preview} err={current?.err} onOpen={props.onClose} />
      </Dialog>
    );
  }

  // Running or finished: the job's state and output.
  const state = job?.state ?? 'running';
  const running = state === 'running';
  const cancelling = running && job?.step === 'Cancelling…';
  const local = hosts.value?.find((h) => h.id === host)?.local ?? host === 'local';
  const port = deploy?.openPort;
  const label = deploy?.name || deploy?.image || '';
  return (
    <Dialog
      title={mode === 'redeploy' ? 'Redeploy' : 'Run'}
      label={mode === 'redeploy' ? 'Redeploy' : 'Run'}
      meta={meta}
      onClose={props.onClose}
      closeButton
      size="xl"
      class="rundlg"
      bodyClass="runbody"
      footer={
        running ? (
          <>
            <span class="note">Keeps going if you close this.</span>
            <Button onClick={() => jobId && cancelJob(jobId)} disabled={cancelling || !job?.cancellable}>
              {cancelling ? 'Cancelling…' : `Cancel ${VERB[mode]}`}
            </Button>
            <Button variant="cancel" onClick={props.onClose}>
              Run in background
            </Button>
            <Button variant="primary" busy disabled>
              {mode === 'run' ? 'Run container' : mode === 'compose' ? 'Deploy project' : 'Redeploy'}
            </Button>
          </>
        ) : state === 'done' ? (
          <>
            <Button variant="cancel" class="runanother" onClick={runAnother}>
              Run another
            </Button>
            <span class="note" />
            {mode === 'run' ? (
              <a class="btn" href={containerHref(deploy?.containerId || deploy?.name || '', undefined, host)} onClick={props.onClose}>
                Open container
              </a>
            ) : (
              <a class="btn" href={withHost(`/containers?project=${encodeURIComponent(deploy?.name ?? '')}`, host)} onClick={props.onClose}>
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
            <span class="note" />
            <Button variant="cancel" onClick={props.onClose}>
              Close
            </Button>
            {canEdit ? (
              <Button variant="primary" onClick={backToEdit}>
                Back to edit
              </Button>
            ) : null}
          </>
        )
      }
    >
      <Outcome job={job} mode={mode} label={label} />
      <OutputLog lines={lines} mode={mode} />
    </Dialog>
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
        <b>Cancelled the {VERB[mode]}{mode === 'run' ? '' : '. Some containers may have started.'}</b>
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

const ICON = { ok: '✓', warn: '!', error: '✕', info: '·' } as const;

function WhatWillHappen(p: { host: string; tab: Mode; empty: boolean; pending: boolean; preview?: Preview; err?: string; onOpen: () => void }) {
  let body;
  if (p.empty) {
    body = <p class="pvempty">{p.tab === 'run' ? 'Paste a command to see what it will do.' : 'Name the project and paste its compose.yaml to see what it will do.'}</p>;
  } else if (p.err) {
    body = <ErrorAlert>{p.err}</ErrorAlert>;
  } else if (!p.preview) {
    body = (
      <p class="pvempty">
        <span class="spinner" aria-hidden="true" /> Checking…
      </p>
    );
  } else if (p.preview.error) {
    body = (
      <div class="pvchecks first">
        <div class="pvcheck error">
          <i aria-hidden="true">{ICON.error}</i>
          <span>{p.preview.error}</span>
        </div>
      </div>
    );
  } else {
    body = (
      <>
        {p.preview.rows.map((r, i) => (
          <div class="pvrow" key={r.label + i}>
            <span>{r.label}</span>
            <span>{r.value}</span>
          </div>
        ))}
        {p.preview.checks.length ? (
          <div class={p.preview.rows.length ? 'pvchecks' : 'pvchecks first'}>
            {p.preview.checks.map((c, i) => (
              <div class={'pvcheck ' + c.level} key={i}>
                <i aria-hidden="true">{ICON[c.level]}</i>
                <span>
                  {c.text}
                  {c.open ? (
                    <>
                      {' '}
                      <a href={editorHref(c.open.t, c.open.path, p.host)} onClick={p.onOpen}>
                        Open it
                      </a>
                    </>
                  ) : null}
                </span>
              </div>
            ))}
          </div>
        ) : null}
      </>
    );
  }
  return (
    <section class="runright" aria-label="What will happen" aria-busy={p.pending && !p.empty}>
      <h3>What will happen</h3>
      {body}
    </section>
  );
}

/**
 * The compose.yaml box: a plain textarea over the same text drawn with the board's
 * key colouring, with line numbers. The box scrolls; the textarea grows with the text.
 */
function YamlEditor({ value, onValue }: { value: string; onValue: (v: string) => void }) {
  const lines = value.split('\n');
  const count = Math.max(lines.length, 12);
  return (
    <div class="yamled">
      <div class="gutter" aria-hidden="true">
        {Array.from({ length: count }, (_, i) => i + 1).join('\n')}
      </div>
      <div class="code">
        <pre aria-hidden="true">
          {lines.map((l, i) => {
            const y = yamlParts(l);
            return (
              <div key={i}>
                <span class="i">{y.indent}</span>
                <span class="k">{y.key}</span>
                <span class="r">{y.rest}</span>
                {l === '' ? ' ' : null}
              </div>
            );
          })}
        </pre>
        <textarea
          aria-label="compose.yaml"
          value={value}
          wrap="off"
          spellcheck={false}
          autocapitalize="off"
          autocomplete="off"
          placeholder={'services:\n  web:\n    image: nginx:alpine\n    ports:\n      - "8080:80"'}
          onInput={(e) => onValue((e.target as HTMLTextAreaElement).value)}
        />
      </div>
    </div>
  );
}
