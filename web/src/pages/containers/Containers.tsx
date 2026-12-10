// Containers list (board 02): state filters with counts, text filter, grouping by
// Compose project, live CPU and memory, bulk actions, and per-row actions.
import { HostSwitcher } from '../../components/HostSwitcher';
import { type Signal, useSignal } from '@preact/signals';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { hostPath } from '../../lib/api';
import { type Host, DOCKLET_SELF, containerHref, currentHost, hostLabel, hosts, isAway, isDocklet, showingAll, withHost } from '../../lib/hosts';
import { query, setQuery } from '../../lib/router';
import { live } from '../../lib/stream';
import { type HostList, useEachHost, useHostList } from '../../lib/useHostList';
import { useTick } from '../../lib/hooks';
import { ago, bytes, duration, plural } from '../../lib/format';
import {
  type Action,
  type Container,
  type StateFilter,
  byStateThenName,
  containerAction,
  ING,
  isUp,
  kindLabel,
  matchesText,
  PAST,
  passes,
  portURL,
  publishedPorts,
} from '../../lib/containers';
import { Segmented } from '../../components/Segmented';
import { FilterBox } from '../../components/FilterBox';
import { type Column, type Group, SelectionBar, Table } from '../../components/Table';
import { StatusDot } from '../../components/Status';
import { MenuButton } from '../../components/Menu';
import { openDialog } from '../../components/Dialog';
import { notify } from '../../components/Toasts';
import { DockerUnreachable, EmptyState, LoadError, NoMatch } from '../../components/States';
import { locationHref } from '../../lib/files';
import { navigate } from '../../lib/router';
import { RemoveDialog, openRemove } from './RemoveDialog';
import { pauseActions } from '../../components/OfflineBanner';
import { narrow } from '../../lib/viewport';
import { MobileContainers } from './MobileContainers';

interface Brief {
  cpu: number;
  mem: number;
  memLimit: number;
}

const FILTERS: { value: StateFilter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'running', label: 'Running' },
  { value: 'attention', label: 'Needs attention' },
  { value: 'stopped', label: 'Stopped' },
];

/** Runs an action with a toast for the result; returns when Docker has answered. */
export async function runAction(host: string, c: Pick<Container, 'id' | 'name'>, action: Action) {
  const t0 = Date.now();
  try {
    await containerAction(host, c.id, action);
    const s = Math.max(1, Math.round((Date.now() - t0) / 1000));
    notify.ok(`${PAST[action]} ${c.name}`, action === 'restart' || action === 'stop' ? `Took ${plural(s, 'second')}.` : undefined);
  } catch (e) {
    notify.err(`Couldn't ${action} ${c.name}`, (e as Error).message);
  }
}

/** What a host's rows need: live CPU and memory, which rows are busy, and actions. */
export interface RowTools {
  stats: Signal<Record<string, Brief>>;
  busy: Record<string, Action>;
  setBusy: (f: (b: Record<string, Action>) => Record<string, Action>) => void;
  act: (c: Container, a: Action) => Promise<void>;
  groupAct: (items: Container[], a: Action, label: string) => Promise<void>;
}

export function useRowTools(host: string, reload: () => Promise<void>): RowTools {
  const stats = useSignal<Record<string, Brief>>({});
  const [busy, setBusy] = useState<Record<string, Action>>({});
  useEffect(
    () =>
      live.subscribe(`stats/${host}`, (m) => {
        if (m.type === 'stats') stats.value = m.data ?? {};
      }),
    [host],
  );
  const act = async (c: Container, a: Action) => {
    setBusy((b) => ({ ...b, [c.id]: a }));
    await runAction(host, c, a);
    setBusy((b) => {
      const n = { ...b };
      delete n[c.id];
      return n;
    });
    reload();
  };
  const groupAct = async (items: Container[], a: Action, label: string) => {
    // Stop all leaves Docklet running: it can't stop itself.
    const todo = items.filter((c) => (a === 'stop' ? (isUp(c.kind) || c.kind === 'crashloop') && !isDocklet(host, c.id) : true));
    if (!todo.length) {
      notify.info(`Nothing running in ${label}`);
      return;
    }
    setBusy((b) => ({ ...b, ...Object.fromEntries(todo.map((c) => [c.id, a])) }));
    const failed: string[] = [];
    await Promise.all(todo.map((c) => containerAction(host, c.id, a).catch((e: Error) => failed.push(`${c.name}: ${e.message}`))));
    setBusy(() => ({}));
    reload();
    if (failed.length) notify.err(`Couldn't ${a} everything in ${label}`, failed.join('\n'));
    else notify.ok(`${PAST[a]} ${label}`, plural(todo.length, 'container'));
  };
  return { stats, busy, setBusy, act, groupAct };
}

/** The list's columns for one host's containers. */
function containerColumns(host: string, t: RowTools, remove: (cs: Container[]) => void): Column<Container>[] {
  return [
    {
      key: 'name',
      header: 'Name',
      class: 'nowrap',
      cell: (c) => (
        <>
          <a href={containerHref(c.name, undefined, host)} style="font-weight: 500">
            {c.name}
          </a>
          {isDocklet(host, c.id) ? (
            <span class="chip" style="margin-left: 8px" title={DOCKLET_SELF}>
              Docklet
            </span>
          ) : null}
          <div class="sub">{c.image}</div>
        </>
      ),
    },
    {
      key: 'state',
      header: 'State',
      class: 'nowrap',
      cell: (c) => {
        const k = kindLabel(c);
        return (
          <StatusDot tone={k.tone} strong={k.strong}>
            {t.busy[c.id] ? ING[t.busy[c.id]] + '…' : k.word}
          </StatusDot>
        );
      },
    },
    {
      key: 'cpu',
      header: 'CPU',
      class: 'r mono',
      cell: (c) => {
        const s = t.stats.value[c.id];
        return isUp(c.kind) && s ? `${s.cpu.toFixed(1)}%` : '—';
      },
    },
    {
      key: 'mem',
      header: 'Memory',
      class: 'r mono nowrap',
      cell: (c) => {
        const s = t.stats.value[c.id];
        if (!isUp(c.kind)) return c.memLimit ? `limit ${bytes(c.memLimit)}` : '—';
        if (!s) return '—';
        const near = c.memLimit > 0 && s.mem / c.memLimit >= 0.8;
        return <span class={near ? 'amber' : undefined}>{bytes(s.mem) + (c.memLimit ? ' / ' + bytes(c.memLimit) : '')}</span>;
      },
    },
    {
      key: 'ports',
      header: 'Ports',
      class: 'mono nowrap',
      cell: (c) => {
        const ps = publishedPorts(c);
        if (!ps.length) return <span class="muted">—</span>;
        return ps.map((p) =>
          p.local || p.proto !== 'tcp' ? (
            <span key={p.port} class="text-2" style="margin-right: 8px" title={p.local ? 'Bound to 127.0.0.1 on the host' : p.proto.toUpperCase()}>
              {p.port}
              {p.proto !== 'tcp' ? '/' + p.proto : ''}
            </span>
          ) : (
            <a key={p.port} href={portURL(p.port)} target="_blank" rel="noopener external" class="blue" style="margin-right: 8px" title={`Open port ${p.port} → ${p.inner}`}>
              {p.port}
            </a>
          ),
        );
      },
    },
    {
      key: 'uptime',
      header: 'Uptime',
      class: 'mono nowrap text-2',
      cell: (c) => (isUp(c.kind) && c.startedAt ? duration(Date.now() - new Date(c.startedAt).getTime()) : '—'),
    },
    {
      key: 'restarts',
      header: 'Restarts',
      class: 'r mono',
      cell: (c) => <span class={c.restartCount > 2 ? 'red' : 'text-2'}>{c.restartCount}</span>,
    },
    {
      key: 'actions',
      header: 'Actions',
      class: 'actions',
      cell: (c) => {
        const up = isUp(c.kind) || c.kind === 'crashloop';
        const a: Action = up ? 'stop' : 'start';
        const self = isDocklet(host, c.id);
        return (
          <>
            <a class="btn row" href={containerHref(c.name, 'logs', host)}>
              Logs
            </a>
            {c.state === 'running' ? (
              <a class="btn row" href={locationHref('ctr:' + c.id, '/', host)}>
                Files
              </a>
            ) : (
              <button type="button" class="btn row" disabled title="Start it to browse its files">
                Files
              </button>
            )}
            <button type="button" class="btn row" style="min-width: 54px" disabled={!!t.busy[c.id] || (self && up)} title={self && up ? DOCKLET_SELF : undefined} onClick={() => t.act(c, a)}>
              {t.busy[c.id] === a ? <span class="spinner" aria-label={ING[a]} /> : up ? 'Stop' : 'Start'}
            </button>
            <MenuButton
              label={`More actions for ${c.name}`}
              items={[
                { label: 'Restart', onSelect: () => t.act(c, 'restart'), disabled: !!t.busy[c.id] },
                { label: 'Details', onSelect: () => navigate(containerHref(c.name, 'details', host)) },
                'sep',
                { label: 'Remove…', danger: true, onSelect: () => remove([c]), disabled: self, title: self ? DOCKLET_SELF : undefined },
              ]}
            />
          </>
        );
      },
    },
  ];
}

/** Rows grouped by Compose project, standalone containers last. */
function projectGroups(visible: Container[], all: Container[], t: RowTools): Group<Container>[] {
  const by = new Map<string, Container[]>();
  for (const c of visible) {
    const k = c.project ?? '';
    by.set(k, [...(by.get(k) ?? []), c]);
  }
  const keys = [...by.keys()].sort((a, b) => (a === '' ? 1 : b === '' ? -1 : a.localeCompare(b)));
return keys.map((k) => {
    const total = all.filter((c) => (c.project ?? '') === k);
    const running = total.filter((c) => isUp(c.kind)).length;
    const bad = total.filter((c) => c.attention).length;
    const label = k || 'standalone';
    return {
      key: k || '\u0000standalone',
      label,
      rows: by.get(k)!,
      header: (
        <>
          <span style="font-weight: 600">{k || 'Standalone'}</span>
          <span class="muted" style="margin-left: 10px">
            {k ? 'Compose project' : 'No project'} · {running} of {total.length} running
          </span>
          {bad ? (
            <span class="amber" style="margin-left: 10px">
              {bad} {bad === 1 ? 'needs' : 'need'} attention
            </span>
          ) : null}
        </>
      ),
      actions: (
        <>
          <button type="button" class="btn ghost sm" style="height: 24px; padding: 0 8px" onClick={() => t.groupAct(total, 'restart', k || 'standalone containers')}>
            Restart all
          </button>
          <button type="button" class="btn ghost sm" style="height: 24px; padding: 0 8px" onClick={() => t.groupAct(total, 'stop', k || 'standalone containers')}>
            Stop all
          </button>
        </>
      ),
    };
  });
}

/** The selected containers' bulk Start, Stop or Restart; ones already there are skipped. */
export async function bulkAction(host: string, chosen: Container[], a: Action, setBusy: RowTools['setBusy'], reload: () => unknown) {
  const todo = chosen.filter((c) => (a === 'start' ? !isUp(c.kind) : a === 'stop' ? (isUp(c.kind) || c.kind === 'crashloop') && !isDocklet(host, c.id) : true));
  if (!todo.length) {
    notify.info(a === 'start' ? 'Already running' : a === 'stop' ? 'Already stopped' : 'Nothing to do');
    return;
  }
  setBusy((b) => ({ ...b, ...Object.fromEntries(todo.map((c) => [c.id, a])) }));
  const failed: string[] = [];
  await Promise.all(todo.map((c) => containerAction(host, c.id, a).catch((e: Error) => failed.push(`${c.name}: ${e.message}`))));
  setBusy(() => ({}));
  reload();
  if (failed.length) notify.err(`Couldn't ${a} ${plural(failed.length, 'container')}`, failed.join('\n'));
  else notify.ok(`${PAST[a]} ${plural(todo.length, 'container')}`);
}

export function Containers() {
  // A phone shows one host at a time, in its own layout.
  if (narrow.value) return <MobileContainers />;
  return showingAll() ? <AllContainers /> : <HostContainers />;
}

function HostContainers() {
  const host = currentHost.value;
  const q = query.value;
  const filter = (q.get('state') as StateFilter) || 'all';
  const text = q.get('q') ?? '';
  const grouped = q.get('group') !== 'none';
  // One Compose project, from Open project in the Run dialog.
  const project = q.get('project') ?? '';
  const list = useHostList<Container[]>(host, hostPath(host, 'containers'), ['container']);
  const selection = useSignal(new Set<string>());
  const collapsed = useSignal(new Set<string>());
  const tools = useRowTools(host, list.reload);
  const { setBusy } = tools;
  useTick(30000); // uptimes

  const all = list.data;
  // Drop selections that no longer exist.
  useEffect(() => {
    if (!all || !selection.value.size) return;
    const ids = new Set(all.map((c) => c.id));
    const kept = [...selection.value].filter((id) => ids.has(id));
    if (kept.length !== selection.value.size) selection.value = new Set(kept);
  }, [all]);

  const counts = useMemo(() => {
    const c = { all: 0, running: 0, attention: 0, stopped: 0 };
    for (const x of all ?? []) for (const f of FILTERS) if ((!project || x.project === project) && passes(x, f.value)) c[f.value]++;
    return c;
  }, [all, project]);

  const visible = useMemo(
    () => (all ? all.filter((c) => (!project || c.project === project) && passes(c, filter) && matchesText(c, text)).sort(byStateThenName) : undefined),
    [all, filter, text, project],
  );

  const bulk = (a: Action) => bulkAction(host, (all ?? []).filter((c) => selection.value.has(c.id)), a, setBusy, list.reload);

  const remove = (sel: Container[]) =>
    openRemove(host, sel, (cs) =>
      openDialog((close) => (
      <RemoveDialog
        host={host}
        containers={cs}
        onClose={close}
        onRemoved={() => {
          const s = new Set(selection.value);
          cs.forEach((c) => s.delete(c.id));
          selection.value = s;
          list.reload();
        }}
      />
    )),
  );

  const columns = containerColumns(host, tools, remove);

  const groups = grouped && visible && all ? projectGroups(visible, all, tools) : undefined;

  const projects = new Set((all ?? []).map((c) => c.project).filter(Boolean)).size;
  const name = hostLabel(host);
  const n = selection.value.size;
  const chosen = (all ?? []).filter((c) => selection.value.has(c.id));
  const clear = () => setQuery({ state: null, q: null, project: null });

  if (list.unreachable) {
    return (
      <section class="page" aria-label="Containers">
        <DockerUnreachable host={name} error={list.error?.message ?? undefined} onRetry={list.reload} />
      </section>
    );
  }

  return (
    <section class="page" aria-label="Containers">
      <div class="toolbar">
        <div class="title">
          <h1>Containers</h1>
          <span class="sub">
            <HostSwitcher host={host} all />
            {all ? ` · ${plural(all.length, 'container')}${projects ? ` in ${plural(projects, 'project')}` : ''}` : ''}
          </span>
        </div>
        <Segmented
          label="Filter by state"
          value={filter}
          onChange={(v) => setQuery({ state: v === 'all' ? null : v })}
          options={FILTERS.map((f) => ({ value: f.value, label: f.label, count: all ? counts[f.value] : undefined, countClass: f.value === 'attention' && counts.attention ? 'amber' : undefined }))}
        />
        <FilterBox label="Filter containers" placeholder="Filter by name, image or port" value={text} onValue={(v) => setQuery({ q: v || null })} />
        {project ? (
          <span class="fchip">
            Project <span class="mono">{project}</span>
            <button type="button" onClick={() => setQuery({ project: null })} aria-label={`Show all projects, not only ${project}`}>
              Clear
            </button>
          </span>
        ) : null}
        <div class="end">
          <span class="muted" style="font-size: 12px">
            Group
          </span>
          <Segmented label="Grouping" value={grouped ? 'project' : 'none'} onChange={(v) => setQuery({ group: v === 'none' ? 'none' : null })} options={[{ value: 'project', label: 'Project' }, { value: 'none', label: 'None' }]} />
        </div>
      </div>
      <SelectionBar count={n} onClear={() => (selection.value = new Set())}>
        <button type="button" class="btn sm" onClick={() => bulk('start')}>
          Start
        </button>
        <button type="button" class="btn sm" onClick={() => bulk('stop')}>
          Stop
        </button>
        <button type="button" class="btn sm" onClick={() => bulk('restart')}>
          Restart
        </button>
        <button type="button" class="btn sm danger-text" onClick={() => remove(chosen)}>
          Remove…
        </button>
      </SelectionBar>
      {list.error && !all ? (
        <LoadError title="Couldn't load containers" message={list.error.message} onRetry={list.reload} />
      ) : (
        <Table
          label="Containers"
          columns={columns}
          rows={visible}
          groups={groups}
          collapsed={collapsed}
          rowKey={(c) => c.id}
          selection={selection}
          selectLabel={(c) => `Select ${c.name}`}
          minWidth={1080}
          loadingLabel="Loading containers…"
          empty={
            all && all.length === 0 ? (
              <EmptyState title="No containers yet" action={<a class="btn" href={withHost('/run', host)}>Run…</a>}>
                Paste a <span class="mono">docker run</span> command or a Compose file to start one.
              </EmptyState>
            ) : (
              <NoMatch query={text || undefined} onClear={clear}>
                Filtering {filter === 'all' ? 'all' : FILTERS.find((f) => f.value === filter)!.label.toLowerCase()} containers by name, image and port.
              </NoMatch>
            )
          }
        />
      )}
      <div class="pagefoot">
        <span>{all ? `Showing ${visible?.length ?? 0} of ${plural(all.length, 'container')}` : ' '}</span>
        <span>CPU is a share of the whole machine · stats refresh every 2 s while this page is open</span>
      </div>
    </section>
  );
}

/** Containers on every host: a section per host, grouped by Compose project inside. */
function AllContainers() {
  const q = query.value;
  const filter = (q.get('state') as StateFilter) || 'all';
  const text = q.get('q') ?? '';
  const project = q.get('project') ?? '';
  const list = hosts.value ?? [];
  const lists = useEachHost<Container[]>(
    list.map((h) => h.id),
    'containers',
    ['container'],
  );
  useTick(30000); // uptimes

  const counts = { all: 0, running: 0, attention: 0, stopped: 0 };
  let total = 0;
  for (const h of list) {
    for (const x of lists[h.id].data ?? []) {
      total++;
      for (const f of FILTERS) if ((!project || x.project === project) && passes(x, f.value)) counts[f.value]++;
    }
  }
  const clear = () => setQuery({ state: null, q: null, project: null });

  return (
    <section class="page" aria-label="Containers">
      <div class="toolbar">
        <div class="title">
          <h1>Containers</h1>
          <span class="sub">
            <HostSwitcher host={currentHost.value} all /> · {plural(total, 'container')} on {plural(list.length, 'host')}
          </span>
        </div>
        <Segmented
          label="Filter by state"
          value={filter}
          onChange={(v) => setQuery({ state: v === 'all' ? null : v })}
          options={FILTERS.map((f) => ({ value: f.value, label: f.label, count: counts[f.value], countClass: f.value === 'attention' && counts.attention ? 'amber' : undefined }))}
        />
        <FilterBox label="Filter containers" placeholder="Filter by name, image or port" value={text} onValue={(v) => setQuery({ q: v || null })} />
        {project ? (
          <span class="fchip">
            Project <span class="mono">{project}</span>
            <button type="button" onClick={() => setQuery({ project: null })} aria-label={`Show all projects, not only ${project}`}>
              Clear
            </button>
          </span>
        ) : null}
      </div>
      <div class="hsections">
        {list.map((h) => (
          <HostSection key={h.id} h={h} list={lists[h.id]} filter={filter} text={text} project={project} onClear={clear} />
        ))}
      </div>
      <div class="pagefoot">
        <span> </span>
        <span>CPU is a share of each machine · stats refresh every 2 s while this page is open</span>
      </div>
    </section>
  );
}

/** One host's part of All hosts: its name and counts, then its containers by project. */
function HostSection(props: { h: Host; list: HostList<Container[]>; filter: StateFilter; text: string; project: string; onClear: () => void }) {
  const { h, list, filter, text, project } = props;
  const tools = useRowTools(h.id, list.reload);
  const collapsed = useSignal(new Set<string>());
  const all = list.data;
  const away = isAway(h);
  const visible = useMemo(
    () => (all ? all.filter((c) => (!project || c.project === project) && passes(c, filter) && matchesText(c, text)).sort(byStateThenName) : undefined),
    [all, filter, text, project],
  );
  const remove = (cs: Container[]) => openDialog((close) => <RemoveDialog host={h.id} containers={cs} onClose={close} onRemoved={() => list.reload()} />);
  const running = all?.filter((c) => isUp(c.kind)).length ?? 0;
  const what = list.unreachable
    ? "Can't reach Docker"
    : all
      ? `${running} of ${plural(all.length, 'container')} running`
      : list.error
        ? list.error.message
        : 'Loading…';
  return (
    <section class={'hsection' + (away ? ' away' : '')} aria-label={hostLabel(h.id)} onClickCapture={away ? pauseActions : undefined}>
      <div class="hshead">
        <StatusDot tone={away ? 'gray' : list.unreachable ? 'red' : 'green'}>
          <a href={withHost('/containers', h.id)}>{h.name}</a>
        </StatusDot>
        <span class="muted">
          {h.local ? 'Local' : 'Remote'} · {what}
          {away ? ` · ${h.state === 'offline' ? 'offline' : 'reconnecting'}, last seen ${ago(h.lastSeen)}` : ''}
        </span>
      </div>
      {list.unreachable || (list.error && !all) ? null : (
        <Table
          label={`Containers on ${h.name}`}
          columns={containerColumns(h.id, tools, remove)}
          rows={visible}
          groups={visible && all ? projectGroups(visible, all, tools) : undefined}
          collapsed={collapsed}
          rowKey={(c) => c.id}
          minWidth={1080}
          loadingLabel={`Loading containers on ${h.name}…`}
          empty={all && all.length === 0 ? <p class="dnote pad">No containers on {h.name}.</p> : <NoMatch query={text || undefined} onClear={props.onClear}>Nothing on {h.name} matches.</NoMatch>}
        />
      )}
    </section>
  );
}
