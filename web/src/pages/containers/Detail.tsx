// Container detail (board 03): summary with live KPIs, the Logs, Console, Stats and
// Details tabs, and the health check, ports, mounts, networks and labels sidebar.
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, dockerPath, get, hostPath } from '../../lib/api';
import { DOCKLET_SELF, containerHref, currentHost, hostById, hostLabel, isDocklet, manyHosts, withHost } from '../../lib/hosts';
import { live } from '../../lib/stream';
import { navigate } from '../../lib/router';
import { copyText, useTick } from '../../lib/hooks';
import { bytes, clock, duration, memPair, pct, shortId, stamp } from '../../lib/format';
import { type Action, ING, isUp, kindLabel, portURL } from '../../lib/containers';
import { type Inspect, asContainer, classify, healthTest, interval, nameOf, project, restartPolicy, shellJoin } from '../../lib/inspect';
import { useStats } from '../../lib/useStats';
import { pullAndRecreate } from '../../lib/run';
import { Tabs } from '../../components/Tabs';
import { Pill } from '../../components/Status';
import { MenuButton } from '../../components/Menu';
import { openDialog } from '../../components/Dialog';
import { notify } from '../../components/Toasts';
import { DockerUnreachable, EmptyState, LoadError } from '../../components/States';
import { exportUrl, locationHref, mountHref, startDownload } from '../../lib/files';
import { locations, refreshLocations } from '../files/Files';
import { runAction } from './Containers';
import { RemoveDialog } from './RemoveDialog';
import { LogsTab } from './LogsTab';
import { ConsoleTab } from './ConsoleTab';
import { StatsTab } from './StatsTab';
import { MobileDetail } from './MobileDetail';
import { MobilePage } from '../../components/MobilePage';
import { narrow } from '../../lib/viewport';

const TABS = [
  { key: 'logs', label: 'Logs' },
  { key: 'console', label: 'Console' },
  { key: 'stats', label: 'Stats' },
  { key: 'details', label: 'Details' },
];

export function ContainerDetail(props: { name: string; tab?: string }) {
  const host = currentHost.value;
  const [ins, setIns] = useState<Inspect | undefined>(undefined);
  const [err, setErr] = useState<ApiError | undefined>(undefined);
  const [gone, setGone] = useState(false);
  const [busy, setBusy] = useState<Action | null>(null);
  const idRef = useRef<string | undefined>(undefined);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useTick(30000);

  const load = async () => {
    try {
      const i = await get<Inspect>(dockerPath(host, `containers/${encodeURIComponent(props.name)}/json`));
      idRef.current = i.Id;
      setIns(i);
      setErr(undefined);
      setGone(false);
    } catch (e) {
      const a = e as ApiError;
      if (a.status === 404 && idRef.current) setGone(true);
      setErr(a);
    }
  };

  useEffect(() => {
    setIns(undefined);
    setErr(undefined);
    setGone(false);
    idRef.current = undefined;
    load();
    const offEv = live.subscribe(`events/${host}`, (m) => {
      if (m.type === 'resync') return void load();
      const d = m.data;
      if (m.type !== 'docker' || d?.type !== 'container') return;
      if (d.id !== idRef.current && d.name !== props.name) return;
      if (d.action === 'destroy') {
        setGone(true);
        return;
      }
      clearTimeout(timer.current);
      timer.current = setTimeout(load, 200);
    });
    let was = hostById(host)?.status.reachable ?? true;
    const offHost = live.subscribe(`host/${host}`, (m) => {
      if (m.type !== 'status') return;
      if (m.data?.reachable && !was) load();
      was = !!m.data?.reachable;
    });
    return () => {
      clearTimeout(timer.current);
      offEv();
      offHost();
    };
  }, [host, props.name]);

  const kind = ins ? classify(ins.State).kind : undefined;
  const up = kind ? isUp(kind) : false;
  const points = useStats(host, ins?.Id, !!kind && isUp(kind) && kind !== 'paused');
  const hname = hostLabel(host);
  const phone = narrow.value;
  // On a phone the states below sit under a page header with the way back.
  const frame = (body: preact.ComponentChildren, busy = false) =>
    phone ? (
      <MobilePage title={props.name} back={{ href: withHost('/containers', host), label: 'Containers' }}>
        {busy ? <p class="mempty mpad">Loading…</p> : body}
      </MobilePage>
    ) : (
      <section class="page" aria-label="Container" aria-busy={busy || undefined}>
        {body}
      </section>
    );

  if (err?.unreachable || hostById(host)?.status.reachable === false) {
    return frame(<DockerUnreachable host={hname} error={err?.message} onRetry={load} />);
  }
  if (gone) {
    return frame(
      <EmptyState title={`${props.name} was removed`} action={<a class="btn" href="/containers">Back to containers</a>}>
        It no longer exists on {hname}.
      </EmptyState>,
    );
  }
  if (err && !ins) {
    return frame(
      err.status === 404 ? (
        <EmptyState title={`No container called ${props.name}`} action={<a class="btn" href="/containers">Back to containers</a>}>
          There's no container with that name or ID on {hname}.
        </EmptyState>
      ) : (
        <LoadError title="Couldn't load this container" message={err.message} onRetry={load} />
      ),
    );
  }
  if (!ins || !kind) return frame(null, true);
  if (phone) {
    const t = TABS.some((x) => x.key === props.tab) ? props.tab! : 'logs';
    return <MobileDetail host={host} name={props.name} tab={t} ins={ins} kind={kind} points={points} reload={load} />;
  }

  const c = asContainer(ins);
  const name = nameOf(ins);
  const k = kindLabel(c);
  const proj = project(ins);
  // Part of Docklet: it doesn't stop, remove, update or take console commands from the panel.
  const self = isDocklet(host, { id: ins.Id, project: project(ins) });
  const tab = TABS.some((t) => t.key === props.tab) ? props.tab! : 'logs';
  const last = points.length ? points[points.length - 1].s : undefined;
  const limit = ins.HostConfig.Memory ?? 0;
  const near = last && limit > 0 && last.mem / limit >= 0.8;
  const started = new Date(ins.State.StartedAt).getTime();

  const act = async (a: Action) => {
    setBusy(a);
    await runAction(host, { id: ins.Id, name }, a);
    setBusy(null);
    load();
  };
  const toggle: Action = kind === 'paused' ? 'unpause' : up || kind === 'crashloop' ? 'stop' : 'start';
  const toggleLabel = { stop: 'Stop', start: 'Start', unpause: 'Resume' }[toggle as 'stop' | 'start' | 'unpause'];

  const kpis: [string, string, string?][] = [
    ['CPU', up && last ? pct(last.cpu) : '—'],
    ['Memory', up && last ? (limit ? memPair(last.mem, limit) : bytes(last.mem)) : limit ? `limit ${bytes(limit)}` : '—', near ? 'var(--amber)' : undefined],
    ['Net in / out', up && last ? `${bytes(last.netRx)} / ${bytes(last.netTx)}` : '—'],
    ['Uptime', up && started > 0 ? duration(Date.now() - started) : '—'],
    ['Restarts', String(ins.RestartCount), ins.RestartCount > 2 ? 'var(--red)' : undefined],
    ['Restart policy', restartPolicy(ins)],
  ];

  return (
    <div class="detail">
      <section class="summary" aria-label="Container summary">
        <div class="top">
          <div class="who">
            <span class="crumb">
              {manyHosts() ? <>{hname} / </> : null}
              <a href={withHost('/containers')}>Containers</a>
              {proj ? ` / ${proj}` : ''}
            </span>
            <div class="line">
              <h1>{name}</h1>
              <Pill tone={k.tone}>{busy ? ING[busy] + '…' : k.word}</Pill>
              <span class="img">
                {ins.Config.Image} · {shortId(ins.Id)}
              </span>
            </div>
          </div>
          <div class="buttons">
            <button type="button" class="btn" disabled={!!busy || !up} onClick={() => act('restart')}>
              {busy === 'restart' ? <span class="spinner" aria-hidden="true" /> : null}
              Restart
            </button>
            <button type="button" class="btn" disabled={!!busy || (self && toggle === 'stop')} title={self && toggle === 'stop' ? DOCKLET_SELF : undefined} onClick={() => act(toggle)}>
              {busy === toggle ? <span class="spinner" aria-hidden="true" /> : null}
              {toggleLabel}
            </button>
            {ins.State.Running ? (
              <a class="btn" href={locationHref('ctr:' + ins.Id)}>
                Browse files
              </a>
            ) : (
              <button type="button" class="btn" disabled title="Start it to browse its files. Download its filesystem from the ⋯ menu.">
                Browse files
              </button>
            )}
            <MenuButton
              class="btn icon"
              label={`More actions for ${name}`}
              items={[
                { label: 'Copy ID', onSelect: () => copyText(ins.Id).then((ok) => ok && notify.ok('Copied the container ID', shortId(ins.Id))) },
                { label: 'Download logs', onSelect: () => (location.href = hostPath(host, `containers/${encodeURIComponent(ins.Id)}/logs?download=1&tail=all&timestamps=1`)) },
                { label: 'Download filesystem (.tar)', onSelect: () => startDownload(exportUrl(host, ins.Id), name + '.tar') },
                // A Compose container only: recreating it means redeploying its project.
                ...(proj && !self ? ['sep' as const, { label: 'Pull image and recreate', onSelect: () => pullAndRecreate(host, ins.Config.Image, proj) }] : []),
                'sep',
                {
                  label: 'Remove…',
                  danger: true,
                  disabled: self,
                  title: self ? DOCKLET_SELF : undefined,
                  onSelect: () => openDialog((close) => <RemoveDialog host={host} containers={[c]} onClose={close} onRemoved={() => navigate('/containers')} />),
                },
              ]}
            />
          </div>
        </div>
        <div class="kpis">
          {kpis.map(([label, value, color]) => (
            <div key={label}>
              <span>{label}</span>
              <span style={color ? `color: ${color}` : undefined}>{value}</span>
            </div>
          ))}
        </div>
      </section>
      <div class="dbody">
        <section class="tools" aria-label="Container tools">
          <Tabs label="Container tools" current={tab} items={TABS.map((t) => ({ ...t, href: containerHref(props.name, t.key === 'logs' ? undefined : t.key) }))} />
          {tab === 'logs' ? <LogsTab host={host} id={ins.Id} name={name} /> : null}
          {tab === 'console' && self ? (
            <EmptyState title="No console for Docklet's containers">
              A command here could stop Docklet or cut this page off. Run it on the host instead, with docker exec.
            </EmptyState>
          ) : null}
          {tab === 'console' && !self ? <ConsoleTab host={host} id={ins.Id} name={name} running={kind !== 'paused' && up} defaultUser={ins.Config.User || 'root'} defaultDir={ins.Config.WorkingDir || '/'} /> : null}
          {tab === 'stats' ? <StatsTab points={points} running={up} name={name} memLimit={limit} /> : null}
          {tab === 'details' ? <DetailsTab ins={ins} /> : null}
        </section>
        <aside class="dside" aria-label="Container facts">
          <HealthCard ins={ins} />
          <PortsCard ins={ins} />
          <MountsCard ins={ins} host={host} />
          <NetworksCard ins={ins} />
          <LabelsCard ins={ins} />
        </aside>
      </div>
    </div>
  );
}

function ymdhm(t: string) {
  return stamp(t, 'min') || '—';
}

function DetailsTab({ ins }: { ins: Inspect }) {
  const [reveal, setReveal] = useState(false);
  const env = ins.Config.Env ?? [];
  const labels = ins.Config.Labels ?? {};
  const proj = labels['com.docker.compose.project'];
  const rows: [string, preact.ComponentChildren][] = [
    ['Container ID', ins.Id],
    ['Image', `${ins.Config.Image} (${ins.Image.replace(/^(sha256:)?(.{12}).*$/, 'sha256:$2')}…)`],
    ['Created', ymdhm(ins.Created)],
    ['Started', ymdhm(ins.State.StartedAt)],
  ];
  if (!ins.State.Running && ymdhm(ins.State.FinishedAt) !== '—') rows.push(['Finished', `${ymdhm(ins.State.FinishedAt)} · exit ${ins.State.ExitCode}${ins.State.OOMKilled ? ' · OOM killed' : ''}`]);
  rows.push(['Command', shellJoin(ins.Config.Cmd)], ['Entrypoint', shellJoin(ins.Config.Entrypoint)], ['Restart policy', restartPolicy(ins)], ['Memory limit', ins.HostConfig.Memory ? bytes(ins.HostConfig.Memory) : 'None']);
  if (proj) {
    const svc = labels['com.docker.compose.service'];
    const file = labels['com.docker.compose.project.config_files'];
    rows.push(['Compose', [`project ${proj}`, svc && `service ${svc}`, file].filter(Boolean).join(' · ')]);
  }
  rows.push([
    'Environment',
    !env.length ? (
      'None'
    ) : reveal ? (
      <span class="envs">
        {env.map((e) => (
          <span key={e}>{e}</span>
        ))}
      </span>
    ) : (
      `${env.map((e) => e.split('=')[0]).join(' · ')} (${env.length})`
    ),
  ]);
  return (
    <div class="dtable">
      {rows.map(([k, v]) => (
        <div class="r" key={k}>
          <span>{k}</span>
          <span>{v}</span>
        </div>
      ))}
      {env.length ? (
        <span class="foot">
          {reveal ? 'Environment values are shown. ' : 'Environment values are hidden. '}
          <button type="button" class="btn link" style="font-size: 12px; font-weight: 400" onClick={() => setReveal(!reveal)}>
            {reveal ? 'Hide' : 'Reveal'}
          </button>
        </span>
      ) : null}
    </div>
  );
}

function HealthCard({ ins }: { ins: Inspect }) {
  const test = healthTest(ins.Config.Healthcheck?.Test);
  const h = ins.State.Health;
  if (!test && !h) return null;
  const log = [...(h?.Log ?? [])].reverse();
  const streak = h?.FailingStreak ?? 0;
  const status = !ins.State.Running ? (
    <span class="muted" style="font-size: 12px">
      Not running
    </span>
  ) : streak > 0 ? (
    <span class="amber" style="font-size: 12px">
      {streak === 1 ? '1 failure' : `${streak} failures in a row`}
    </span>
  ) : h?.Status === 'starting' ? (
    <span class="muted" style="font-size: 12px">
      Starting
    </span>
  ) : (
    <span class="green" style="font-size: 12px">
      Healthy
    </span>
  );
  return (
    <section class="card" aria-label="Health check">
      <div class="head">
        <h2>Health check</h2>
        {status}
      </div>
      {test ? (
        <span class="mono muted" style="font-size: 11px; overflow-wrap: anywhere">
          {test} · every {interval(ins.Config.Healthcheck?.Interval)}
        </span>
      ) : null}
      {log.map((l, i) => {
        const msg = l.Output.trim().split('\n').filter(Boolean).pop() || `exit ${l.ExitCode}`;
        return (
          <div class="hc" key={i}>
            <span style={`color: var(--${l.ExitCode === 0 ? 'green' : 'red'})`}>{l.ExitCode === 0 ? 'Pass' : 'Fail'}</span>
            <span>{clock(l.End || l.Start)}</span>
            <span title={l.Output.trim()}>{msg}</span>
          </div>
        );
      })}
      {!log.length ? <span class="none">No checks yet.</span> : null}
    </section>
  );
}

function PortsCard({ ins }: { ins: Inspect }) {
  const items: { a: string; b: string; href?: string }[] = [];
  const seen = new Set<string>();
  for (const [key, binds] of Object.entries(ins.NetworkSettings.Ports ?? {})) {
    const proto = key.split('/')[1] ?? 'tcp';
    if (!binds || !binds.length) {
      items.push({ a: key, b: 'not published' });
      continue;
    }
    for (const b of binds) {
      const id = `${b.HostPort}/${proto}`;
      if (seen.has(id)) continue; // the IPv6 twin of an IPv4 binding
      seen.add(id);
      const ip = b.HostIp === '::' || b.HostIp === '' ? '0.0.0.0' : b.HostIp;
      const local = ip === '127.0.0.1' || ip === '::1';
      const port = Number(b.HostPort);
      const scheme = proto !== 'tcp' ? proto : port === 443 || port === 8443 ? 'https' : 'http';
      items.push({ a: `${ip}:${b.HostPort} → ${key}`, b: local ? 'local only' : scheme, href: proto === 'tcp' && !local ? portURL(port) : undefined });
    }
  }
  if (!items.length && !Object.keys(ins.Config.ExposedPorts ?? {}).length) return <Card title="Ports" none="No ports." />;
  return (
    <section class="card" aria-label="Ports">
      <h2>Ports</h2>
      {items.length
        ? items.map((i) => (
            <div class="item" key={i.a}>
              <span title={i.a}>{i.a}</span>
              <span class="b">{i.b}</span>
              {i.href ? (
                <a class="btn xs" style="display: inline-flex; align-items: center" href={i.href} target="_blank" rel="noopener external">
                  Open
                </a>
              ) : null}
            </div>
          ))
        : Object.keys(ins.Config.ExposedPorts ?? {}).map((p) => (
            <div class="item" key={p}>
              <span>{p}</span>
              <span class="b">not published</span>
            </div>
          ))}
    </section>
  );
}

function MountBrowse({ href }: { href: string | null }) {
  return href ? (
    <a class="btn xs" href={href}>
      Browse
    </a>
  ) : (
    <button type="button" class="btn xs" disabled title="Start the container to browse this folder">
      Browse
    </button>
  );
}

function MountsCard({ ins, host }: { ins: Inspect; host: string }) {
  const ms = ins.Mounts ?? [];
  const folders = locations.value[host]?.data?.folders;
  // Bind mounts open in the host folder that holds them, when Docklet has one.
  useEffect(() => {
    if (!folders && ms.some((m) => m.Type === 'bind')) void refreshLocations(host);
  }, [host]);
  if (!ms.length) return <Card title="Mounts" none="No mounts." />;
  return (
    <section class="card" aria-label="Mounts">
      <h2>Mounts</h2>
      {ms.map((m) => {
        const a = `${m.Type === 'volume' ? m.Name : m.Source || m.Type} → ${m.Destination}`;
        return (
          <div class="item" key={m.Destination}>
            <span title={a}>{a}</span>
            <span class="b">
              {m.Type}
              {m.RW ? '' : ' · read-only'}
            </span>
            {m.Type === 'volume' || m.Type === 'bind' ? <MountBrowse href={mountHref(m, { id: ins.Id, running: ins.State.Running, folders: folders ?? [] })} /> : null}
          </div>
        );
      })}
    </section>
  );
}

function NetworksCard({ ins }: { ins: Inspect }) {
  const ns = Object.entries(ins.NetworkSettings.Networks ?? {});
  if (!ns.length) return <Card title="Networks" none="Not connected to a network." />;
  return (
    <section class="card" aria-label="Networks">
      <h2>Networks</h2>
      {ns.map(([n, v]) => (
        <div class="item" key={n}>
          <span>{n}</span>
          <span class="b">{v.IPAddress || (ins.State.Running ? '—' : 'no address while stopped')}</span>
        </div>
      ))}
    </section>
  );
}

function LabelsCard({ ins }: { ins: Inspect }) {
  const [all, setAll] = useState(false);
  const ls = Object.entries(ins.Config.Labels ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (!ls.length) return <Card title="Labels" none="No labels." />;
  const shown = all ? ls : ls.slice(0, 6);
  return (
    <section class="card" aria-label="Labels">
      <h2>Labels</h2>
      {shown.map(([k, v]) => (
        <div class="item" key={k}>
          <span title={k}>{k}</span>
          <span class="b" title={v} style="max-width: 45%; overflow: hidden; text-overflow: ellipsis">
            {v || '""'}
          </span>
        </div>
      ))}
      {ls.length > 6 ? (
        <button type="button" class="btn link" style="align-self: flex-start; font-size: 12px; font-weight: 400" onClick={() => setAll(!all)}>
          {all ? 'Show fewer' : `Show all ${ls.length}`}
        </button>
      ) : null}
    </section>
  );
}

function Card({ title, none }: { title: string; none: string }) {
  return (
    <section class="card" aria-label={title}>
      <h2>{title}</h2>
      <span class="none">{none}</span>
    </section>
  );
}
