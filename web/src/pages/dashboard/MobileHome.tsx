// The mobile Home (boards Mobile · Home and Mobile · Quick actions sheet): what needs
// me, with a tap to fix it. The containers' state as one bar, the problems as cards
// that open a sheet of quick actions, CPU, memory and disk, the containers using the
// most memory, space to free and the latest events. One host at a time.
import { useEffect, useState } from 'preact/hooks';
import { hostPath } from '../../lib/api';
import { awayHost, containerHref, currentHost, hostLabel } from '../../lib/hosts';
import { useHostList } from '../../lib/useHostList';
import { useTick } from '../../lib/hooks';
import { bytes, int, pct, plural, time } from '../../lib/format';
import { type Action, type Container, isUp } from '../../lib/containers';
import { type EventRow, type Issue, type Range, breakdown, chartView, counts, diskTone, reclaimTotal, topConsumers } from '../../lib/dashboard';
import { live, logsTopic } from '../../lib/stream';
import { lineLevel } from '../../lib/loglevel';
import { locationHref } from '../../lib/files';
import { Pill } from '../../components/Status';
import { openDialog } from '../../components/Dialog';
import { Sheet } from '../../components/Sheet';
import { DockerUnreachable } from '../../components/States';
import { AlertIcon, CheckIcon, ChevronRight, CloseIcon, FolderIcon, InfoIcon, MenuLinesIcon, TerminalIcon, TrashIcon } from '../../components/icons';
import { runAction } from '../containers/Containers';
import { RemoveDialog } from '../containers/RemoveDialog';
import { ACTION_LABEL, openPrune, useBriefs, useDiskUsage, useMetrics } from './Dashboard';
import { COLOR, LONG, plot } from './UsageChart';

export function MobileHome() {
  const host = currentHost.value;
  const list = useHostList<Container[]>(host, hostPath(host, 'containers'), ['container']);
  useTick(30000);
  if (list.unreachable) {
    return (
      <section class="page" aria-label="Home">
        <DockerUnreachable host={hostLabel(host)} error={list.error?.message ?? undefined} onRetry={list.reload} />
      </section>
    );
  }
  return (
    <div class="mhome">
      <h1 class="sr-only">Home</h1>
      <Summary list={list.data} />
      <Issues host={host} containers={list.data} />
      <Resources host={host} />
      <TopMemory host={host} list={list.data} />
      <Reclaim host={host} />
      <Events host={host} />
      <p class="mfoot">Figures update live while this page is open.</p>
    </div>
  );
}

// ---- the containers at a glance ----

function Summary(props: { list: Container[] | undefined }) {
  const l = props.list;
  const c = l ? counts(l) : undefined;
  const b = l ? breakdown(l) : undefined;
  const bad = !!c?.attention;
  const head = !c ? 'Containers' : bad ? `${int(c.attention)} ${c.attention === 1 ? 'needs' : 'need'} attention` : 'All good';
  const sub = !c ? 'Loading…' : !c.total ? 'No containers yet' : `${int(c.running)} of ${int(c.total)} running · ${int(c.stopped)} stopped`;
  const parts: [keyof NonNullable<typeof b>, string, string][] = [
    ['healthy', 'var(--green)', 'healthy'],
    ['unhealthy', 'var(--amber)', 'unhealthy'],
    ['down', 'var(--red)', 'down'],
    ['stopped', '#3A3E46', 'stopped'],
  ];
  return (
    <a class="msum" href={bad ? '/containers?state=attention' : '/containers'}>
      <span class="msumrow">
        <span class={'mbadge ' + (bad ? 'amber' : 'green')} aria-hidden="true">
          {bad ? <AlertIcon size={22} /> : <CheckIcon size={22} />}
        </span>
        <span class="mtitle">
          <b>{head}</b>
          <span>{sub}</span>
        </span>
        <ChevronRight size={18} />
      </span>
      {b && c?.total ? (
        <>
          <span class="mstack" aria-hidden="true">
            {parts.map(([k, color]) => (b[k] ? <span key={k} style={`flex: ${b[k]}; background: ${color}`} /> : null))}
          </span>
          <span class="mlegend">
            {parts.slice(0, 3).map(([k, color, word]) =>
              k === 'healthy' || b[k] ? (
                <span key={k}>
                  <i style={`background: ${color}`} />
                  {int(b[k])} {word}
                </span>
              ) : null,
            )}
          </span>
        </>
      ) : null}
    </a>
  );
}

// ---- needs attention, and the quick actions sheet ----

/** What the sheet's big button says: a crash loop's Stop ends the restarts. */
function primaryLabel(is: Issue) {
  return is.action === 'stop' && is.kind === 'crashloop' ? 'Stop restarting' : ACTION_LABEL[is.action];
}

function Issues(props: { host: string; containers: Container[] | undefined }) {
  const host = props.host;
  const list = useHostList<Issue[]>(host, hostPath(host, 'attention'), ['container'], 1000);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  /** Runs the issue's action; Remove asks first. */
  const act = async (is: Issue) => {
    if (is.action === 'remove') {
      const c = props.containers?.find((x) => x.id === is.id);
      if (c) openDialog((close) => <RemoveDialog host={host} containers={[c]} onClose={close} onRemoved={() => list.reload()} />);
      return;
    }
    setBusy((b) => ({ ...b, [is.id]: true }));
    await runAction(host, is, is.action as Action);
    setBusy((b) => ({ ...b, [is.id]: false }));
    list.reload();
  };
  const open = (is: Issue) => openDialog((close) => <IssueSheet host={host} is={is} onAct={act} onClose={close} />);
  if (!list.data?.length) return null;
  return (
    <section class="missues" aria-label="Needs attention">
      {list.data.map((is) => (
        <div class="missue" key={is.id}>
          <button type="button" class="mopen" aria-label={`${is.name}: ${is.problem}. Quick actions`} onClick={() => open(is)}>
            <span class={'mbar ' + is.tone} />
            <span class="mtext">
              <span class="mname">
                <b>{is.name}</b>
                <Pill tone={is.tone}>{is.problem}</Pill>
              </span>
              <span class="mdetail">{is.detail}</span>
            </span>
          </button>
          <button type="button" class="mact" disabled={busy[is.id]} onClick={() => act(is)}>
            {busy[is.id] ? <span class="spinner" aria-hidden="true" /> : null}
            {ACTION_LABEL[is.action]}
          </button>
        </div>
      ))}
    </section>
  );
}

interface Line {
  s: 'out' | 'err' | 'mark';
  t: string;
  x: string;
}

/** The container's last few log lines, live. */
function useLastLines(host: string, id: string, n: number) {
  const [lines, setLines] = useState<Line[] | undefined>(undefined);
  useEffect(
    () =>
      live.subscribe(logsTopic(host, id, n), (m) => {
        if (m.type === 'resync') setLines(undefined);
        else if (m.type === 'open') setLines((l) => l ?? []);
        else if (m.type === 'lines') setLines((l) => [...(l ?? []), ...(m.data as Line[]).filter((x) => x.s !== 'mark')].slice(-n));
        else if (m.type === 'gone' || m.type === 'error') setLines((l) => l ?? []);
      }),
    [host, id, n],
  );
  return lines;
}

export function IssueSheet(props: { host: string; is: Issue; onAct: (is: Issue) => Promise<void>; onClose: () => void }) {
  const { host, is, onClose } = props;
  const lines = useLastLines(host, is.id, 3);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      await props.onAct(is);
    } finally {
      setBusy(false);
    }
    onClose();
  };
  const links: [string, preact.ComponentChildren, string][] = [
    ['Logs', <MenuLinesIcon size={20} />, containerHref(is.name, undefined, host)],
    ['Console', <TerminalIcon size={20} />, containerHref(is.name, 'console', host)],
    ['Files', <FolderIcon size={20} />, locationHref('ctr:' + is.id, '/', host)],
    ['Details', <InfoIcon size={20} />, containerHref(is.name, 'details', host)],
  ];
  return (
    <Sheet label={is.name} onClose={onClose} busy={busy} class="missuesheet">
      <div class="qhead">
        <span class="qtitle">
          <span class="mname">
            <b>{is.name}</b>
            <Pill tone={is.tone}>{is.problem}</Pill>
          </span>
          <span class="simage">{is.image}</span>
        </span>
        <button type="button" class="sx" aria-label="Close" disabled={busy} onClick={onClose}>
          <CloseIcon size={16} />
        </button>
      </div>
      <p class="sdetail">{is.detail}</p>
      <div class="slogs">
        <span>Last log lines</span>
        {lines === undefined ? <span class="muted">Loading…</span> : !lines.length ? <span class="muted">No log lines.</span> : null}
        {lines?.map((l, i) => {
          const lvl = lineLevel(l.x);
          return (
            <code key={i} class={lvl === 'err' ? 'red' : lvl === 'warn' ? 'amber' : undefined}>
              {time(l.t, true)} {l.x}
            </code>
          );
        })}
      </div>
      <button type="button" class="sprimary" disabled={busy || !!awayHost.value} title={awayHost.value ? `${awayHost.value.name} is offline` : undefined} onClick={run}>
        {busy ? <span class="spinner" aria-hidden="true" /> : null}
        {primaryLabel(is)}
      </button>
      <nav class="qgrid" aria-label={`Open ${is.name}`}>
        {links.map(([label, icon, href]) => (
          <a key={label} href={href} onClick={onClose}>
            {icon}
            {label}
          </a>
        ))}
      </nav>
    </Sheet>
  );
}

// ---- CPU, memory and disk ----

const RANGES: { value: Range; label: string }[] = [
  { value: '15m', label: '15M' },
  { value: '1h', label: '1H' },
  { value: '24h', label: '24H' },
];

function Resources(props: { host: string }) {
  const [metric, setMetric] = useState<'cpu' | 'memory'>('cpu');
  const [range, setRange] = useState<Range>('1h');
  const { series, error } = useMetrics(props.host, range);
  const n = series?.now ?? null;
  const disk = n?.disk;
  const tone = disk ? diskTone(disk.free, disk.total) : undefined;
  const tile = (label: string, value: string, sub: string, share: number | undefined, color: string, m?: 'cpu' | 'memory', hint?: string) => {
    const body = (
      <>
        <span class="tl">{label}</span>
        <span class="tv">{value}</span>
        <span class="ts">{sub}</span>
        <span class="tb">{share !== undefined ? <span style={`width: ${Math.min(100, Math.max(0, share * 100))}%; background: ${color}`} /> : null}</span>
      </>
    );
    return m ? (
      <button type="button" class="mtile" aria-pressed={metric === m} onClick={() => setMetric(m)} aria-label={`${label} ${value} ${sub}. Show its chart`}>
        {body}
      </button>
    ) : (
      <div class="mtile" title={hint}>
        {body}
      </div>
    );
  };
  const v = chartView(series, metric);
  const { n: count, line, area } = plot(v, series, range, 320, 90);
  const color = COLOR[metric];
  const name = metric === 'cpu' ? 'CPU' : 'Memory';
  const missing = error ?? v.missing ?? (count < 2 ? 'Collecting the first samples…' : undefined);
  return (
    <section class="mres" aria-label="Resources">
      <div class="mtiles">
        {tile('CPU', n ? pct(n.cpu, 0) : '—', n ? `of ${plural(n.ncpu, 'core')}` : '', n ? n.cpu / 100 : undefined, 'var(--blue)', 'cpu')}
        {tile('Memory', n ? bytes(n.mem) : '—', n ? `of ${bytes(n.memTotal)}` : '', n && n.memTotal ? n.mem / n.memTotal : undefined, 'var(--amber)', 'memory')}
        {tile('Disk free', disk ? bytes(disk.free, 0) : '—', disk ? `of ${bytes(disk.total, 0)}` : '', disk && disk.total ? 1 - disk.free / disk.total : undefined, tone ? `var(--${tone})` : 'var(--green)', undefined, disk ? undefined : series?.diskHint)}
      </div>
      <div class="mcard mchart">
        <span class="mchead">
          <b>
            {name} · last {range}
          </b>
          <span>{v.stats}</span>
        </span>
        <div class="mplot">
          <svg viewBox="0 0 320 90" preserveAspectRatio="none" role="img" aria-label={`${name} over the last ${LONG[range]}`}>
            <path d="M0 30H320M0 60H320" stroke="#1E2025" vector-effect="non-scaling-stroke" />
            {count > 1 ? (
              <>
                <polygon points={area} fill={color} fill-opacity="0.12" />
                <polyline points={line} fill="none" stroke={color} stroke-width="2" vector-effect="non-scaling-stroke" stroke-linejoin="round" />
              </>
            ) : null}
          </svg>
          {missing ? <p>{missing}</p> : null}
        </div>
        <div role="group" aria-label="Range" class="mranges">
          {RANGES.map((r) => (
            <button key={r.value} type="button" aria-pressed={r.value === range} onClick={() => setRange(r.value)}>
              {r.label}
            </button>
          ))}
        </div>
      </div>
    </section>
  );
}

// ---- using the most memory ----

function TopMemory(props: { host: string; list: Container[] | undefined }) {
  const stats = useBriefs(props.host);
  const rows = props.list && stats ? topConsumers(props.list, stats, 'memory', 4) : undefined;
  if (rows && !rows.length && props.list?.every((c) => !isUp(c.kind))) return null;
  return (
    <section class="mcard mtop" aria-label="Using the most memory">
      <span class="mchead">
        <b>Using the most memory</b>
        <a href="/containers">All</a>
      </span>
      {!rows ? <p class="mempty">Measuring…</p> : null}
      {rows?.map((r) => (
        <a key={r.id} class={'mtrow' + (r.near ? ' near' : '')} href={containerHref(r.name)} title={r.near ? 'At 80% of its memory limit or more' : undefined}>
          <span class="mtname">
            <span>{r.name}</span>
            <span class="mono">{r.memText}</span>
          </span>
          <span class="mtbar">
            <span style={`width: ${Math.max(4, r.share * 100)}%`} />
          </span>
        </a>
      ))}
    </section>
  );
}

// ---- reclaimable space ----

function Reclaim(props: { host: string }) {
  const { u, err, calculating, recalc } = useDiskUsage(props.host);
  const parts = u
    ? [u.images.count ? 'Unused images' : '', u.buildCache.size ? 'build cache' : '', u.stopped.count ? plural(u.stopped.count, 'stopped container') : ''].filter(Boolean)
    : [];
  const head = calculating ? 'Calculating…' : u ? `${bytes(reclaimTotal(u))} can be freed` : 'Space to free';
  const sub = err || (calculating ? 'It can take a while on a busy machine.' : u ? (parts.length ? cap(parts.join(', ')) : 'Nothing unused but volumes') : 'Not calculated yet');
  return (
    <section class="mcard mreclaim" aria-label="Reclaimable space">
      <span class="mbadge blue" aria-hidden="true">
        {calculating ? <span class="spinner" /> : <TrashIcon size={20} />}
      </span>
      <span class="mtitle">
        <b>{head}</b>
        <span class={err ? 'red' : undefined}>{sub}</span>
      </span>
      {u && !calculating ? (
        <button type="button" class="mlink" onClick={() => openPrune(props.host, u)}>
          Review
        </button>
      ) : (
        <button type="button" class="mlink" disabled={calculating} onClick={recalc}>
          Calculate
        </button>
      )}
    </section>
  );
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// ---- recent events ----

const TONE: Record<EventRow['tone'], string> = { good: 'var(--green)', warn: 'var(--amber)', bad: 'var(--red)', info: 'var(--blue)', muted: '#5B616B' };

function Events(props: { host: string }) {
  const ev = useHostList<EventRow[]>(props.host, hostPath(props.host, 'events/recent?n=5'), ['container', 'image', 'volume'], 600);
  return (
    <section class="mcard mevents" aria-label="Recent events">
      <span class="mchead">
        <b>Recent events</b>
        <a href="/settings/activity">All</a>
      </span>
      <ol>
        {ev.data && !ev.data.length ? <li class="mempty">No state changes yet.</li> : null}
        {ev.data?.slice(0, 5).map((e) => (
          <li key={e.seq}>
            <i style={`background: ${TONE[e.tone]}`} />
            <span class="eo">
              <b>{e.object}</b> <span>{e.what}</span>
            </span>
            <span class="et">{time(e.t)}</span>
          </li>
        ))}
      </ol>
    </section>
  );
}
