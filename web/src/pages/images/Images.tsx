// Images (board 05): filters, one row per tag, Used by chips, inspect panel with
// layers, Pull image with live progress, and remove confirmations.
import { HostSub } from '../../components/HostSwitcher';
import { useSignal } from '@preact/signals';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { type ApiError, dockerPath, get, hostPath, request } from '../../lib/api';
import { containerHref, currentHost, hostLabel, withHost } from '../../lib/hosts';
import { PagePrune } from '../dashboard/PruneDialog';
import { query, setQuery } from '../../lib/router';
import { useHostList } from '../../lib/useHostList';
import { ago, bytes, plural, shortId } from '../../lib/format';
import { type Container, isUp } from '../../lib/containers';
import { type ImageRow, type ImageSummary, imageRows, layerCommand, startPull } from '../../lib/images';
import { Segmented } from '../../components/Segmented';
import { FilterBox } from '../../components/FilterBox';
import { type Column, SelectionBar, Table } from '../../components/Table';
import { Chip } from '../../components/Status';
import { ConfirmDialog, openDialog } from '../../components/Dialog';
import { notify } from '../../components/Toasts';
import { DockerUnreachable, EmptyState, LoadError, NoMatch } from '../../components/States';
import { Fact, Facts, Section, SidePanel } from '../../components/SidePanel';
import { LayersIcon } from '../../components/icons';
import { PullDialog } from './PullDialog';
import { runCommandFor } from '../../lib/run';
import { narrow } from '../../lib/viewport';
import { MobileImages } from '../resources/MobileImages';
import { useUpdates } from '../../lib/updates';

/** "Updates 7": the Image updates page, with how many the last check found. */
export function UpdatesLink({ host, class: cls = 'btn' }: { host: string; class?: string }) {
  const { data } = useUpdates(host);
  const n = data?.updates?.length ?? 0;
  return (
    <a class={cls} href={withHost('/images/updates', host)}>
      Updates
      {n ? <span class="count blue"> {n}</span> : null}
    </a>
  );
}

type Filter = 'all' | 'inuse' | 'unused' | 'dangling';
const FILTERS: { value: Filter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'inuse', label: 'In use' },
  { value: 'unused', label: 'Unused' },
  { value: 'dangling', label: 'Dangling' },
];

export function Images() {
  const host = currentHost.value;
  const q = query.value;
  const filter = (q.get('filter') as Filter) || 'all';
  const text = q.get('q') ?? '';
  const inspect = q.get('inspect');
  const images = useHostList<ImageSummary[]>(host, dockerPath(host, 'images/json'), ['image']);
  const ctrs = useHostList<Container[]>(host, hostPath(host, 'containers'), ['container']);
  const selection = useSignal(new Set<string>());

  const usedBy = useMemo(() => {
    const m = new Map<string, Container[]>();
    for (const c of ctrs.data ?? []) m.set(c.imageId, [...(m.get(c.imageId) ?? []), c]);
    return m;
  }, [ctrs.data]);
  const rows = useMemo(() => (images.data ? imageRows(images.data).sort((a, b) => b.size - a.size || a.key.localeCompare(b.key)) : undefined), [images.data]);
  const kindOf = (r: ImageRow): Filter => (r.dangling ? 'dangling' : usedBy.get(r.id)?.length ? 'inuse' : 'unused');
  const counts = { all: 0, inuse: 0, unused: 0, dangling: 0 };
  for (const r of rows ?? []) {
    counts.all++;
    counts[kindOf(r)]++;
  }
  const s = text.trim().toLowerCase();
  const visible = rows?.filter((r) => (filter === 'all' || kindOf(r) === filter) && (!s || r.key.toLowerCase().includes(s) || r.id.replace('sha256:', '').startsWith(s.replace('sha256:', ''))));

  useEffect(() => {
    if (!rows) return;
    const keys = new Set(rows.map((r) => r.key));
    const kept = [...selection.value].filter((k) => keys.has(k));
    if (kept.length !== selection.value.size) selection.value = new Set(kept);
    if (inspect && !keys.has(inspect)) setQuery({ inspect: null });
  }, [rows]);

  const reload = () => {
    images.reload();
    ctrs.reload();
  };
  if (narrow.value) return <MobileImages host={host} list={images} rows={rows} usedBy={usedBy} reload={reload} />;
  const remove = (list: ImageRow[]) => openDialog((close) => <RemoveImages host={host} rows={list} onClose={close} onDone={reload} />);
  // One background job pulls them all; its notification reports which got newer.
  const pullNewer = (list: ImageRow[]) => {
    const todo = list.filter((r) => !r.dangling);
    if (!todo.length) return notify.info('Nothing to pull', 'Untagged images have no name to pull.');
    startPull(host, todo.map((r) => r.key)).catch((e) => notify.err("Couldn't start the pull", (e as ApiError).message));
  };

  const columns: Column<ImageRow>[] = [
    {
      key: 'name',
      header: 'Repository : tag',
      class: 'nowrap',
      cell: (r) => (
        <button type="button" class="linkcell" onClick={() => setQuery({ inspect: r.key })} title="Inspect">
          {r.dangling ? (
            <span class="muted">&lt;none&gt;</span>
          ) : (
            <>
              {r.repo}
              <span class="muted">:</span>
              <span class="tagc">{r.tag}</span>
            </>
          )}
        </button>
      ),
    },
    { key: 'id', header: 'ID', class: 'mono muted', cell: (r) => shortId(r.id) },
    { key: 'size', header: 'Size', class: 'r mono nowrap', cell: (r) => bytes(r.size, 2) },
    { key: 'created', header: 'Created', class: 'nowrap text-2', cell: (r) => ago(r.created * 1000) },
    {
      key: 'used',
      header: 'Used by',
      class: 'nowrap',
      cell: (r) => {
        const us = usedBy.get(r.id) ?? [];
        if (us.length) return us.map((c) => <Chip key={c.id} name={c.name} running={isUp(c.kind)} href={containerHref(c.name)} />);
        return <span style={`font-size: 11px; color: var(--${r.dangling ? 'amber' : 'muted'})`}>{r.dangling ? 'dangling' : 'unused'}</span>;
      },
    },
    {
      key: 'actions',
      header: 'Actions',
      class: 'actions',
      cell: (r) => {
        const us = usedBy.get(r.id) ?? [];
        return (
          <>
            <a class="btn row" href={withHost(`/run?command=${encodeURIComponent(runCommandFor(r.key))}`, host)}>
              Run…
            </a>
            <button type="button" class="btn row" onClick={() => setQuery({ inspect: r.key })}>
              Inspect
            </button>
            <button type="button" class={'btn row' + (us.length ? '' : ' danger-text')} disabled={us.length > 0} title={us.length ? `Used by ${us.map((c) => c.name).join(', ')}. Remove the container first.` : undefined} onClick={() => remove([r])}>
              Remove…
            </button>
          </>
        );
      },
    },
  ];

  const name = hostLabel(host);
  if (images.unreachable) {
    return (
      <section class="page" aria-label="Images">
        <DockerUnreachable host={name} error={images.error?.message} onRetry={reload} />
      </section>
    );
  }
  const uniq = new Map((images.data ?? []).map((i) => [i.Id, i.Size]));
  const total = [...uniq.values()].reduce((a, b) => a + b, 0);
  const notInUse = counts.unused + counts.dangling;
  const chosen = (rows ?? []).filter((r) => selection.value.has(r.key));
  const inUseChosen = chosen.filter((r) => usedBy.get(r.id)?.length).length;
  const detail = inspect ? rows?.find((r) => r.key === inspect) : undefined;

  return (
    <div class="split">
      <section class="page" aria-label="Images">
        <div class="toolbar">
          <div class="title">
            <h1>Images</h1>
            <span class="sub">
              <HostSub host={host}>{rows ? `${plural(rows.length, 'image')} · ${bytes(total, 2)} · ${notInUse} not in use` : null}</HostSub>
            </span>
          </div>
          <Segmented label="Filter" value={filter} onChange={(v) => setQuery({ filter: v === 'all' ? null : v })} options={FILTERS.map((f) => ({ ...f, count: rows ? counts[f.value] : undefined }))} />
          <FilterBox label="Filter images" placeholder="Filter by name, tag or ID" value={text} onValue={(v) => setQuery({ q: v || null })} style="max-width: 300px" />
          <div class="end">
            <UpdatesLink host={host} />
            <button type="button" class="btn" onClick={() => openDialog((close) => <PullDialog host={host} onClose={close} />)}>
              Pull image…
            </button>
            <button type="button" class="btn" onClick={() => openDialog((close) => <PagePrune host={host} hostName={name} page="images" onClose={close} />)}>
              Prune unused…
            </button>
          </div>
        </div>
        <SelectionBar count={chosen.length} onClear={() => (selection.value = new Set())} note={inUseChosen ? `${inUseChosen} in use and will be skipped` : undefined}>
          <button type="button" class="btn sm" onClick={() => pullNewer(chosen)}>
            Pull newer
          </button>
          <button type="button" class="btn sm danger-text" onClick={() => remove(chosen.filter((r) => !usedBy.get(r.id)?.length))} disabled={inUseChosen === chosen.length}>
            Remove…
          </button>
        </SelectionBar>
        {images.error && !rows ? (
          <LoadError title="Couldn't load images" message={images.error.message} onRetry={reload} />
        ) : (
          <Table
            label="Images"
            columns={columns}
            rows={visible}
            rowKey={(r) => r.key}
            rowClass={(r) => 'h40' + (r.key === inspect ? ' active' : '')}
            selection={selection}
            selectLabel={(r) => `Select ${r.key}`}
            minWidth={900}
            loadingLabel="Loading images…"
            empty={
              rows && rows.length === 0 ? (
                <EmptyState icon={<LayersIcon size={28} style="color: var(--blue)" />} title="No images yet" action={<button type="button" class="btn" onClick={() => openDialog((close) => <PullDialog host={host} onClose={close} />)}>Pull image…</button>}>
                  Pull one from Docker Hub or another registry.
                </EmptyState>
              ) : (
                <NoMatch query={text || undefined} onClear={() => setQuery({ filter: null, q: null })}>
                  Filtering {FILTERS.find((f) => f.value === filter)!.label.toLowerCase()} images by name, tag and ID.
                </NoMatch>
              )
            }
          />
        )}
        <div class="pagefoot">
          <span>{rows ? `Showing ${visible?.length ?? 0} of ${plural(rows.length, 'image')}` : ' '}</span>
          <span>Images in use by a container can't be removed until the container is removed.</span>
        </div>
      </section>
      {detail ? <ImagePanel key={detail.key} host={host} row={detail} users={usedBy.get(detail.id) ?? []} onClose={() => setQuery({ inspect: null })} /> : null}
    </div>
  );
}

interface ImageInspect {
  Id: string;
  Created: string;
  Size: number;
  Os: string;
  Architecture: string;
  Variant?: string;
  Config?: { ExposedPorts?: Record<string, object> | null; Entrypoint?: string[] | null; Cmd?: string[] | null } | null;
}
interface HistoryItem {
  CreatedBy: string;
  Size: number;
}

function ImagePanel(props: { host: string; row: ImageRow; users: Container[]; onClose: () => void }) {
  const r = props.row;
  return (
    <SidePanel
      label="Image details"
      name={r.dangling ? `<none> · ${shortId(r.id)}` : r.key}
      sub={props.users.length ? `Used by ${props.users.map((c) => c.name).join(', ')}` : r.dangling ? 'Untagged and not used by any container' : 'Not used by any container'}
      onClose={props.onClose}
    >
      <ImageDetails host={props.host} row={r} />
    </SidePanel>
  );
}

/** The inspect panel's facts and layers: beside the list, or in the phone's sheet. */
export function ImageDetails(props: { host: string; row: ImageRow }) {
  const [ins, setIns] = useState<ImageInspect | null>(null);
  const [hist, setHist] = useState<HistoryItem[] | null>(null);
  const [err, setErr] = useState('');
  useEffect(() => {
    const id = encodeURIComponent(props.row.id);
    get<ImageInspect>(dockerPath(props.host, `images/${id}/json`)).then(setIns, (e: Error) => setErr(e.message));
    get<HistoryItem[]>(dockerPath(props.host, `images/${id}/history`)).then((h) => setHist([...h].reverse()), () => setHist([]));
  }, [props.row.id]);
  const max = Math.max(1, ...(hist ?? []).map((h) => h.Size));
  const r = props.row;
  return (
    <>
      <Facts>
        <Fact k="ID">sha256:{shortId(r.id)}</Fact>
        <Fact k="Size">{bytes(r.size, 2)}</Fact>
        <Fact k="Created">{ago(r.created * 1000)}</Fact>
        {ins ? <Fact k="Platform">{[ins.Os, ins.Architecture, ins.Variant].filter(Boolean).join('/')}</Fact> : null}
        {ins?.Config?.ExposedPorts && Object.keys(ins.Config.ExposedPorts).length ? <Fact k="Exposed ports">{Object.keys(ins.Config.ExposedPorts).join(', ')}</Fact> : null}
        {ins?.Config?.Entrypoint?.length ? <Fact k="Entrypoint">{ins.Config.Entrypoint.join(' ')}</Fact> : null}
        {ins?.Config?.Cmd?.length ? <Fact k="Command">{ins.Config.Cmd.join(' ')}</Fact> : null}
        {r.otherTags.length ? <Fact k="Also tagged">{r.otherTags.join(', ')}</Fact> : null}
      </Facts>
      {err ? <p class="red" style="padding: 0 16px; font-size: 12px">{err}</p> : null}
      <Section title="Layers" aside={hist ? plural(hist.length, 'layer') : '…'}>
        {(hist ?? []).map((h, i) => {
          const cmd = layerCommand(h.CreatedBy);
          return (
            <div class="layer" key={i}>
              <span>
                <span title={cmd}>{cmd}</span>
                <span>{bytes(h.Size)}</span>
              </span>
              <span class="bar3">
                <span style={`width: ${Math.max(1, (h.Size / max) * 100)}%`} />
              </span>
            </div>
          );
        })}
      </Section>
    </>
  );
}

/**
 * Removes images one at a time, untagging a tag that shares its image, then says
 * how it went. Throws with every failure, one per line.
 */
export async function removeImageRows(host: string, list: ImageRow[], onDone: () => void) {
  const failed: string[] = [];
  for (const r of list) {
    await request('DELETE', dockerPath(host, `images/${encodeURIComponent(r.dangling ? r.id : r.key)}`)).catch((e: Error) => failed.push(`${r.dangling ? shortId(r.id) : r.key}: ${e.message}`));
  }
  onDone();
  if (failed.length) throw new Error(failed.join('\n'));
  const one = list.length === 1 ? list[0] : null;
  notify.ok(one ? `Removed ${one.dangling ? 'an untagged image' : one.key}` : `Removed ${plural(list.length, 'image')}`);
}

export function RemoveImages(props: { host: string; rows: ImageRow[]; onClose: () => void; onDone: () => void }) {
  const list = props.rows;
  const one = list.length === 1 ? list[0] : null;
  const hname = hostLabel(props.host);
  const run = () => removeImageRows(props.host, list, props.onDone);
  let text: string;
  if (one?.dangling) text = `Deletes this untagged image (${bytes(one.size, 2)}) from ${hname}.`;
  else if (one && one.otherTags.length) text = `Removes the tag ${one.key}. The image stays, because ${one.otherTags.join(', ')} still ${one.otherTags.length === 1 ? 'points' : 'point'} to it.`;
  else if (one) text = `Deletes the image (${bytes(one.size, 2)}) from ${hname}. Pulling it again downloads it again.`;
  else text = `Deletes these images from ${hname}. Tags that share an image with another tag are only untagged.`;
  return (
    <ConfirmDialog title={one ? `Remove ${one.dangling ? 'this untagged image' : one.key}?` : `Remove ${plural(list.length, 'image')}?`} confirmLabel={one ? 'Remove' : `Remove ${list.length}`} danger onConfirm={run} onClose={props.onClose}>
      <p>{text}</p>
      {!one ? (
        <div class="inset" style="max-height: 200px; overflow: auto">
          {list.map((r) => (
            <span key={r.key} style="display: flex; justify-content: space-between; gap: 10px; font-size: 12px">
              <span class="mono">{r.dangling ? `<none> ${shortId(r.id)}` : r.key}</span>
              <span class="muted mono">{bytes(r.size, 2)}</span>
            </span>
          ))}
        </div>
      ) : null}
    </ConfirmDialog>
  );
}
