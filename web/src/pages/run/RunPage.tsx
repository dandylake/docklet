// The Run page (board 04): paste a docker run command or a Compose file, see what
// will happen, run it. Running is a background job in the panel and the page is a
// view of it: leaving mid-run leaves a progress notification, and "View output" on
// the finished notification opens the page again on that job.
import { useEffect, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { currentHost, hostLabel } from '../../lib/hosts';
import type { Job } from '../../lib/jobs';
import { editorHref } from '../../lib/files';
import { navigate, query, setQuery } from '../../lib/router';
import { type Deploy, type Mode, type Preview, type PreviewRequest, previewRun, startRun } from '../../lib/run';
import { Button } from '../../components/Button';
import { Segmented } from '../../components/Segmented';
import { Tabs } from '../../components/Tabs';
import { Checkbox, ErrorAlert } from '../../components/form';
import { NotFound } from '../NotFound';
import { fillIns, loadTemplates, templates } from '../../lib/templates';
import { clearDraft, draft, pickTemplate, setDraft } from './draft';
import { TemplatePicker, TemplateValues } from './TemplateFields';
import { openSaveTemplate, Templates } from './Templates';
import { JobView } from './JobView';
import { YamlEditor } from './YamlEditor';
import { MobileRun } from './MobileRun';
import { narrow } from '../../lib/viewport';

const SECTIONS = ['run', 'templates'];

export function RunPage({ section = 'run' }: { section?: string }) {
  const host = currentHost.value;
  const q = query.value;
  // Links from elsewhere fill the form once: Run… on an image row (?command=).
  const command = q.get('command');
  useEffect(() => {
    if (command == null) return;
    setDraft({ mode: 'run', command });
    setQuery({ command: null });
  }, [command]);
  // Use on the Templates tab (?template=).
  const template = q.get('template');
  const [tplErr, setTplErr] = useState('');
  useEffect(() => {
    if (template == null) return;
    setQuery({ template: null });
    pickTemplate(template).then(setTplErr);
  }, [template]);
  if (!SECTIONS.includes(section)) return <NotFound />;
  if (narrow.value) return <MobileRun section={section} host={host} jobId={q.get('job') ?? undefined} loadErr={tplErr} />;
  const count = templates.value?.length;
  return (
    <div class="runpage">
      <section class="panel runhead" aria-label="Run">
        <h1>Run</h1>
        <Tabs
          label="Section"
          current={section}
          items={[
            { key: 'run', label: 'Run', href: '/run' },
            {
              key: 'templates',
              label: (
                <>
                  Templates{count !== undefined ? <span class="tabcount">{count}</span> : null}
                </>
              ),
              href: '/run/templates',
            },
          ]}
        />
        <span class="host-dot">
          <span class="dot" style="width: 6px; height: 6px; background: var(--green)" />
          on {hostLabel(host)}
        </span>
      </section>
      {section === 'run' ? <RunView key={host} host={host} jobId={q.get('job') ?? undefined} loadErr={tplErr} /> : <Templates />}
    </div>
  );
}

/**
 * The Run form's state, for both layouts: the draft and its fill-ins, the preview
 * asked 400 ms after typing stops, starting the job, and the job shown.
 */
export function useRunForm(props: { host: string; jobId?: string }) {
  const { host } = props;
  const d = draft.value;
  const [started, setStarted] = useState<Job | null>(null);
  // A failed deploy from this page may leave its file behind; the next try replaces it.
  const [after, setAfter] = useState<{ id: string; project: string } | null>(null);
  const [starting, setStarting] = useState(false);
  const [startErr, setStartErr] = useState('');
  const [tplErr, setTplErr] = useState('');
  useEffect(() => {
    if (templates.peek() === undefined) loadTemplates();
  }, []);
  // The file's fill-ins, with the labels and secret marks its template keeps.
  const tpl = templates.value?.find((t) => t.id === d.template);
  const vars = d.mode === 'compose' ? fillIns(d.yaml).map((v) => ({ ...v, ...tpl?.vars.find((t) => t.name === v.name), default: v.default, hasDefault: v.hasDefault })) : [];
  const values = Object.fromEntries(vars.filter((v) => d.values[v.name]).map((v) => [v.name, d.values[v.name]]));
  // The job shown: one this page started, or one from a notification (?job=).
  const [jobId, setJobId] = useState(props.jobId);
  const [fromLink] = useState(!!props.jobId);
  useEffect(() => setJobId(props.jobId), [props.jobId]);
  const show = (id: string | undefined) => {
    setJobId(id);
    setQuery({ job: id });
  };

  const name = d.project.trim();
  const replacing = d.mode === 'compose' && after?.project === name;
  const req: PreviewRequest =
    d.mode === 'run'
      ? { mode: 'run', command: d.command }
      : {
          mode: 'compose',
          project: name,
          yaml: d.yaml,
          pull: d.pull,
          ...(replacing ? { replace: true } : {}),
          ...(vars.length ? { values } : {}),
          ...(d.template ? { template: d.template } : {}),
        };
  const key = JSON.stringify(req);
  const empty = d.mode === 'run' ? !d.command.trim() : !name && !d.yaml.trim();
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

  const start = async () => {
    setStarting(true);
    setStartErr('');
    try {
      const j = await startRun(host, { ...req, ...(replacing ? { after: after!.id } : {}) });
      setStarted(j);
      show(j.id);
    } catch (e) {
      setStartErr((e as ApiError).message);
    } finally {
      setStarting(false);
    }
  };
  // Back to edit keeps what was typed. A failed deploy's file may be replaced.
  const backToEdit = (deploy?: Deploy) => {
    if (deploy?.mode === 'compose' && deploy.name && jobId) setAfter({ id: jobId, project: deploy.name });
    setStarted(null);
    show(undefined);
  };
  const runAnother = () => {
    clearDraft();
    setAfter(null);
    setStarted(null);
    show(undefined);
  };

  return { d, name, tpl, vars, values, req, empty, current, preview, ready, starting, startErr, tplErr, setTplErr, start, backToEdit, runAnother, jobId, started, fromLink };
}

/** The Run section: the form, or the job it started. */
export function RunView(props: { host: string; jobId?: string; loadErr?: string }) {
  const { host } = props;
  const { d, name, tpl, vars, empty, current, preview, ready, starting, startErr, tplErr, setTplErr, start, backToEdit, runAnother, jobId, started, fromLink } = useRunForm(props);
  if (jobId) {
    // Back to edit needs something to go back to: not for a job opened from a notification.
    const canEdit = !fromLink && !!(d.command || d.yaml || d.project);
    return <JobView host={host} jobId={jobId} started={started} canEdit={canEdit} onBack={backToEdit} onAnother={runAnother} />;
  }

  const hostName = hostLabel(host);
  const compose = d.mode === 'compose';
  return (
    <>
      <div class="runcols">
        <section class="panel runleft" aria-label="Input">
          <div class="runmodes">
            <Segmented<Mode>
              label="What to run"
              value={d.mode}
              onChange={(mode) => setDraft({ mode })}
              options={[
                { value: 'compose', label: 'Compose project' },
                { value: 'run', label: 'docker run' },
              ]}
            />
            <span class="runhint">{compose ? 'Start from a template or paste your own compose.yaml.' : 'Paste a command from a README. Multi-line with \\ is fine.'}</span>
            {compose ? (
              <Button disabled={!d.yaml.trim()} title={d.yaml.trim() ? undefined : 'Write or paste a compose.yaml first'} onClick={() => openSaveTemplate(d.yaml, { name: tpl?.name ?? d.project })}>
                Save as template…
              </Button>
            ) : null}
          </div>
          {compose ? (
            <>
              <div class="runproject">
                <TemplatePicker list={templates.value} value={d.template} onPick={(id) => pickTemplate(id).then(setTplErr)} />
                <label class="runfield" style="flex: 1 1 160px">
                  <span>Project name</span>
                  <input class="input mono" aria-label="Project name" value={d.project} onInput={(e) => setDraft({ project: (e.target as HTMLInputElement).value })} placeholder="media" spellcheck={false} autocapitalize="off" autocomplete="off" />
                </label>
                <div class="runfield" style="flex: 1 1 220px">
                  <span>Saved to</span>
                  {/* A long path keeps its end; the marks keep its slashes in place under rtl. */}
                  <span class="runpath" title={preview?.file}>
                    {'‎' + (preview?.file ?? (name ? `stacks folder/${name}/compose.yaml` : '—')) + '‎'}
                  </span>
                </div>
              </div>
              <ErrorAlert>{tplErr || props.loadErr}</ErrorAlert>
              {vars.length ? <TemplateValues vars={vars} values={d.values} onValue={(n, v) => setDraft({ values: { ...draft.value.values, [n]: v } })} /> : null}
              <YamlEditor value={d.yaml} onValue={(yaml) => setDraft({ yaml })} />
              <Checkbox small checked={d.pull} onChange={(pull) => setDraft({ pull })}>
                Pull newer images before starting
              </Checkbox>
            </>
          ) : (
            <label class="runfield">
              <span>Paste a docker run command</span>
              <textarea
                class="runcmd"
                aria-label="docker run command"
                rows={8}
                value={d.command}
                onInput={(e) => setDraft({ command: (e.target as HTMLTextAreaElement).value })}
                placeholder={'docker run -d --name web \\\n  -p 8080:80 \\\n  nginx:alpine'}
                spellcheck={false}
                autocapitalize="off"
                autocomplete="off"
              />
            </label>
          )}
          <ErrorAlert>{startErr}</ErrorAlert>
        </section>
        <WhatWillHappen host={host} mode={d.mode} empty={empty} pending={!current} preview={preview} err={current?.err} />
      </div>
      <div class="runfoot">
        <span class="note">{compose ? `Runs docker compose up -d.${vars.length ? ' The file is saved with your values filled in;' : ''} Edit it later in Files and redeploy.` : `Same as running the command on ${hostName}. Progress keeps going if you leave this page.`}</span>
        <Button
          variant="cancel"
          onClick={() => {
            clearDraft();
            if (history.length > 1) history.back();
            else navigate('/');
          }}
          disabled={starting}
        >
          Cancel
        </Button>
        <Button variant="primary" onClick={start} busy={starting} disabled={!ready}>
          {compose ? 'Deploy project' : 'Run container'}
        </Button>
      </div>
    </>
  );
}

const ICON = { ok: '✓', warn: '!', error: '✕', info: '·' } as const;

function WhatWillHappen(p: { host: string; mode: Mode; empty: boolean; pending: boolean; preview?: Preview; err?: string }) {
  let body;
  if (p.empty) {
    body = <p class="pvempty">{p.mode === 'run' ? 'Paste a command to see what it will do.' : 'Name the project and paste its compose.yaml to see what it will do.'}</p>;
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
                      <a href={editorHref(c.open.t, c.open.path, p.host)}>Open it</a>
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
    <aside class="panel runright" aria-label="What will happen" aria-busy={p.pending && !p.empty}>
      <h2>What will happen</h2>
      {body}
    </aside>
  );
}
