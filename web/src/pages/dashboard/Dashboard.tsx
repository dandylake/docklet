// Dashboard (board 01): is anything wrong, and what needs me? Host strip, usage chart,
// top consumers, events, needs attention and reclaimable space. Full lists live on
// their own pages.
import { HostSwitcher } from '../../components/HostSwitcher';
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, get, hostPath, post } from '../../lib/api';
import { containerHref, currentHost, dotTone, hostById, hostLabel, isAway, showingAll } from '../../lib/hosts';
import { AllHostsDashboard } from './AllHosts';
import { live } from '../../lib/stream';
import { useHostList } from '../../lib/useHostList';
import { useTick } from '../../lib/hooks';
import { ago, bytes, fullTime, int, pct, plural, time } from '../../lib/format';
import { type Container, type Action } from '../../lib/containers';
import { onJobDone, runningJob } from '../../lib/jobs';
import {
  type Brief,
  type DiskUsage,
  type EventRow,
  type Issue,
  type Metric,
  type MetricsNow,
  type MetricsPoint,
  type Range,
  type Series,
  RANGE_MS,
  counts,
  diskTone,
  reclaimTotal,
  sinceShort,
  topConsumers,
} from '../../lib/dashboard';
import { Pill } from '../../components/Status';
import { openDialog } from '../../components/Dialog';
import { DockerUnreachable } from '../../components/States';
import { runAction } from '../containers/Containers';
import { RemoveDialog } from '../containers/RemoveDialog';
import { Segs, UsageChart } from './UsageChart';
import { PruneDialog } from './PruneDialog';
import { settings } from '../../lib/settings';
import { narrow } from '../../lib/viewport';
import { MobileHome } from './MobileHome';

export function Dashboard() {
  // A phone shows one host: All hosts' strips and table don't fit on it.
  if (narrow.value) return <MobileHome />;
  return showingAll() ? <AllHostsDashboard /> : <HostDashboard />;
}

function HostDashboard() {
  const host = currentHost.value;
  const list = useHostList<Container[]>(host, hostPath(host, 'containers'), ['container']);
  const [metric, setMetric] = useState<Metric>('cpu');
  const [range, setRange] = useState<Range>('1h');
  const { series, error: metricsError } = useMetrics(host, range);
  useTick(30000);

  if (list.unreachable) {
    return (
      <section class="page" aria-label="Dashboard">
        <DockerUnreachable host={hostLabel(host)} error={list.error?.message ?? undefined} onRetry={list.reload} />
      </section>
    );
  }
  return (
    <div class="dash">
      <HostStrip host={host} list={list.data} now={series?.now ?? null} diskHint={series?.diskHint} />
      <div class="drow">
        <UsageChart series={series} error={metricsError} metric={metric} range={range} onMetric={setMetric} onRange={setRange} />
        <TopConsumers host={host} list={list.data} ncpu={series?.now?.ncpu} />
        <Events host={host} />
      </div>
      <div class="drow">
        <NeedsAttention host={host} containers={list.data} />
        <Reclaimable host={host} />
      </div>
    </div>
  );
}

// ---- metrics ----

/** The history for a range, kept current from the metrics/{host} topic. */
export function useMetrics(host: string, range: Range) {
  const [series, setSeries] = useState<Series | undefined>(undefined);
  const [error, setError] = useState<string | undefined>(undefined);
  const minute = useRef(0);
  useEffect(() => {
    let alive = true;
    const load = () =>
      get<Series>(hostPath(host, `metrics?range=${range}`))
        .then((s) => {
          if (!alive) return;
          const last = s.points[s.points.length - 1];
          minute.current = last ? Math.floor(last[0] / 60_000) : 0;
          setSeries(s);
          setError(undefined);
        })
        .catch((e) => alive && setError((e as ApiError).message));
    setSeries(undefined);
    load();
    const off = live.subscribe(`metrics/${host}`, (m) => {
      if (m.type === 'resync') return void load();
      if (m.type !== 'sample') return;
      const n = m.data as MetricsNow;
      if (range === '24h') {
        // The agent averages each minute; fetch again when a new one starts.
        setSeries((prev) => prev && { ...prev, now: n });
        if (Math.floor(n.t / 60_000) !== minute.current) {
          minute.current = Math.floor(n.t / 60_000);
          load();
        }
        return;
      }
      setSeries((prev) => {
        if (!prev) return prev;
        const last = prev.points[prev.points.length - 1];
        if (last && n.t <= last[0]) return { ...prev, now: n };
        const p: MetricsPoint = [n.t, n.cpu, n.mem, n.netIn, n.netOut];
        const cut = n.t - RANGE_MS[range];
        return { ...prev, now: n, points: [...prev.points.filter((x) => x[0] > cut), p] };
      });
    });
    return () => {
      alive = false;
      off();
    };
  }, [host, range]);
  return { series, error };
}

// ---- host strip ----

/**
 * The host's name and figures. link: one of All hosts' strips, which opens that
 * host's dashboard; an away host's is dimmed, with when it was last seen.
 */
export function HostStrip(props: { host: string; list: Container[] | undefined; now: MetricsNow | null; diskHint?: string; link?: boolean }) {
  const h = hostById(props.host);
  const away = isAway(h);
  const st = h?.status;
  const c = props.list ? counts(props.list) : undefined;
  const n = props.now;
  const disk = n?.disk;
  const tone = disk ? diskTone(disk.free, disk.total) : undefined;
  const kpis: [string, string, string | undefined, string?][] = [
    ['Running', c ? `${int(c.running)} / ${int(c.total)}` : '—', 'var(--green)'],
    ['Needs attention', c ? int(c.attention) : '—', c?.attention ? 'var(--amber)' : 'var(--muted)'],
    ['Stopped', c ? int(c.stopped) : '—', 'var(--muted)'],
    ['CPU', n ? pct(n.cpu) : '—', undefined],
    ['Memory', n ? memOf(n.mem, n.memTotal) : '—', undefined],
    ['Disk free', disk ? `${bytes(disk.free, 0)} of ${bytes(disk.total, 0)}` : '—', tone ? `var(--${tone})` : undefined, disk ? undefined : props.diskHint],
  ];
  const sub = h?.local === false ? (away ? `Remote · last seen ${ago(h.lastSeen)}` : 'Remote') : 'Local';
  const body = (
    <>
      <div class="hostid">
        <span class="havatar" aria-hidden="true">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
            <rect x="3" y="4" width="18" height="7" rx="1.5" />
            <rect x="3" y="13" width="18" height="7" rx="1.5" />
            <path d="M7 7.5h.01M7 16.5h.01" />
          </svg>
        </span>
        <span class="hname">
          <b>{props.link ? hostLabel(props.host) : <HostSwitcher host={props.host} all />}</b>
          <span>
            <span class="dot" style={`background: var(--${h ? dotTone(h) : 'green'})`} />
            {sub}
            {st?.dockerVersion && !away ? ` · Docker ${st.dockerVersion}` : ''}
          </span>
        </span>
      </div>
      {kpis.map(([label, value, color, hint]) => (
        <div class="kpi" key={label} title={hint}>
          <span>{label}</span>
          <span style={color ? `color: ${color}` : undefined}>{value}</span>
        </div>
      ))}
    </>
  );
  if (props.link) {
    return (
      <a class={'hoststrip link' + (away ? ' away' : '')} href={`/?host=${encodeURIComponent(props.host)}`} aria-label={`${hostLabel(props.host)}: open its dashboard`}>
        {body}
      </a>
    );
  }
  return (
    <section class="hoststrip" aria-label="Host summary">
      {body}
    </section>
  );
}

/** "6.1 / 15.5 GB" */
function memOf(used: number, total: number) {
  const a = bytes(used);
  const b = bytes(total);
  return a.endsWith(' GB') && b.endsWith(' GB') ? `${a.slice(0, -3)} / ${b}` : `${a} / ${b}`;
}

// ---- top consumers ----

/** Every container's CPU and memory now, from the stats/{host} topic; undefined until the first. */
export function useBriefs(host: string) {
  const [stats, setStats] = useState<Record<string, Brief> | undefined>(undefined);
  useEffect(() => {
    setStats(undefined);
    return live.subscribe(`stats/${host}`, (m) => {
      if (m.type === 'stats') setStats(m.data ?? {});
    });
  }, [host]);
  return stats;
}

function TopConsumers(props: { host: string; list: Container[] | undefined; ncpu?: number }) {
  const [by, setBy] = useState<'cpu' | 'memory'>('memory');
  const stats = useBriefs(props.host);
  const rows = props.list && stats ? topConsumers(props.list, stats, by) : undefined;
  return (
    <section class="dpanel top" aria-label="Top consumers">
      <div class="dhead">
        <h2>Top consumers</h2>
        <Segs
          label="Sort by"
          value={by}
          onChange={setBy}
          options={[
            { value: 'cpu', label: 'CPU' },
            { value: 'memory', label: 'Memory' },
          ]}
        />
      </div>
      <div class="tcols" aria-hidden="true">
        <span>Container</span>
        <span>CPU</span>
        <span>Mem / limit</span>
      </div>
      <div class="trows" role="list">
        {!rows ? <p class="dnote">Measuring…</p> : !rows.length ? <p class="dnote">Nothing is running.</p> : null}
        {rows?.map((r) => (
          <div role="listitem" class={'trow' + (r.near ? ' near' : '')} key={r.id}>
            <span class="tbar" style={`width: ${Math.max(3, r.share * 100)}%`} />
            <a class="tname" href={containerHref(r.name)}>
              {r.name}
            </a>
            <span class="tcpu">{pct(r.cpu)}</span>
            <span class="tmem" title={r.near ? 'At 80% of its memory limit or more' : undefined}>
              {r.memText}
            </span>
          </div>
        ))}
      </div>
      <p class="dfoot">CPU is a share of the whole machine{props.ncpu ? ` (${plural(props.ncpu, 'core')} = 100%)` : ''}.</p>
    </section>
  );
}

// ---- events ----

function hhmm(t: number) {
  return time(t);
}

function Events(props: { host: string }) {
  const ev = useHostList<EventRow[]>(props.host, hostPath(props.host, 'events/recent?n=50'), ['container', 'image', 'volume'], 600);
  return (
    <section class="dpanel events" aria-label="Events">
      <div class="dhead tall">
        <h2>Events</h2>
        <span class="muted-dot">
          <span class="dot" style="background: var(--green)" />
          State changes only
        </span>
      </div>
      <ol class={'erows' + (settings.value.timeFormat === '12h' ? ' h12' : '')}>
        {ev.data && !ev.data.length ? <li class="dnote">No state changes yet.</li> : null}
        {ev.data?.map((e) => (
          <li key={e.seq} title={fullTime(e.t)}>
            <span class="et">{hhmm(e.t)}</span>
            <span class="eo">{e.object}</span>
            <span class={'ew ' + e.tone}>{e.what}</span>
          </li>
        ))}
      </ol>
    </section>
  );
}

// ---- needs attention ----

export const ACTION_LABEL: Record<Issue['action'], string> = { stop: 'Stop', restart: 'Restart', remove: 'Remove…' };

function NeedsAttention(props: { host: string; containers: Container[] | undefined }) {
  const list = useHostList<Issue[]>(props.host, hostPath(props.host, 'attention'), ['container'], 1000);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const issues = list.data;
  const act = async (is: Issue) => {
    if (is.action === 'remove') {
      const c = props.containers?.find((x) => x.id === is.id);
      if (c) openDialog((close) => <RemoveDialog host={props.host} containers={[c]} onClose={close} onRemoved={() => list.reload()} />);
      return;
    }
    setBusy((b) => ({ ...b, [is.id]: true }));
    await runAction(props.host, is, is.action as Action);
    setBusy((b) => ({ ...b, [is.id]: false }));
    list.reload();
  };
  return <AttentionPanel items={issues?.map((is) => ({ host: props.host, is }))} busy={busy} onAct={(_, is) => act(is)} />;
}

/** Needs attention's table. showHost: All hosts' merged list, with a Host column. */
export function AttentionPanel(props: { items: { host: string; is: Issue }[] | undefined; showHost?: boolean; busy: Record<string, boolean>; onAct: (host: string, is: Issue) => void }) {
  const { items, busy } = props;
  return (
    <section class="dpanel attention" aria-label="Needs attention">
      <div class="dhead tall start">
        <h2>Needs attention</h2>
        {items?.length ? <span class="count">{int(items.length)}</span> : null}
      </div>
      {items && !items.length ? (
        <p class="dnote pad">Nothing needs attention. Crash loops, out-of-memory kills, failing health checks and non-zero exits show up here.</p>
      ) : (
        <div class="ascroll">
          <table class="atable">
            <thead>
              <tr>
                <th>Container</th>
                {props.showHost ? <th>Host</th> : null}
                <th>Problem</th>
                <th>Detail</th>
                <th class="r">Restarts</th>
                <th>Since</th>
                <th class="r">Actions</th>
              </tr>
            </thead>
            <tbody>
              {items?.map(({ host, is }) => (
                <tr key={host + '/' + is.id} class={props.showHost && isAway(hostById(host)) ? 'away' : undefined}>
                  <td class="aname">
                    <a href={containerHref(is.name, undefined, host)}>{is.name}</a>
                    <div>{is.image}</div>
                  </td>
                  {props.showHost ? <td class="nowrap">{hostLabel(host)}</td> : null}
                  <td>
                    <Pill tone={is.tone}>{is.problem}</Pill>
                  </td>
                  <td class="adetail">{is.detail}</td>
                  <td class={'r mono' + (is.restarts > 2 ? ' red' : '')}>{int(is.restarts)}</td>
                  <td class="mono" title={is.since ? fullTime(is.since) : undefined}>
                    {sinceShort(is.since)}
                  </td>
                  <td class="r nowrap">
                    <a class="btn xs" href={containerHref(is.name, 'logs', host)}>
                      Logs
                    </a>
                    <button type="button" class="btn xs solid" disabled={busy[is.id] || (props.showHost && isAway(hostById(host)))} onClick={() => props.onAct(host, is)}>
                      {busy[is.id] ? <span class="spinner" aria-hidden="true" /> : null}
                      {ACTION_LABEL[is.action]}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

// ---- reclaimable space ----

/** The host's reclaimable space: the last calculation, whether one is running, and starting one. */
export function useDiskUsage(host: string) {
  const [u, setU] = useState<DiskUsage | undefined>(undefined);
  const [err, setErr] = useState('');
  const load = () =>
    get<DiskUsage>(hostPath(host, 'diskusage'))
      .then((x) => (setU(x), setErr('')))
      .catch((e) => setErr((e as ApiError).message));
  useEffect(() => {
    setU(undefined);
    load();
    return onJobDone(host, 'diskusage', (j) => (j.state === 'failed' ? setErr(j.error ?? 'Calculating disk usage failed.') : load()));
  }, [host]);
  const calculating = !!runningJob(host, 'diskusage');
  const recalc = () => {
    setErr('');
    post(hostPath(host, 'diskusage')).catch((e) => setErr((e as ApiError).message));
  };
  return { u: u && u.at > 0 ? u : undefined, err, calculating, recalc };
}

/** Opens Review and prune for the host's last calculation. */
export function openPrune(host: string, u: DiskUsage) {
  openDialog((close) => <PruneDialog host={host} hostName={hostById(host)?.status.name || hostLabel(host)} usage={u} onClose={close} />);
}

function Reclaimable(props: { host: string }) {
  const host = props.host;
  const { u, err, calculating, recalc } = useDiskUsage(host);
  const has = !!u;
  const rows: [string, number | null, number][] = has
    ? [
        ['Unused images', u.images.count, u.images.size],
        ['Build cache', null, u.buildCache.size],
        ['Stopped containers', u.stopped.count, u.stopped.size],
        ['Unused volumes', u.volumes.count, u.volumes.size],
      ]
    : [];
  return (
    <section class="dpanel reclaim" aria-label="Reclaimable space">
      <div class="dhead tall">
        <h2>Reclaimable space</h2>
        <button type="button" class="linkbtn" onClick={recalc} disabled={calculating}>
          {has ? 'Recalculate' : 'Calculate'}
        </button>
      </div>
      <div class="rtotal">
        <span class="rbig">{has ? bytes(reclaimTotal(u)) : '—'}</span>
        <span class="rcap">
          {calculating ? (
            <>
              <span class="spinner" aria-hidden="true" /> Calculating…
            </>
          ) : has ? (
            `+ ${bytes(u.volumes.size)} in volumes · ${ago(u.at)}`
          ) : (
            'Not calculated yet. It can take a while on a busy machine.'
          )}
        </span>
      </div>
      {rows.map(([label, n, size]) => (
        <div class="rrow" key={label}>
          <span>{label}</span>
          <span class="rn">{n ? int(n) : ''}</span>
          <span class="rs">{bytes(size)}</span>
        </div>
      ))}
      {err ? <p class="dnote red pad">{err}</p> : null}
      <div class="rfoot">
        <p>Unused volumes are left out unless you tick them, because removing them deletes data.</p>
        <button
          type="button"
          class="btn"
          disabled={!has || calculating}
          title={!has ? 'Calculate first' : undefined}
          onClick={() => openPrune(host, u!)}
        >
          Review and prune…
        </button>
      </div>
    </section>
  );
}
