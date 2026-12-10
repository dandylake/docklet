// A container on a phone (boards Mobile · Container detail: Logs, Stats, Console,
// Details). The header has the back link, name, state, "image · project · restarts",
// Restart, Stop or Start, and Files; ⋯ opens the rest. The tabs are the desktop's
// URLs. Data, stats, logs and the console are the desktop page's.
import type { ComponentChildren } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { type ApiError, dockerPath, hostPath, post } from '../../lib/api';
import { DOCKLET_SELF, containerHref, isDocklet, withHost } from '../../lib/hosts';
import { navigate } from '../../lib/router';
import { copyText, useTick } from '../../lib/hooks';
import { bytes, clock, duration, int, pct, plural, shortId, stamp } from '../../lib/format';
import { type Action, ING, isUp, kindLabel, type Kind } from '../../lib/containers';
import { type Inspect, asContainer, healthTest, interval, nameOf, project, restartPolicy, shellJoin } from '../../lib/inspect';
import type { Point } from '../../lib/useStats';
import { editorHref, exportUrl, locationHref, mountHref, startDownload } from '../../lib/files';
import { pullAndRecreate } from '../../lib/run';
import { lineLevel } from '../../lib/loglevel';
import { MobilePage, MobileSearch } from '../../components/MobilePage';
import { ChipRow } from '../../components/ChipRow';
import { GroupList } from '../../components/GroupList';
import { openActions, type SheetAction } from '../../components/RowMenu';
import { Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert, Field, TextInput } from '../../components/form';
import { notify } from '../../components/Toasts';
import { AreaChart, niceMax } from '../../components/AreaChart';
import {
  AlertIcon,
  ArrowDownIcon,
  ChevronLeft,
  CopyIcon,
  DownloadIcon,
  FolderIcon,
  MenuLinesIcon,
  MoreIcon,
  PencilIcon,
  PlayIcon,
  RefreshIcon,
  StopIcon,
  TrashIcon,
} from '../../components/icons';
import { locations, refreshLocations } from '../files/Files';
import { runAction } from './Containers';
import { RemoveDialog } from './RemoveDialog';
import { Block, type Line, useLogStream } from './LogsTab';
import { useConsole } from './ConsoleTab';

const TABS = [
  { key: 'logs', label: 'Logs' },
  { key: 'stats', label: 'Stats' },
  { key: 'console', label: 'Console' },
  { key: 'details', label: 'Details' },
];

/** Names that look like they hold a secret: the rule Run's template fill-ins use (internal/templates). */
export const SECRET_NAME = /(PASS|SECRET|TOKEN|(^|_)KEY$|APIKEY|PRIVATE)/i;

export function MobileDetail(props: { host: string; name: string; tab: string; ins: Inspect; kind: Kind; points: Point[]; reload: () => void }) {
  const { host, ins, kind } = props;
  const c = asContainer(ins);
  const name = nameOf(ins);
  const k = kindLabel(c);
  const proj = project(ins);
  const up = isUp(kind);
  const [busy, setBusy] = useState<Action | null>(null);
  const tab = props.tab;
  const fill = tab === 'logs' || tab === 'console';
  // The ⋯ sheet's Edit Compose file needs the host's folders, which only Files loads.
  useEffect(() => {
    if (proj && !locations.peek()[host]?.data) void refreshLocations(host);
  }, [host, proj]);

  const act = async (a: Action) => {
    setBusy(a);
    await runAction(host, { id: ins.Id, name }, a);
    setBusy(null);
    props.reload();
  };
  const toggle: Action = kind === 'paused' ? 'unpause' : up || kind === 'crashloop' ? 'stop' : 'start';
  const toggleLabel = { stop: 'Stop', start: 'Start', unpause: 'Resume' }[toggle as 'stop' | 'start' | 'unpause'];
  const self = isDocklet(host, { id: ins.Id, project: project(ins) });
  const sub = [ins.Config.Image, proj, ins.RestartCount ? plural(ins.RestartCount, 'restart') : ''].filter(Boolean).join(' · ');

  const head = (
    <>
      <div class="mdtop">
        <a class="mback" href={withHost('/containers', host)}>
          <ChevronLeft size={20} />
          Containers
        </a>
        <button type="button" class="mhbtn icon round" aria-label={`More actions for ${name}`} aria-haspopup="dialog" onClick={() => openMore(host, ins, props.reload)}>
          <MoreIcon size={18} />
        </button>
      </div>
      <div class="mdname">
        <span class="mdline">
          <span class={'mcdot ' + k.tone + ' ring'} aria-hidden="true" />
          <h1>{name}</h1>
          <span class={'pill ' + k.tone}>{busy ? ING[busy] + '…' : kind === 'oom' ? 'Out of memory' : k.word}</span>
        </span>
        <span class="mdsub">{sub}</span>
      </div>
      <div class="mdacts">
        <button type="button" disabled={!!busy || !up} onClick={() => act('restart')}>
          {busy === 'restart' ? <span class="spinner" aria-hidden="true" /> : <RefreshIcon size={16} />}
          Restart
        </button>
        <button type="button" disabled={!!busy || (self && toggle === 'stop')} title={self && toggle === 'stop' ? DOCKLET_SELF : undefined} onClick={() => act(toggle)}>
          {busy === toggle ? <span class="spinner" aria-hidden="true" /> : toggle === 'stop' ? <StopIcon size={16} /> : <PlayIcon size={16} />}
          {toggleLabel}
        </button>
        {ins.State.Running ? (
          <a href={locationHref('ctr:' + ins.Id, '/', host)}>
            <FolderIcon size={16} />
            Files
          </a>
        ) : (
          <button type="button" disabled title="Start it to browse its files">
            <FolderIcon size={16} />
            Files
          </button>
        )}
      </div>
      <nav class="mdtabs" aria-label="Container views">
        {TABS.map((t) => (
          <a key={t.key} href={containerHref(props.name, t.key === 'logs' ? undefined : t.key, host)} aria-current={t.key === tab ? 'page' : undefined}>
            {t.label}
          </a>
        ))}
      </nav>
    </>
  );

  return (
    <MobilePage title={name} head={head} class={'mctr' + (fill ? ' mfill' : '')}>
      {tab === 'logs' ? <MobileLogs host={host} id={ins.Id} name={name} /> : null}
      {tab === 'stats' ? <MobileStats ins={ins} points={props.points} running={up} /> : null}
      {tab === 'console' && self ? (
        <div class="mbanner" role="status">
          <span>
            <b>No console for Docklet's containers</b>
            <span>A command here could stop Docklet or cut this page off. Run it on the host instead, with docker exec.</span>
          </span>
        </div>
      ) : null}
      {tab === 'console' && !self ? <MobileConsole host={host} ins={ins} name={name} kind={kind} running={kind !== 'paused' && up} /> : null}
      {tab === 'details' ? <MobileDetails host={host} ins={ins} /> : null}
    </MobilePage>
  );
}

// ---- the ⋯ sheet ----

/** The Compose file a project's container came from, as an editor link when Docklet can browse its folder. */
function composeFileHref(host: string, ins: Inspect): string | null {
  const file = (ins.Config.Labels?.['com.docker.compose.project.config_files'] ?? '').split(',')[0];
  if (!file) return null;
  for (const f of locations.value[host]?.data?.folders ?? []) {
    const root = f.path.replace(/\/$/, '');
    if (file.startsWith(root + '/')) return editorHref(f.t, file.slice(root.length), host);
  }
  return null;
}

function openMore(host: string, ins: Inspect, reload: () => void) {
  const name = nameOf(ins);
  const proj = project(ins);
  // Part of Docklet: no recreate, rename or remove from the panel.
  const self = isDocklet(host, { id: ins.Id, project: project(ins) });
  const notSelf = self ? { disabled: true, note: 'Part of Docklet: do that on the host' } : {};
  const edit = composeFileHref(host, ins);
  const actions: SheetAction[] = [];
  if (proj) {
    actions.push(
      edit
        ? { label: 'Edit Compose file', icon: <PencilIcon size={18} />, href: edit }
        : { label: 'Edit Compose file', icon: <PencilIcon size={18} />, disabled: true, note: "Its folder isn't one Docklet can open" },
    );
    if (!self) actions.push({ label: 'Pull image and recreate', icon: <DownloadIcon size={18} />, onSelect: () => pullAndRecreate(host, ins.Config.Image, proj) });
  }
  actions.push(
    { label: 'Download logs', icon: <MenuLinesIcon size={18} />, href: hostPath(host, `containers/${encodeURIComponent(ins.Id)}/logs?download=1&tail=all&timestamps=1`) },
    { label: 'Download filesystem (.tar)', icon: <DownloadIcon size={18} />, onSelect: () => startDownload(exportUrl(host, ins.Id), name + '.tar') },
    { label: 'Copy ID', icon: <CopyIcon size={18} />, onSelect: () => copyText(ins.Id).then((ok) => ok && notify.ok('Copied the container ID', shortId(ins.Id))) },
    { label: 'Rename', icon: <PencilIcon size={18} />, onSelect: () => openDialog((close) => <RenameDialog host={host} ins={ins} onClose={close} onDone={reload} />), ...notSelf },
    {
      label: 'Remove…',
      icon: <TrashIcon size={18} />,
      danger: true,
      ...notSelf,
      onSelect: () => openDialog((close) => <RemoveDialog host={host} containers={[asContainer(ins)]} onClose={close} onRemoved={() => navigate(withHost('/containers', host))} />),
    },
  );
  openActions({ title: name, label: `${name} actions`, sub: ins.Config.Image, actions });
}

function RenameDialog(props: { host: string; ins: Inspect; onClose: () => void; onDone: () => void }) {
  const old = nameOf(props.ins);
  const [name, setName] = useState(old);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const bad = !/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(name);
  const save = async () => {
    if (bad || name === old) return;
    setBusy(true);
    setErr('');
    try {
      await post(dockerPath(props.host, `containers/${encodeURIComponent(props.ins.Id)}/rename?name=${encodeURIComponent(name)}`));
      notify.ok(`Renamed ${old} to ${name}`);
      props.onClose();
      navigate(containerHref(name, undefined, props.host), { replace: true });
      props.onDone();
    } catch (e) {
      setErr((e as ApiError).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={`Rename ${old}`}
      onClose={props.onClose}
      busy={busy}
      size="sm"
      onSubmit={save}
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={busy} disabled={bad || name === old}>
            Rename
          </Button>
        </>
      }
    >
      <Field label="New name" error={name && bad ? 'Letters, digits, and . _ - after the first character.' : null}>
        {(id, d) => <TextInput id={id} aria-describedby={d} mono value={name} onValue={setName} spellcheck={false} autocapitalize="off" autocomplete="off" />}
      </Field>
      {project(props.ins) ? <p class="pnote">Compose finds its containers by label, so the project keeps this one after a rename.</p> : null}
      {err ? <ErrorAlert>{err}</ErrorAlert> : null}
    </Dialog>
  );
}

// ---- Logs ----

type Level = 'all' | 'warn' | 'err';

/** Each block's warning and error counts, kept while the block is unchanged. */
const levelCounts = new WeakMap<Line[], { warn: number; err: number; n: number }>();
function countBlock(b: Line[]) {
  let c = levelCounts.get(b);
  if (!c) {
    c = { warn: 0, err: 0, n: 0 };
    for (const l of b) {
      if (l.s === 'mark') continue;
      c.n++;
      const v = lineLevel(l.x);
      if (v === 'err') c.err++;
      else if (v === 'warn') c.warn++;
    }
    levelCounts.set(b, c);
  }
  return c;
}

export function MobileLogs(props: { host: string; id: string; name: string }) {
  const [text, setText] = useState('');
  const [wrap, setWrap] = useState(true);
  const [level, setLevel] = useState<Level>('all');
  const log = useLogStream(props.host, props.id, props.name, 500);
  const { box, follow, pending, status, buf } = log;

  const q = text.trim().toLowerCase();
  const key = level + '\u0000' + q;
  const cache = useMemo(() => new WeakMap<Line[], Line[]>(), [key]);
  const blocks = buf.blocks.map((b) => {
    if (level === 'all' && !q) return b;
    let f = cache.get(b);
    if (!f) {
      f = b.filter((l) => {
        if (l.s === 'mark') return true;
        if (q && !l.x.toLowerCase().includes(q)) return false;
        if (level === 'all') return true;
        const v = lineLevel(l.x);
        return level === 'err' ? v === 'err' : v !== '';
      });
      cache.set(b, f);
    }
    return f;
  });
  const n = { all: 0, warn: 0, err: 0 };
  for (const b of buf.blocks) {
    const c = countBlock(b);
    n.all += c.n;
    n.err += c.err;
    n.warn += c.warn + c.err;
  }
  const shown = blocks.reduce((s, b) => s + b.length, 0);

  return (
    <div class="mlogs">
      <MobileSearch
        label="Search logs"
        placeholder="Search logs"
        value={text}
        onValue={setText}
        after={
          <button type="button" class="mtoggle" aria-pressed={wrap} onClick={() => setWrap(!wrap)}>
            Wrap
          </button>
        }
      />
      <ChipRow
        label="Log level"
        value={level}
        onChange={setLevel}
        options={[
          { value: 'all', label: 'All', count: n.all },
          { value: 'warn', label: 'Warnings', count: n.warn },
          { value: 'err', label: 'Errors', count: n.err },
        ]}
      />
      <div class="mlogwrap">
        <div
          ref={box}
          class={'logbox mlogbox' + (wrap ? ' wrap' : '')}
          role="log"
          aria-label="Container logs"
          aria-live="off"
          tabIndex={0}
          onScroll={log.handlers.onScroll}
          onWheel={log.handlers.onWheel}
          onKeyDown={log.handlers.onKeyDown}
          onTouchStart={log.handlers.onTouchStart}
          onTouchMove={log.handlers.onTouchMove}
        >
          {blocks.map((b, i) => (
            <Block key={i} lines={b} ts q={q} short />
          ))}
          {status.k === 'loading' ? <div class="note">Loading logs…</div> : null}
          {status.k === 'open' && buf.count === 0 ? <div class="note">No log lines yet. New lines appear here as {props.name} writes them.</div> : null}
          {status.k === 'open' && buf.count > 0 && shown === 0 ? <div class="note">No lines match.</div> : null}
          {status.k === 'gone' ? <div class="note">{status.msg ?? 'The container was removed.'}</div> : null}
          {status.k === 'error' ? <div class="note red">{status.msg}</div> : null}
        </div>
        <button
          type="button"
          class={'mfollow' + (follow ? ' on' : '')}
          aria-pressed={follow}
          onClick={() => {
            if (follow) log.pause();
            else log.resume();
          }}
        >
          <ArrowDownIcon size={16} />
          {follow ? 'Following' : pending ? `Jump to latest · ${int(pending)} new` : 'Jump to latest'}
        </button>
      </div>
    </div>
  );
}

// ---- Stats ----

const RANGES = [
  { value: '15m', label: '15M', ms: 15 * 60_000, from: '15 min ago' },
  { value: '1h', label: '1H', ms: 60 * 60_000, from: '1 h ago' },
] as const;

function MobileStats(props: { ins: Inspect; points: Point[]; running: boolean }) {
  const [range, setRange] = useState<(typeof RANGES)[number]['value']>('15m');
  useTick(5000);
  const r = RANGES.find((x) => x.value === range)!;
  const cut = Date.now() - r.ms;
  const pts = props.points.filter((p) => p.t >= cut);
  const ins = props.ins;
  const limit = ins.HostConfig.Memory ?? 0;
  const last = pts.length ? pts[pts.length - 1].s : undefined;
  const cpu = pts.map((p) => ({ t: p.t, v: p.s.cpu }));
  const mem = pts.map((p) => ({ t: p.t, v: p.s.mem }));
  const cpuPeak = Math.max(0, ...cpu.map((p) => p.v));
  const memPeak = Math.max(0, ...mem.map((p) => p.v));
  // The charts fill from when the page opened (kept for an hour), as on desktop.
  const from = props.points.length && props.points[0].t > cut ? 'since opened' : r.from;
  const started = new Date(ins.State.StartedAt).getTime();
  const rx = last?.netRx ?? 0;
  const tx = last?.netTx ?? 0;

  const chart = (label: string, note: string, value: string, unit: string, color: string, points: { t: number; v: number }[], max: number, lim?: number) => (
    <section class="mstat" aria-label={label}>
      <span class="mshd">
        <span>{label}</span>
        <span>{note}</span>
      </span>
      <span class="msval">
        {value}
        <small>{unit}</small>
      </span>
      <AreaChart label={`${label}, ${from}`} points={points} max={max} color={color} limit={lim} height={64} />
      <span class="msaxis">
        <span>{from}</span>
        <span>now</span>
      </span>
    </section>
  );

  return (
    <div class="mstats">
      <div class="mranges two" role="group" aria-label="Range">
        {RANGES.map((x) => (
          <button key={x.value} type="button" aria-pressed={x.value === range} onClick={() => setRange(x.value)}>
            {x.label}
          </button>
        ))}
      </div>
      {!props.running && !pts.length ? (
        <p class="mempty mpad">Charts fill while {nameOf(ins)} is running.</p>
      ) : !pts.length ? (
        <p class="mempty mpad">Collecting the first samples…</p>
      ) : (
        <>
          {chart('CPU', last ? `now ${pct(last.cpu)}` : '', cpuPeak.toFixed(cpuPeak < 10 ? 1 : 0), '% peak', '#4C82FB', cpu, niceMax(cpu.map((p) => p.v), 1))}
          {chart(
            'Memory',
            limit ? `limit ${bytes(limit)}` : 'no limit',
            bytes(memPeak).split(' ')[0],
            ' ' + (bytes(memPeak).split(' ')[1] ?? '') + ' peak',
            '#2EBD85',
            mem,
            limit ? limit / 0.8 : niceMax(mem.map((p) => p.v), 64 * 1024 * 1024),
            limit || undefined,
          )}
        </>
      )}
      <div class="mstiles">
        <Tile label="Restarts" value={String(ins.RestartCount)} sub={restartPolicy(ins)} tone={ins.RestartCount > 2 ? 'red' : undefined} />
        <Tile label="Uptime" value={props.running && started > 0 ? duration(Date.now() - started) : '—'} sub={props.running ? `since ${clock(ins.State.StartedAt)}` : 'not running'} />
        <Tile label="Network" value={last ? `↓ ${bytes(rx)} ↑ ${bytes(tx)}` : '—'} sub="since last start" />
        <Tile label="Disk I/O" value={last ? `${bytes(last.blkRead)} / ${bytes(last.blkWrite)}` : '—'} sub="read / written" />
      </div>
    </div>
  );
}

function Tile(props: { label: string; value: string; sub: string; tone?: string }) {
  return (
    <div class="mstile2">
      <span>{props.label}</span>
      <b class={props.tone}>{props.value}</b>
      <small>{props.sub}</small>
    </div>
  );
}

// ---- Console ----

const QUICK = ['env', 'ps aux', 'df -h', 'cat /etc/hosts', 'ls -la'];

function MobileConsole(props: { host: string; ins: Inspect; name: string; kind: Kind; running: boolean }) {
  const { ins, name } = props;
  const con = useConsole(props.host, ins.Id, props.running, ins.Config.User || 'root', ins.Config.WorkingDir || '/');
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [con.runs]);
  const looping = props.kind === 'crashloop' || ins.State.Restarting;
  return (
    <div class="mconsole">
      <div ref={box} class="mruns" role="log" aria-label="Console output" tabIndex={0}>
        {!props.running ? (
          <div class="mbanner amber" role="status">
            <AlertIcon size={18} />
            <span>
              <b>{looping ? `${name} keeps restarting` : `${name} isn't running`}</b>
              <span>{looping ? "Commands only run while it's up. Try again between restarts." : "Commands only run while it's up. Start it to run commands."}</span>
            </span>
          </div>
        ) : null}
        <p class="mhint">
          Each command runs once with <span class="mono">sh -c</span> as <span class="mono">{con.user}</span> in <span class="mono">{con.dir}</span>. No live session.{' '}
          <button type="button" class="mlinkbtn" onClick={() => openDialog((close) => <RunAsDialog con={con} onClose={close} />)}>
            Change
          </button>
        </p>
        {con.runs.map((r) => (
          <div class="mrun" key={r.n}>
            <span class="mrcmd">
              <span class="p">$</span>
              <span class="c">{r.cmd}</span>
              <span class={'e ' + (r.running || r.cancelled ? 'muted' : r.exit === 0 ? 'green' : 'red')}>
                {r.running ? 'running…' : r.cancelled ? 'cancelled' : r.exit !== undefined ? `exit ${r.exit}` : 'failed'}
              </span>
            </span>
            <pre>{r.out ? r.out.replace(/\n$/, '') : r.running ? '' : '(no output)'}</pre>
            {r.error ? <span class="mrerr">{r.error}</span> : null}
          </div>
        ))}
      </div>
      <div class="mcmdbar">
        <div class="mquick" role="group" aria-label="Quick commands">
          {QUICK.map((q) => (
            <button key={q} type="button" disabled={!props.running || con.busy} onClick={() => con.run(q)}>
              {q}
            </button>
          ))}
        </div>
        <div class="mcmdrow">
          <label class="mcmd">
            <span aria-hidden="true">$</span>
            <input
              ref={con.input}
              aria-label="Command"
              placeholder={props.running ? 'Command' : `Start ${name} to run commands`}
              value={con.cmd}
              disabled={!props.running}
              onInput={(e) => con.setCmd(e.currentTarget.value)}
              onKeyDown={con.onKey}
              enterKeyHint="go"
              spellcheck={false}
              autocapitalize="off"
              autocomplete="off"
              autoCorrect="off"
            />
          </label>
          {con.busy ? (
            <button type="button" class="mrunbtn" aria-label="Cancel the command" onClick={con.cancel}>
              <StopIcon size={16} />
            </button>
          ) : (
            <button type="button" class="mrunbtn" aria-label="Run" disabled={!props.running || !con.cmd.trim()} onClick={() => con.run()}>
              <PlayIcon size={18} />
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

function RunAsDialog(props: { con: ReturnType<typeof useConsole>; onClose: () => void }) {
  const [user, setUser] = useState(props.con.user);
  const [dir, setDir] = useState(props.con.dir);
  return (
    <Dialog
      title="Run commands as"
      onClose={props.onClose}
      size="sm"
      onSubmit={() => {
        props.con.setUser(user.trim() || props.con.user);
        props.con.setDir(dir.trim() || props.con.dir);
        props.onClose();
      }}
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit">
            Done
          </Button>
        </>
      }
    >
      <Field label="User">{(id) => <TextInput id={id} mono value={user} onValue={setUser} autocapitalize="off" spellcheck={false} />}</Field>
      <Field label="Folder">{(id) => <TextInput id={id} mono value={dir} onValue={setDir} autocapitalize="off" spellcheck={false} />}</Field>
    </Dialog>
  );
}

// ---- Details ----

function KV(props: { k: ComponentChildren; v: ComponentChildren; tone?: string; after?: ComponentChildren }) {
  return (
    <div class="mkv">
      <span class="k">{props.k}</span>
      <span class={'v' + (props.tone ? ' ' + props.tone : '')}>{props.v}</span>
      {props.after}
    </div>
  );
}

function MobileDetails(props: { host: string; ins: Inspect }) {
  const { ins, host } = props;
  const [shown, setShown] = useState<Set<string>>(new Set());
  const [allLabels, setAllLabels] = useState(false);
  const labels = Object.entries(ins.Config.Labels ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const env = ins.Config.Env ?? [];
  const proj = ins.Config.Labels?.['com.docker.compose.project'];
  const mounts = ins.Mounts ?? [];
  const folders = locations.value[host]?.data?.folders;
  useEffect(() => {
    if (!folders) void refreshLocations(host);
  }, [host]);
  const secrets = env.filter((e) => SECRET_NAME.test(e.split('=')[0])).length;
  const created = stamp(ins.Created, 'min');

  const ports: { a: string; b: string; href?: string }[] = [];
  const seen = new Set<string>();
  for (const [key, binds] of Object.entries(ins.NetworkSettings.Ports ?? {})) {
    const proto = key.split('/')[1] ?? 'tcp';
    if (!binds || !binds.length) {
      ports.push({ a: key, b: 'not published' });
      continue;
    }
    for (const b of binds) {
      const id = `${b.HostPort}/${proto}`;
      if (seen.has(id)) continue;
      seen.add(id);
      const local = b.HostIp === '127.0.0.1' || b.HostIp === '::1';
      ports.push({ a: `${b.HostPort} → ${key}`, b: local ? 'local only' : proto, href: proto === 'tcp' && !local ? `${b.HostPort === '443' || b.HostPort === '8443' ? 'https' : 'http'}://${location.hostname}:${b.HostPort}` : undefined });
    }
  }
  const health = healthTest(ins.Config.Healthcheck?.Test);
  const hlog = [...(ins.State.Health?.Log ?? [])].reverse().slice(0, 5);
  const nets = Object.entries(ins.NetworkSettings.Networks ?? {});

  return (
    <div class="mdetails">
      <GroupList title="Overview">
        <KV k="Image" v={`${ins.Config.Image}  ·  ${shortId(ins.Image.replace(/^sha256:/, ''))}`} />
        <KV k="Created" v={created + (proj ? `  ·  by Compose project ${proj}` : '')} />
        <KV k={ins.State.Running ? 'Started' : 'Finished'} v={ins.State.Running ? stamp(ins.State.StartedAt, 'min') : `${stamp(ins.State.FinishedAt, 'min') || '—'} · exit ${ins.State.ExitCode}${ins.State.OOMKilled ? ' · OOM killed' : ''}`} />
        <KV k="Restart policy" v={restartPolicy(ins)} />
        <KV k="Command" v={shellJoin(ins.Config.Cmd) || '—'} />
        {ins.Config.Entrypoint?.length ? <KV k="Entrypoint" v={shellJoin(ins.Config.Entrypoint)} /> : null}
        <KV k="Limits" v={ins.HostConfig.Memory ? `${bytes(ins.HostConfig.Memory)} memory` : 'No memory limit'} />
        <KV k="Container ID" v={ins.Id} />
      </GroupList>
      {health || ins.State.Health ? (
        <GroupList title="Health check" note={ins.State.Health?.FailingStreak ? `${ins.State.Health.FailingStreak} failing` : ins.State.Health?.Status ?? ''} noteTone={ins.State.Health?.FailingStreak ? 'amber' : undefined}>
          {health ? <KV k={`every ${interval(ins.Config.Healthcheck?.Interval)}`} v={health} /> : null}
          {hlog.map((l, i) => (
            <KV key={i} k={`${l.ExitCode === 0 ? 'Pass' : 'Fail'} · ${clock(l.End || l.Start)}`} v={l.Output.trim().split('\n').filter(Boolean).pop() || `exit ${l.ExitCode}`} tone={l.ExitCode === 0 ? undefined : 'red'} />
          ))}
        </GroupList>
      ) : null}
      <GroupList title="Ports" note={ports.length ? String(ports.length) : ''}>
        {ports.length ? ports.map((p) => <KV key={p.a} k={p.b} v={p.a} after={p.href ? <a class="mkvbtn" href={p.href} target="_blank" rel="noopener external">Open</a> : null} />) : <KV k="None" v="No ports" />}
      </GroupList>
      <GroupList title="Networks" note={String(nets.length)}>
        {nets.length ? nets.map(([n, v]) => <KV key={n} k={n} v={v.IPAddress || (ins.State.Running ? '—' : 'no address while stopped')} />) : <KV k="None" v="Not connected to a network" />}
      </GroupList>
      <GroupList title="Environment" note={env.length ? `${env.length}${secrets ? ' · tap to reveal secrets' : ''}` : ''}>
        {env.length ? (
          env.map((e) => {
            const i = e.indexOf('=');
            const k = i < 0 ? e : e.slice(0, i);
            const v = i < 0 ? '' : e.slice(i + 1);
            const secret = SECRET_NAME.test(k);
            const open = !secret || shown.has(k);
            return secret ? (
              <button
                key={k}
                type="button"
                class="mkv"
                aria-label={open ? `${k}: ${v}. Hide` : `${k}: hidden. Reveal`}
                onClick={() => {
                  const s = new Set(shown);
                  if (open) s.delete(k);
                  else s.add(k);
                  setShown(s);
                }}
              >
                <span class="k">{k}</span>
                <span class="v">{open ? v || '""' : '••••••••••••'}</span>
              </button>
            ) : (
              <KV key={k} k={k} v={v || '""'} />
            );
          })
        ) : (
          <KV k="None" v="No environment variables" />
        )}
      </GroupList>
      <GroupList title="Mounts" note={mounts.length ? String(mounts.length) : ''}>
        {mounts.length ? (
          mounts.map((m) => {
            const href = m.Type === 'volume' || m.Type === 'bind' ? mountHref(m, { id: ins.Id, running: ins.State.Running, folders: folders ?? [] }) : null;
            return <KV key={m.Destination} k={`${m.Type === 'volume' ? m.Name : m.Source || m.Type} → ${m.Destination}`} v={`${m.Type} · ${m.RW ? 'read-write' : 'read-only'}`} after={href ? <a class="mkvbtn" href={href}>Browse</a> : null} />;
          })
        ) : (
          <KV k="None" v="No mounts" />
        )}
      </GroupList>
      <GroupList title="Labels" note={labels.length ? String(labels.length) : ''}>
        {labels.length ? (allLabels ? labels : labels.slice(0, 6)).map(([k, v]) => <KV key={k} k={k} v={v || '""'} />) : <KV k="None" v="No labels" />}
        {labels.length > 6 ? (
          <button type="button" class="mkvmore" onClick={() => setAllLabels(!allLabels)}>
            {allLabels ? 'Show fewer' : `Show all ${labels.length}`}
          </button>
        ) : null}
      </GroupList>
    </div>
  );
}
