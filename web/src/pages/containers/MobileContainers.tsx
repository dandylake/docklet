// Containers on a phone (boards Mobile · Containers and Containers selecting):
// search, chips with live counts, Compose projects as cards with the ones that have
// problems first, and rows with a ⋮ sheet. Swiping a row left shows Restart and
// Stop; Select switches to select mode for bulk Start, Stop, Restart and Remove.
// The data, stats and actions are the desktop page's.
import { useSignal } from '@preact/signals';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { hostPath } from '../../lib/api';
import { containerHref, currentHost, hostLabel, isDocklet, withHost } from '../../lib/hosts';
import { query, setQuery } from '../../lib/router';
import { useHostList } from '../../lib/useHostList';
import { useTick } from '../../lib/hooks';
import { bytes, plural } from '../../lib/format';
import { locationHref } from '../../lib/files';
import { type Action, type Container, type StateFilter, byStateThenName, ING, isUp, kindLabel, matchesText, passes, publishedPorts } from '../../lib/containers';
import { HeadButton, HostLine, MobilePage, MobileSearch } from '../../components/MobilePage';
import { ChipRow } from '../../components/ChipRow';
import { GroupList } from '../../components/GroupList';
import { RowMenu, type SheetAction } from '../../components/RowMenu';
import { SwipeRow } from '../../components/SwipeRow';
import { ActionBar, SelectHeader, SelectTick } from '../../components/SelectBar';
import { openDialog } from '../../components/Dialog';
import { DockerUnreachable, LoadError } from '../../components/States';
import { FolderIcon, MenuLinesIcon, PlayIcon, RefreshIcon, StopIcon, TerminalIcon, TrashIcon } from '../../components/icons';
import { type RowTools, bulkAction, useRowTools } from './Containers';
import { RemoveDialog, openRemove } from './RemoveDialog';

const CHIPS: { value: StateFilter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'attention', label: 'Needs attention' },
  { value: 'running', label: 'Running' },
  { value: 'stopped', label: 'Stopped' },
];

/**
 * Keeps keys in the order they were first seen, so a list doesn't jump under a
 * thumb when things change state. Keys seen for the first time go at the end, in
 * sorted's order.
 */
export function stableOrder(seen: Map<string, number>, sorted: string[]): string[] {
  for (const k of sorted) if (!seen.has(k)) seen.set(k, seen.size);
  return [...sorted].sort((a, b) => seen.get(a)! - seen.get(b)!);
}

/** 0 when something in the group is down, 1 when something is unhealthy, 2 when all is well. */
function severity(cs: Container[]) {
  let n = 2;
  for (const c of cs) if (c.attention) n = Math.min(n, kindLabel(c).tone === 'red' ? 0 : 1);
  return n;
}

/** Up and down: the swipe's and the sheet's Stop, or Start when it's stopped. */
const canStop = (c: Container) => isUp(c.kind) || c.kind === 'crashloop';

export function MobileContainers() {
  const host = currentHost.value;
  const q = query.value;
  const filter = (q.get('state') as StateFilter) || 'all';
  const text = q.get('q') ?? '';
  const project = q.get('project') ?? '';
  const list = useHostList<Container[]>(host, hostPath(host, 'containers'), ['container']);
  const tools = useRowTools(host, list.reload);
  const [selecting, setSelecting] = useState(false);
  const selection = useSignal(new Set<string>());
  const collapsed = useSignal(new Set<string>());
  // Project order, fixed the first time each project shows on this host.
  const order = useRef({ host, seen: new Map<string, number>() });
  if (order.current.host !== host) order.current = { host, seen: new Map() };
  useTick(30000);

  const all = list.data;
  const inProject = useMemo(() => (all ?? []).filter((c) => !project || c.project === project), [all, project]);
  const counts = useMemo(() => {
    const n = { all: 0, running: 0, attention: 0, stopped: 0 };
    for (const c of inProject) for (const f of CHIPS) if (passes(c, f.value)) n[f.value]++;
    return n;
  }, [inProject]);
  const visible = useMemo(() => inProject.filter((c) => passes(c, filter) && matchesText(c, text)).sort(byStateThenName), [inProject, filter, text]);

  // Groups with the worst problems first (down, then unhealthy), then by name,
  // standalone last; once placed, a group keeps its place.
  const groups = useMemo(() => {
    if (!all) return [];
    const by = new Map<string, Container[]>();
    for (const c of all) by.set(c.project ?? '', [...(by.get(c.project ?? '') ?? []), c]);
    const sorted = [...by.keys()].sort((a, b) => {
      if (a === '' || b === '') return a === '' ? 1 : -1;
      return severity(by.get(a)!) - severity(by.get(b)!) || a.localeCompare(b);
    });
    return stableOrder(order.current.seen, sorted)
      .map((k) => ({ key: k, total: by.get(k)!, rows: visible.filter((c) => (c.project ?? '') === k) }))
      .filter((g) => g.rows.length);
  }, [all, visible]);

  // Drop selections that no longer exist; leave select mode when the host changes.
  useEffect(() => {
    if (!all || !selection.value.size) return;
    const ids = new Set(all.map((c) => c.id));
    const kept = [...selection.value].filter((id) => ids.has(id));
    if (kept.length !== selection.value.size) selection.value = new Set(kept);
  }, [all]);
  useEffect(() => stopSelecting(), [host]);

  const stopSelecting = () => {
    setSelecting(false);
    selection.value = new Set();
  };
  const toggle = (c: Container, on: boolean) => {
    const s = new Set(selection.value);
    if (on) s.add(c.id);
    else s.delete(c.id);
    selection.value = s;
  };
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
  const chosen = (all ?? []).filter((c) => selection.value.has(c.id));
  const n = chosen.length;

  const running = all?.filter((c) => isUp(c.kind)).length ?? 0;
  const sub = <HostLine host={host}>{all ? `${running} of ${all.length} running` : ''}</HostLine>;

  if (list.unreachable) {
    return (
      <MobilePage title="Containers" sub={sub}>
        <DockerUnreachable host={hostLabel(host)} error={list.error?.message ?? undefined} onRetry={list.reload} />
      </MobilePage>
    );
  }

  const head = selecting ? (
    <SelectHeader
      count={n}
      total={visible.length}
      noun="containers"
      onAll={(on) => (selection.value = new Set(on ? visible.map((c) => c.id) : []))}
      onDone={stopSelecting}
    />
  ) : undefined;

  return (
    <MobilePage
      title="Containers"
      sub={sub}
      head={head}
      class="mctrs"
      actions={
        <HeadButton onClick={() => setSelecting(true)} disabled={!all?.length}>
          Select
        </HeadButton>
      }
      below={
        <>
          <MobileSearch label="Filter containers" placeholder="Name, image or port" value={text} onValue={(v) => setQuery({ q: v || null })} />
          <ChipRow
            label="Filter by state"
            value={filter}
            onChange={(v) => setQuery({ state: v === 'all' ? null : v })}
            options={CHIPS.map((f) => ({ ...f, count: all ? counts[f.value] : undefined, tone: f.value === 'attention' ? ('amber' as const) : undefined }))}
          />
          {project ? (
            <span class="fchip mfchip">
              Project <span class="mono">{project}</span>
              <button type="button" onClick={() => setQuery({ project: null })} aria-label={`Show all projects, not only ${project}`}>
                Clear
              </button>
            </span>
          ) : null}
        </>
      }
    >
      {list.error && !all ? (
        <LoadError title="Couldn't load containers" message={list.error.message} onRetry={list.reload} />
      ) : !all ? (
        <p class="mempty mpad">Loading containers…</p>
      ) : !all.length ? (
        <div class="mnone">
          <b>No containers yet</b>
          <span>
            Paste a <span class="mono">docker run</span> command or a Compose file to start one.
          </span>
          <a class="mhbtn" href={withHost('/run', host)}>
            Run…
          </a>
        </div>
      ) : !visible.length ? (
        <div class="mnone">
          <b>Nothing matches</b>
          <button type="button" class="mtextbtn" onClick={() => setQuery({ state: null, q: null, project: null })}>
            Clear the filters
          </button>
        </div>
      ) : (
        groups.map((g) => {
          const up = g.total.filter((c) => isUp(c.kind)).length;
          const bad = g.total.filter((c) => c.attention).length;
          const open = !collapsed.value.has(g.key);
          return (
            <GroupList
              key={g.key || '\u0000'}
              title={g.key || 'Standalone'}
              label={g.key ? `Project ${g.key}` : 'Standalone containers'}
              summary={`· ${up} of ${g.total.length} running`}
              note={bad ? `${bad} ${bad === 1 ? 'needs' : 'need'} attention` : undefined}
              noteTone="amber"
              collapse={{
                open,
                onToggle: () => {
                  const s = new Set(collapsed.value);
                  if (open) s.add(g.key);
                  else s.delete(g.key);
                  collapsed.value = s;
                },
              }}
            >
              {g.rows.map((c) => (
                <Row key={c.id} host={host} c={c} tools={tools} selecting={selecting} selected={selection.value.has(c.id)} onSelect={(on) => toggle(c, on)} onRemove={() => remove([c])} />
              ))}
            </GroupList>
          );
        })
      )}
      {all?.length && !selecting ? <p class="mfoot">Swipe a row left for Restart and Stop · tap for details</p> : null}
      {selecting ? (
        <ActionBar
          label="Selected containers"
          note={n ? `${n} selected` : 'Tap containers to select them'}
          actions={[
            { label: 'Start', disabled: !n, onClick: () => bulkAction(host, chosen, 'start', tools.setBusy, list.reload) },
            { label: 'Stop', disabled: !n, onClick: () => bulkAction(host, chosen, 'stop', tools.setBusy, list.reload) },
            { label: 'Restart', disabled: !n, onClick: () => bulkAction(host, chosen, 'restart', tools.setBusy, list.reload) },
            { label: 'Remove', danger: true, disabled: !n, onClick: () => remove(chosen) },
          ]}
        />
      ) : null}
    </MobilePage>
  );
}

/** What a stopped row shows where a running one shows its memory. */
function downWord(c: Container) {
  if (c.kind === 'crashloop') return plural(c.restartCount, 'restart');
  if (c.kind === 'exited') return `exited ${c.exitCode}`;
  if (c.kind === 'created') return 'created';
  return 'stopped';
}

function Row(props: { host: string; c: Container; tools: RowTools; selecting: boolean; selected: boolean; onSelect: (on: boolean) => void; onRemove: () => void }) {
  const { host, c, tools, selecting, selected } = props;
  const k = kindLabel(c);
  const up = isUp(c.kind);
  const stats = tools.stats.value[c.id];
  const busy = tools.busy[c.id];
  const port = publishedPorts(c)[0];
  const near = up && stats && c.memLimit > 0 && stats.mem / c.memLimit >= 0.8;
  const stop: Action = canStop(c) ? 'stop' : 'start';
  const href = containerHref(c.name, undefined, host);
  // Part of Docklet: it can't stop, remove or run console commands in its own containers.
  const self = isDocklet(host, c);
  const notSelf = self ? { disabled: true, note: 'Part of Docklet: do that on the host' } : {};

  const actions = (): SheetAction[] => [
    { label: 'Restart', icon: <RefreshIcon size={18} />, disabled: !!tools.busy[c.id], onSelect: () => tools.act(c, 'restart') },
    stop === 'stop'
      ? { label: 'Stop', icon: <StopIcon size={18} />, disabled: !!tools.busy[c.id], onSelect: () => tools.act(c, 'stop'), ...notSelf }
      : { label: 'Start', icon: <PlayIcon size={18} />, disabled: !!tools.busy[c.id], onSelect: () => tools.act(c, 'start') },
    { label: 'Logs', icon: <MenuLinesIcon size={18} />, href: containerHref(c.name, 'logs', host) },
    self ? { label: 'Console', icon: <TerminalIcon size={18} />, ...notSelf } : { label: 'Console', icon: <TerminalIcon size={18} />, href: containerHref(c.name, 'console', host) },
    c.state === 'running'
      ? { label: 'Files', icon: <FolderIcon size={18} />, href: locationHref('ctr:' + c.id, '/', host) }
      : { label: 'Files', icon: <FolderIcon size={18} />, disabled: true, note: 'Start it to browse its files' },
    { label: 'Remove…', icon: <TrashIcon size={18} />, danger: true, onSelect: props.onRemove, ...notSelf },
  ];

  const right = busy ? (
    <span class="mcright">
      <span class="mcmem text-2">{ING[busy]}…</span>
    </span>
  ) : up ? (
    <span class="mcright">
      <span class={'mcmem' + (near ? ' amber' : '')}>{stats ? bytes(stats.mem) : '—'}</span>
      <span class="mccpu">{stats ? `${stats.cpu.toFixed(1)}% CPU` : ''}</span>
    </span>
  ) : (
    <span class="mcright">
      <span class={'mcmem ' + (k.tone === 'red' ? 'red' : 'muted')}>{downWord(c)}</span>
    </span>
  );

  const body = (
    <>
      <span class={'mcdot ' + k.tone + (c.kind === 'running' ? ' glow' : '')} aria-hidden="true" />
      <span class="mctext">
        <span class="mcname">
          <b>{c.name}</b>
          {self ? <span class="pill gray">Docklet</span> : null}
          {c.kind !== 'running' ? <span class={'pill ' + k.tone}>{c.kind === 'oom' ? 'Out of memory' : k.word}</span> : null}
        </span>
        <span class="mcsub">
          {c.image}
          {port ? ` · :${port.port}` : ''}
        </span>
      </span>
      {right}
    </>
  );

  if (selecting) {
    return (
      <div class={'mcrow' + (selected ? ' on' : '')}>
        <SelectTick on={selected} label={`Select ${c.name}`} onChange={props.onSelect} />
        <button type="button" class="mcmain" tabIndex={-1} aria-hidden="true" onClick={() => props.onSelect(!selected)}>
          {body}
        </button>
      </div>
    );
  }
  return (
    <SwipeRow
      actions={[
        { label: 'Restart', icon: <RefreshIcon size={18} />, disabled: !!busy, onSelect: () => tools.act(c, 'restart') },
        stop === 'stop'
          ? { label: 'Stop', icon: <StopIcon size={18} />, danger: true, disabled: !!busy || self, onSelect: () => tools.act(c, 'stop') }
          : { label: 'Start', icon: <PlayIcon size={18} />, disabled: !!busy, onSelect: () => tools.act(c, 'start') },
      ]}
    >
      <div class="mcrow">
        <a class="mcmain" href={href}>
          {body}
        </a>
        <RowMenu buttonLabel={`More actions for ${c.name}`} title={c.name} sub={c.image} actions={actions} />
      </div>
    </SwipeRow>
  );
}
