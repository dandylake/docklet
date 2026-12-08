// Run on a phone (boards Mobile · Run, Template picker, Template values and
// Templates): a Run / Templates switch under the title. Run has Compose and docker
// run chips, the template row (its picker is a sheet), the project name and where
// it's saved, a field per fill-in with the preview's port check under a taken
// port, the YAML box with the key bar, what will happen, and a Deploy button
// above the tab bar. Templates are cards with their fill-ins as chips. The form's
// state, preview and job are the desktop page's (useRunForm).
import { useRef, useState } from 'preact/hooks';
import { ago, plural } from '../../lib/format';
import { editorHref } from '../../lib/files';
import { hostLabel } from '../../lib/hosts';
import type { Mode, Preview } from '../../lib/run';
import { deleteTemplate, duplicateTemplate, filled, generateSecret, loadTemplates, type Template, type TemplateVar, templates, templatesDir, templatesErr } from '../../lib/templates';
import { navigate } from '../../lib/router';
import { HostLine, MobilePage } from '../../components/MobilePage';
import { ChipRow } from '../../components/ChipRow';
import { GroupList } from '../../components/GroupList';
import { KeyBar, type Key, indentLines, typeText } from '../../components/KeyBar';
import { RowMenu } from '../../components/RowMenu';
import { Sheet } from '../../components/Sheet';
import { ConfirmDialog, openDialog } from '../../components/Dialog';
import { Checkbox, ErrorAlert } from '../../components/form';
import { LoadError } from '../../components/States';
import { notify } from '../../components/Toasts';
import { CheckIcon, CopyIcon, EyeIcon, EyeOffIcon, KeyboardDownIcon, LayersIcon, PencilIcon, PlusIcon, TrashIcon } from '../../components/icons';
import { lineTokens } from '../editor/phoneText';
import { draft, pickTemplate, setDraft } from './draft';
import { JobView } from './JobView';
import { useRunForm } from './RunPage';
import { BLANK_YAML, openSaveTemplate, templateEditHref } from './Templates';
import { YamlEditor } from './YamlEditor';

const usedLabel = (n: number) => (n === 0 ? 'never used' : n === 1 ? 'used once' : `used ${n} times`);

export function MobileRun(p: { section: string; host: string; jobId?: string; loadErr?: string }) {
  const count = templates.value?.length;
  const below = (
    <nav class="mseg" aria-label="Section">
      <a href="/run" aria-current={p.section === 'run' ? 'page' : undefined}>
        Run
      </a>
      <a href="/run/templates" aria-current={p.section === 'templates' ? 'page' : undefined}>
        Templates{count !== undefined ? <span class="n">{count}</span> : null}
      </a>
    </nav>
  );
  const sub = <HostLine host={p.host}>{''}</HostLine>;
  return (
    <MobilePage title="Run" sub={<>on {sub}</>} below={below} class="mrunpg">
      {p.section === 'run' ? <RunForm key={p.host} host={p.host} jobId={p.jobId} loadErr={p.loadErr} /> : <TemplateCards />}
    </MobilePage>
  );
}

function RunForm(props: { host: string; jobId?: string; loadErr?: string }) {
  const { host } = props;
  const f = useRunForm(props);
  const { d, name, vars, preview } = f;
  const box = useRef<HTMLDivElement>(null);
  const cmd = useRef<HTMLTextAreaElement>(null);
  const yamlArea = () => box.current?.querySelector('textarea') ?? null;

  if (f.jobId) {
    const canEdit = !f.fromLink && !!(d.command || d.yaml || d.project);
    return (
      <div class="mrunjob">
        <JobView host={host} jobId={f.jobId} started={f.started} canEdit={canEdit} onBack={f.backToEdit} onAnother={f.runAnother} />
      </div>
    );
  }

  const compose = d.mode === 'compose';
  const tpl = f.tpl;
  const checks = preview?.checks ?? [];
  const paste = async (into: 'yaml' | 'command') => {
    try {
      const text = await navigator.clipboard.readText();
      if (text) setDraft(into === 'yaml' ? { yaml: text } : { command: text });
      else notify.err('The clipboard is empty');
    } catch {
      notify.err("Can't read the clipboard here", 'Touch and hold in the box, then choose Paste.');
    }
  };
  const hide: Key = { label: 'Hide keyboard', icon: <KeyboardDownIcon size={18} />, onPress: () => (document.activeElement as HTMLElement | null)?.blur() };
  const yamlKeys: Key[] = [
    { label: 'Indent', text: '⇥', onPress: () => indentLines(yamlArea(), 1) },
    { label: 'Outdent', text: '⇤', onPress: () => indentLines(yamlArea(), -1) },
    { label: 'Dash', text: '-', onPress: () => typeText(yamlArea(), '- ') },
    { label: 'Colon', text: ':', onPress: () => typeText(yamlArea(), ': ') },
    { label: 'Quote', text: '"', onPress: () => typeText(yamlArea(), '""', 1) },
    { label: 'Hash', text: '#', onPress: () => typeText(yamlArea(), '#') },
    { label: 'Fill-in', text: '${}', onPress: () => typeText(yamlArea(), '${}', 2) },
    hide,
  ];
  const cmdKeys: Key[] = [
    { label: 'Line break', text: '\\', onPress: () => typeText(cmd.current, ' \\\n  ') },
    { label: 'Dash', text: '-', onPress: () => typeText(cmd.current, '-') },
    { label: 'Equals', text: '=', onPress: () => typeText(cmd.current, '=') },
    { label: 'Colon', text: ':', onPress: () => typeText(cmd.current, ':') },
    { label: 'Slash', text: '/', onPress: () => typeText(cmd.current, '/') },
    { label: 'Quote', text: '"', onPress: () => typeText(cmd.current, '""', 1) },
    hide,
  ];
  const showFilled = () => {
    const secret = new Set(vars.filter((v) => v.secret).map((v) => v.name));
    const text = filled(d.yaml, d.values, secret);
    openDialog((close) => (
      <Sheet label="compose.yaml with these values" onClose={close} class="mfilled">
        <div class="mstitle">
          <b>compose.yaml</b>
          <span>with these values{secret.size ? ' · secrets hidden' : ''}</span>
        </div>
        <pre class="mfpre">
          {text.split('\n').map((l, i) => (
            <div key={i}>{l ? lineTokens(l, 'yaml').map((t, j) => (t.cls ? <span key={j} class={t.cls}>{t.text}</span> : t.text)) : ' '}</div>
          ))}
        </pre>
        <button type="button" class="mcancelbtn" onClick={close}>
          Close
        </button>
      </Sheet>
    ));
  };

  return (
    <>
      <ChipRow<Mode>
        label="What to run"
        value={d.mode}
        onChange={(mode) => setDraft({ mode })}
        options={[
          { value: 'compose', label: 'Compose' },
          { value: 'run', label: 'docker run' },
        ]}
      />
      {compose ? (
        <>
          <button type="button" class="mtplrow" aria-haspopup="dialog" onClick={() => openDialog((close) => <PickerSheet value={d.template} onPick={(id) => pickTemplate(id).then(f.setTplErr)} onClose={close} />)}>
            <span class={'mtplicon' + (tpl ? ' on' : '')}>
              <LayersIcon size={18} />
            </span>
            <span class="mtpltext">
              <span>Template</span>
              <b>{tpl ? tpl.name : d.template || 'None'}</b>
            </span>
            <span class="mtplgo">{d.template ? 'Change' : 'Choose'}</span>
          </button>
          <label class="mrfield">
            <span>Project name</span>
            <input class="mrinput mono" aria-label="Project name" value={d.project} onInput={(e) => setDraft({ project: e.currentTarget.value })} placeholder="media" spellcheck={false} autocapitalize="off" autocomplete="off" />
            <span class="mrpath mono">
              → <span class="lead-ellipsis">{'\u200e' + (preview?.file ?? (name ? `stacks folder/${name}/compose.yaml` : 'stacks folder/…/compose.yaml')) + '\u200e'}</span>
            </span>
          </label>
          <ErrorAlert>{f.tplErr || props.loadErr}</ErrorAlert>
          {vars.length ? (
            <GroupList title="Template values" class="mtvals">
              {vars.map((v) => (
                <ValueField key={v.name} v={v} value={d.values[v.name] ?? ''} checks={checks} onValue={(val) => setDraft({ values: { ...draft.value.values, [v.name]: val } })} />
              ))}
              <button type="button" class="mtvshow" disabled={!d.yaml.trim()} onClick={showFilled}>
                Show compose.yaml with these values
              </button>
            </GroupList>
          ) : null}
          <div class="mrcard" ref={box}>
            <div class="mrchead">
              <span class="mono">compose.yaml</span>
              <button type="button" class="mrcbtn" onClick={() => paste('yaml')}>
                Paste
              </button>
              <button type="button" class="mrcbtn" disabled={!d.yaml} onClick={() => setDraft({ yaml: '', template: '', values: {} })}>
                Clear
              </button>
            </div>
            <YamlEditor value={d.yaml} onValue={(yaml) => setDraft({ yaml })} />
            <KeyBar keys={yamlKeys} label="Extra keys for compose.yaml" />
          </div>
          <Checkbox small checked={d.pull} onChange={(pull) => setDraft({ pull })}>
            Pull newer images before starting
          </Checkbox>
        </>
      ) : (
        <div class="mrcard">
          <div class="mrchead">
            <span>docker run command</span>
            <button type="button" class="mrcbtn" onClick={() => paste('command')}>
              Paste
            </button>
            <button type="button" class="mrcbtn" disabled={!d.command} onClick={() => setDraft({ command: '' })}>
              Clear
            </button>
          </div>
          <textarea
            ref={cmd}
            class="mrcmdbox mono"
            aria-label="docker run command"
            rows={7}
            value={d.command}
            onInput={(e) => setDraft({ command: e.currentTarget.value })}
            placeholder={'docker run -d --name web \\\n  -p 8080:80 \\\n  nginx:alpine'}
            spellcheck={false}
            autocapitalize="off"
            autocomplete="off"
          />
          <KeyBar keys={cmdKeys} label="Extra keys for the command" />
        </div>
      )}
      {f.empty ? null : <WillHappen host={host} pending={!f.current} preview={preview} err={f.current?.err} />}
      <ErrorAlert>{f.startErr}</ErrorAlert>
      <p class="mfoot">{compose ? 'Runs docker compose up -d. Edit it later in Files and redeploy.' : `Same as running the command on ${hostLabel(host)}. Progress keeps going if you leave.`}</p>
      <div class="mdeploy">
        <button type="button" class="mdeploybtn" disabled={!f.ready} onClick={f.start}>
          {f.starting ? (compose ? 'Deploying…' : 'Starting…') : compose ? (name ? `Deploy ${name}` : 'Deploy project') : 'Run container'}
        </button>
      </div>
    </>
  );
}

/** One fill-in: its name, the field (secrets hidden until the eye is tapped), and its default or the port check. */
function ValueField(p: { v: TemplateVar; value: string; checks: Preview['checks']; onValue: (v: string) => void }) {
  const { v } = p;
  const [shown, setShown] = useState(false);
  const effective = p.value || v.default || '';
  const taken = p.checks.find((c) => c.port && String(c.port) === effective.trim());
  const id = 'tv-' + v.name;
  return (
    <div class={'mtvar' + (taken ? ' warn' : '')}>
      <label for={id} class="mono">
        {v.name}
        {v.secret ? <span class="tag amber">secret</span> : null}
      </label>
      <span class="mtvin">
        <input
          id={id}
          class="mrinput mono"
          // A secret is hidden until its eye is tapped.
          type={(v.secret && !shown ? 'password' : 'text') as 'text'}
          autocomplete={v.secret ? 'new-password' : 'off'}
          aria-label={v.label}
          aria-describedby={id + '-hint'}
          value={p.value}
          placeholder={v.hasDefault ? v.default || '(empty)' : 'Required'}
          spellcheck={false}
          autocapitalize="off"
          onInput={(e) => p.onValue(e.currentTarget.value)}
        />
        {v.secret ? (
          <>
            <button type="button" class="mtvbtn" aria-label={shown ? 'Hide ' + v.label : 'Show ' + v.label} aria-pressed={shown} onClick={() => setShown(!shown)}>
              {shown ? <EyeOffIcon size={18} /> : <EyeIcon size={18} />}
            </button>
            <button type="button" class="mtvbtn text" onClick={() => (p.onValue(generateSecret()), setShown(true))}>
              Generate
            </button>
          </>
        ) : null}
      </span>
      <span id={id + '-hint'} class="mtvhint">
        {taken ? (
          <>
            {taken.text.replace(/^Port /, '')}
            {taken.suggest ? (
              <>
                {' — '}
                <button type="button" class="mtvuse" onClick={() => p.onValue(String(taken.suggest))}>
                  use {taken.suggest}
                </button>
                , it's free
              </>
            ) : null}
          </>
        ) : v.secret ? (
          'Written into compose.yaml when you deploy; never kept in the template.'
        ) : v.hasDefault ? (
          `Default ${v.default || '(empty)'}`
        ) : (
          'Required'
        )}
      </span>
    </div>
  );
}

const ICON = { ok: '✓', warn: '!', error: '✕', info: '·' } as const;

/** The preview, as the desktop's "What will happen" panel says it. */
function WillHappen(p: { host: string; pending: boolean; preview?: Preview; err?: string }) {
  let body;
  if (p.err) body = <ErrorAlert>{p.err}</ErrorAlert>;
  else if (!p.preview) body = <p class="mempty mpad">Checking…</p>;
  else if (p.preview.error)
    body = (
      <div class="pvcheck error">
        <i aria-hidden="true">{ICON.error}</i>
        <span>{p.preview.error}</span>
      </div>
    );
  else
    body = (
      <>
        {p.preview.rows.map((r, i) => (
          <div class="mwrow" key={r.label + i}>
            <span>{r.label}</span>
            <span class="mono">{r.value}</span>
          </div>
        ))}
        {p.preview.checks.map((c, i) => (
          <div class={'pvcheck ' + c.level} key={'c' + i}>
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
      </>
    );
  return (
    <GroupList title="What will happen" class="mwill" label="What will happen">
      <div class="mwbody" aria-busy={p.pending}>
        {body}
      </div>
    </GroupList>
  );
}

/** Start from a template (board Mobile · Run › Template picker). */
function PickerSheet(p: { value: string; onPick: (id: string) => void; onClose: () => void }) {
  const list = templates.value;
  const pick = (id: string) => {
    p.onClose();
    if (id !== p.value) p.onPick(id);
  };
  const row = (id: string, name: string, sub: string) => (
    <li key={id || '\u0000'}>
      <button type="button" class="maction" aria-pressed={id === p.value} onClick={() => pick(id)}>
        <span class="malabel">
          {name}
          <small>{sub}</small>
        </span>
        {id === p.value ? (
          <span class="maicon blue">
            <CheckIcon size={18} />
          </span>
        ) : null}
      </button>
    </li>
  );
  return (
    <Sheet label="Start from a template" onClose={p.onClose} class="msheet mpicker">
      <div class="mshead">
        <span class="mstitle">
          <b>Start from a template</b>
        </span>
        <a class="mlink" href="/run/templates" onClick={p.onClose}>
          Manage
        </a>
      </div>
      <ul class="mactions">
        {row('', 'None', 'Paste or write your own Compose file')}
        {(list ?? []).map((t) => row(t.id, t.name, `${plural(t.vars.length, 'fill-in')} · ${usedLabel(t.used)}`))}
      </ul>
      {list === undefined ? <p class="mempty">Loading templates…</p> : null}
    </Sheet>
  );
}

/** "Pg" for Postgres: the tile on a template's card. */
const initials = (name: string) => {
  const w = name.replace(/[^A-Za-z0-9 ]/g, '').trim();
  return (w[0] ?? '?').toUpperCase() + (w[1] ?? '').toLowerCase();
};

/** The Templates tab (board Mobile · Run › Templates). */
function TemplateCards() {
  const list = templates.value;
  const file = useRef<HTMLInputElement>(null);
  if (list === undefined && !templatesErr.value) void loadTemplates();
  const newTemplate = () => openSaveTemplate(BLANK_YAML, { title: 'New template', then: (t) => navigate(templateEditHref(t.id)) });
  const importFile = async (f: File | undefined) => {
    if (!f) return;
    const text = await f.text();
    const base = f.name.replace(/\.(ya?ml)$/i, '');
    openSaveTemplate(text, { title: 'Import template', name: /^(docker-)?compose$/i.test(base) ? '' : base });
  };
  const remove = (t: Template) =>
    openDialog((close) => (
      <ConfirmDialog
        title={`Delete ${t.name}?`}
        confirmLabel="Delete template"
        danger
        onClose={close}
        onConfirm={async () => {
          await deleteTemplate(t.id);
          await loadTemplates();
        }}
      >
        <p>The template and its fill-ins are deleted. Projects deployed from it keep running and keep their own compose.yaml.</p>
      </ConfirmDialog>
    ));

  if (templatesErr.value && !list) return <LoadError title="Couldn't load the templates" message={templatesErr.value} onRetry={loadTemplates} />;
  return (
    <>
      <p class="mtplintro">
        Compose files with <span class="mono">{'${VAR:-default}'}</span> fill-ins.{templatesDir.value ? ` Kept in ${templatesDir.value}.` : ''} Secrets are asked for at deploy and never saved here.
      </p>
      {list === undefined ? <p class="mempty mpad">Loading templates…</p> : null}
      {list && !list.length ? (
        <div class="mnone">
          <b>No templates yet</b>
          <span>Save a Compose project you deploy often as a template, and pick which values to fill in each time.</span>
        </div>
      ) : null}
      {list?.map((t) => (
        <article key={t.id} class="mtplcard" aria-label={t.name}>
          <div class="mtplhead">
            <span class="mtpltile mono" aria-hidden="true">
              {initials(t.name)}
            </span>
            <span class="mtpltitle">
              <b>{t.name}</b>
              <span>
                {plural(t.services.length, 'service')} · {usedLabel(t.used)} · edited {ago(t.updated)}
              </span>
            </span>
            <RowMenu
              buttonLabel={'More for ' + t.name}
              title={t.name}
              sub={t.description || t.services.join(', ')}
              actions={() => [
                { label: 'Edit', icon: <PencilIcon size={18} />, href: templateEditHref(t.id) },
                {
                  label: 'Duplicate',
                  icon: <CopyIcon size={18} />,
                  onSelect: async () => {
                    await duplicateTemplate(t.id);
                    await loadTemplates();
                  },
                },
                { label: 'Delete…', icon: <TrashIcon size={18} />, danger: true, onSelect: () => remove(t) },
              ]}
            />
          </div>
          {t.vars.length ? (
            <span class="mtplvars">
              {t.vars.map((v) => (
                <span key={v.name} class={'mono' + (v.secret ? ' secret' : '')}>
                  {v.name}
                </span>
              ))}
            </span>
          ) : null}
          <a class="mtpluse" href={`/run?template=${encodeURIComponent(t.id)}`}>
            Use template
          </a>
        </article>
      ))}
      <button type="button" class="mtplnew" onClick={newTemplate}>
        <PlusIcon size={18} />
        New template
      </button>
      <input ref={file} type="file" accept=".yaml,.yml,application/yaml,text/yaml" hidden aria-label="Compose file to import" onChange={(e) => {
          const el = e.currentTarget;
          void importFile(el.files?.[0]).finally(() => (el.value = ''));
        }} />
      <button type="button" class="mtextbtn mtplimport" onClick={() => file.current?.click()}>
        Import a compose.yaml
      </button>
    </>
  );
}

